package tencent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

const (
	defaultTTSEndpoint = "https://tts.tencentcloudapi.com/"
	defaultASREndpoint = "https://asr.tencentcloudapi.com/"
	maxSentenceB64Len  = 3 << 20
	maxRecTaskRawBytes = 5 << 20
	maxFlashRawBytes   = 100 << 20
)

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "tencent",
		Name:            "腾讯云语音 Tencent Cloud",
		Description:     "腾讯云专用语音合成（基础/长文本/实时/双工）与语音识别（一句话/录音文件/极速版/实时大模型），支持 TC3 与流式签名",
		Category:        "builtin",
		Homepage:        "https://console.cloud.tencent.com",
		DefaultEndpoint: defaultTTSEndpoint,
		Regions: []driver.RegionOption{
			{ID: "ap-guangzhou", Label: "华南地区（广州）"},
			{ID: "ap-shanghai", Label: "华东地区（上海）"},
			{ID: "ap-beijing", Label: "华北地区（北京）"},
			{ID: "ap-singapore", Label: "亚太东南（新加坡）"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "secret_id", Label: "SecretId", Type: "string", Secret: true, Required: true, Placeholder: "AKID..."},
			{Key: "secret_key", Label: "SecretKey", Type: "string", Secret: true, Required: true, Placeholder: "输入腾讯云 SecretKey"},
			{Key: "app_id", Label: "AppId（流式 TTS / 实时及极速 ASR 必填）", Type: "string", Placeholder: "如 1250000000", Hint: "腾讯云账号 AppId（整数），用于 WebSocket 流式合成/识别与极速版 ASR"},
			{Key: "token", Label: "临时安全令牌 Token（可选）", Type: "string", Secret: true, Advanced: true, Placeholder: "STS 临时密钥可选"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			DuplexTTS:    true,
			RealtimeASR:  true,
		},
		StaticModels: d.Catalog.Models("tencent"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("tencent"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("tencent", modelID), nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func digestHex(s []byte) string {
	v := sha256.Sum256(s)
	return hex.EncodeToString(v[:])
}

func hmacSHA256(k []byte, s string) []byte {
	h := hmac.New(sha256.New, k)
	h.Write([]byte(s))
	return h.Sum(nil)
}

func hmacSHA1Base64(key, msg string) string {
	h := hmac.New(sha1.New, []byte(key))
	h.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func classifyTC3Error(code, msg string) *driver.UpstreamError {
	httpStatus := http.StatusBadGateway
	switch {
	case strings.HasPrefix(code, "AuthFailure"), strings.HasPrefix(code, "UnauthorizedOperation"):
		httpStatus = http.StatusUnauthorized
	case strings.HasPrefix(code, "RequestLimitExceeded"), strings.HasPrefix(code, "LimitExceeded"):
		httpStatus = http.StatusTooManyRequests
	case strings.HasPrefix(code, "InvalidParameter"), strings.HasPrefix(code, "MissingParameter"),
		strings.HasPrefix(code, "UnsupportedOperation"), strings.HasPrefix(code, "UnsupportedRegion"):
		httpStatus = http.StatusUnprocessableEntity
	}
	return &driver.UpstreamError{Status: httpStatus, Code: code, Message: msg}
}

// mapSpeed converts gateway multiplier [0.6, 2.5] to Tencent Speed [-2, 6] using official piecewise anchors:
// (0.6,-2), (0.8,-1), (1.0,0), (1.2,1), (1.5,2), (2.5,6).
func mapSpeed(s float64) float64 {
	type pt struct{ x, y float64 }
	anchors := []pt{
		{0.6, -2.0},
		{0.8, -1.0},
		{1.0, 0.0},
		{1.2, 1.0},
		{1.5, 2.0},
		{2.5, 6.0},
	}
	if s <= anchors[0].x {
		return anchors[0].y
	}
	last := anchors[len(anchors)-1]
	if s >= last.x {
		return last.y
	}
	for i := 0; i < len(anchors)-1; i++ {
		a, b := anchors[i], anchors[i+1]
		if s >= a.x && s <= b.x {
			ratio := (s - a.x) / (b.x - a.x)
			val := a.y + ratio*(b.y-a.y)
			return math.Round(val*100) / 100
		}
	}
	return 0
}

func (d Driver) resolveTC3Endpoint(cfg driver.ResolvedConfig, defaultURL string) (string, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = defaultURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: invalid tencent endpoint %q", driver.ErrBadConfig, base)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

func (d Driver) call(ctx context.Context, cfg driver.ResolvedConfig, defaultURL, service, version, action string, sendRegion bool, body, out any) error {
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	token := strings.TrimSpace(cfg.String("token"))
	if secretID == "" || secretKey == "" {
		return fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	endpoint, err := d.resolveTC3Endpoint(cfg, defaultURL)
	if err != nil {
		return err
	}
	u, _ := url.Parse(endpoint)
	req, data, err := upstream.JSONRequest(ctx, endpoint, "", body)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	stamp := strconv.FormatInt(now.Unix(), 10)
	date := now.Format("2006-01-02")
	scope := date + "/" + service + "/tc3_request"
	canonicalURI := u.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	contentType := "application/json"
	req.Header.Set("Content-Type", contentType)
	canonical := "POST\n" + canonicalURI + "\n" + u.RawQuery + "\ncontent-type:" + contentType + "\nhost:" + strings.ToLower(u.Host) + "\n\ncontent-type;host\n" + digestHex(data)
	sign := hmacSHA256(hmacSHA256(hmacSHA256([]byte("TC3"+secretKey), date), service), "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(sign, "TC3-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+digestHex([]byte(canonical))))

	req.Header.Set("Authorization", "TC3-HMAC-SHA256 Credential="+secretID+"/"+scope+", SignedHeaders=content-type;host, Signature="+signature)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", version)
	req.Header.Set("X-TC-Timestamp", stamp)
	if sendRegion {
		if region := strings.TrimSpace(cfg.Region); region != "" {
			req.Header.Set("X-TC-Region", region)
		}
	}
	if token != "" {
		req.Header.Set("X-TC-Token", token)
	}

	x, err := d.Transport.Do(req, "tencent."+action, endpoint+"\n"+string(data), 64<<20)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	if x.Status/100 != 2 {
		return &driver.UpstreamError{Status: x.Status, Code: "TENCENT_HTTP_ERROR", Message: strings.TrimSpace(string(x.Body)), RetryAfter: x.RetryAfter}
	}
	var env struct {
		Response json.RawMessage `json:"Response"`
	}
	if json.Unmarshal(x.Body, &env) != nil || len(env.Response) == 0 {
		return errors.New("invalid Tencent response")
	}
	var state struct {
		Error     *struct{ Code, Message string } `json:"Error"`
		RequestID string                          `json:"RequestId"`
	}
	if json.Unmarshal(env.Response, &state) != nil || state.RequestID == "" {
		return errors.New("invalid Tencent status payload")
	}
	if state.Error != nil {
		return classifyTC3Error(state.Error.Code, state.Error.Message)
	}
	return json.Unmarshal(env.Response, out)
}

var ttsExtraKeyMap = map[string]string{
	"volume":                   "Volume",
	"enable_subtitle":          "EnableSubtitle",
	"segment_rate":             "SegmentRate",
	"project_id":               "ProjectId",
	"primary_language":         "PrimaryLanguage",
	"fast_voice_type":          "FastVoiceType",
	"emotion_category":         "EmotionCategory",
	"emotion_intensity":        "EmotionIntensity",
	"enable_latex":             "EnableLatex",
	"callback_url":             "CallbackUrl",
	"voiceover_dialogue_split": "VoiceoverDialogueSplit",
	"model_type":               "ModelType",
}

func buildTTSBody(req driver.TTSRequest, includeSessionID bool) (map[string]any, error) {
	if req.Audio.Format != "wav" && req.Audio.Format != "mp3" && req.Audio.Format != "pcm" {
		return nil, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("Tencent TTS does not support format %q", req.Audio.Format),
		}
	}
	p := make(map[string]any, len(req.Extra)+10)
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		if mapped, ok := ttsExtraKeyMap[k]; ok {
			p[mapped] = v
			continue
		}
		switch strings.ToLower(k) {
		case "text", "sessionid", "voicetype", "codec", "samplerate", "speed":
			continue
		}
		p[k] = v
	}

	voiceInt, err := strconv.Atoi(strings.TrimSpace(req.Voice))
	if err != nil {
		if _, hasFast := p["FastVoiceType"]; !hasFast {
			return nil, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("Tencent VoiceType must be an integer ID, got %q", req.Voice),
			}
		}
	} else {
		p["VoiceType"] = voiceInt
	}
	if _, ok := p["ModelType"]; !ok {
		p["ModelType"] = 1
	}
	if _, ok := p["PrimaryLanguage"]; !ok && req.Language != "" {
		if strings.HasPrefix(strings.ToLower(req.Language), "en") {
			p["PrimaryLanguage"] = 2
		} else {
			p["PrimaryLanguage"] = 1
		}
	}
	p["Text"] = req.Input
	if includeSessionID {
		p["SessionId"] = randomHex(12)
	}
	p["Codec"] = req.Audio.Format
	p["SampleRate"] = req.Audio.SampleRate
	if req.Speed != nil {
		p["Speed"] = mapSpeed(*req.Speed)
	}
	return p, nil
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	switch req.Model {
	case "TextToStreamAudioWS", "TextToStreamAudioWSv2":
		mode := "stream"
		if req.Model == "TextToStreamAudioWSv2" {
			mode = "duplex"
		}
		sess, err := d.OpenStream(ctx, cfg, driver.StreamStart{
			Operation: "tts",
			Mode:      mode,
			TTS:       req,
		})
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		return driver.StreamFromSession(ctx, sess, req.Input, req.Audio)
	case "CreateTtsTask":
		return d.synthesizeLongTask(ctx, cfg, req)
	default:
		p, err := buildTTSBody(req, true)
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		var r struct {
			Audio string `json:"Audio"`
		}
		if err := d.call(ctx, cfg, defaultTTSEndpoint, "tts", "2019-08-23", "TextToVoice", cfg.Region != "", p, &r); err != nil {
			return nil, driver.AudioMeta{}, err
		}
		if r.Audio == "" {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "TENCENT_EMPTY_AUDIO", Message: "Tencent TextToVoice returned empty Audio"}
		}
		raw, err := base64.StdEncoding.DecodeString(r.Audio)
		if err != nil {
			return nil, driver.AudioMeta{}, fmt.Errorf("decode Tencent audio: %w", err)
		}
		rc, meta := driver.BytesReader(raw, req.Audio)
		return rc, meta, nil
	}
}

func (d Driver) synthesizeLongTask(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	p, err := buildTTSBody(req, false)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	var created struct {
		Data struct {
			TaskId string `json:"TaskId"`
		} `json:"Data"`
	}
	if err := d.call(ctx, cfg, defaultTTSEndpoint, "tts", "2019-08-23", "CreateTtsTask", false, p, &created); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	taskID := created.Data.TaskId
	if taskID == "" {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "TENCENT_TASK_ERROR", Message: "CreateTtsTask returned empty TaskId"}
	}

	var resultURL string
	for attempt := 0; attempt < 120; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, driver.AudioMeta{}, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		var statusResp struct {
			Data struct {
				Status    int    `json:"Status"`
				StatusStr string `json:"StatusStr"`
				ResultUrl string `json:"ResultUrl"`
				ErrorMsg  string `json:"ErrorMsg"`
			} `json:"Data"`
		}
		if err := d.call(ctx, cfg, defaultTTSEndpoint, "tts", "2019-08-23", "DescribeTtsTaskStatus", false, map[string]string{"TaskId": taskID}, &statusResp); err != nil {
			return nil, driver.AudioMeta{}, err
		}
		switch statusResp.Data.Status {
		case 2:
			resultURL = statusResp.Data.ResultUrl
		case 3:
			msg := statusResp.Data.ErrorMsg
			if msg == "" {
				msg = "Tencent CreateTtsTask failed"
			}
			return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "TENCENT_TASK_FAILED", Message: fmt.Sprintf("%s (task_id=%s)", msg, taskID)}
		}
		if resultURL != "" {
			break
		}
	}
	if resultURL == "" {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 504, Code: "TENCENT_TASK_TIMEOUT", Message: "Tencent CreateTtsTask polling timed out"}
	}
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, resultURL, nil)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	dlResp, err := d.Transport.DoStream(dlReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if dlResp.StatusCode/100 != 2 {
		_ = dlResp.Body.Close()
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: dlResp.StatusCode, Code: "TENCENT_DOWNLOAD_ERROR", Message: "failed to download CreateTtsTask audio"}
	}
	ct := dlResp.Header.Get("Content-Type")
	if ct == "" {
		ct = driver.ContentTypeForFormat(req.Audio.Format)
	}
	return dlResp.Body, driver.AudioMeta{Format: req.Audio, ContentType: ct}, nil
}

var asrExtraKeyMap = map[string]string{
	"hotword_id":             "HotwordId",
	"hotword_list":           "HotwordList",
	"customization_id":       "CustomizationId",
	"replace_text_id":        "ReplaceTextId",
	"word_info":              "WordInfo",
	"filter_dirty":           "FilterDirty",
	"filter_modal":           "FilterModal",
	"filter_punc":            "FilterPunc",
	"convert_num_mode":       "ConvertNumMode",
	"input_sample_rate":      "InputSampleRate",
	"res_text_format":        "ResTextFormat",
	"speaker_diarization":    "SpeakerDiarization",
	"speaker_number":         "SpeakerNumber",
	"extra":                  "Extra",
	"context_data":           "ContextData",
	"enable_speaker_context": "EnableSpeakerContext",
	"speaker_context_id":     "SpeakerContextId",
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	switch req.Model {
	case "16k_multi_lang":
		return d.transcribeFlash(ctx, cfg, req)
	case "16k_zh_en_2.0", "16k_zh_en_meeting":
		return d.transcribeRecTask(ctx, cfg, req)
	default:
		return d.transcribeSentence(ctx, cfg, req)
	}
}

func (d Driver) transcribeSentence(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	if req.AudioInfo.Duration > 60*time.Second {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "AUDIO_TOO_LONG", Message: "Tencent SentenceRecognition supports up to 60s audio"}
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, media.MaxFile+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if base64.StdEncoding.EncodedLen(len(raw)) > maxSentenceB64Len {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusRequestEntityTooLarge, Code: "FILE_TOO_LARGE", Message: "Tencent SentenceRecognition Base64 payload exceeds 3 MB"}
	}

	p := make(map[string]any, len(req.Extra)+8)
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		if mapped, ok := asrExtraKeyMap[k]; ok {
			p[mapped] = v
			continue
		}
		switch strings.ToLower(k) {
		case "engservicetype", "subservicetype", "voiceformat", "sourcetype", "data", "datalen":
			continue
		}
		p[k] = v
	}
	if _, ok := p["WordInfo"]; !ok && req.Timestamps == "word" {
		p["WordInfo"] = 2
	}
	p["EngSerViceType"] = req.Model
	p["VoiceFormat"] = req.AudioInfo.Format.Format
	p["SourceType"] = 1
	p["Data"] = raw
	p["DataLen"] = len(raw)

	var r struct {
		Result        *string `json:"Result"`
		AudioDuration int64   `json:"AudioDuration"`
		WordList      []struct {
			Word          string `json:"Word"`
			OffsetStartMs int64  `json:"OffsetStartMs"`
			OffsetEndMs   int64  `json:"OffsetEndMs"`
		} `json:"WordList"`
	}
	if err := d.call(ctx, cfg, defaultASREndpoint, "asr", "2019-06-14", "SentenceRecognition", false, p, &r); err != nil {
		return driver.Transcript{}, err
	}
	if r.Result == nil {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "TENCENT_ASR_EMPTY", Message: "Tencent SentenceRecognition returned no Result"}
	}
	dur := r.AudioDuration
	if dur == 0 {
		dur = req.AudioInfo.Duration.Milliseconds()
	}
	out := driver.Transcript{
		Text:       *r.Result,
		DurationMS: dur,
	}
	for _, w := range r.WordList {
		out.Words = append(out.Words, driver.Word{
			Word:    w.Word,
			StartMS: w.OffsetStartMs,
			EndMS:   w.OffsetEndMs,
		})
	}
	return out, nil
}

func (d Driver) transcribeRecTask(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	limit := int64(maxRecTaskRawBytes)
	if media.MaxFile < limit {
		limit = media.MaxFile
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, limit+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if int64(len(raw)) > limit {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusRequestEntityTooLarge, Code: "FILE_TOO_LARGE", Message: "Tencent CreateRecTask inline audio exceeds 5 MB limit"}
	}

	p := make(map[string]any, len(req.Extra)+8)
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		if mapped, ok := asrExtraKeyMap[k]; ok {
			p[mapped] = v
			continue
		}
		switch strings.ToLower(k) {
		case "enginemodeltype", "channelnum", "sourcetype", "data", "datalen":
			continue
		}
		p[k] = v
	}
	if _, ok := p["ResTextFormat"]; !ok {
		if req.Timestamps == "word" || req.Timestamps == "segment" || req.Diarize {
			p["ResTextFormat"] = 3
		} else {
			p["ResTextFormat"] = 0
		}
	}
	if _, ok := p["SpeakerDiarization"]; !ok && req.Diarize {
		p["SpeakerDiarization"] = 1
	}
	if extraVal, ok := p["Extra"]; ok {
		if m, ok := extraVal.(map[string]any); ok {
			if b, err := json.Marshal(m); err == nil {
				p["Extra"] = string(b)
			}
		}
	}
	p["EngineModelType"] = req.Model
	p["ChannelNum"] = 1
	p["SourceType"] = 1
	p["Data"] = raw
	p["DataLen"] = len(raw)

	var created struct {
		Data struct {
			TaskId int64 `json:"TaskId"`
		} `json:"Data"`
	}
	if err := d.call(ctx, cfg, defaultASREndpoint, "asr", "2019-06-14", "CreateRecTask", false, p, &created); err != nil {
		return driver.Transcript{}, err
	}
	if created.Data.TaskId == 0 {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "TENCENT_ASR_TASK_ERROR", Message: "CreateRecTask returned empty TaskId"}
	}

	for attempt := 0; attempt < 180; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return driver.Transcript{}, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		var st struct {
			Data struct {
				Status        int     `json:"Status"`
				ErrorMsg      string  `json:"ErrorMsg"`
				Result        string  `json:"Result"`
				AudioDuration float64 `json:"AudioDuration"`
				ResultDetail  []struct {
					FinalSentence string `json:"FinalSentence"`
					StartMs       int64  `json:"StartMs"`
					EndMs         int64  `json:"EndMs"`
					SpeakerId     int    `json:"SpeakerId"`
					Words         []struct {
						Word          string `json:"Word"`
						OffsetStartMs int64  `json:"OffsetStartMs"`
						OffsetEndMs   int64  `json:"OffsetEndMs"`
					} `json:"Words"`
				} `json:"ResultDetail"`
			} `json:"Data"`
		}
		if err := d.call(ctx, cfg, defaultASREndpoint, "asr", "2019-06-14", "DescribeTaskStatus", false, map[string]int64{"TaskId": created.Data.TaskId}, &st); err != nil {
			return driver.Transcript{}, err
		}
		switch st.Data.Status {
		case 2:
			dur := int64(st.Data.AudioDuration)
			if dur == 0 {
				dur = req.AudioInfo.Duration.Milliseconds()
			}
			out := driver.Transcript{
				Text:       st.Data.Result,
				DurationMS: dur,
			}
			for _, seg := range st.Data.ResultDetail {
				spk := ""
				if seg.SpeakerId > 0 || req.Diarize {
					spk = strconv.Itoa(seg.SpeakerId)
				}
				out.Segments = append(out.Segments, driver.Segment{
					StartMS: seg.StartMs,
					EndMS:   seg.EndMs,
					Text:    seg.FinalSentence,
					Speaker: spk,
				})
				for _, w := range seg.Words {
					out.Words = append(out.Words, driver.Word{
						StartMS: seg.StartMs + w.OffsetStartMs,
						EndMS:   seg.StartMs + w.OffsetEndMs,
						Word:    w.Word,
						Speaker: spk,
					})
				}
			}
			if out.Text == "" && len(out.Segments) > 0 {
				var sb strings.Builder
				for _, seg := range out.Segments {
					sb.WriteString(seg.Text)
				}
				out.Text = sb.String()
			}
			return out, nil
		case 3:
			return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "TENCENT_ASR_TASK_FAILED", Message: st.Data.ErrorMsg}
		}
	}
	return driver.Transcript{}, &driver.UpstreamError{Status: 504, Code: "TENCENT_ASR_TIMEOUT", Message: "Tencent CreateRecTask polling timed out"}
}

func requireAppID(cfg driver.ResolvedConfig) (string, error) {
	appID := strings.TrimSpace(cfg.String("app_id"))
	if appID == "" {
		return "", fmt.Errorf("%w: tencent streaming/flash API requires app_id", driver.ErrBadConfig)
	}
	if _, err := strconv.ParseInt(appID, 10, 64); err != nil {
		return "", fmt.Errorf("%w: tencent app_id must be an integer, got %q", driver.ErrBadConfig, appID)
	}
	return appID, nil
}

func buildSortedRawQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	return strings.Join(parts, "&")
}

func buildEncodedQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(params[k]))
	}
	return strings.Join(parts, "&")
}

func resolveAppIDEndpoint(cfg driver.ResolvedConfig, defaultTemplate, pathPrefix, appID string) (*url.URL, error) {
	raw := strings.TrimSpace(cfg.BaseURL)
	if raw == "" {
		raw = defaultTemplate
	}
	if strings.Contains(raw, "<appid>") {
		raw = strings.ReplaceAll(raw, "<appid>", appID)
		return url.Parse(raw)
	}
	ep, err := driver.Endpoint(raw, pathPrefix+"/"+appID)
	if err != nil {
		return nil, err
	}
	return url.Parse(ep)
}

func (d Driver) transcribeFlash(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	if secretID == "" || secretKey == "" {
		return driver.Transcript{}, fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	appID, err := requireAppID(cfg)
	if err != nil {
		return driver.Transcript{}, err
	}
	limit := int64(maxFlashRawBytes)
	if media.MaxFile < limit {
		limit = media.MaxFile
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, limit+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if int64(len(raw)) > limit {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusRequestEntityTooLarge, Code: "FILE_TOO_LARGE", Message: "Tencent Flash ASR audio exceeds size limit"}
	}

	u, err := resolveAppIDEndpoint(cfg, "https://asr.cloud.tencent.com/asr/flash/v1/<appid>", "/asr/flash/v1", appID)
	if err != nil {
		return driver.Transcript{}, err
	}
	params := map[string]string{
		"secretid":     secretID,
		"timestamp":    strconv.FormatInt(time.Now().UTC().Unix(), 10),
		"engine_type":  req.Model,
		"voice_format": req.AudioInfo.Format.Format,
	}
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		if k == "secretid" || k == "timestamp" || k == "engine_type" || k == "voice_format" {
			continue
		}
		params[k] = fmt.Sprint(v)
	}
	if _, ok := params["word_info"]; !ok && req.Timestamps == "word" {
		params["word_info"] = "2"
	}
	if _, ok := params["speaker_diarization"]; !ok && req.Diarize {
		params["speaker_diarization"] = "1"
	}

	rawQuery := buildSortedRawQuery(params)
	sig := hmacSHA1Base64(secretKey, "POST"+u.Host+u.Path+"?"+rawQuery)
	u.RawQuery = buildEncodedQuery(params)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(raw))
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq.Header.Set("Content-Type", "application/octet-stream")
	httpReq.Header.Set("Authorization", sig)

	res, err := d.Transport.DoPrivate(httpReq, "tencent.flash_asr", 16<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.Transcript{}, &driver.UpstreamError{Status: res.Status, Code: "TENCENT_FLASH_HTTP_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
	}
	var parsed struct {
		Code          int    `json:"code"`
		Message       string `json:"message"`
		AudioDuration int64  `json:"audio_duration"`
		FlashResult   []struct {
			Text         string `json:"text"`
			SentenceList []struct {
				Text      string `json:"text"`
				StartTime int64  `json:"start_time"`
				EndTime   int64  `json:"end_time"`
				SpeakerId int    `json:"speaker_id"`
				WordList  []struct {
					Word      string `json:"word"`
					StartTime int64  `json:"start_time"`
					EndTime   int64  `json:"end_time"`
				} `json:"word_list"`
			} `json:"sentence_list"`
		} `json:"flash_result"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode Tencent Flash ASR: %w", err)
	}
	if parsed.Code != 0 {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_FLASH_%d", parsed.Code), Message: parsed.Message}
	}
	dur := parsed.AudioDuration
	if dur == 0 {
		dur = req.AudioInfo.Duration.Milliseconds()
	}
	out := driver.Transcript{DurationMS: dur}
	var sb strings.Builder
	for _, ch := range parsed.FlashResult {
		if ch.Text != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(ch.Text)
		}
		for _, seg := range ch.SentenceList {
			spk := ""
			if seg.SpeakerId > 0 || req.Diarize {
				spk = strconv.Itoa(seg.SpeakerId)
			}
			out.Segments = append(out.Segments, driver.Segment{
				StartMS: seg.StartTime,
				EndMS:   seg.EndTime,
				Text:    seg.Text,
				Speaker: spk,
			})
			for _, w := range seg.WordList {
				out.Words = append(out.Words, driver.Word{
					StartMS: w.StartTime,
					EndMS:   w.EndTime,
					Word:    w.Word,
					Speaker: spk,
				})
			}
		}
	}
	out.Text = sb.String()
	return out, nil
}

func toWSScheme(u *url.URL) error {
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return fmt.Errorf("%w: invalid websocket scheme %q", driver.ErrBadConfig, u.Scheme)
	}
	return nil
}

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	switch start.Operation {
	case "tts":
		return d.openTTSStream(ctx, cfg, start)
	case "asr":
		return d.openASRStream(ctx, cfg, start)
	default:
		return nil, driver.ErrUnsupported
	}
}

type ttsWSStream struct {
	mu       sync.Mutex
	driver   Driver
	cfg      driver.ResolvedConfig
	req      driver.TTSRequest
	isDuplex bool
	appID    string
	secretID string
	secret   string
	session  string
	socket   upstream.Socket
	finished bool
	pending  []driver.StreamEvent
}

func (d Driver) openTTSStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	if secretID == "" || secretKey == "" {
		return nil, fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	appID, err := requireAppID(cfg)
	if err != nil {
		return nil, err
	}
	isDuplex := start.TTS.Model == "TextToStreamAudioWSv2" || start.Mode == "duplex"
	sess := &ttsWSStream{
		driver:   d,
		cfg:      cfg,
		req:      start.TTS,
		isDuplex: isDuplex,
		appID:    appID,
		secretID: secretID,
		secret:   secretKey,
		session:  randomHex(12),
	}
	if isDuplex {
		if err := sess.dial(ctx, ""); err != nil {
			return nil, err
		}
	}
	return sess, nil
}

func (s *ttsWSStream) dial(ctx context.Context, singleText string) error {
	defaultPath := "/stream_ws"
	action := "TextToStreamAudioWS"
	defaultBase := "wss://tts.cloud.tencent.com/stream_ws"
	if s.isDuplex {
		defaultPath = "/stream_wsv2"
		action = "TextToStreamAudioWSv2"
		defaultBase = "wss://tts.cloud.tencent.com/stream_wsv2"
	}
	base := strings.TrimSpace(s.cfg.BaseURL)
	if base == "" {
		base = defaultBase
	}
	ep, err := driver.Endpoint(base, defaultPath)
	if err != nil {
		return err
	}
	u, err := url.Parse(ep)
	if err != nil {
		return err
	}
	if err := toWSScheme(u); err != nil {
		return err
	}

	now := time.Now().UTC().Unix()
	params := map[string]string{
		"Action":     action,
		"AppId":      s.appID,
		"SecretId":   s.secretID,
		"Timestamp":  strconv.FormatInt(now, 10),
		"Expired":    strconv.FormatInt(now+3600, 10),
		"SessionId":  s.session,
		"Codec":      s.req.Audio.Format,
		"SampleRate": strconv.Itoa(s.req.Audio.SampleRate),
	}
	if s.req.Voice != "" {
		params["VoiceType"] = s.req.Voice
	}
	if s.req.Speed != nil {
		params["Speed"] = strconv.FormatFloat(mapSpeed(*s.req.Speed), 'f', -1, 64)
	}
	if !s.isDuplex {
		params["Text"] = singleText
	}
	for k, v := range s.req.Extra {
		if v == nil {
			continue
		}
		if mapped, ok := ttsExtraKeyMap[k]; ok {
			params[mapped] = fmt.Sprint(v)
			continue
		}
		switch strings.ToLower(k) {
		case "action", "appid", "secretid", "timestamp", "expired", "sessionid", "signature", "text", "codec", "samplerate", "voicetype", "speed":
			continue
		}
		params[k] = fmt.Sprint(v)
	}
	rawQuery := buildSortedRawQuery(params)
	params["Signature"] = hmacSHA1Base64(s.secret, "GET"+u.Host+u.Path+"?"+rawQuery)
	u.RawQuery = buildEncodedQuery(params)

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := s.driver.Transport.Dial(initCtx, u.String(), nil, "tencent.tts_ws", u.Host+u.Path+"/"+s.req.Model, "")
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	s.socket = sock

	if s.isDuplex {
		for {
			k, b, err := sock.Read(initCtx)
			if err != nil {
				_ = sock.CloseNow()
				s.socket = nil
				return err
			}
			if k != websocket.MessageText {
				continue
			}
			var msg struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Ready   int    `json:"ready"`
			}
			if json.Unmarshal(b, &msg) != nil {
				continue
			}
			if msg.Code != 0 {
				_ = sock.CloseNow()
				s.socket = nil
				return &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_TTS_WS_%d", msg.Code), Message: msg.Message}
			}
			if msg.Ready == 1 {
				break
			}
		}
	}
	return nil
}

func (s *ttsWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isDuplex {
		switch in.Type {
		case "text":
			if s.socket == nil {
				return s.dial(ctx, in.Text)
			}
			return nil
		case "flush", "finish":
			return nil
		case "cancel":
			if s.socket != nil {
				return s.socket.CloseNow()
			}
			return nil
		default:
			return driver.ErrUnsupported
		}
	}
	if s.socket == nil {
		return errors.New("Tencent WS TTS session is not connected")
	}
	sendCmd := func(action, data string) error {
		b, err := json.Marshal(map[string]string{
			"session_id": s.session,
			"message_id": randomHex(8),
			"action":     action,
			"data":       data,
		})
		if err != nil {
			return err
		}
		return s.socket.Write(ctx, websocket.MessageText, b)
	}
	switch in.Type {
	case "text":
		return sendCmd("ACTION_SYNTHESIS", in.Text)
	case "flush":
		return nil
	case "finish":
		return sendCmd("ACTION_COMPLETE", "")
	case "cancel":
		return sendCmd("ACTION_RESET", "")
	default:
		return driver.ErrUnsupported
	}
}

func (s *ttsWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	s.mu.Lock()
	sock := s.socket
	s.mu.Unlock()
	if sock == nil {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		k, b, err := sock.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		if k == websocket.MessageBinary {
			return driver.StreamEvent{Type: "audio", Audio: b}, nil
		}
		var msg struct {
			Code      int    `json:"code"`
			Message   string `json:"message"`
			Final     int    `json:"final"`
			Heartbeat int    `json:"heartbeat"`
			Result    *struct {
				Subtitles []struct {
					Text      string `json:"Text"`
					BeginTime int64  `json:"BeginTime"`
					EndTime   int64  `json:"EndTime"`
				} `json:"subtitles"`
			} `json:"result"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Tencent TTS WS frame: %w", err)
		}
		if msg.Code != 0 {
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_TTS_WS_%d", msg.Code), Message: msg.Message}
		}
		if msg.Heartbeat == 1 {
			continue
		}
		if msg.Result != nil {
			for _, sub := range msg.Result.Subtitles {
				s.pending = append(s.pending, driver.StreamEvent{
					Type:    "alignment",
					Text:    sub.Text,
					StartMS: sub.BeginTime,
					EndMS:   sub.EndTime,
				})
			}
		}
		if msg.Final == 1 {
			s.finished = true
		}
		if len(s.pending) > 0 {
			ev := s.pending[0]
			s.pending = s.pending[1:]
			return ev, nil
		}
		if s.finished {
			return driver.StreamEvent{Type: "done"}, nil
		}
	}
}

func (s *ttsWSStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.socket != nil {
		return s.socket.CloseNow()
	}
	return nil
}

type asrWSStream struct {
	socket   upstream.Socket
	finished bool
}

func asrVoiceFormatCode(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "pcm", "":
		return "1"
	case "speex":
		return "4"
	case "silk":
		return "6"
	case "mp3":
		return "8"
	case "opus", "ogg-opus":
		return "10"
	case "wav":
		return "12"
	case "m4a":
		return "14"
	case "aac":
		return "16"
	default:
		return "1"
	}
}

func (d Driver) openASRStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	if secretID == "" || secretKey == "" {
		return nil, fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	appID, err := requireAppID(cfg)
	if err != nil {
		return nil, err
	}
	u, err := resolveAppIDEndpoint(cfg, "wss://asr.cloud.tencent.com/asr/v2/<appid>", "/asr/v2", appID)
	if err != nil {
		return nil, err
	}
	if err := toWSScheme(u); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Unix()
	params := map[string]string{
		"secretid":          secretID,
		"timestamp":         strconv.FormatInt(now, 10),
		"expired":           strconv.FormatInt(now+3600, 10),
		"nonce":             strconv.FormatInt(now%1000000+1000, 10),
		"engine_model_type": start.Model,
		"voice_id":          randomHex(12),
		"voice_format":      asrVoiceFormatCode(start.Audio.Format),
	}
	for k, v := range start.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "secretid", "timestamp", "expired", "nonce", "signature", "engine_model_type", "voice_id":
			continue
		}
		params[k] = fmt.Sprint(v)
	}
	rawQuery := buildSortedRawQuery(params)
	params["signature"] = hmacSHA1Base64(secretKey, u.Host+u.Path+"?"+rawQuery)
	u.RawQuery = buildEncodedQuery(params)

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), nil, "tencent.asr_ws", u.Host+u.Path+"/"+start.Model, "")
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	// Read initial handshake frame.
	_, b, err := sock.Read(initCtx)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	var ack struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(b, &ack); err != nil || ack.Code != 0 {
		_ = sock.CloseNow()
		if err != nil {
			return nil, fmt.Errorf("decode Tencent ASR handshake: %w", err)
		}
		return nil, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_ASR_WS_%d", ack.Code), Message: ack.Message}
	}
	return &asrWSStream{socket: sock}, nil
}

func (s *asrWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		return s.socket.Write(ctx, websocket.MessageBinary, in.Audio)
	case "commit":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"end"}`))
	case "cancel":
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *asrWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		_, b, err := s.socket.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		var msg struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Final   int    `json:"final"`
			Result  *struct {
				SliceType    int    `json:"slice_type"`
				Index        int    `json:"index"`
				StartTime    int64  `json:"start_time"`
				EndTime      int64  `json:"end_time"`
				VoiceTextStr string `json:"voice_text_str"`
				SpeakerId    any    `json:"speaker_id"`
			} `json:"result"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Tencent ASR WS frame: %w", err)
		}
		if msg.Code != 0 {
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_ASR_WS_%d", msg.Code), Message: msg.Message}
		}
		if msg.Final == 1 {
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		}
		if msg.Result != nil && msg.Result.VoiceTextStr != "" {
			evType := "partial"
			if msg.Result.SliceType == 2 {
				evType = "final"
			}
			spk := ""
			if msg.Result.SpeakerId != nil {
				spk = fmt.Sprint(msg.Result.SpeakerId)
			}
			return driver.StreamEvent{
				Type:      evType,
				SegmentID: strconv.Itoa(msg.Result.Index),
				Text:      msg.Result.VoiceTextStr,
				StartMS:   msg.Result.StartTime,
				EndMS:     msg.Result.EndTime,
				Speaker:   spk,
			}, nil
		}
	}
}

func (s *asrWSStream) Close() error { return s.socket.CloseNow() }
