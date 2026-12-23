package tencent

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dolphin/internal/driver"
)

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
		p["SessionId"] = driver.RandomHex(12)
	}
	p["Codec"] = req.Audio.Format
	p["SampleRate"] = req.Audio.SampleRate
	if req.Speed != nil {
		p["Speed"] = mapSpeed(*req.Speed)
	}
	return p, nil
}

func (d Driver) synthesizeTC3(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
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
		return nil, driver.AudioMeta{}, driver.StreamHTTPError(dlResp, "TENCENT_DOWNLOAD_ERROR")
	}
	ct := dlResp.Header.Get("Content-Type")
	if ct == "" {
		ct = driver.ContentTypeForFormat(req.Audio.Format)
	}
	return dlResp.Body, driver.AudioMeta{Format: req.Audio, ContentType: ct}, nil
}
