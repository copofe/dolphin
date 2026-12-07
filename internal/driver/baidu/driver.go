package baidu

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

type Driver struct {
	Transport *upstream.Transport
	Tokens    *upstream.TokenManager
	Catalog   *driver.CatalogStore
	OAuthURL  string
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "baidu",
		Name:            "百度智能云语音 Baidu",
		Description:     "百度智能云语音合成（JSON 同步 / 表单短文本 / 流式 WS）与语音识别（标准版 / 极速版 / 经典实时 / 千帆实时大模型）",
		Category:        "builtin",
		Homepage:        "https://console.bce.baidu.com/ai",
		DefaultEndpoint: "https://aip.baidubce.com",
		Regions: []driver.RegionOption{
			{ID: "cn-bj", Label: "中国内地（北京）"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "app_id", Label: "应用 App ID", Type: "string", Placeholder: "如 45678901（经典实时 ASR 必填，亦作默认 cuid）"},
			{Key: "client_id", Label: "API Key (client_id / appkey)", Type: "string", Secret: true, Placeholder: "OAuth 及经典实时 ASR 必填"},
			{Key: "client_secret", Label: "Secret Key (client_secret)", Type: "string", Secret: true, Placeholder: "OAuth 方式必填"},
			{Key: "api_key", Label: "平台 Bearer API Key（可选）", Type: "string", Secret: true, Advanced: true, Placeholder: "用于 JSON 同步 TTS、流式 WS TTS、标准 ASR、千帆实时 ASR"},
			{Key: "cuid", Label: "终端标识 cuid（可选）", Type: "string", Advanced: true, Placeholder: "留空默认复用 App ID 或 voice-gateway"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			DuplexTTS:    true,
			RealtimeASR:  true,
		},
		StaticModels: d.Catalog.Models("baidu"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("baidu"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("baidu", modelID), nil
}

func randomSN() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "vg-" + hex.EncodeToString(b)
}

func resolveCUID(cfg driver.ResolvedConfig) string {
	if s := strings.TrimSpace(cfg.String("cuid")); s != "" {
		return s
	}
	if s := strings.TrimSpace(cfg.String("app_id")); s != "" {
		return s
	}
	return "voice-gateway"
}

func (d Driver) oauthToken(ctx context.Context, cfg driver.ResolvedConfig) (string, error) {
	cid := strings.TrimSpace(cfg.String("client_id"))
	csec := strings.TrimSpace(cfg.String("client_secret"))
	if cid == "" || csec == "" {
		return "", fmt.Errorf("%w: baidu OAuth requires client_id and client_secret", driver.ErrBadConfig)
	}
	issuer := d.OAuthURL
	if issuer == "" {
		issuer = "https://aip.baidubce.com/oauth/2.0/token"
	}
	cacheKey := fmt.Sprintf("%s/%x", cfg.KeyID, sha256.Sum256([]byte(issuer+"|"+cid+":"+csec)))
	return d.Tokens.Get(ctx, cacheKey, func(ctx context.Context) (upstream.Token, error) {
		form := url.Values{"grant_type": {"client_credentials"}, "client_id": {cid}, "client_secret": {csec}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer, strings.NewReader(form.Encode()))
		if err != nil {
			return upstream.Token{}, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		x, err := d.Transport.DoPrivate(req, "baidu.oauth", 64<<10)
		if err != nil {
			return upstream.Token{}, driver.MapUpstreamErr(err)
		}
		var v struct {
			Token   string `json:"access_token"`
			Expires int64  `json:"expires_in"`
			ErrDesc string `json:"error_description"`
		}
		if x.Status != 200 || json.Unmarshal(x.Body, &v) != nil || v.Token == "" || v.Expires <= 0 {
			msg := v.ErrDesc
			if msg == "" {
				msg = strings.TrimSpace(string(x.Body))
			}
			return upstream.Token{}, &driver.UpstreamError{Status: http.StatusUnauthorized, Code: "BAIDU_OAUTH_FAILED", Message: "Baidu OAuth token issuance failed: " + msg}
		}
		return upstream.Token{Value: v.Token, Expiry: time.Now().Add(time.Duration(v.Expires) * time.Second)}, nil
	})
}

func (d Driver) applyBearerOrQueryToken(ctx context.Context, cfg driver.ResolvedConfig, rawURL string) (string, http.Header, error) {
	if bearer := strings.TrimSpace(cfg.String("api_key")); bearer != "" {
		return rawURL, driver.Bearer(bearer), nil
	}
	tok, err := d.oauthToken(ctx, cfg)
	if err != nil {
		return "", nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", nil, err
	}
	q := u.Query()
	q.Set("access_token", tok)
	u.RawQuery = q.Encode()
	return u.String(), nil, nil
}

func classifyBaiduErr(code int, msg, sn string) *driver.UpstreamError {
	httpStatus := http.StatusBadGateway
	switch code {
	case 502, 3302, 110, 111:
		httpStatus = http.StatusUnauthorized
	case 18, 19, 3303, 3304, 3305:
		httpStatus = http.StatusTooManyRequests
	case 500, 501, 513, 3300, 3301, 3307, 3308:
		httpStatus = http.StatusUnprocessableEntity
	}
	fullMsg := fmt.Sprintf("Baidu error %d: %s", code, strings.TrimSpace(msg))
	if sn != "" {
		fullMsg += " (sn=" + sn + ")"
	}
	return &driver.UpstreamError{Status: httpStatus, Code: fmt.Sprintf("BAIDU_%d", code), Message: fullMsg}
}

func mapBaiduAUE(f media.Format) (int, error) {
	switch strings.ToLower(f.Format) {
	case "mp3":
		return 3, nil
	case "pcm":
		if f.SampleRate == 8000 {
			return 5, nil
		}
		return 4, nil
	case "wav":
		return 6, nil
	default:
		return 0, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Baidu TTS does not support format %q", f.Format)}
	}
}

func toIntVal(raw any, fallback int) int {
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(math.Round(v))
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

func isBasicVoice(voice string) bool {
	return voice == "0" || voice == "1" || voice == "3" || voice == "4"
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	switch req.Model {
	case "text2audio":
		return d.synthesizeForm(ctx, cfg, req)
	case "流式文本在线合成":
		sess, err := d.OpenStream(ctx, cfg, driver.StreamStart{
			Operation: "tts",
			Mode:      "duplex",
			TTS:       req,
		})
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		return driver.StreamFromSession(ctx, sess, req.Input, req.Audio)
	default:
		return d.synthesizeJSON(ctx, cfg, req)
	}
}

func (d Driver) synthesizeJSON(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	fmtLower := strings.ToLower(req.Audio.Format)
	if (fmtLower == "mp3" || fmtLower == "wav") && req.Audio.SampleRate == 8000 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("Baidu JSON TTS %s only supports 16000/24000 Hz, got 8000", fmtLower),
		}
	}

	p := driver.ApplyExtraBase(req.Extra, "text", "voice", "format", "sample_rate", "speed", "lang", "metadata_content_propagator", "metadata_propagate_id")
	if _, hasMeta := p["metadata"]; !hasMeta {
		if prop := strings.TrimSpace(fmt.Sprint(req.Extra["metadata_content_propagator"])); req.Extra["metadata_content_propagator"] != nil && prop != "" {
			pid := strings.TrimSpace(fmt.Sprint(req.Extra["metadata_propagate_id"]))
			if req.Extra["metadata_propagate_id"] == nil {
				pid = ""
			}
			p["metadata"] = map[string]string{
				"ContentPropagator": prop,
				"PropagateID":       pid,
			}
		}
	}
	p["text"] = req.Input
	p["voice"] = req.Voice
	p["format"] = fmtLower
	p["sample_rate"] = req.Audio.SampleRate
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "zh"
	} else if strings.HasPrefix(strings.ToLower(lang), "en") {
		lang = "en"
	} else {
		lang = "zh"
	}
	p["lang"] = lang
	if req.Speed != nil {
		p["speed"] = *req.Speed
	}

	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://aip.baidubce.com"
	}
	u, err := driver.Endpoint(base, "/rest/2.0/speech/publiccloudspeech/v1/tts")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	endpoint, h, err := d.applyBearerOrQueryToken(ctx, cfg, u)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, data, err := upstream.JSONRequest(ctx, endpoint, "", p)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	for k := range h {
		httpReq.Header.Set(k, h.Get(k))
	}
	res, err := d.Transport.Do(httpReq, "baidu.speech", u+"\n"+string(data), 48<<20)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: res.Status, Code: "BAIDU_HTTP_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
	}
	if !strings.HasPrefix(res.ContentType, "audio/") && res.ContentType != "application/octet-stream" {
		var errJSON struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			ErrNo   int    `json:"err_no"`
			ErrMsg  string `json:"err_msg"`
			SN      string `json:"sn"`
		}
		if json.Unmarshal(res.Body, &errJSON) == nil {
			if errJSON.Code != 0 {
				return nil, driver.AudioMeta{}, classifyBaiduErr(errJSON.Code, errJSON.Message, errJSON.SN)
			}
			if errJSON.ErrNo != 0 {
				return nil, driver.AudioMeta{}, classifyBaiduErr(errJSON.ErrNo, errJSON.ErrMsg, errJSON.SN)
			}
		}
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "BAIDU_NON_AUDIO", Message: strings.TrimSpace(string(res.Body))}
	}
	rc, meta := driver.BytesReader(res.Body, req.Audio)
	return rc, meta, nil
}

func (d Driver) synthesizeForm(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	tok, err := d.oauthToken(ctx, cfg)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	aue, err := mapBaiduAUE(req.Audio)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	per, err := strconv.Atoi(strings.TrimSpace(req.Voice))
	if err != nil {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Baidu text2audio voice (per) must be integer, got %q", req.Voice)}
	}
	spd := 5
	if req.Speed != nil {
		spd = int(math.Round(*req.Speed))
	}
	pit := toIntVal(req.Extra["pitch"], 5)
	vol := toIntVal(req.Extra["volume"], 5)
	if isBasicVoice(req.Voice) && vol > 9 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "Baidu basic voices (0/1/3/4) support volume 0..9 only"}
	}

	form := url.Values{
		"tex":  {url.QueryEscape(req.Input)},
		"tok":  {tok},
		"cuid": {resolveCUID(cfg)},
		"ctp":  {"1"},
		"lan":  {"zh"},
		"per":  {strconv.Itoa(per)},
		"spd":  {strconv.Itoa(spd)},
		"pit":  {strconv.Itoa(pit)},
		"vol":  {strconv.Itoa(vol)},
		"aue":  {strconv.Itoa(aue)},
	}
	audioCtrl := map[string]any{"sampling_rate": req.Audio.SampleRate}
	if aigcObj, ok := req.Extra["aigc"].(map[string]any); ok && len(aigcObj) > 0 {
		audioCtrl["AIGC"] = aigcObj
	} else if prop := strings.TrimSpace(fmt.Sprint(req.Extra["aigc_content_propagator"])); req.Extra["aigc_content_propagator"] != nil && prop != "" {
		pid := strings.TrimSpace(fmt.Sprint(req.Extra["aigc_propagate_id"]))
		if req.Extra["aigc_propagate_id"] == nil {
			pid = ""
		}
		audioCtrl["AIGC"] = map[string]string{
			"ContentPropagator": prop,
			"PropagateID":       pid,
		}
	}
	if b, err := json.Marshal(audioCtrl); err == nil {
		form.Set("audio_ctrl", string(b))
	}
	if emo := strings.TrimSpace(fmt.Sprint(req.Extra["emotion"])); req.Extra["emotion"] != nil && emo != "" {
		if b, err := json.Marshal(map[string]string{"emo": emo}); err == nil {
			form.Set("text_ctrl", string(b))
		}
	}

	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://tsn.baidu.com"
	}
	u, err := driver.Endpoint(base, "/text2audio")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	encoded := form.Encode()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(encoded))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := d.Transport.DoPrivate(httpReq, "baidu.text2audio", 48<<20)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: res.Status, Code: "BAIDU_HTTP_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
	}
	if !strings.HasPrefix(res.ContentType, "audio/") && res.ContentType != "application/octet-stream" {
		var errJSON struct {
			ErrNo  int    `json:"err_no"`
			ErrMsg string `json:"err_msg"`
			SN     string `json:"sn"`
		}
		if json.Unmarshal(res.Body, &errJSON) == nil && errJSON.ErrNo != 0 {
			return nil, driver.AudioMeta{}, classifyBaiduErr(errJSON.ErrNo, errJSON.ErrMsg, errJSON.SN)
		}
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "BAIDU_NON_AUDIO", Message: strings.TrimSpace(string(res.Body))}
	}
	rc, meta := driver.BytesReader(res.Body, req.Audio)
	return rc, meta, nil
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	pid, err := strconv.Atoi(req.Model)
	if err != nil {
		return driver.Transcript{}, driver.ErrUnsupported
	}
	if req.AudioInfo.Duration > 60*time.Second {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "AUDIO_TOO_LONG", Message: "Baidu short ASR supports up to 60s audio"}
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, media.MaxFile+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if int64(len(raw)) > media.MaxFile {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusRequestEntityTooLarge, Code: "FILE_TOO_LARGE", Message: "Baidu ASR audio exceeds gateway limit"}
	}

	isPro := pid == 80001
	path := "/server_api"
	if isPro {
		path = "/pro_api"
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://vop.baidu.com"
	}
	endpoint, err := driver.Endpoint(base, path)
	if err != nil {
		return driver.Transcript{}, err
	}

	var headers http.Header
	var bodyToken string
	if isPro {
		// Pro API requires OAuth access_token in body.
		bodyToken, err = d.oauthToken(ctx, cfg)
		if err != nil {
			return driver.Transcript{}, err
		}
	} else if bearer := strings.TrimSpace(cfg.String("api_key")); bearer != "" {
		headers = driver.Bearer(bearer)
	} else {
		bodyToken, err = d.oauthToken(ctx, cfg)
		if err != nil {
			return driver.Transcript{}, err
		}
	}

	p := driver.ApplyExtraBase(req.Extra, "format", "rate", "channel", "cuid", "len", "speech", "dev_pid", "token", "lm_id")
	if (pid == 1537 || pid == 80001) && req.Extra["lm_id"] != nil {
		p["lm_id"] = toIntVal(req.Extra["lm_id"], 0)
	}
	p["format"] = req.AudioInfo.Format.Format
	p["rate"] = req.AudioInfo.Format.SampleRate
	p["channel"] = 1
	p["cuid"] = resolveCUID(cfg)
	p["len"] = len(raw)
	p["speech"] = raw
	p["dev_pid"] = pid
	if bodyToken != "" {
		p["token"] = bodyToken
	}

	var r struct {
		Code   *int     `json:"err_no"`
		Msg    string   `json:"err_msg"`
		SN     string   `json:"sn"`
		Result []string `json:"result"`
	}
	if err := driver.JSONPost(ctx, d.Transport, endpoint, "baidu.asr", headers, p, &r); err != nil {
		return driver.Transcript{}, err
	}
	if r.Code == nil {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "BAIDU_ASR_INVALID", Message: "missing err_no in Baidu ASR response"}
	}
	if *r.Code != 0 {
		return driver.Transcript{}, classifyBaiduErr(*r.Code, r.Msg, r.SN)
	}
	text := ""
	if len(r.Result) > 0 {
		text = r.Result[0]
	}
	return driver.Transcript{
		Text:       text,
		DurationMS: req.AudioInfo.Duration.Milliseconds(),
	}, nil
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
		return d.openTTSWS(ctx, cfg, start)
	case "asr":
		return d.openASRWS(ctx, cfg, start)
	default:
		return nil, driver.ErrUnsupported
	}
}

type ttsWSStream struct {
	socket   upstream.Socket
	finished bool
}

func (d Driver) openTTSWS(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	aue, err := mapBaiduAUE(start.TTS.Audio)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "wss://aip.baidubce.com/ws/2.0/speech/publiccloudspeech/v1/tts"
	}
	ep, err := driver.Endpoint(base, "/ws/2.0/speech/publiccloudspeech/v1/tts")
	if err != nil {
		return nil, err
	}
	endpoint, headers, err := d.applyBearerOrQueryToken(ctx, cfg, ep)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if err := toWSScheme(u); err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("per", start.TTS.Voice)
	u.RawQuery = q.Encode()

	spd := 5
	if start.TTS.Speed != nil {
		spd = int(math.Round(*start.TTS.Speed))
	}
	pit := toIntVal(start.TTS.Extra["pitch"], 5)
	vol := toIntVal(start.TTS.Extra["volume"], 5)
	if isBasicVoice(start.TTS.Voice) && vol > 9 {
		return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "Baidu basic voices support volume 0..9 only"}
	}
	audioCtrl := map[string]any{"sampling_rate": start.TTS.Audio.SampleRate}
	if aigcObj, ok := start.TTS.Extra["aigc"].(map[string]any); ok && len(aigcObj) > 0 {
		audioCtrl["AIGC"] = aigcObj
	} else if prop := strings.TrimSpace(fmt.Sprint(start.TTS.Extra["aigc_content_propagator"])); start.TTS.Extra["aigc_content_propagator"] != nil && prop != "" {
		pid := strings.TrimSpace(fmt.Sprint(start.TTS.Extra["aigc_propagate_id"]))
		if start.TTS.Extra["aigc_propagate_id"] == nil {
			pid = ""
		}
		audioCtrl["AIGC"] = map[string]string{"ContentPropagator": prop, "PropagateID": pid}
	}
	acBytes, _ := json.Marshal(audioCtrl)

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), headers, "baidu.tts_ws", u.Host+u.Path+"/"+start.TTS.Voice, "")
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{
		"type": "system.start",
		"payload": map[string]any{
			"spd":        spd,
			"pit":        pit,
			"vol":        vol,
			"aue":        aue,
			"audio_ctrl": string(acBytes),
		},
	})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	_, b, err := sock.Read(initCtx)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	var ack struct {
		Type    string `json:"type"`
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(b, &ack); err != nil || ack.Type != "system.started" || ack.Code != 0 {
		_ = sock.CloseNow()
		if ack.Code != 0 {
			return nil, classifyBaiduErr(ack.Code, ack.Message, "")
		}
		return nil, fmt.Errorf("Baidu TTS WS start rejected (type=%q)", ack.Type)
	}
	return &ttsWSStream{socket: sock}, nil
}

func (s *ttsWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		b, _ := json.Marshal(map[string]any{"type": "text", "payload": map[string]string{"text": in.Text}})
		return s.socket.Write(ctx, websocket.MessageText, b)
	case "flush":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"system.finish"}`))
	case "cancel":
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *ttsWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		k, b, err := s.socket.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		if k == websocket.MessageBinary {
			return driver.StreamEvent{Type: "audio", Audio: b}, nil
		}
		var msg struct {
			Type    string `json:"type"`
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Baidu TTS WS frame: %w", err)
		}
		switch msg.Type {
		case "system.finished":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		case "system.error":
			return driver.StreamEvent{}, classifyBaiduErr(msg.Code, msg.Message, "")
		default:
			if msg.Code != 0 {
				return driver.StreamEvent{}, classifyBaiduErr(msg.Code, msg.Message, "")
			}
		}
	}
}

func (s *ttsWSStream) Close() error { return s.socket.CloseNow() }

type asrWSStream struct {
	socket   upstream.Socket
	finished bool
}

func (d Driver) openASRWS(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	isQianfan := start.Model == "qianfan-asr-v1"
	var u *url.URL
	var headers http.Header
	var startData map[string]any

	sample := start.Audio.SampleRate
	if sample == 0 {
		sample = 16000
	}

	if isQianfan {
		base := strings.TrimSpace(cfg.BaseURL)
		if base == "" {
			base = "wss://aip.baidubce.com/ws/2.0/speech/publiccloudspeech/v1/asr"
		}
		ep, err := driver.Endpoint(base, "/ws/2.0/speech/publiccloudspeech/v1/asr")
		if err != nil {
			return nil, err
		}
		endpoint, h, err := d.applyBearerOrQueryToken(ctx, cfg, ep)
		if err != nil {
			return nil, err
		}
		u, err = url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		headers = h
		startData = map[string]any{
			"model":  "qianfan-asr-v1",
			"format": "pcm",
			"sample": sample,
		}
	} else {
		pid, err := strconv.Atoi(start.Model)
		if err != nil {
			return nil, driver.ErrUnsupported
		}
		appIDStr := strings.TrimSpace(cfg.String("app_id"))
		appID, err := strconv.Atoi(appIDStr)
		if err != nil || appID <= 0 {
			return nil, fmt.Errorf("%w: baidu classic realtime ASR requires numeric app_id", driver.ErrBadConfig)
		}
		appKey := strings.TrimSpace(cfg.String("client_id"))
		if appKey == "" {
			return nil, fmt.Errorf("%w: baidu classic realtime ASR requires client_id (appkey)", driver.ErrBadConfig)
		}
		base := strings.TrimSpace(cfg.BaseURL)
		if base == "" {
			base = "wss://vop.baidu.com/realtime_asr"
		}
		ep, err := driver.Endpoint(base, "/realtime_asr")
		if err != nil {
			return nil, err
		}
		u, err = url.Parse(ep)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		if !q.Has("sn") {
			q.Set("sn", randomSN())
		}
		u.RawQuery = q.Encode()
		startData = map[string]any{
			"appid":   appID,
			"appkey":  appKey,
			"dev_pid": pid,
			"cuid":    resolveCUID(cfg),
			"format":  "pcm",
			"sample":  16000,
		}
		if start.Extra["lm_id"] != nil {
			startData["lm_id"] = toIntVal(start.Extra["lm_id"], 0)
		}
		if user := strings.TrimSpace(fmt.Sprint(start.Extra["user"])); start.Extra["user"] != nil && user != "" {
			startData["user"] = user
		}
	}

	if err := toWSScheme(u); err != nil {
		return nil, err
	}
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), headers, "baidu.asr_ws", u.Host+u.Path+"/"+start.Model, "")
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{"type": "START", "data": startData})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return nil, err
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
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"FINISH"}`))
	case "cancel":
		_ = s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"CANCEL"}`))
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
			if errors.Is(err, io.EOF) {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			var ce websocket.CloseError
			if errors.As(err, &ce) && ce.Code == websocket.StatusNormalClosure {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			return driver.StreamEvent{}, err
		}
		var msg struct {
			Type      string `json:"type"`
			ErrNo     int    `json:"err_no"`
			ErrMsg    string `json:"err_msg"`
			SN        string `json:"sn"`
			Result    string `json:"result"`
			StartTime int64  `json:"start_time"`
			EndTime   int64  `json:"end_time"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Baidu ASR WS frame: %w", err)
		}
		if msg.ErrNo != 0 && msg.ErrNo != -3005 {
			return driver.StreamEvent{}, classifyBaiduErr(msg.ErrNo, msg.ErrMsg, msg.SN)
		}
		switch msg.Type {
		case "HEARTBEAT":
			continue
		case "MID_TEXT":
			return driver.StreamEvent{
				Type:    "partial",
				Text:    msg.Result,
				StartMS: msg.StartTime,
				EndMS:   msg.EndTime,
			}, nil
		case "FIN_TEXT":
			return driver.StreamEvent{
				Type:    "final",
				Text:    msg.Result,
				StartMS: msg.StartTime,
				EndMS:   msg.EndTime,
			}, nil
		case "FINISH", "FIN_FINISH":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		}
	}
}

func (s *asrWSStream) Close() error { return s.socket.CloseNow() }
