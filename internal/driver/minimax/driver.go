package minimax

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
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

const (
	defaultCNEndpoint = "https://api.minimax.cn"
	maxASRBytes       = 50 << 20
	maxASRDurationMS  = 500000
)

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "minimax",
		Name:            "MiniMax 海螺语音",
		Description:     "MiniMax Speech 2.8/2.6/02 语音合成（HTTP SSE / WS 逐句与双向流式）、ASR 1.0 文件转写与动态系统音色拉取",
		Category:        "builtin",
		Homepage:        "https://platform.minimax.cn",
		DefaultEndpoint: defaultCNEndpoint,
		Regions: []driver.RegionOption{
			{ID: "cn", Label: "中国内地 (api.minimax.cn)", Endpoint: defaultCNEndpoint},
			{ID: "cn-bj", Label: "华北专线 (api-bj.minimaxi.com · 仅 TTS)", Endpoint: "https://api-bj.minimaxi.com"},
			{ID: "global", Label: "海外国际 (api.minimax.io)", Endpoint: "https://api.minimax.io"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "eyJ...", Hint: "在 MiniMax 开放平台获取 API Key"},
		},
		Capabilities: driver.Capabilities{
			DynamicVoices: true,
			StreamingTTS:  true,
			DuplexTTS:     true,
		},
		StaticModels: d.Catalog.Models("minimax"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("minimax"), nil
}

type status struct {
	Code int    `json:"status_code"`
	Msg  string `json:"status_msg"`
}

func checkStatus(s *status, traceID string) error {
	if s == nil {
		return &driver.UpstreamError{Status: 502, Code: "MINIMAX_ERROR", Message: "MiniMax returned empty base_resp"}
	}
	if s.Code == 0 {
		return nil
	}
	msg := fmt.Sprintf("MiniMax error %d: %s", s.Code, strings.TrimSpace(s.Msg))
	if traceID != "" {
		msg += " (trace_id=" + traceID + ")"
	}
	httpStatus := 502
	code := "MINIMAX_ERROR"
	switch s.Code {
	case 1004:
		httpStatus, code = http.StatusUnauthorized, "MINIMAX_AUTH_FAILED"
	case 1002, 1039:
		httpStatus, code = http.StatusTooManyRequests, "MINIMAX_RATE_LIMITED"
	case 1001:
		httpStatus, code = http.StatusGatewayTimeout, "MINIMAX_TIMEOUT"
	case 1042, 2013, 2204, 2206:
		httpStatus, code = http.StatusUnprocessableEntity, "MINIMAX_INVALID_PARAMS"
	case 2205:
		httpStatus, code = http.StatusServiceUnavailable, "MINIMAX_QUEUE_BUSY"
	}
	return &driver.UpstreamError{Status: httpStatus, Code: code, Message: msg}
}

func (d Driver) isGlobal(cfg driver.ResolvedConfig) bool {
	if cfg.Region == "global" {
		return true
	}
	return strings.Contains(strings.ToLower(cfg.BaseURL), "minimax.io")
}

func (d Driver) resolveNonTTSEndpoint(cfg driver.ResolvedConfig) string {
	// api-bj.minimaxi.com is only documented for TTS; fall back to api.minimax.cn for ASR/voice APIs unless custom BaseURL set.
	if strings.TrimSpace(cfg.BaseURL) != "" {
		return strings.TrimSpace(cfg.BaseURL)
	}
	if cfg.Region == "cn-bj" {
		return defaultCNEndpoint
	}
	return driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
}

func (d Driver) ListVoices(ctx context.Context, cfg driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	if modelID != "" {
		if m, ok := d.Catalog.Model("minimax", modelID); ok && m.Operation != "tts" {
			return nil, nil
		}
		if strings.HasPrefix(strings.ToLower(modelID), "asr") {
			return nil, nil
		}
	}
	staticVoices := d.Catalog.Voices("minimax", modelID)
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return staticVoices, nil
	}
	base := d.resolveNonTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/get_voice")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Base    *status `json:"base_resp"`
		TraceID string  `json:"trace_id"`
		System  []struct {
			ID   string `json:"voice_id"`
			Name string `json:"voice_name"`
		} `json:"system_voice"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "minimax.voices", driver.Bearer(apiKey), map[string]string{"voice_type": "system"}, &resp); err != nil {
		return nil, err
	}
	if err := checkStatus(resp.Base, resp.TraceID); err != nil {
		return nil, err
	}
	staticByID := make(map[string]driver.VoiceSpec, len(staticVoices))
	for _, sv := range staticVoices {
		staticByID[sv.ID] = sv
	}
	out := make([]driver.VoiceSpec, 0, len(resp.System))
	for _, v := range resp.System {
		spec := driver.VoiceSpec{
			ID:       v.ID,
			Name:     v.Name,
			Category: "system",
		}
		if sv, ok := staticByID[v.ID]; ok {
			if spec.Name == "" {
				spec.Name = sv.Name
			}
			spec.Languages = sv.Languages
			spec.Gender = sv.Gender
			spec.Tags = sv.Tags
			spec.ParamOverrides = sv.ParamOverrides
		}
		if spec.Name == "" {
			spec.Name = v.ID
		}
		out = append(out, spec)
	}
	return out, nil
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	if strings.TrimSpace(cfg.String("api_key")) == "" {
		return fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	_, err := d.ListVoices(ctx, cfg, "")
	return err
}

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

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func toBool(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		s := strings.TrimSpace(strings.ToLower(b))
		if s == "true" {
			return true, true
		}
		if s == "false" {
			return false, true
		}
		return false, false
	default:
		return false, false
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
		if lr, ok := toBool(voice["latex_read"]); ok && lr {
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

func shouldUseHTTPStream(req driver.TTSRequest, payload map[string]any) bool {
	if raw, ok := req.Extra["stream"]; ok {
		if b, ok := toBool(raw); ok {
			return b
		}
	}
	// Features only supported on non-streaming HTTP.
	if b, ok := toBool(payload["aigc_watermark"]); ok && b {
		return false
	}
	if strings.EqualFold(fmt.Sprint(payload["text_normalization_mode"]), "quality") {
		return false
	}
	if _, hasMod := payload["voice_modify"]; hasMod && !strings.EqualFold(req.Audio.Format, "mp3") {
		return false
	}
	return true
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, driver.AudioMeta{}, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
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

	useStream := shouldUseHTTPStream(req, p)
	p["stream"] = useStream
	if useStream {
		opts, _ := p["stream_options"].(map[string]any)
		if opts == nil {
			opts = map[string]any{}
		}
		if _, set := opts["exclude_aggregated_audio"]; !set {
			opts["exclude_aggregated_audio"] = true
		}
		p["stream_options"] = opts
		return d.synthesizeSSE(ctx, u, apiKey, p, req.Audio)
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
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  resp.StatusCode,
			Code:    "MINIMAX_HTTP_ERROR",
			Message: string(bytes.TrimSpace(errBody)),
		}
	}

	// Graceful fallback if upstream returned application/json instead of SSE (e.g. error or sync response).
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		defer resp.Body.Close()
		rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 48<<20))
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
		if env.Data == nil || env.Data.Audio == "" {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "MINIMAX_INCOMPLETE", Message: "empty MiniMax audio payload"}
		}
		audioBytes, err := hex.DecodeString(env.Data.Audio)
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		actualFmt := reqFmt
		if env.ExtraInfo != nil {
			if env.ExtraInfo.SampleRate > 0 {
				actualFmt.SampleRate = env.ExtraInfo.SampleRate
			}
			if env.ExtraInfo.Channel > 0 {
				actualFmt.Channels = env.ExtraInfo.Channel
			}
		}
		r, meta := driver.BytesReader(audioBytes, actualFmt)
		return r, meta, nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	excludeAgg := true
	if opts, ok := payload["stream_options"].(map[string]any); ok {
		if b, ok := toBool(opts["exclude_aggregated_audio"]); ok {
			excludeAgg = b
		}
	}

	nextChunk := func(emittedAny bool) (chunk []byte, done bool, actualFmt media.Format, err error) {
		actualFmt = reqFmt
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
					return nil, true, actualFmt, nil
				}
				continue
			}
			var env sseEnvelope
			if uErr := json.Unmarshal([]byte(dataStr), &env); uErr != nil {
				return nil, false, actualFmt, fmt.Errorf("decode MiniMax SSE frame: %w", uErr)
			}
			if env.Base != nil && env.Base.Code != 0 {
				return nil, false, actualFmt, checkStatus(env.Base, env.TraceID)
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
						return nil, false, actualFmt, dErr
					}
					return b, true, actualFmt, nil
				}
				return nil, true, actualFmt, nil
			}
			if env.Data.Audio != "" {
				b, dErr := hex.DecodeString(env.Data.Audio)
				if dErr != nil {
					return nil, false, actualFmt, dErr
				}
				if len(b) > 0 {
					return b, false, actualFmt, nil
				}
			}
		}
		if sErr := scanner.Err(); sErr != nil {
			return nil, false, actualFmt, sErr
		}
		if !emittedAny {
			return nil, false, actualFmt, io.ErrUnexpectedEOF
		}
		return nil, true, actualFmt, nil
	}

	first, done, actualFmt, err := nextChunk(false)
	if err != nil {
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, err
	}
	if done {
		_ = resp.Body.Close()
		if len(first) == 0 {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "MINIMAX_INCOMPLETE", Message: "MiniMax stream produced no audio"}
		}
		r, meta := driver.BytesReader(first, actualFmt)
		return r, meta, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer resp.Body.Close()
		if _, wErr := pw.Write(first); wErr != nil {
			return
		}
		for {
			chunk, finished, _, rErr := nextChunk(true)
			if rErr != nil {
				_ = pw.CloseWithError(rErr)
				return
			}
			if len(chunk) > 0 {
				if _, wErr := pw.Write(chunk); wErr != nil {
					return
				}
			}
			if finished {
				_ = pw.Close()
				return
			}
		}
	}()
	return pr, driver.AudioMeta{
		Format:      actualFmt,
		ContentType: driver.ContentTypeForFormat(actualFmt.Format),
	}, nil
}

type wsStream struct {
	socket   upstream.Socket
	isBidi   bool
	finished bool
	pending  []driver.StreamEvent
}

type wsSubtitle struct {
	Text      string `json:"text"`
	TimeBegin int64  `json:"time_begin"`
	TimeEnd   int64  `json:"time_end"`
}

type wsFrame struct {
	Event   string  `json:"event"`
	TraceID string  `json:"trace_id"`
	Base    *status `json:"base_resp"`
	IsFinal bool    `json:"is_final"`
	Data    *struct {
		Audio    string      `json:"audio"`
		Subtitle *wsSubtitle `json:"subtitle"`
	} `json:"data"`
}

func (s *wsStream) read(ctx context.Context) (wsFrame, error) {
	k, b, err := s.socket.Read(ctx)
	var r wsFrame
	if err != nil {
		return r, err
	}
	if k != websocket.MessageText {
		return r, errors.New("MiniMax stream returned non-text frame")
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("decode MiniMax WS frame: %w", err)
	}
	if r.Event == "task_failed" || (r.Base != nil && r.Base.Code != 0) {
		return r, checkStatus(r.Base, r.TraceID)
	}
	return r, nil
}

func (s *wsStream) write(ctx context.Context, p any) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, b)
}

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Operation != "tts" {
		return nil, driver.ErrUnsupported
	}
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return nil, fmt.Errorf("%w: invalid MiniMax endpoint scheme", driver.ErrBadConfig)
	}
	isBidi := start.Mode == "duplex"
	if isBidi {
		u.Path = "/ws/v1/t2a_v2_bidi"
	} else {
		u.Path = "/ws/v1/t2a_v2"
	}
	u.RawQuery = ""

	p, err := buildPayload(start.TTS, true, isBidi, d.isGlobal(cfg))
	if err != nil {
		return nil, err
	}
	p["event"] = "task_start"

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), driver.Bearer(apiKey), "minimax.stream", u.String()+"/"+start.TTS.Model+"/"+start.TTS.Voice, "")
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	live := &wsStream{socket: sock, isBidi: isBidi}
	ok := false
	defer func() {
		if !ok {
			_ = live.Close()
		}
	}()
	f, err := live.read(initCtx)
	if err != nil || f.Event != "connected_success" {
		if err == nil {
			err = fmt.Errorf("MiniMax connection was not acknowledged (event=%q)", f.Event)
		}
		return nil, err
	}
	if err := live.write(initCtx, p); err != nil {
		return nil, err
	}
	f, err = live.read(initCtx)
	if err != nil || f.Event != "task_started" {
		if err == nil {
			err = fmt.Errorf("MiniMax task was not acknowledged (event=%q)", f.Event)
		}
		return nil, err
	}
	ok = true
	return live, nil
}

func (s *wsStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		return s.write(ctx, map[string]string{"event": "task_continue", "text": in.Text})
	case "flush":
		if s.isBidi {
			return s.write(ctx, map[string]string{"event": "task_flush"})
		}
		return nil
	case "finish":
		return s.write(ctx, map[string]string{"event": "task_finish"})
	case "cancel":
		if s.isBidi {
			return s.write(ctx, map[string]string{"event": "task_cancel"})
		}
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func (s *wsStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		r, err := s.read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		switch r.Event {
		case "task_finished":
			s.finished = true
		case "task_continued":
		case "sentence_start", "sentence_end", "task_flushed", "task_canceled":
			// Control/lifecycle events on bidi WS: continue reading until audio/alignment/task_finished.
			continue
		default:
			return driver.StreamEvent{}, fmt.Errorf("unexpected MiniMax stream event %q", r.Event)
		}

		if r.Data != nil {
			if r.Data.Subtitle != nil && r.Data.Subtitle.Text != "" {
				s.pending = append(s.pending, driver.StreamEvent{
					Type:    "alignment",
					Text:    r.Data.Subtitle.Text,
					StartMS: r.Data.Subtitle.TimeBegin,
					EndMS:   r.Data.Subtitle.TimeEnd,
				})
			}
			if r.Data.Audio != "" {
				b, err := hex.DecodeString(r.Data.Audio)
				if err != nil {
					return driver.StreamEvent{}, err
				}
				return driver.StreamEvent{Type: "audio", Audio: b}, nil
			}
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

func (s *wsStream) Close() error { return s.socket.CloseNow() }

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return driver.Transcript{}, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	if req.AudioInfo.Duration.Milliseconds() > maxASRDurationMS {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "AUDIO_TOO_LONG",
			Message: "MiniMax ASR audio exceeds 500s limit",
		}
	}
	limit := int64(maxASRBytes)
	if media.MaxFile < limit {
		limit = media.MaxFile
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, limit+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if int64(len(raw)) > limit {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusRequestEntityTooLarge,
			Code:    "FILE_TOO_LARGE",
			Message: "MiniMax ASR audio exceeds 50 MB limit",
		}
	}

	respFmt := strings.TrimSpace(fmt.Sprint(req.Extra["response_format"]))
	if req.Extra["response_format"] == nil {
		respFmt = ""
	}
	tsLevel := strings.TrimSpace(fmt.Sprint(req.Extra["timestamp_level"]))
	if req.Extra["timestamp_level"] == nil {
		tsLevel = ""
	}
	wantStream := false
	if v, ok := req.Extra["stream"]; ok {
		if b, ok := toBool(v); ok {
			wantStream = b
		}
	}
	if respFmt == "" {
		if !wantStream && (req.Diarize || req.Timestamps == "segment" || req.Timestamps == "word") {
			respFmt = "verbose_json"
		} else {
			respFmt = "json"
		}
	}
	if tsLevel == "" {
		switch req.Timestamps {
		case "word":
			tsLevel = "word"
		case "segment":
			tsLevel = "sentence"
		}
	}
	if wantStream && respFmt != "json" {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: "MiniMax ASR stream=true only supports response_format=json",
		}
	}

	base := d.resolveNonTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/speech_to_text")
	if err != nil {
		return driver.Transcript{}, err
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	model := req.Model
	if model == "" {
		model = "asr-1.0"
	}
	if err := mw.WriteField("model", model); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.WriteField("response_format", respFmt); err != nil {
		return driver.Transcript{}, err
	}
	if tsLevel != "" {
		if err := mw.WriteField("timestamp_level", tsLevel); err != nil {
			return driver.Transcript{}, err
		}
	}
	if wantStream {
		if err := mw.WriteField("stream", "true"); err != nil {
			return driver.Transcript{}, err
		}
	}
	for k, v := range req.Extra {
		switch k {
		case "model", "file", "response_format", "timestamp_level", "stream", "language":
			continue
		}
		if v == nil {
			continue
		}
		if err := mw.WriteField(k, fmt.Sprint(v)); err != nil {
			return driver.Transcript{}, err
		}
	}

	filename := req.Filename
	if filename == "" {
		ext := req.AudioInfo.Format.Format
		if ext == "" {
			ext = "wav"
		}
		filename = "audio." + ext
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return driver.Transcript{}, err
	}
	if _, err := part.Write(raw); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.Close(); err != nil {
		return driver.Transcript{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &buf)
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	if lang := strings.TrimSpace(req.Language); lang != "" {
		httpReq.Header.Set("language", lang)
	}

	res, err := d.Transport.DoPrivate(httpReq, "minimax.asr", 16<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		msg := strings.TrimSpace(string(res.Body))
		var errWrap struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(res.Body, &errWrap) == nil && errWrap.Error != nil && errWrap.Error.Message != "" {
			msg = errWrap.Error.Message
		}
		return driver.Transcript{}, &driver.UpstreamError{
			Status:     res.Status,
			Code:       "MINIMAX_ASR_ERROR",
			Message:    msg,
			RetryAfter: res.RetryAfter,
		}
	}

	ct := strings.ToLower(res.ContentType)
	if wantStream || strings.Contains(ct, "text/event-stream") {
		return parseASRSSE(res.Body, req.AudioInfo.Duration.Milliseconds())
	}
	if respFmt == "srt" || respFmt == "vtt" || (strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json")) {
		return driver.Transcript{
			Text:       strings.TrimSpace(string(res.Body)),
			DurationMS: req.AudioInfo.Duration.Milliseconds(),
			Extra:      map[string]any{"format": respFmt},
		}, nil
	}

	var parsed struct {
		Text      string  `json:"text"`
		Duration  float64 `json:"duration"`
		TraceID   string  `json:"trace_id"`
		NSpeakers int     `json:"n_speakers"`
		Segments  []struct {
			Start   float64 `json:"start"`
			End     float64 `json:"end"`
			Text    string  `json:"text"`
			Speaker any     `json:"speaker"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode MiniMax ASR response: %w", err)
	}
	out := driver.Transcript{
		Text:       parsed.Text,
		Language:   req.Language,
		DurationMS: int64(parsed.Duration * 1000),
	}
	if out.DurationMS == 0 {
		out.DurationMS = req.AudioInfo.Duration.Milliseconds()
	}
	for _, seg := range parsed.Segments {
		speaker := ""
		if seg.Speaker != nil {
			speaker = fmt.Sprint(seg.Speaker)
		}
		if tsLevel == "word" {
			out.Words = append(out.Words, driver.Word{
				StartMS: int64(seg.Start * 1000),
				EndMS:   int64(seg.End * 1000),
				Word:    seg.Text,
				Speaker: speaker,
			})
		} else {
			out.Segments = append(out.Segments, driver.Segment{
				StartMS: int64(seg.Start * 1000),
				EndMS:   int64(seg.End * 1000),
				Text:    seg.Text,
				Speaker: speaker,
			})
		}
	}
	extra := map[string]any{}
	if parsed.TraceID != "" {
		extra["trace_id"] = parsed.TraceID
	}
	if parsed.NSpeakers > 0 {
		extra["n_speakers"] = parsed.NSpeakers
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out, nil
}

func parseASRSSE(body []byte, fallbackDurationMS int64) (driver.Transcript, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 32*1024), 8*1024*1024)
	var text strings.Builder
	var durationMS int64
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev struct {
			Delta    string  `json:"delta"`
			Finish   bool    `json:"finish"`
			Duration float64 `json:"duration"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return driver.Transcript{}, fmt.Errorf("decode MiniMax ASR SSE: %w", err)
		}
		text.WriteString(ev.Delta)
		if ev.Finish && ev.Duration > 0 {
			durationMS = int64(ev.Duration * 1000)
		}
	}
	if err := scanner.Err(); err != nil {
		return driver.Transcript{}, err
	}
	if durationMS == 0 {
		durationMS = fallbackDurationMS
	}
	return driver.Transcript{
		Text:       text.String(),
		DurationMS: durationMS,
	}, nil
}
