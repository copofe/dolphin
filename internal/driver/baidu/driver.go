package baidu

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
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
		EndpointMode:    driver.EndpointFixed,
		Homepage:        "https://console.bce.baidu.com/ai",
		DefaultEndpoint: "https://aip.baidubce.com",
		Regions: []driver.RegionOption{
			{ID: "cn-bj", Label: "中国内地（北京）"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Scope: "account", Label: "平台 Bearer API Key", Type: "string", Secret: true, Placeholder: "用于 JSON 同步 TTS、流式 WS TTS、标准 ASR、千帆实时 ASR"},
			{Key: "client_id", Scope: "account", Label: "应用 API Key (client_id / appkey)", Type: "string", Secret: true, Placeholder: "OAuth 及经典实时 ASR 必填"},
			{Key: "client_secret", Scope: "account", Label: "应用 Secret Key (client_secret)", Type: "string", Secret: true, Placeholder: "OAuth 方式必填（text2audio / 80001 极速 ASR 等）"},
			{Key: "app_id", Scope: "account", Label: "应用 App ID", Type: "string", Placeholder: "如 45678901（经典实时 ASR 必填，亦作默认 cuid）"},
			{Key: "auth_mode", Scope: "account", Label: "首选鉴权方式", Type: "select", Default: "auto", Options: []driver.FieldOption{
				{Value: "auto", Label: "自动按模型优先选择（推荐）"},
				{Value: "api_key", Label: "优先平台 Bearer API Key"},
				{Value: "oauth", Label: "优先 OAuth (client_id + client_secret)"},
			}, Hint: "baidu-tts / text2audio / 流式 WS / 标准 ASR / 80001 / 千帆均支持 Bearer 或 OAuth；经典实时 ASR 仅 App ID + client_id。"},
			{Key: "cuid", Scope: "account", Label: "终端标识 cuid（可选）", Type: "string", Advanced: true, Placeholder: "留空默认复用 App ID 或 dolphin"},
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

func (d Driver) modelProtocol(modelID string) string {
	if d.Catalog != nil {
		if spec, ok := d.Catalog.Model("baidu", modelID); ok && spec.Protocol != "" {
			return spec.Protocol
		}
	}
	switch modelID {
	case "text2audio":
		return "tts_form"
	case "流式文本在线合成":
		return "tts_ws"
	case "80001":
		return "asr_pro"
	case "15372", "15376", "17372":
		return "asr_ws"
	case "qianfan-asr-v1":
		return "asr_qianfan_ws"
	default:
		if _, err := strconv.Atoi(modelID); err == nil {
			return "asr_http"
		}
		return "tts_json"
	}
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	switch d.modelProtocol(req.Model) {
	case "tts_form":
		if req.Mode == "stream" {
			return nil, driver.AudioMeta{}, driver.ErrUnsupported
		}
		return d.synthesizeForm(ctx, cfg, req)
	case "tts_ws":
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
		if req.Mode == "stream" {
			return nil, driver.AudioMeta{}, driver.ErrUnsupported
		}
		return d.synthesizeJSON(ctx, cfg, req)
	}
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	switch d.modelProtocol(req.Model) {
	case "asr_http":
		return d.transcribeHTTP(ctx, cfg, req, false)
	case "asr_pro":
		return d.transcribeHTTP(ctx, cfg, req, true)
	default:
		return driver.Transcript{}, driver.ErrUnsupported
	}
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

func randomSN() string {
	return "vg-" + driver.RandomHex(12)
}

func resolveCUID(cfg driver.ResolvedConfig) string {
	if s := strings.TrimSpace(cfg.String("cuid")); s != "" {
		return s
	}
	if s := strings.TrimSpace(cfg.String("app_id")); s != "" {
		return s
	}
	return "dolphin"
}

func resolveBaiduBase(cfg driver.ResolvedConfig, defaultURL string) string {
	if s := strings.TrimSpace(cfg.BaseURL); s != "" {
		return s
	}
	return defaultURL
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
	if n, ok := driver.ExtraInt(raw); ok {
		return n
	}
	return fallback
}

func isBasicVoice(voice string) bool {
	return voice == "0" || voice == "1" || voice == "3" || voice == "4"
}
