package tencent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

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
	p["VoiceFormat"] = tencentVoiceFormat(req.AudioInfo.Format.Format)
	p["SourceType"] = 1
	p["Data"] = raw
	p["DataLen"] = len(raw)

	var r struct {
		Result        *string `json:"Result"`
		AudioDuration int64   `json:"AudioDuration"`
		WordList      []struct {
			Word          string `json:"Word"`
			StartTime     int64  `json:"StartTime"`
			EndTime       int64  `json:"EndTime"`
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
		startMS, endMS := w.StartTime, w.EndTime
		if startMS == 0 && endMS == 0 {
			startMS, endMS = w.OffsetStartMs, w.OffsetEndMs
		}
		out.Words = append(out.Words, driver.Word{
			Word:    w.Word,
			StartMS: startMS,
			EndMS:   endMS,
		})
	}
	return out, nil
}

func (d Driver) transcribeRecTask(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	limit := int64(maxRecTaskRawBytes)
	if media.MaxFile < limit {
		limit = media.MaxFile
	}
	raw, err := driver.ReadLimitedAudio(req.Reader, limit, "Tencent CreateRecTask inline audio exceeds 5 MB limit")
	if err != nil {
		return driver.Transcript{}, err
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
			dur := int64(math.Round(st.Data.AudioDuration * 1000))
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
	raw, err := driver.ReadLimitedAudio(req.Reader, limit, "Tencent Flash ASR audio exceeds size limit")
	if err != nil {
		return driver.Transcript{}, err
	}

	u, err := resolveAppIDEndpoint(cfg, "https://asr.cloud.tencent.com/asr/flash/v1/<appid>", "/asr/flash/v1", appID)
	if err != nil {
		return driver.Transcript{}, err
	}
	params := map[string]string{
		"secretid":     secretID,
		"timestamp":    strconv.FormatInt(time.Now().UTC().Unix(), 10),
		"engine_type":  req.Model,
		"voice_format": tencentVoiceFormat(req.AudioInfo.Format.Format),
	}
	if token := strings.TrimSpace(cfg.String("token")); token != "" {
		params["token"] = token
	}
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		if k == "secretid" || k == "timestamp" || k == "engine_type" || k == "voice_format" || k == "token" {
			continue
		}
		params[k] = formatQueryScalar(v)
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

	res, err := d.Transport.Do(httpReq, 16<<20)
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
