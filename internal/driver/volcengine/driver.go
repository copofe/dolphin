package volcengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"os"
	"strings"

	"github.com/google/uuid"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/upstream"
)

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "volcengine",
		Name:            "火山引擎豆包语音",
		Description:     "火山引擎豆包大模型语音合成 v3，同时支持「App ID + Access Token」与「独立 API Key」两种鉴权模式",
		Category:        "builtin",
		Homepage:        "https://console.volcengine.com/speech",
		DefaultEndpoint: "https://openspeech.bytedance.com",
		Regions: []driver.RegionOption{
			{ID: "cn-beijing", Label: "默认接入点 (openspeech.bytedance.com)", Endpoint: "https://openspeech.bytedance.com"},
		},
		ConfigSchema: []driver.ConfigField{
			{
				Key:     "auth_mode",
				Label:   "鉴权方式",
				Type:    "select",
				Default: "auto",
				Options: []driver.FieldOption{
					{Value: "auto", Label: "自动识别（填了 App ID 走 Access Token，留空走 API Key）"},
					{Value: "access_token", Label: "App ID + Access Token（应用管理页，X-Api-App-Id / X-Api-Access-Key）"},
					{Value: "api_key", Label: "独立 API Key（API Key 管理页，X-Api-Key）"},
				},
				Hint: "在火山语音控制台「应用管理」获取的是 App ID + Access Token；在「API Key 管理」获取的是独立 API Key",
			},
			{
				Key:         "app_id",
				Label:       "App ID（Access Token 模式必填）",
				Type:        "string",
				Placeholder: "如 1234567890（使用独立 API Key 时请留空）",
				Hint:        "火山语音控制台「应用管理」页中的 App ID",
			},
			{
				Key:         "api_key",
				Label:       "Access Token / API Key",
				Type:        "string",
				Secret:      true,
				Required:    true,
				Placeholder: "输入 Access Token 或独立 API Key",
			},
			{
				Key:         "resource_id",
				Label:       "默认 Resource ID（可选）",
				Type:        "string",
				Advanced:    true,
				Placeholder: "留空自动按所选模型推导（如 seed-tts-2.0 / seed-tts-1.0 / seed-icl-2.0）",
			},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
		},
		StaticModels: d.Catalog.Models("volcengine"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("volcengine"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("volcengine", modelID), nil
}

func resolveAuthMode(cfg driver.ResolvedConfig) (mode, appID, secret string, err error) {
	secret = strings.TrimSpace(cfg.String("api_key"))
	if secret == "" {
		secret = strings.TrimSpace(cfg.String("access_token"))
	}
	appID = strings.TrimSpace(cfg.String("app_id"))
	mode = strings.TrimSpace(cfg.String("auth_mode"))
	switch mode {
	case "", "auto":
		if appID != "" {
			mode = "access_token"
		} else {
			mode = "api_key"
		}
	case "access_token", "api_key":
	default:
		return "", "", "", fmt.Errorf("%w: unsupported volcengine auth_mode %q", driver.ErrBadConfig, mode)
	}
	if secret == "" {
		return "", "", "", fmt.Errorf("%w: volcengine requires Access Token or API Key", driver.ErrBadConfig)
	}
	if mode == "access_token" && appID == "" {
		return "", "", "", fmt.Errorf("%w: volcengine access_token 模式需要填写 app_id（或切换鉴权方式为独立 API Key）", driver.ErrBadConfig)
	}
	return mode, appID, secret, nil
}

func resolveResourceAndModel(cfg driver.ResolvedConfig, req driver.TTSRequest) (resourceID, reqModel string) {
	resourceID = strings.TrimSpace(cfg.String("resource_id"))
	if v, ok := req.Extra["resource_id"].(string); ok && strings.TrimSpace(v) != "" {
		resourceID = strings.TrimSpace(v)
	}
	if resourceID == "" {
		if req.Model == "seed-tts-1.1" {
			resourceID = "seed-tts-1.0"
		} else {
			resourceID = req.Model
		}
	}
	// Only send req_params.model for explicit ICL 2.0 sub-versions (via extra.model) or legacy seed-tts-1.1.
	if req.Model == "seed-tts-1.1" {
		reqModel = "seed-tts-1.1"
	}
	return resourceID, reqModel
}

var audioParamKeys = map[string]bool{
	"loudness_rate":    true,
	"speech_rate":      true,
	"bit_rate":         true,
	"emotion":          true,
	"emotion_scale":    true,
	"enable_timestamp": true,
	"enable_subtitle":  true,
}

var reqParamKeys = map[string]bool{
	"mix_speaker": true,
	"ssml":        true,
}

func buildVolcPayload(appID, resourceID, reqModel string, req driver.TTSRequest) (map[string]any, error) {
	audioParams := map[string]any{}
	additions := map[string]any{}
	reqParams := map[string]any{}
	rootExtra := map[string]any{}

	// Phase 1: apply explicit container objects first so deterministic flat overrides win cleanly.
	if req.Extra != nil {
		if m, ok := req.Extra["audio_params"].(map[string]any); ok {
			for ak, av := range m {
				if ak != "format" && ak != "sample_rate" {
					audioParams[ak] = av
				}
			}
		}
		if rawAdd, exists := req.Extra["additions"]; exists && rawAdd != nil {
			switch av := rawAdd.(type) {
			case map[string]any:
				for ak, aval := range av {
					additions[ak] = aval
				}
			case string:
				if strings.TrimSpace(av) != "" {
					var parsed map[string]any
					if err := json.Unmarshal([]byte(av), &parsed); err != nil {
						return nil, &driver.ParamError{Field: "extra.additions", Message: "volcengine extra.additions 不是合法 JSON 字符串: " + err.Error()}
					}
					for ak, aval := range parsed {
						additions[ak] = aval
					}
				}
			}
		}
		if m, ok := req.Extra["req_params"].(map[string]any); ok {
			for rk, rv := range m {
				if rk != "text" && rk != "speaker" && rk != "audio_params" && rk != "additions" {
					reqParams[rk] = rv
				}
			}
		}
	}

	// Phase 2: apply flat keys deterministically on top of container keys.
	for k, v := range req.Extra {
		switch k {
		case "resource_id", "format", "sample_rate", "text", "speaker", "audio_params", "additions", "req_params":
			continue
		case "namespace":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				rootExtra["namespace"] = strings.TrimSpace(s)
			}
		case "pitch":
			pp := map[string]any{}
			if existing, ok := additions["post_process"].(map[string]any); ok {
				maps.Copy(pp, existing)
			}
			pp["pitch"] = v
			additions["post_process"] = pp
		case "context_texts":
			if s, ok := v.(string); ok {
				if strings.TrimSpace(s) != "" {
					additions["context_texts"] = []string{s}
				}
			} else {
				additions["context_texts"] = v
			}
		case "model":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				reqParams["model"] = strings.TrimSpace(s)
			}
		default:
			if audioParamKeys[k] {
				audioParams[k] = v
			} else if reqParamKeys[k] {
				reqParams[k] = v
			} else {
				additions[k] = v
			}
		}
	}

	// Phase 3: apply standard gateway fields if not already explicitly overridden.
	if strings.TrimSpace(req.Instructions) != "" && (strings.HasPrefix(resourceID, "seed-tts-2") || strings.HasPrefix(resourceID, "seed-icl-2")) {
		if _, has := additions["context_texts"]; !has {
			additions["context_texts"] = []string{strings.TrimSpace(req.Instructions)}
		}
	}
	if strings.TrimSpace(req.Language) != "" {
		// Never auto-inject explicit_language when explicit_dialect is requested (avoids Volcengine dialect/language conflict).
		if _, hasLang := additions["explicit_language"]; !hasLang {
			if _, hasDialect := additions["explicit_dialect"]; !hasDialect {
				additions["explicit_language"] = strings.TrimSpace(req.Language)
			}
		}
	}

	// Phase 4: enforce gateway-controlled audio & synthesis fields last.
	format := req.Audio.Format
	if format == "opus" {
		format = "ogg_opus"
	}
	audioParams["format"] = format
	audioParams["sample_rate"] = req.Audio.SampleRate
	if req.Speed != nil {
		rate := math.Round((*req.Speed - 1) * 100)
		audioParams["speech_rate"] = int(rate)
	}

	reqParams["text"] = req.Input
	reqParams["speaker"] = req.Voice
	reqParams["audio_params"] = audioParams
	if reqModel != "" {
		if _, has := reqParams["model"]; !has {
			reqParams["model"] = reqModel
		}
	}
	if len(additions) > 0 {
		rawAdd, err := json.Marshal(additions)
		if err != nil {
			return nil, &driver.ParamError{Field: "extra.additions", Message: "序列化 additions 失败: " + err.Error()}
		}
		reqParams["additions"] = string(rawAdd)
	}

	uid := appID
	if uid == "" {
		uid = "voice-gateway"
	}
	out := map[string]any{
		"user":       map[string]string{"uid": uid},
		"req_params": reqParams,
	}
	for k, v := range rootExtra {
		out[k] = v
	}
	return out, nil
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	mode, appID, secret, err := resolveAuthMode(cfg)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if req.Audio.Channels > 1 {
		return nil, driver.AudioMeta{}, driver.ErrUnsupported
	}
	resourceID, reqModel := resolveResourceAndModel(cfg, req)
	payload, err := buildVolcPayload(appID, resourceID, reqModel, req)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	endpoint, err := driver.Endpoint(base, "/api/v3/tts/unidirectional")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if mode == "access_token" {
		httpReq.Header.Set("X-Api-App-Id", appID)
		httpReq.Header.Set("X-Api-Access-Key", secret)
	} else {
		httpReq.Header.Set("X-Api-Key", secret)
	}
	reqID := uuid.NewString()
	httpReq.Header.Set("X-Api-Request-Id", reqID)
	httpReq.Header.Set("X-Api-Resource-Id", resourceID)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if os.Getenv("VG_DEBUG_UPSTREAM") == "1" {
		rp, _ := payload["req_params"].(map[string]any)
		slog.Info("volcengine upstream tts",
			"endpoint", endpoint,
			"auth_mode", mode,
			"resource_id", resourceID,
			"speaker", req.Voice,
			"additions", rp["additions"],
			"status", resp.StatusCode,
			"x_tt_logid", resp.Header.Get("X-Tt-Logid"),
			"request_id", reqID,
		)
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, parseVolcError(resp.StatusCode, errBody)
	}

	// Stream NDJSON audio chunks directly to an io.Pipe for low-TTFA streaming.
	dec := json.NewDecoder(resp.Body)
	type frame struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
		Data    []byte `json:"data"`
		Header  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"header"`
	}

	var first []byte
	done := false
	for {
		var f frame
		err := dec.Decode(&f)
		if err == io.EOF {
			if !done {
				_ = resp.Body.Close()
				return nil, driver.AudioMeta{}, io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			_ = resp.Body.Close()
			return nil, driver.AudioMeta{}, errors.New("malformed Doubao audio stream")
		}
		if f.Code == nil && f.Header != nil {
			_ = resp.Body.Close()
			return nil, driver.AudioMeta{}, &driver.UpstreamError{
				Status:  502,
				Code:    fmt.Sprintf("DOUBAO_%d", f.Header.Code),
				Message: f.Header.Message,
			}
		}
		if f.Code == nil {
			_ = resp.Body.Close()
			return nil, driver.AudioMeta{}, errors.New("malformed Doubao audio stream")
		}
		switch *f.Code {
		case 0:
			if len(f.Data) > 0 {
				first = f.Data
			}
		case 20000000:
			done = true
		default:
			_ = resp.Body.Close()
			return nil, driver.AudioMeta{}, &driver.UpstreamError{
				Status:  502,
				Code:    fmt.Sprintf("DOUBAO_%d", *f.Code),
				Message: f.Message,
			}
		}
		if len(first) > 0 || done {
			break
		}
	}

	meta := driver.AudioMeta{Format: req.Audio, ContentType: driver.ContentTypeForFormat(req.Audio.Format)}
	if done {
		_ = resp.Body.Close()
		if len(first) == 0 {
			return nil, driver.AudioMeta{}, errors.New("incomplete Doubao synthesis")
		}
		r, m := driver.BytesReader(first, req.Audio)
		return r, m, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer resp.Body.Close()
		if _, err := pw.Write(first); err != nil {
			return
		}
		for {
			var f frame
			err := dec.Decode(&f)
			if err == io.EOF {
				_ = pw.CloseWithError(io.ErrUnexpectedEOF)
				return
			}
			if err != nil || f.Code == nil {
				_ = pw.CloseWithError(errors.New("malformed Doubao audio stream"))
				return
			}
			switch *f.Code {
			case 0:
				if len(f.Data) > 0 {
					if _, err := pw.Write(f.Data); err != nil {
						return
					}
				}
			case 20000000:
				_ = pw.Close()
				return
			default:
				_ = pw.CloseWithError(fmt.Errorf("Doubao synthesis failed (%d): %s", *f.Code, f.Message))
				return
			}
		}
	}()
	return pr, meta, nil
}

func parseVolcError(status int, body []byte) error {
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Header  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"header"`
	}
	if json.Unmarshal(body, &env) == nil {
		if env.Header != nil && env.Header.Message != "" {
			return &driver.UpstreamError{
				Status:  status,
				Code:    fmt.Sprintf("DOUBAO_%d", env.Header.Code),
				Message: env.Header.Message,
			}
		}
		if env.Message != "" {
			return &driver.UpstreamError{
				Status:  status,
				Code:    fmt.Sprintf("DOUBAO_%d", env.Code),
				Message: env.Message,
			}
		}
	}
	return &driver.UpstreamError{
		Status:  status,
		Code:    "VOLCENGINE_HTTP_ERROR",
		Message: string(bytes.TrimSpace(body)),
	}
}

func (d Driver) Transcribe(_ context.Context, _ driver.ResolvedConfig, _ driver.ASRRequest) (driver.Transcript, error) {
	return driver.Transcript{}, driver.ErrUnsupported
}

func (d Driver) OpenStream(_ context.Context, _ driver.ResolvedConfig, _ driver.StreamStart) (driver.StreamSession, error) {
	return nil, driver.ErrUnsupported
}
