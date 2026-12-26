package volcengine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

const (
	defaultOpenspeechEndpoint = "https://openspeech.bytedance.com"
	seedTTS3Model             = "doubao-seed-tts-3.0"
	seedTTS3Base              = "https://voice.cn-beijing.volces.com"
	seedASRRealtime2Model     = "seed-asr-realtime-2.0"
	seedASR2FlashModel        = "seed-asr-2.0-flash"
	seedASR2NoStreamModel     = "seed-asr-2.0-nostream"
)

var volcRegions = []driver.RegionOption{
	{ID: "cn-beijing", Label: "默认接入点 (openspeech.bytedance.com)", Endpoint: defaultOpenspeechEndpoint},
}

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "volcengine",
		Name:            "火山引擎豆包语音",
		Description:     "豆包语音合成 1.0 / 2.0 / 3.0 与语音识别 2.0。3.0 合成与新版实时识别使用独立 API Key。",
		Category:        "builtin",
		EndpointMode:    driver.EndpointFixed,
		Homepage:        "https://console.volcengine.com/speech",
		DefaultEndpoint: defaultOpenspeechEndpoint,
		Regions:         volcRegions,
		ConfigSchema: []driver.ConfigField{
			{
				Key: "auth_mode", Scope: "account",
				Label:   "优先鉴权方式",
				Type:    "select",
				Default: "auto",
				Options: []driver.FieldOption{
					{Value: "auto", Label: "按模型默认优先级（优先独立 API Key，未填则用 Access Token）"},
					{Value: "api_key", Label: "优先独立 API Key（模型不支持或未填时自动回退）"},
					{Value: "access_token", Label: "优先 App ID + Access Token（模型不支持如 3.0 或未填时自动回退）"},
				},
				Hint: "每个模型声明自己支持的鉴权方式；实际调用时按优先顺序选用已填写的凭据。",
			},
			{
				Key: "api_key", Scope: "account",
				Label:       "独立 API Key",
				Type:        "string",
				Secret:      true,
				Placeholder: "新版控制台「API Key 管理」获取（X-Api-Key，支持全系 TTS 与 ASR）",
				Hint:        "豆包语音合成 3.0 与实时语音识别 2.0 必填；其余模型也支持且推荐优先使用",
			},
			{
				Key: "app_id", Scope: "account",
				Label:       "App ID（使用 Access Token 时必填）",
				Type:        "string",
				Placeholder: "如 1234567890（仅旧版 Access Token 方式需要）",
				Hint:        "火山语音旧版控制台「应用管理」页中的 App ID",
			},
			{
				Key: "access_token", Scope: "account",
				Label:       "Access Token（旧版应用鉴权）",
				Type:        "string",
				Secret:      true,
				Placeholder: "旧版控制台「应用管理」获取（X-Api-Access-Key，支持 TTS 1.0/2.0 与 ASR 极速版/一句话）",
				Hint:        "需配合上方 App ID 使用；不支持 TTS 3.0 与实时语音识别 2.0",
			},
			{
				Key: "resource_id", Scope: "provider",
				Label:       "旧模型的默认 Resource ID（可选）",
				Type:        "string",
				Advanced:    true,
				Placeholder: "留空自动按所选模型推导（如 seed-tts-2.0 / seed-tts-1.0 / seed-icl-2.0）",
			},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			DuplexTTS:    true,
			RealtimeASR:  true,
			VoiceClone:   true,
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

func (d Driver) modelProtocol(modelID string) string {
	if d.Catalog != nil {
		if spec, ok := d.Catalog.Model("volcengine", modelID); ok && spec.Protocol != "" {
			return spec.Protocol
		}
	}
	switch modelID {
	case seedTTS3Model:
		return "volces_v3"
	case seedASRRealtime2Model:
		return "asr_realtime_v3"
	case seedASR2FlashModel:
		return "asr_auc_flash"
	case seedASR2NoStreamModel:
		return "asr_sauc_nostream"
	default:
		return "openspeech_v3"
	}
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	if d.modelProtocol(req.Model) == "volces_v3" {
		return d.synthesizeSeedTTS3(ctx, cfg, req)
	}
	return d.synthesizeOpenspeech(ctx, cfg, req)
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	switch d.modelProtocol(req.Model) {
	case "asr_auc_flash":
		return d.transcribeFlash(ctx, cfg, req)
	case "asr_sauc_nostream":
		return d.transcribeNoStream(ctx, cfg, req)
	default:
		return driver.Transcript{}, driver.ErrUnsupported
	}
}

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	switch start.Operation {
	case "tts":
		modelID := start.TTS.Model
		if modelID == "" {
			modelID = start.Model
		}
		if d.modelProtocol(modelID) != "volces_v3" {
			return nil, driver.ErrUnsupported
		}
		return d.openSeedTTS3WS(ctx, cfg, modelID, start)
	case "asr":
		if d.modelProtocol(start.Model) != "asr_realtime_v3" {
			return nil, driver.ErrUnsupported
		}
		return d.openSeedASRRealtimeWS(ctx, cfg, start)
	default:
		return nil, driver.ErrUnsupported
	}
}

func (d Driver) resolveOpenspeechEndpoint(cfg driver.ResolvedConfig) string {
	return driver.ResolveEndpoint(defaultOpenspeechEndpoint, volcRegions, cfg.Region, cfg.BaseURL, "")
}

func parseVolcError(status int, body []byte, hdr http.Header) error {
	retryAfter := upstream.ParseRetryAfter(hdr)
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
				Status:     status,
				Code:       fmt.Sprintf("DOUBAO_%d", env.Header.Code),
				Message:    env.Header.Message,
				RetryAfter: retryAfter,
			}
		}
		if env.Message != "" {
			return &driver.UpstreamError{
				Status:     status,
				Code:       fmt.Sprintf("DOUBAO_%d", env.Code),
				Message:    env.Message,
				RetryAfter: retryAfter,
			}
		}
	}
	return &driver.UpstreamError{
		Status:     status,
		Code:       "VOLCENGINE_HTTP_ERROR",
		Message:    string(bytes.TrimSpace(body)),
		RetryAfter: retryAfter,
	}
}
