package minimax

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		if m, ok := v.(map[string]any); ok {
			out[k] = cloneMap(m)
		} else {
			out[k] = v
		}
	}
	return out
}

func parseJSONField(name string, raw any, target any) error {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil
		}
		if err := json.Unmarshal([]byte(s), target); err != nil {
			return &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("extra.%s must be valid JSON: %v", name, err),
			}
		}
		return nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("extra.%s invalid value: %v", name, err),
			}
		}
		if err := json.Unmarshal(b, target); err != nil {
			return &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("extra.%s invalid structure: %v", name, err),
			}
		}
		return nil
	}
}

func mapLanguageBoost(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "cmn", "chinese":
		return "Chinese"
	case "yue", "zh-hk", "cantonese":
		return "Chinese,Yue"
	case "en", "en-us", "en-gb", "english":
		return "English"
	case "ja", "ja-jp", "japanese":
		return "Japanese"
	case "ko", "ko-kr", "korean":
		return "Korean"
	case "fr", "french":
		return "French"
	case "de", "german":
		return "German"
	case "es", "spanish":
		return "Spanish"
	case "pt", "portuguese":
		return "Portuguese"
	case "ru", "russian":
		return "Russian"
	case "it", "italian":
		return "Italian"
	case "ar", "arabic":
		return "Arabic"
	case "th", "th-th", "thai":
		return "Thai"
	case "vi", "vi-vn", "vietnamese":
		return "Vietnamese"
	case "id", "id-id", "indonesian":
		return "Indonesian"
	case "ms", "ms-my", "malay":
		return "Malay"
	case "fil", "tl", "filipino":
		return "Filipino"
	case "tr", "tr-tr", "turkish":
		return "Turkish"
	case "pl", "pl-pl", "polish":
		return "Polish"
	case "uk", "uk-ua", "ukrainian":
		return "Ukrainian"
	case "auto":
		return "auto"
	default:
		return ""
	}
}

func buildPayload(req driver.TTSRequest, isWS, isBidi, isGlobal bool) (map[string]any, error) {
	voice := map[string]any{}
	audio := map[string]any{}
	modify := map[string]any{}
	streamOpts := map[string]any{}
	payload := map[string]any{}

	// Pass 1: copy native container objects & unknown top-level keys first.
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "model", "text", "stream", "event":
			continue
		case "voice_setting":
			if m, ok := v.(map[string]any); ok {
				voice = cloneMap(m)
			}
		case "audio_setting":
			if m, ok := v.(map[string]any); ok {
				audio = cloneMap(m)
			}
		case "voice_modify":
			if m, ok := v.(map[string]any); ok {
				modify = cloneMap(m)
			}
		case "stream_options":
			if m, ok := v.(map[string]any); ok {
				streamOpts = cloneMap(m)
			}
		case "emotion", "pitch", "volume", "vol", "latex_read",
			"bitrate", "force_cbr",
			"voice_modify_pitch", "voice_modify_intensity", "voice_modify_timbre", "voice_modify_sound_effects",
			"exclude_aggregated_audio", "pronunciation_dict", "timbre_weights",
			"output_format", "aigc_watermark", "session_id", "continuous_sound":
			// Handled deterministically in pass 2.
			continue
		default:
			payload[k] = v
		}
	}

	// Pass 2: apply flat extra shortcuts with deterministic precedence.
	if v, ok := req.Extra["emotion"]; ok && v != nil && fmt.Sprint(v) != "" {
		voice["emotion"] = v
	}
	if v, ok := req.Extra["pitch"]; ok && v != nil {
		voice["pitch"] = v
	}
	if v, ok := req.Extra["latex_read"]; ok && v != nil {
		voice["latex_read"] = v
	}
	// Deterministic precedence: volume overrides vol.
	var volRaw any
	var hasVol bool
	if v, ok := req.Extra["vol"]; ok && v != nil {
		volRaw, hasVol = v, true
	}
	if v, ok := req.Extra["volume"]; ok && v != nil {
		volRaw, hasVol = v, true
	}
	if hasVol {
		voice["vol"] = volRaw
	}
	if existingVol, ok := voice["vol"]; ok && existingVol != nil {
		f, ok := toFloat64(existingVol)
		if !ok || f <= 0 || f > 10 {
			return nil, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "MiniMax voice_setting.vol must be in (0, 10]",
			}
		}
		voice["vol"] = f
	}

	if v, ok := req.Extra["bitrate"]; ok && v != nil {
		audio["bitrate"] = v
	}
	if !isWS {
		if v, ok := req.Extra["force_cbr"]; ok && v != nil {
			audio["force_cbr"] = v
		}
		if v, ok := req.Extra["exclude_aggregated_audio"]; ok && v != nil {
			streamOpts["exclude_aggregated_audio"] = v
		}
		if v, ok := req.Extra["output_format"]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" {
				payload["output_format"] = s
			}
		}
		if !isGlobal {
			if v, ok := req.Extra["aigc_watermark"]; ok && v != nil {
				payload["aigc_watermark"] = v
			}
		}
	} else {
		if v, ok := req.Extra["continuous_sound"]; ok && v != nil {
			payload["continuous_sound"] = v
		}
		if isBidi {
			if v, ok := req.Extra["session_id"]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
				payload["session_id"] = strings.TrimSpace(fmt.Sprint(v))
			}
		}
	}

	if v, ok := req.Extra["voice_modify_pitch"]; ok && v != nil {
		modify["pitch"] = v
	}
	if v, ok := req.Extra["voice_modify_intensity"]; ok && v != nil {
		modify["intensity"] = v
	}
	if v, ok := req.Extra["voice_modify_timbre"]; ok && v != nil {
		modify["timbre"] = v
	}
	if v, ok := req.Extra["voice_modify_sound_effects"]; ok && v != nil && fmt.Sprint(v) != "" {
		modify["sound_effects"] = v
	}

	if raw, ok := req.Extra["pronunciation_dict"]; ok && raw != nil {
		var dict map[string]any
		if err := parseJSONField("pronunciation_dict", raw, &dict); err != nil {
			return nil, err
		}
		if len(dict) > 0 {
			payload["pronunciation_dict"] = dict
		}
	}

	hasTimbreWeights := false
	if raw, ok := req.Extra["timbre_weights"]; ok && raw != nil {
		var weights []map[string]any
		if err := parseJSONField("timbre_weights", raw, &weights); err != nil {
			return nil, err
		}
		if len(weights) > 0 {
			payload["timbre_weights"] = weights
			hasTimbreWeights = true
		}
	}

	// Auto-populate language_boost for latex_read, Cantonese_GentleLady, or standard req.Language when not explicitly set.
	if _, hasBoost := payload["language_boost"]; !hasBoost || fmt.Sprint(payload["language_boost"]) == "" {
		if lr, ok := driver.ExtraBool(voice["latex_read"]); ok && lr {
			payload["language_boost"] = "Chinese"
		} else if req.Voice == "Cantonese_GentleLady" {
			payload["language_boost"] = "Chinese,Yue"
		} else if lb := mapLanguageBoost(req.Language); lb != "" {
			payload["language_boost"] = lb
		}
	}

	// Gateway-controlled fields written last.
	if hasTimbreWeights {
		voice["voice_id"] = ""
	} else {
		voice["voice_id"] = req.Voice
	}
	if req.Speed != nil {
		voice["speed"] = *req.Speed
	}
	audio["sample_rate"] = req.Audio.SampleRate
	audio["channel"] = req.Audio.Channels
	audio["format"] = req.Audio.Format

	payload["model"] = req.Model
	payload["voice_setting"] = voice
	payload["audio_setting"] = audio
	if len(modify) > 0 {
		payload["voice_modify"] = modify
	}
	if !isWS && len(streamOpts) > 0 {
		payload["stream_options"] = streamOpts
	}
	return payload, nil
}

func shouldUseHTTPStream(req driver.TTSRequest, payload map[string]any) (bool, error) {
	syncOnlyReason := ""
	if b, ok := driver.ExtraBool(payload["aigc_watermark"]); ok && b {
		syncOnlyReason = "aigc_watermark 仅支持非流式 (sync)"
	} else if strings.EqualFold(fmt.Sprint(payload["text_normalization_mode"]), "quality") {
		syncOnlyReason = "text_normalization_mode=quality 仅支持非流式 (sync)"
	} else if _, hasMod := payload["voice_modify"]; hasMod && !strings.EqualFold(req.Audio.Format, "mp3") {
		syncOnlyReason = "非 mp3 格式的 voice_modify 仅支持非流式 (sync)"
	}

	if req.Mode == "sync" {
		return false, nil
	}
	if req.Mode == "stream" {
		if syncOnlyReason != "" {
			return false, &driver.ParamError{Field: "stream", Message: "MiniMax " + syncOnlyReason + "，请设置 stream=false"}
		}
		return true, nil
	}
	if raw, ok := req.Extra["stream"]; ok {
		if b, ok := driver.ExtraBool(raw); ok {
			if b && syncOnlyReason != "" {
				return false, &driver.ParamError{Field: "extra.stream", Message: "MiniMax " + syncOnlyReason}
			}
			return b, nil
		}
	}
	if syncOnlyReason != "" {
		return false, nil
	}
	return true, nil
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, driver.AudioMeta{}, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	base := d.resolveTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/t2a_v2")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	p, err := buildPayload(req, false, false, d.isGlobal(cfg))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if outFmt, ok := p["output_format"].(string); ok && strings.EqualFold(outFmt, "url") {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: "MiniMax output_format=url is not supported by binary audio endpoint; use output_format=hex",
		}
	}
	p["text"] = req.Input
	p["output_format"] = "hex"

	useStream, err := shouldUseHTTPStream(req, p)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	p["stream"] = useStream
	if useStream {
		opts, _ := p["stream_options"].(map[string]any)
		if opts == nil {
			opts = map[string]any{}
		}
		// Default to omitting the duplicate full-audio tail frame unless caller explicitly asked for it.
		if _, set := opts["exclude_aggregated_audio"]; !set {
			opts["exclude_aggregated_audio"] = true
		}
		p["stream_options"] = opts
		return d.synthesizeSSE(ctx, u, apiKey, p, req.Audio)
	}
	delete(p, "stream_options")
	if as, ok := p["audio_setting"].(map[string]any); ok {
		delete(as, "force_cbr")
	}

	var result struct {
		Base    *status `json:"base_resp"`
		TraceID string  `json:"trace_id"`
		Data    struct {
			Audio  string `json:"audio"`
			Status int    `json:"status"`
		} `json:"data"`
		ExtraInfo struct {
			SampleRate int `json:"audio_sample_rate"`
			Channel    int `json:"audio_channel"`
		} `json:"extra_info"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "minimax.speech", driver.Bearer(apiKey), p, &result); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if err := checkStatus(result.Base, result.TraceID); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if result.Data.Status != 2 || result.Data.Audio == "" {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "MINIMAX_INCOMPLETE", Message: "incomplete MiniMax audio response"}
	}
	raw, err := hex.DecodeString(result.Data.Audio)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	actualFmt := req.Audio
	if result.ExtraInfo.SampleRate > 0 {
		actualFmt.SampleRate = result.ExtraInfo.SampleRate
	}
	if result.ExtraInfo.Channel > 0 {
		actualFmt.Channels = result.ExtraInfo.Channel
	}
	r, meta := driver.BytesReader(raw, actualFmt)
	return r, meta, nil
}

type sseEnvelope struct {
	Base    *status `json:"base_resp"`
	TraceID string  `json:"trace_id"`
	Data    *struct {
		Audio  string `json:"audio"`
		Status int    `json:"status"`
	} `json:"data"`
	ExtraInfo *struct {
		SampleRate int `json:"audio_sample_rate"`
		Channel    int `json:"audio_channel"`
	} `json:"extra_info"`
}

func (d Driver) synthesizeSSE(ctx context.Context, endpoint, apiKey string, payload map[string]any, reqFmt media.Format) (io.ReadCloser, driver.AudioMeta, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, driver.AudioMeta{}, driver.StreamHTTPError(resp, "MINIMAX_HTTP_ERROR")
	}

	// If upstream returned application/json instead of SSE for a stream=true request,
	// propagate any upstream business error code, otherwise reject non-streaming payload.
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		defer resp.Body.Close()
		rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		var env sseEnvelope
		if err := json.Unmarshal(rawBody, &env); err != nil {
			return nil, driver.AudioMeta{}, fmt.Errorf("decode MiniMax response: %w", err)
		}
		if err := checkStatus(env.Base, env.TraceID); err != nil {
			return nil, driver.AudioMeta{}, err
		}
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  502,
			Code:    "MINIMAX_NON_STREAM",
			Message: "MiniMax returned non-streaming JSON response for stream=true",
		}
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	excludeAgg := true
	if opts, ok := payload["stream_options"].(map[string]any); ok {
		if b, ok := driver.ExtraBool(opts["exclude_aggregated_audio"]); ok {
			excludeAgg = b
		}
	}

	actualFmt := reqFmt
	emittedAny := false
	return driver.StreamChunks(
		&actualFmt,
		&driver.UpstreamError{Status: 502, Code: "MINIMAX_INCOMPLETE", Message: "MiniMax stream produced no audio"},
		func() { _ = resp.Body.Close() },
		func() ([]byte, bool, error) {
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") {
					continue
				}
				dataStr := line
				if strings.HasPrefix(line, "data:") {
					dataStr = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				}
				if dataStr == "" || dataStr == "[DONE]" {
					if dataStr == "[DONE]" {
						return nil, true, nil
					}
					continue
				}
				var env sseEnvelope
				if uErr := json.Unmarshal([]byte(dataStr), &env); uErr != nil {
					return nil, false, fmt.Errorf("decode MiniMax SSE frame: %w", uErr)
				}
				if env.Base != nil && env.Base.Code != 0 {
					return nil, false, checkStatus(env.Base, env.TraceID)
				}
				if env.ExtraInfo != nil {
					if env.ExtraInfo.SampleRate > 0 {
						actualFmt.SampleRate = env.ExtraInfo.SampleRate
					}
					if env.ExtraInfo.Channel > 0 {
						actualFmt.Channels = env.ExtraInfo.Channel
					}
				}
				if env.Data == nil {
					continue
				}
				if env.Data.Status == 2 {
					// Final frame: if exclude_aggregated_audio=false and we already emitted incremental chunks,
					// do NOT append the full aggregated audio again.
					if env.Data.Audio != "" && (!emittedAny || excludeAgg) {
						b, dErr := hex.DecodeString(env.Data.Audio)
						if dErr != nil {
							return nil, false, dErr
						}
						return b, true, nil
					}
					return nil, true, nil
				}
				if env.Data.Audio != "" {
					b, dErr := hex.DecodeString(env.Data.Audio)
					if dErr != nil {
						return nil, false, dErr
					}
					if len(b) > 0 {
						emittedAny = true
						return b, false, nil
					}
				}
			}
			if sErr := scanner.Err(); sErr != nil {
				return nil, false, sErr
			}
			return nil, false, io.ErrUnexpectedEOF
		},
	)
}
