package elevenlabs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

const (
	defaultGlobalEndpoint = "https://api.elevenlabs.io"
	defaultVoiceID        = "JBFqnCBsd6RMkjVDRZzb" // George
)

var elevenlabsRegions = []driver.RegionOption{
	{ID: "global", Label: "全球默认 (api.elevenlabs.io)", Endpoint: defaultGlobalEndpoint},
	{ID: "us", Label: "美国区域 (api.us.elevenlabs.io)", Endpoint: "https://api.us.elevenlabs.io"},
	{ID: "eu", Label: "欧盟数据驻留 (api.eu.residency.elevenlabs.io)", Endpoint: "https://api.eu.residency.elevenlabs.io"},
	{ID: "in", Label: "印度数据驻留 (api.in.residency.elevenlabs.io)", Endpoint: "https://api.in.residency.elevenlabs.io"},
	{ID: "sg", Label: "新加坡数据驻留 (api.sg.residency.elevenlabs.io)", Endpoint: "https://api.sg.residency.elevenlabs.io"},
}

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	var models []driver.ModelSpec
	if d.Catalog != nil {
		models = d.Catalog.Models("elevenlabs")
	}
	return driver.Manifest{
		ID:              "elevenlabs",
		Name:            "ElevenLabs",
		Description:     "ElevenLabs 语音合成（Eleven v4 / v4 Turbo / v3 / Multilingual v2 / Flash v2.5 / v2，HTTP 流式 & WS 双向流式）、Scribe v3 / v3 Live / v2 Medical / v2 文件与实时转写、动态音色拉取、音色克隆与设计",
		Category:        "builtin",
		EndpointMode:    driver.EndpointOptional,
		Homepage:        "https://elevenlabs.io",
		DefaultEndpoint: defaultGlobalEndpoint,
		Regions:         elevenlabsRegions,
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Scope: "account", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "sk_...", Hint: "在 ElevenLabs 控制台获取 API Key（通过 xi-api-key 请求头鉴权）"},
		},
		Capabilities: driver.Capabilities{
			DynamicVoices: true,
			StreamingTTS:  true,
			DuplexTTS:     true,
			RealtimeASR:   true,
			VoiceClone:    true,
			VoiceDesign:   true,
		},
		StaticModels: models,
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	if d.Catalog == nil {
		return nil, nil
	}
	return d.Catalog.Models("elevenlabs"), nil
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return err
	}
	_, _, _, err = d.fetchVoicesPage(ctx, cfg, apiKey, 1, "")
	return err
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

func requireAPIKey(cfg driver.ResolvedConfig) (string, error) {
	key := strings.TrimSpace(cfg.String("api_key"))
	if key == "" {
		return "", fmt.Errorf("%w: missing elevenlabs api_key", driver.ErrBadConfig)
	}
	return key, nil
}

func apiHeaders(apiKey string) http.Header {
	h := http.Header{}
	if s := strings.TrimSpace(apiKey); s != "" {
		h.Set("xi-api-key", s)
	}
	return h
}

func (d Driver) resolveEndpoint(cfg driver.ResolvedConfig) string {
	return driver.ResolveEndpoint(defaultGlobalEndpoint, elevenlabsRegions, cfg.Region, cfg.BaseURL, "")
}

func parseAPIError(status int, body []byte, retryAfter time.Duration, fallbackCode string) *driver.UpstreamError {
	if fallbackCode == "" {
		fallbackCode = "ELEVENLABS_HTTP_ERROR"
	}
	code := fallbackCode
	msg := strings.TrimSpace(string(body))

	var envelope struct {
		Detail json.RawMessage `json:"detail"`
	}
	if len(body) > 0 && json.Unmarshal(body, &envelope) == nil && len(envelope.Detail) > 0 {
		var detailObj struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}
		var detailStr string
		var detailArr []struct {
			Msg string `json:"msg"`
		}
		switch {
		case json.Unmarshal(envelope.Detail, &detailObj) == nil && (detailObj.Message != "" || detailObj.Status != ""):
			if detailObj.Status != "" {
				code = "ELEVENLABS_" + strings.ToUpper(strings.ReplaceAll(detailObj.Status, "-", "_"))
			}
			if detailObj.Message != "" {
				msg = detailObj.Message
			}
		case json.Unmarshal(envelope.Detail, &detailStr) == nil && detailStr != "":
			msg = detailStr
		case json.Unmarshal(envelope.Detail, &detailArr) == nil && len(detailArr) > 0:
			parts := make([]string, 0, len(detailArr))
			for _, item := range detailArr {
				if item.Msg != "" {
					parts = append(parts, item.Msg)
				}
			}
			if len(parts) > 0 {
				msg = strings.Join(parts, "; ")
			}
		}
	}
	if len(msg) > 400 {
		msg = msg[:400] + "..."
	}
	return &driver.UpstreamError{
		Status:     status,
		Code:       code,
		Message:    msg,
		RetryAfter: retryAfter,
	}
}

func nearestBitrateKbps(raw any, allowed []int, def int) int {
	bps, ok := driver.ExtraInt(raw)
	if !ok || bps <= 0 {
		return def
	}
	kbps := bps
	if bps >= 1000 {
		kbps = bps / 1000
	}
	best := allowed[0]
	bestDiff := absInt(kbps - best)
	for _, cand := range allowed[1:] {
		if d := absInt(kbps - cand); d < bestDiff {
			best = cand
			bestDiff = d
		}
	}
	return best
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func resolveOutputFormat(f media.Format, extra map[string]any) (string, error) {
	if extra != nil {
		if raw, ok := extra["output_format"]; ok && raw != nil {
			if s := strings.TrimSpace(fmt.Sprint(raw)); s != "" {
				return s, nil
			}
		}
	}

	fmtName := strings.ToLower(strings.TrimSpace(f.Format))
	if fmtName == "" {
		fmtName = "mp3"
	}
	sr := f.SampleRate

	switch fmtName {
	case "mp3":
		if sr == 0 {
			sr = 44100
		}
		switch sr {
		case 22050:
			return "mp3_22050_32", nil
		case 24000:
			return "mp3_24000_48", nil
		case 44100:
			var br any
			if extra != nil {
				br = extra["bitrate"]
			}
			kbps := nearestBitrateKbps(br, []int{32, 64, 96, 128, 192}, 128)
			return fmt.Sprintf("mp3_44100_%d", kbps), nil
		default:
			return "", &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs mp3 does not support sample_rate=%d (supported: 22050, 24000, 44100)", sr),
			}
		}
	case "pcm":
		if sr == 0 {
			sr = 24000
		}
		switch sr {
		case 8000, 16000, 22050, 24000, 32000, 44100, 48000:
			return fmt.Sprintf("pcm_%d", sr), nil
		default:
			return "", &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs pcm does not support sample_rate=%d (supported: 8000, 16000, 22050, 24000, 32000, 44100, 48000)", sr),
			}
		}
	case "wav":
		if sr == 0 {
			sr = 44100
		}
		switch sr {
		case 8000, 16000, 22050, 24000, 32000, 44100, 48000:
			return fmt.Sprintf("wav_%d", sr), nil
		default:
			return "", &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs wav does not support sample_rate=%d (supported: 8000, 16000, 22050, 24000, 32000, 44100, 48000)", sr),
			}
		}
	case "opus":
		if sr == 0 {
			sr = 48000
		}
		if sr != 48000 {
			return "", &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs opus only supports sample_rate=48000, got %d", sr),
			}
		}
		var br any
		if extra != nil {
			br = extra["bitrate"]
		}
		kbps := nearestBitrateKbps(br, []int{32, 64, 96, 128, 192}, 128)
		return fmt.Sprintf("opus_48000_%d", kbps), nil
	case "mulaw", "ulaw":
		if sr != 0 && sr != 8000 {
			return "", &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs mulaw only supports sample_rate=8000, got %d", sr),
			}
		}
		return "ulaw_8000", nil
	case "alaw":
		if sr != 0 && sr != 8000 {
			return "", &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs alaw only supports sample_rate=8000, got %d", sr),
			}
		}
		return "alaw_8000", nil
	default:
		return "", &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("ElevenLabs does not support audio format %q", f.Format),
		}
	}
}

func resolveVoiceSettings(req driver.TTSRequest) map[string]any {
	vs := map[string]any{}
	if rawVS, ok := req.Extra["voice_settings"].(map[string]any); ok {
		for k, v := range rawVS {
			vs[k] = v
		}
	}
	if v, ok := driver.ExtraFloat(req.Extra["stability"]); ok {
		vs["stability"] = v
	}
	if v, ok := driver.ExtraFloat(req.Extra["similarity_boost"]); ok {
		vs["similarity_boost"] = v
	}
	if v, ok := driver.ExtraFloat(req.Extra["clone_strength"]); ok {
		vs["clone_strength"] = v
	}
	if v, ok := driver.ExtraFloat(req.Extra["style"]); ok {
		vs["style"] = v
	}
	if v, ok := driver.ExtraBool(req.Extra["use_speaker_boost"]); ok {
		vs["use_speaker_boost"] = v
	}
	if req.Speed != nil {
		vs["speed"] = *req.Speed
	}
	return vs
}

func resolveDialogueVoiceSettings(req driver.TTSRequest, modelID string) map[string]any {
	vs := map[string]any{}
	if rawVS, ok := req.Extra["voice_settings"].(map[string]any); ok {
		if v, ok := driver.ExtraFloat(rawVS["stability"]); ok {
			vs["stability"] = v
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), "eleven_v4") {
			if v, ok := driver.ExtraFloat(rawVS["similarity"]); ok {
				vs["similarity"] = v
			} else if v, ok := driver.ExtraFloat(rawVS["similarity_boost"]); ok {
				vs["similarity"] = v
			}
			if v, ok := driver.ExtraFloat(rawVS["clone_strength"]); ok {
				vs["clone_strength"] = v
			}
		}
	}
	if v, ok := driver.ExtraFloat(req.Extra["stability"]); ok {
		vs["stability"] = v
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), "eleven_v4") {
		if v, ok := driver.ExtraFloat(req.Extra["similarity"]); ok {
			vs["similarity"] = v
		} else if v, ok := driver.ExtraFloat(req.Extra["similarity_boost"]); ok {
			vs["similarity"] = v
		}
		if v, ok := driver.ExtraFloat(req.Extra["clone_strength"]); ok {
			vs["clone_strength"] = v
		}
	}
	return vs
}

func supportsLanguageCode(modelID string) bool {
	// eleven_multilingual_v2 does not accept language_code (returns 400 on ElevenLabs API).
	return strings.TrimSpace(modelID) != "eleven_multilingual_v2"
}

func isDialogueWSModel(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	return strings.HasPrefix(id, "eleven_v4") || strings.HasPrefix(id, "eleven_v3")
}

func isWSOnlyTTSModel(modelID string) bool {
	switch strings.ToLower(strings.TrimSpace(modelID)) {
	case "eleven_v4_turbo", "eleven_v3_conversational":
		return true
	default:
		return false
	}
}
