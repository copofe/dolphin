package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

const (
	openAIMaxUploadBytes    = 25 << 20
	openAIMaxInputRunes     = 4096
	defaultOfficialEndpoint = "https://api.openai.com/v1"
	defaultCompatEndpoint   = "http://127.0.0.1:8000/v1"
)

var openaiRegions = []driver.RegionOption{
	{ID: "global", Label: "OpenAI 官方 (api.openai.com)", Endpoint: defaultOfficialEndpoint},
}

// Driver implements both official OpenAI Audio ("openai") and generic zero-code
// OpenAI-compatible audio endpoints ("openai_compat", e.g., Kokoro, FishSpeech, Faster-Whisper, relays).
type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
	Compat    bool // true for generic configurable "openai_compat"
}

func (d Driver) Manifest() driver.Manifest {
	if d.Compat {
		return driver.Manifest{
			ID:              "openai_compat",
			Name:            "OpenAI 兼容协议",
			Description:     "接入任意提供 OpenAI Audio 兼容接口的服务（中转站，或 Kokoro-FastAPI / Speaches / Faster-Whisper / vLLM-Omni 等本地引擎）。模型、能力、音色与参数由你自由声明或从上游探测导入。",
			Category:        "compat",
			EndpointMode:    driver.EndpointRequired,
			DefaultEndpoint: defaultCompatEndpoint,
			OptionalAuth:    true,
			ConfigSchema: []driver.ConfigField{
				{Key: "api_key", Scope: "account", Label: "API Key（本地无鉴权可留空）", Type: "string", Secret: true, Placeholder: "可选 Bearer Key"},
				{Key: "auth_header", Scope: "provider", Label: "认证请求头名称", Type: "string", Default: "Authorization", Advanced: true, Hint: "默认 Authorization (自动加 Bearer 前缀)；如填 xi-api-key 则直接传原值"},
				{Key: "speech_path", Scope: "provider", Label: "TTS 路径", Type: "string", Default: "/audio/speech", Advanced: true},
				{Key: "transcription_path", Scope: "provider", Label: "ASR 路径", Type: "string", Default: "/audio/transcriptions", Advanced: true},
				{Key: "voices_path", Scope: "provider", Label: "音色探测路径", Type: "string", Default: "/audio/voices", Advanced: true, Hint: "可选，用于探测 Kokoro-FastAPI / Speaches 等支持音色列表的兼容服务"},
			},
			Capabilities: driver.Capabilities{
				DynamicModels: true,
				DynamicVoices: true,
				StreamingTTS:  true,
			},
			StaticModels: nil,
		}
	}
	return driver.Manifest{
		ID:              "openai",
		Name:            "OpenAI Audio",
		Description:     "OpenAI 官方语音转写（GPT-Transcribe / GPT-4o Transcribe / Diarize / Whisper）与语音合成（GPT-4o Mini TTS / TTS-1）",
		Category:        "builtin",
		EndpointMode:    driver.EndpointOptional,
		Homepage:        "https://platform.openai.com",
		DefaultEndpoint: defaultOfficialEndpoint,
		Regions:         openaiRegions,
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Scope: "account", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "sk-..."},
			{Key: "organization", Scope: "account", Label: "Organization ID", Type: "string", Advanced: true, Placeholder: "org-...（可选）"},
			{Key: "project", Scope: "account", Label: "Project ID", Type: "string", Advanced: true, Placeholder: "proj_...（可选）"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
		},
		StaticModels: d.Catalog.Models("openai"),
	}
}

func inferCompatOperation(id string) string {
	lower := strings.ToLower(id)
	for _, kw := range []string{"tts", "speech", "kokoro", "piper", "cosyvoice", "fish", "f5-", "chattts", "indextts", "melotts", "orpheus", "xtts", "vits"} {
		if strings.Contains(lower, kw) {
			return "tts"
		}
	}
	for _, kw := range []string{"whisper", "transcribe", "asr", "sensevoice", "paraformer", "funasr", "wav2vec", "stt"} {
		if strings.Contains(lower, kw) {
			return "asr"
		}
	}
	return ""
}

func (d Driver) requireOfficialKey(cfg driver.ResolvedConfig) error {
	if !d.Compat && strings.TrimSpace(cfg.String("api_key")) == "" {
		return fmt.Errorf("%w: missing openai api_key", driver.ErrBadConfig)
	}
	return nil
}

func (d Driver) applyHeaders(h http.Header, cfg driver.ResolvedConfig) {
	key := strings.TrimSpace(cfg.String("api_key"))
	if key != "" {
		header := strings.TrimSpace(cfg.String("auth_header"))
		if !d.Compat || header == "" || strings.EqualFold(header, "Authorization") {
			h.Set("Authorization", "Bearer "+key)
		} else {
			h.Set(header, key)
		}
	}
	if !d.Compat {
		if org := strings.TrimSpace(cfg.String("organization")); org != "" {
			h.Set("OpenAI-Organization", org)
		}
		if proj := strings.TrimSpace(cfg.String("project")); proj != "" {
			h.Set("OpenAI-Project", proj)
		}
	}
}

func (d Driver) ProbeModels(ctx context.Context, cfg driver.ResolvedConfig) ([]driver.DiscoveredModel, error) {
	if !d.Compat {
		return nil, driver.ErrUnsupported
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		return nil, driver.ErrUnsupported
	}
	u, err := driver.Endpoint(base, "/models")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	d.applyHeaders(req.Header, cfg)
	resp, err := d.Transport.DoStream(req)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		return nil, driver.ErrUnsupported
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &driver.UpstreamError{Status: resp.StatusCode, Code: "MODEL_SYNC_FAILED", Message: strings.TrimSpace(string(errBody))}
	}
	var listing struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&listing); err != nil {
		return nil, fmt.Errorf("decode /models response: %w", err)
	}
	seen := make(map[string]bool, len(listing.Data))
	out := make([]driver.DiscoveredModel, 0, len(listing.Data))
	for _, item := range listing.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, driver.DiscoveredModel{
			ID:                 id,
			SuggestedOperation: inferCompatOperation(id),
			OwnedBy:            strings.TrimSpace(item.OwnedBy),
		})
	}
	return out, nil
}

func (d Driver) resolveEndpoint(cfg driver.ResolvedConfig) string {
	if d.Compat {
		return driver.ResolveEndpoint(defaultCompatEndpoint, nil, cfg.Region, cfg.BaseURL, "")
	}
	return driver.ResolveEndpoint(defaultOfficialEndpoint, openaiRegions, cfg.Region, cfg.BaseURL, "")
}

func (d Driver) ListModels(ctx context.Context, cfg driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	// Official OpenAI uses the verified catalog directly so Realtime models are not misrouted to HTTP Audio endpoints.
	if !d.Compat {
		return d.Catalog.Models("openai"), nil
	}
	discovered, err := d.ProbeModels(ctx, cfg)
	if err != nil {
		if err == driver.ErrUnsupported {
			return nil, nil
		}
		return nil, err
	}
	out := make([]driver.ModelSpec, 0, len(discovered))
	for _, item := range discovered {
		if item.SuggestedOperation == "" {
			continue
		}
		spec := driver.ModelSpec{
			ID:                item.ID,
			DisplayName:       item.ID,
			Operation:         item.SuggestedOperation,
			AllowUnknownExtra: true,
			Languages:         []string{"zh", "en"},
		}
		if item.SuggestedOperation == "tts" {
			minSpeed, maxSpeed := 0.25, 4.0
			spec.Modes = []string{"sync", "stream"}
			spec.InputFormats = []string{"text"}
			spec.Audio = driver.AudioSpec{Formats: []string{"mp3", "wav", "pcm", "opus", "flac", "aac"}, Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}}
			spec.Params = map[string]driver.ParamSpec{
				"speed": {Type: "number", Label: "语速", Min: &minSpeed, Max: &maxSpeed, Default: 1.0},
			}
		} else {
			spec.Modes = []string{"file"}
			spec.Audio = driver.AudioSpec{Formats: []string{"wav", "mp3", "m4a", "opus", "flac", "ogg", "webm"}, Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}}
			spec.Params = map[string]driver.ParamSpec{
				"language":   {Type: "string", Label: "识别语言"},
				"prompt":     {Type: "string", Label: "提示词"},
				"timestamps": {Type: "string", Label: "时间戳粒度", Enum: []any{"none", "segment", "word"}},
			}
		}
		out = append(out, spec)
	}
	return out, nil
}

func parseCompatVoiceEntry(raw any) (driver.VoiceSpec, bool) {
	switch v := raw.(type) {
	case string:
		id := strings.TrimSpace(v)
		if id == "" {
			return driver.VoiceSpec{}, false
		}
		return driver.VoiceSpec{ID: id, Name: id, Category: "system"}, true
	case map[string]any:
		id := strings.TrimSpace(firstMapString(v, "id", "voice_id", "voice", "name"))
		if id == "" {
			return driver.VoiceSpec{}, false
		}
		name := strings.TrimSpace(firstMapString(v, "name", "display_name", "label"))
		if name == "" {
			name = id
		}
		vs := driver.VoiceSpec{
			ID:         id,
			Name:       name,
			Gender:     strings.TrimSpace(firstMapString(v, "gender")),
			Category:   strings.TrimSpace(firstMapString(v, "category")),
			PreviewURL: strings.TrimSpace(firstMapString(v, "preview_url")),
		}
		if vs.Category == "" {
			vs.Category = "system"
		}
		if langs, ok := v["languages"].([]any); ok {
			for _, item := range langs {
				if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
					vs.Languages = append(vs.Languages, s)
				}
			}
		} else if lang := strings.TrimSpace(firstMapString(v, "language", "lang")); lang != "" {
			vs.Languages = []string{lang}
		}
		return vs, true
	default:
		return driver.VoiceSpec{}, false
	}
}

func firstMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

func (d Driver) ListVoices(ctx context.Context, cfg driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	if d.Compat {
		base := strings.TrimSpace(cfg.BaseURL)
		if base == "" {
			return nil, driver.ErrUnsupported
		}
		path := strings.TrimSpace(cfg.String("voices_path"))
		if path == "" {
			path = "/audio/voices"
		}
		u, err := driver.Endpoint(base, path)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		d.applyHeaders(req.Header, cfg)
		resp, err := d.Transport.DoStream(req)
		if err != nil {
			return nil, driver.MapUpstreamErr(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
			return nil, driver.ErrUnsupported
		}
		if resp.StatusCode/100 != 2 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return nil, &driver.UpstreamError{Status: resp.StatusCode, Code: "VOICE_SYNC_FAILED", Message: strings.TrimSpace(string(errBody))}
		}
		var raw any
		if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&raw); err != nil {
			return nil, fmt.Errorf("decode voices response: %w", err)
		}
		var items []any
		switch x := raw.(type) {
		case []any:
			items = x
		case map[string]any:
			if v, ok := x["voices"].([]any); ok {
				items = v
			} else if v, ok := x["data"].([]any); ok {
				items = v
			}
		}
		seen := make(map[string]bool, len(items))
		out := make([]driver.VoiceSpec, 0, len(items))
		for _, item := range items {
			if vs, ok := parseCompatVoiceEntry(item); ok && !seen[vs.ID] {
				seen[vs.ID] = true
				out = append(out, vs)
			}
		}
		return out, nil
	}

	// Official OpenAI: return exact TTS model voices; ASR models return empty.
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("openai", modelID); ok {
			if m.Operation != "tts" {
				return nil, nil
			}
			return d.Catalog.Voices("openai", modelID), nil
		}
	}
	return nil, nil
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	if err := d.requireOfficialKey(cfg); err != nil {
		return err
	}
	base := d.resolveEndpoint(cfg)
	u, err := driver.Endpoint(base, "/models")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	d.applyHeaders(req.Header, cfg)
	resp, err := d.Transport.DoStream(req)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if d.Compat && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
		return driver.ErrUnsupported
	}
	code := "UPSTREAM_ERROR"
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		code = "AUTH_FAILED"
	} else if resp.StatusCode == http.StatusTooManyRequests {
		code = "RATE_LIMITED"
	}
	return driver.StreamHTTPError(resp, code)
}

func (d Driver) OpenStream(_ context.Context, _ driver.ResolvedConfig, _ driver.StreamStart) (driver.StreamSession, error) {
	return nil, driver.ErrUnsupported
}
