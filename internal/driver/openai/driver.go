package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

const (
	openAIMaxUploadBytes = 25 << 20
	openAIMaxInputRunes  = 4096
)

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
			Name:            "OpenAI 兼容 / 本地开源引擎",
			Description:     "零代码接入任意 OpenAI Audio 兼容服务（Kokoro / Fish Speech / Faster-Whisper / Speaches / 各类中转站）",
			Category:        "compat",
			DefaultEndpoint: "http://127.0.0.1:8000/v1",
			OptionalAuth:    true,
			ConfigSchema: []driver.ConfigField{
				{Key: "api_key", Label: "API Key（本地无鉴权可留空）", Type: "string", Secret: true, Placeholder: "可选 Bearer Key"},
				{Key: "auth_header", Label: "认证请求头名称", Type: "string", Default: "Authorization", Advanced: true, Hint: "默认 Authorization (自动加 Bearer 前缀)；如填 xi-api-key 则直接传原值"},
				{Key: "speech_path", Label: "TTS 路径", Type: "string", Default: "/audio/speech", Advanced: true},
				{Key: "transcription_path", Label: "ASR 路径", Type: "string", Default: "/audio/transcriptions", Advanced: true},
			},
			Capabilities: driver.Capabilities{
				DynamicModels: true,
				StreamingTTS:  true,
			},
			StaticModels: d.compatPresetModels(),
		}
	}
	return driver.Manifest{
		ID:              "openai",
		Name:            "OpenAI Audio",
		Description:     "OpenAI 官方语音转写（GPT-Transcribe / GPT-4o Transcribe / Diarize / Whisper）与语音合成（GPT-4o Mini TTS / TTS-1）",
		Category:        "builtin",
		Homepage:        "https://platform.openai.com",
		DefaultEndpoint: "https://api.openai.com/v1",
		Regions: []driver.RegionOption{
			{ID: "global", Label: "OpenAI 官方 (api.openai.com)", Endpoint: "https://api.openai.com/v1"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "sk-..."},
			{Key: "organization", Label: "Organization ID", Type: "string", Advanced: true, Placeholder: "org-...（可选）"},
			{Key: "project", Label: "Project ID", Type: "string", Advanced: true, Placeholder: "proj_...（可选）"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
		},
		StaticModels: d.Catalog.Models("openai"),
	}
}

func (d Driver) compatPresetModels() []driver.ModelSpec {
	minSpeed, maxSpeed := 0.25, 4.0
	return []driver.ModelSpec{
		{
			ID: "kokoro", DisplayName: "Kokoro TTS (本地开源)", Operation: "tts",
			Description: "Kokoro-FastAPI 轻量级本地开源语音合成", Modes: []string{"sync", "stream"},
			Audio:             driver.AudioSpec{Formats: []string{"wav", "mp3", "pcm", "opus", "flac"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 24000, Channels: 1}},
			Languages:         []string{"en", "zh"},
			Params:            map[string]driver.ParamSpec{"speed": {Type: "number", Label: "语速", Min: &minSpeed, Max: &maxSpeed, Default: 1.0}},
			AllowUnknownExtra: true,
		},
		{
			ID: "fish-speech", DisplayName: "Fish Speech (本地开源)", Operation: "tts",
			Description: "Fish Speech 多语种高表现力开源语音合成", Modes: []string{"sync", "stream"},
			Audio:             driver.AudioSpec{Formats: []string{"wav", "mp3", "pcm", "flac"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 24000, Channels: 1}},
			Languages:         []string{"zh", "en", "ja"},
			AllowUnknownExtra: true,
		},
		{
			ID: "Systran/faster-whisper-large-v3", DisplayName: "Faster-Whisper Large v3", Operation: "asr",
			Description: "CTranslate2 加速 Whisper Large v3 本地文件语音识别", Modes: []string{"file"},
			Audio:             driver.AudioSpec{Formats: []string{"wav", "mp3", "m4a", "opus", "flac"}, SampleRates: []int{16000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}},
			Languages:         []string{"zh", "en", "ja", "ko"},
			Params:            map[string]driver.ParamSpec{"prompt": {Type: "string", Label: "提示词"}},
			AllowUnknownExtra: true,
		},
		{
			ID: "tts-1", DisplayName: "OpenAI 兼容 TTS (tts-1)", Operation: "tts",
			Description: "通用 OpenAI 协议语音合成模型", Modes: []string{"sync", "stream"},
			Audio:             driver.AudioSpec{Formats: []string{"mp3", "wav", "pcm", "opus", "flac"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}},
			Languages:         []string{"en", "zh"},
			Params:            map[string]driver.ParamSpec{"speed": {Type: "number", Label: "语速", Min: &minSpeed, Max: &maxSpeed, Default: 1.0}},
			AllowUnknownExtra: true,
		},
		{
			ID: "whisper-1", DisplayName: "OpenAI 兼容 ASR (whisper-1)", Operation: "asr",
			Description: "通用 OpenAI 协议文件语音识别模型", Modes: []string{"file"},
			Audio:             driver.AudioSpec{Formats: []string{"wav", "mp3", "m4a", "opus", "flac"}, SampleRates: []int{16000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}},
			Languages:         []string{"en", "zh"},
			Params:            map[string]driver.ParamSpec{"prompt": {Type: "string", Label: "提示词"}},
			AllowUnknownExtra: true,
		},
	}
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

func (d Driver) ListModels(ctx context.Context, cfg driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	baseModels := d.Manifest().StaticModels
	// Official OpenAI uses the verified catalog directly so Realtime models are not misrouted to HTTP Audio endpoints.
	if !d.Compat {
		return baseModels, nil
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	if base == "" {
		return baseModels, nil
	}
	u, err := driver.Endpoint(base, "/models")
	if err != nil {
		return baseModels, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return baseModels, nil
	}
	d.applyHeaders(req.Header, cfg)
	resp, err := d.Transport.DoStream(req)
	if err != nil {
		return baseModels, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return baseModels, nil
	}
	var listing struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&listing); err != nil {
		return baseModels, nil
	}
	seen := make(map[string]bool, len(baseModels))
	out := append([]driver.ModelSpec(nil), baseModels...)
	for _, m := range baseModels {
		seen[m.ID] = true
	}
	for _, item := range listing.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		lower := strings.ToLower(id)
		var op string
		switch {
		case strings.Contains(lower, "tts") || strings.Contains(lower, "speech") || strings.Contains(lower, "kokoro") || strings.Contains(lower, "piper"):
			op = "tts"
		case strings.Contains(lower, "whisper") || strings.Contains(lower, "transcribe") || strings.Contains(lower, "asr"):
			op = "asr"
		default:
			continue
		}
		seen[id] = true
		spec := driver.ModelSpec{
			ID: id, DisplayName: id, Operation: op, AllowUnknownExtra: true,
			Languages: []string{"en", "zh"},
		}
		if op == "tts" {
			spec.Modes = []string{"sync", "stream"}
			spec.Audio = driver.AudioSpec{Formats: []string{"mp3", "wav", "pcm", "opus", "flac"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}}
		} else {
			spec.Modes = []string{"file"}
			spec.Audio = driver.AudioSpec{Formats: []string{"wav", "mp3", "m4a", "opus", "flac"}, SampleRates: []int{16000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}}
		}
		out = append(out, spec)
	}
	return out, nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	if d.Compat {
		if modelID == "kokoro" {
			return []driver.VoiceSpec{
				{ID: "af_heart", Name: "Heart（美式女声）", Languages: []string{"en"}, Gender: "female", Category: "system"},
				{ID: "af_bella", Name: "Bella（温柔女声）", Languages: []string{"en"}, Gender: "female", Category: "system"},
				{ID: "am_adam", Name: "Adam（美式男声）", Languages: []string{"en"}, Gender: "male", Category: "system"},
				{ID: "zf_xiaobei", Name: "小北（中文女声）", Languages: []string{"zh"}, Gender: "female", Category: "system"},
				{ID: "zm_yunxi", Name: "云希（中文男声）", Languages: []string{"zh"}, Gender: "male", Category: "system"},
			}, nil
		}
		lower := strings.ToLower(modelID)
		if strings.Contains(lower, "whisper") || strings.Contains(lower, "transcribe") || strings.Contains(lower, "asr") {
			return nil, nil
		}
		if voices := d.Catalog.Voices("openai", modelID); len(voices) > 0 {
			return voices, nil
		}
		return d.Catalog.Voices("openai", "tts-1"), nil
	}

	// Official OpenAI: return exact TTS model voices; ASR models return empty.
	if m, ok := d.Catalog.Model("openai", modelID); ok {
		if m.Operation != "tts" {
			return nil, nil
		}
		return d.Catalog.Voices("openai", modelID), nil
	}
	return nil, nil
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	if err := d.requireOfficialKey(cfg); err != nil {
		return err
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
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
	errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	code := "UPSTREAM_ERROR"
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		code = "AUTH_FAILED"
	} else if resp.StatusCode == http.StatusTooManyRequests {
		code = "RATE_LIMITED"
	}
	var retryAfter time.Duration
	if s := strings.TrimSpace(resp.Header.Get("Retry-After")); s != "" {
		if secs, err := strconv.Atoi(s); err == nil && secs > 0 {
			retryAfter = time.Duration(secs) * time.Second
		}
	}
	return &driver.UpstreamError{
		Status:     resp.StatusCode,
		Code:       code,
		Message:    strings.TrimSpace(string(errBody)),
		RetryAfter: retryAfter,
	}
}

func isMiniTTSModel(model string) bool {
	return strings.HasPrefix(model, "gpt-4o-mini-tts")
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	if err := d.requireOfficialKey(cfg); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if !d.Compat {
		if utf8.RuneCountInString(req.Input) > openAIMaxInputRunes {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "OpenAI TTS input exceeds 4096 characters limit",
			}
		}
		if req.Instructions != "" && !isMiniTTSModel(req.Model) {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("model %q does not support instructions", req.Model),
			}
		}
	}

	path := strings.TrimSpace(cfg.String("speech_path"))
	if path == "" {
		path = "/audio/speech"
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	u, err := driver.Endpoint(base, path)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	payload := driver.ApplyExtraBase(req.Extra, "model", "input", "voice", "response_format", "speed", "instructions", "voice_id_object")
	streamFmt := strings.TrimSpace(fmt.Sprint(payload["stream_format"]))
	if payload["stream_format"] == nil {
		streamFmt = ""
	}
	if !d.Compat && streamFmt == "sse" && !isMiniTTSModel(req.Model) {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("model %q only supports stream_format=audio", req.Model),
		}
	}

	payload["model"] = req.Model
	payload["input"] = req.Input
	if useVoiceObj(req, d.Compat) {
		payload["voice"] = map[string]string{"id": req.Voice}
	} else {
		payload["voice"] = req.Voice
	}
	payload["response_format"] = req.Audio.Format
	if req.Speed != nil {
		payload["speed"] = *req.Speed
	}
	if req.Instructions != "" {
		payload["instructions"] = req.Instructions
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	d.applyHeaders(httpReq.Header, cfg)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  resp.StatusCode,
			Code:    "OPENAI_HTTP_ERROR",
			Message: string(bytes.TrimSpace(errBody)),
		}
	}

	ct := resp.Header.Get("Content-Type")
	if streamFmt == "sse" || strings.Contains(strings.ToLower(ct), "text/event-stream") {
		return decodeSpeechSSE(resp.Body, req.Audio)
	}
	if ct == "" {
		ct = driver.ContentTypeForFormat(req.Audio.Format)
	}
	return resp.Body, driver.AudioMeta{Format: req.Audio, ContentType: ct}, nil
}

func useVoiceObj(req driver.TTSRequest, compat bool) bool {
	if b, ok := req.Extra["voice_id_object"].(bool); ok && b {
		return true
	}
	return !compat && strings.HasPrefix(req.Voice, "voice_")
}

func decodeSpeechSSE(body io.ReadCloser, f media.Format) (io.ReadCloser, driver.AudioMeta, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	nextChunk := func() ([]byte, bool, error) {
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			if data == "[DONE]" {
				return nil, true, nil
			}
			var ev struct {
				Type  string `json:"type"`
				Audio string `json:"audio"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				return nil, false, fmt.Errorf("decode OpenAI speech SSE: %w", err)
			}
			if ev.Error != nil && ev.Error.Message != "" {
				return nil, false, &driver.UpstreamError{Status: 502, Code: "OPENAI_SSE_ERROR", Message: ev.Error.Message}
			}
			switch ev.Type {
			case "speech.audio.delta":
				if ev.Audio != "" {
					b, err := base64.StdEncoding.DecodeString(ev.Audio)
					if err != nil {
						return nil, false, fmt.Errorf("decode OpenAI speech SSE audio: %w", err)
					}
					if len(b) > 0 {
						return b, false, nil
					}
				}
			case "speech.audio.done":
				return nil, true, nil
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}

	first, done, err := nextChunk()
	if err != nil {
		_ = body.Close()
		return nil, driver.AudioMeta{}, err
	}
	if done {
		_ = body.Close()
		if len(first) == 0 {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "OPENAI_EMPTY_STREAM", Message: "OpenAI SSE stream returned no audio"}
		}
		r, meta := driver.BytesReader(first, f)
		return r, meta, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer body.Close()
		if _, err := pw.Write(first); err != nil {
			return
		}
		for {
			chunk, finished, err := nextChunk()
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if len(chunk) > 0 {
				if _, err := pw.Write(chunk); err != nil {
					return
				}
			}
			if finished {
				_ = pw.Close()
				return
			}
		}
	}()
	return pr, driver.AudioMeta{Format: f, ContentType: driver.ContentTypeForFormat(f.Format)}, nil
}

func parseStringSlice(name string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, nil
		}
		if strings.HasPrefix(s, "[") {
			var arr []string
			if err := json.Unmarshal([]byte(s), &arr); err != nil {
				return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.%s must be a JSON string array: %v", name, err)}
			}
			return arr, nil
		}
		return []string{s}, nil
	case []string:
		return v, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
		return out, nil
	default:
		return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.%s must be a string array", name)}
	}
}

func writeChunkingStrategy(mw *multipart.Writer, raw any) error {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil
		}
		if s == "auto" {
			return mw.WriteField("chunking_strategy", "auto")
		}
		if strings.HasPrefix(s, "{") {
			var obj map[string]any
			if err := json.Unmarshal([]byte(s), &obj); err != nil {
				return &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.chunking_strategy invalid JSON: %v", err)}
			}
			return writeBracketedObject(mw, "chunking_strategy", obj)
		}
		return mw.WriteField("chunking_strategy", s)
	case map[string]any:
		return writeBracketedObject(mw, "chunking_strategy", v)
	default:
		return &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "extra.chunking_strategy must be \"auto\" or an object"}
	}
}

func writeBracketedObject(mw *multipart.Writer, prefix string, obj map[string]any) error {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		val := obj[k]
		if val == nil {
			continue
		}
		if err := mw.WriteField(fmt.Sprintf("%s[%s]", prefix, k), fmt.Sprint(val)); err != nil {
			return err
		}
	}
	return nil
}

func parseBoolExtra(raw any) bool {
	switch b := raw.(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(strings.TrimSpace(b), "true")
	default:
		return false
	}
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	if err := d.requireOfficialKey(cfg); err != nil {
		return driver.Transcript{}, err
	}
	limit := int64(media.MaxFile)
	if !d.Compat && openAIMaxUploadBytes < limit {
		limit = openAIMaxUploadBytes
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, limit+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if int64(len(raw)) > limit {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusRequestEntityTooLarge,
			Code:    "FILE_TOO_LARGE",
			Message: fmt.Sprintf("audio upload exceeds %d MB limit", limit>>20),
		}
	}

	isGPTTranscribe := !d.Compat && req.Model == "gpt-transcribe"
	isDiarize := !d.Compat && req.Model == "gpt-4o-transcribe-diarize"
	isWhisper := !d.Compat && req.Model == "whisper-1"
	isGPT4oStandard := !d.Compat && !isDiarize && (strings.HasPrefix(req.Model, "gpt-4o-transcribe") || strings.HasPrefix(req.Model, "gpt-4o-mini-transcribe"))

	if isDiarize && strings.TrimSpace(req.Prompt) != "" {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: "gpt-4o-transcribe-diarize does not support prompt",
		}
	}

	// Negotiate response_format according to model capabilities.
	respFmt := ""
	if v, ok := req.Extra["response_format"]; ok && v != nil {
		respFmt = strings.TrimSpace(fmt.Sprint(v))
	}
	if respFmt == "" {
		switch {
		case isDiarize && (req.Diarize || req.Timestamps == "segment" || req.Timestamps == "word"):
			respFmt = "diarized_json"
		case (isWhisper || d.Compat) && (req.Timestamps == "segment" || req.Timestamps == "word"):
			respFmt = "verbose_json"
		default:
			respFmt = "json"
		}
	}
	if !d.Compat {
		switch {
		case isGPTTranscribe || isGPT4oStandard:
			if respFmt != "json" {
				return driver.Transcript{}, &driver.UpstreamError{
					Status:  http.StatusUnprocessableEntity,
					Code:    "INVALID_PARAMS",
					Message: fmt.Sprintf("model %q only supports response_format=json", req.Model),
				}
			}
		case isDiarize:
			if respFmt != "json" && respFmt != "text" && respFmt != "diarized_json" {
				return driver.Transcript{}, &driver.UpstreamError{
					Status:  http.StatusUnprocessableEntity,
					Code:    "INVALID_PARAMS",
					Message: fmt.Sprintf("model %q does not support response_format=%q", req.Model, respFmt),
				}
			}
		}
	}

	path := strings.TrimSpace(cfg.String("transcription_path"))
	if path == "" {
		path = "/audio/transcriptions"
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	u, err := driver.Endpoint(base, path)
	if err != nil {
		return driver.Transcript{}, err
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("model", req.Model); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.WriteField("response_format", respFmt); err != nil {
		return driver.Transcript{}, err
	}

	// Language handling: gpt-transcribe uses repeated languages[] and forbids singular language.
	if isGPTTranscribe {
		langs, err := parseStringSlice("languages", req.Extra["languages"])
		if err != nil {
			return driver.Transcript{}, err
		}
		if len(langs) == 0 && strings.TrimSpace(req.Language) != "" {
			langs = []string{strings.TrimSpace(req.Language)}
		}
		for _, l := range langs {
			if l != "" {
				if err := mw.WriteField("languages[]", l); err != nil {
					return driver.Transcript{}, err
				}
			}
		}
	} else if strings.TrimSpace(req.Language) != "" {
		if err := mw.WriteField("language", strings.TrimSpace(req.Language)); err != nil {
			return driver.Transcript{}, err
		}
	}

	if strings.TrimSpace(req.Prompt) != "" && !isDiarize {
		if err := mw.WriteField("prompt", req.Prompt); err != nil {
			return driver.Transcript{}, err
		}
	}

	// Array fields encoded as repeated foo[] parts.
	for _, field := range []string{"keywords", "include", "known_speaker_names", "known_speaker_references"} {
		if rawVal, ok := req.Extra[field]; ok && rawVal != nil {
			items, err := parseStringSlice(field, rawVal)
			if err != nil {
				return driver.Transcript{}, err
			}
			for _, item := range items {
				if err := mw.WriteField(field+"[]", item); err != nil {
					return driver.Transcript{}, err
				}
			}
		}
	}

	// Timestamp granularities (Whisper / compat verbose_json only).
	if respFmt == "verbose_json" {
		grans, err := parseStringSlice("timestamp_granularities", req.Extra["timestamp_granularities"])
		if err != nil {
			return driver.Transcript{}, err
		}
		if len(grans) == 0 && (req.Timestamps == "segment" || req.Timestamps == "word") {
			grans = []string{req.Timestamps}
		}
		for _, g := range grans {
			if err := mw.WriteField("timestamp_granularities[]", g); err != nil {
				return driver.Transcript{}, err
			}
		}
	}

	// Chunking strategy (auto or bracketed server_vad object; required for Diarize >30s).
	if rawCS, ok := req.Extra["chunking_strategy"]; ok && rawCS != nil && strings.TrimSpace(fmt.Sprint(rawCS)) != "" {
		if err := writeChunkingStrategy(mw, rawCS); err != nil {
			return driver.Transcript{}, err
		}
	} else if isDiarize && req.AudioInfo.Duration > 30*time.Second {
		if err := mw.WriteField("chunking_strategy", "auto"); err != nil {
			return driver.Transcript{}, err
		}
	}

	wantStream := parseBoolExtra(req.Extra["stream"])
	if wantStream && !isWhisper {
		if err := mw.WriteField("stream", "true"); err != nil {
			return driver.Transcript{}, err
		}
	}

	// Pass through remaining unknown extra keys cleanly.
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "file", "model", "language", "languages", "prompt", "response_format",
			"keywords", "include", "known_speaker_names", "known_speaker_references",
			"timestamp_granularities", "chunking_strategy", "stream":
			continue
		}
		switch val := v.(type) {
		case string:
			if err := mw.WriteField(k, val); err != nil {
				return driver.Transcript{}, err
			}
		case []any:
			for _, item := range val {
				if err := mw.WriteField(k+"[]", fmt.Sprint(item)); err != nil {
					return driver.Transcript{}, err
				}
			}
		case []string:
			for _, item := range val {
				if err := mw.WriteField(k+"[]", item); err != nil {
					return driver.Transcript{}, err
				}
			}
		default:
			if b, err := json.Marshal(val); err == nil {
				if err := mw.WriteField(k, string(b)); err != nil {
					return driver.Transcript{}, err
				}
			}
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
	d.applyHeaders(httpReq.Header, cfg)
	res, err := d.Transport.DoPrivate(httpReq, "openai.transcribe", 16<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:     res.Status,
			Code:       "OPENAI_ASR_ERROR",
			Message:    strings.TrimSpace(string(res.Body)),
			RetryAfter: res.RetryAfter,
		}
	}

	ct := strings.ToLower(res.ContentType)
	if strings.Contains(ct, "text/event-stream") || (wantStream && !isWhisper && bytes.Contains(res.Body, []byte("data:"))) {
		return parseTranscriptionSSE(res.Body, req.AudioInfo.Duration.Milliseconds())
	}
	if respFmt == "text" || respFmt == "srt" || respFmt == "vtt" || (strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json")) {
		return driver.Transcript{
			Text:       strings.TrimSpace(string(res.Body)),
			DurationMS: req.AudioInfo.Duration.Milliseconds(),
			Extra:      map[string]any{"format": respFmt},
		}, nil
	}

	var parsed struct {
		Text      string `json:"text"`
		Language  string `json:"language"`
		Languages []struct {
			Code string `json:"code"`
		} `json:"languages"`
		Duration float64 `json:"duration"`
		Segments []struct {
			Start   float64 `json:"start"`
			End     float64 `json:"end"`
			Text    string  `json:"text"`
			Speaker string  `json:"speaker"`
		} `json:"segments"`
		Words []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Word  string  `json:"word"`
		} `json:"words"`
		Logprobs any `json:"logprobs"`
		Usage    any `json:"usage"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode OpenAI transcript: %w", err)
	}
	lang := parsed.Language
	if lang == "" && len(parsed.Languages) > 0 {
		lang = parsed.Languages[0].Code
	}
	out := driver.Transcript{
		Text:       parsed.Text,
		Language:   lang,
		DurationMS: int64(parsed.Duration * 1000),
	}
	if out.DurationMS == 0 {
		out.DurationMS = req.AudioInfo.Duration.Milliseconds()
	}
	for _, s := range parsed.Segments {
		out.Segments = append(out.Segments, driver.Segment{
			StartMS: int64(s.Start * 1000),
			EndMS:   int64(s.End * 1000),
			Text:    s.Text,
			Speaker: s.Speaker,
		})
	}
	for _, w := range parsed.Words {
		out.Words = append(out.Words, driver.Word{
			StartMS: int64(w.Start * 1000),
			EndMS:   int64(w.End * 1000),
			Word:    w.Word,
		})
	}
	extra := map[string]any{}
	if len(parsed.Languages) > 0 {
		extra["languages"] = parsed.Languages
	}
	if parsed.Logprobs != nil {
		extra["logprobs"] = parsed.Logprobs
	}
	if parsed.Usage != nil {
		extra["usage"] = parsed.Usage
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out, nil
}

func parseTranscriptionSSE(body []byte, fallbackDurationMS int64) (driver.Transcript, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 32*1024), 8*1024*1024)
	var deltaBuf strings.Builder
	var doneText string
	var lang string
	var segs []driver.Segment
	var extra map[string]any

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
			Type      string  `json:"type"`
			Delta     string  `json:"delta"`
			Text      string  `json:"text"`
			Start     float64 `json:"start"`
			End       float64 `json:"end"`
			Speaker   string  `json:"speaker"`
			Languages []struct {
				Code string `json:"code"`
			} `json:"languages"`
			Usage any `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return driver.Transcript{}, fmt.Errorf("decode OpenAI transcription SSE: %w", err)
		}
		switch ev.Type {
		case "transcript.text.delta":
			deltaBuf.WriteString(ev.Delta)
		case "transcript.text.segment":
			segs = append(segs, driver.Segment{
				StartMS: int64(ev.Start * 1000),
				EndMS:   int64(ev.End * 1000),
				Text:    ev.Text,
				Speaker: ev.Speaker,
			})
		case "transcript.text.done":
			doneText = ev.Text
			if len(ev.Languages) > 0 {
				lang = ev.Languages[0].Code
				if extra == nil {
					extra = map[string]any{}
				}
				extra["languages"] = ev.Languages
			}
			if ev.Usage != nil {
				if extra == nil {
					extra = map[string]any{}
				}
				extra["usage"] = ev.Usage
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return driver.Transcript{}, err
	}
	finalText := doneText
	if finalText == "" {
		finalText = deltaBuf.String()
	}
	return driver.Transcript{
		Text:       finalText,
		Language:   lang,
		DurationMS: fallbackDurationMS,
		Segments:   segs,
		Extra:      extra,
	}, nil
}

func (d Driver) OpenStream(_ context.Context, _ driver.ResolvedConfig, _ driver.StreamStart) (driver.StreamSession, error) {
	return nil, driver.ErrUnsupported
}
