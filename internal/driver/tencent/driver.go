package tencent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

const (
	defaultTTSEndpoint = "https://tts.tencentcloudapi.com/"
	defaultASREndpoint = "https://asr.tencentcloudapi.com/"
	maxSentenceB64Len  = 3 << 20
	maxRecTaskRawBytes = 5 << 20
	maxFlashRawBytes   = 100 << 20
)

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "tencent",
		Name:            "腾讯云语音 Tencent Cloud",
		Description:     "腾讯云专用语音合成（基础/长文本/实时/双工）与语音识别（一句话/录音文件/极速版/实时大模型），支持 TC3 与流式签名",
		Category:        "builtin",
		EndpointMode:    driver.EndpointFixed,
		Homepage:        "https://console.cloud.tencent.com",
		DefaultEndpoint: defaultTTSEndpoint,
		Regions: []driver.RegionOption{
			{ID: "ap-guangzhou", Label: "华南地区（广州）"},
			{ID: "ap-shanghai", Label: "华东地区（上海）"},
			{ID: "ap-beijing", Label: "华北地区（北京）"},
			{ID: "ap-singapore", Label: "亚太东南（新加坡）"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "secret_id", Scope: "account", Label: "SecretId", Type: "string", Secret: true, Required: true, Placeholder: "AKID..."},
			{Key: "secret_key", Scope: "account", Label: "SecretKey", Type: "string", Secret: true, Required: true, Placeholder: "输入腾讯云 SecretKey"},
			{Key: "app_id", Scope: "account", Label: "AppId（流式 TTS / 实时及极速 ASR 必填）", Type: "string", Placeholder: "如 1250000000", Hint: "腾讯云账号 AppId（整数），用于 WebSocket 流式合成/识别与极速版 ASR"},
			{Key: "token", Scope: "account", Label: "临时安全令牌 Token（可选）", Type: "string", Secret: true, Advanced: true, Placeholder: "STS 临时密钥可选"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			DuplexTTS:    true,
			RealtimeASR:  true,
		},
		StaticModels: d.Catalog.Models("tencent"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("tencent"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("tencent", modelID), nil
}

func (d Driver) modelProtocol(modelID string) string {
	if d.Catalog != nil {
		if spec, ok := d.Catalog.Model("tencent", modelID); ok && spec.Protocol != "" {
			return spec.Protocol
		}
	}
	switch modelID {
	case "TextToVoice":
		return "tts_tc3"
	case "CreateTtsTask":
		return "tts_long_task"
	case "TextToStreamAudioWS":
		return "tts_ws"
	case "TextToStreamAudioWSv2":
		return "tts_ws_v2"
	case "16k_multi_lang":
		return "asr_flash"
	case "16k_zh_en_2.0", "16k_zh_en_meeting":
		return "asr_rec_task"
	case "8k_zh_large", "16k_zh_en", "16k_en_large", "16k_zh_en_speaker_2.0", "Hy-ASR-3.0-preview":
		return "asr_ws"
	default:
		return "asr_sentence"
	}
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	proto := d.modelProtocol(req.Model)
	switch proto {
	case "tts_ws", "tts_ws_v2":
		mode := "stream"
		if proto == "tts_ws_v2" {
			mode = "duplex"
		}
		sess, err := d.OpenStream(ctx, cfg, driver.StreamStart{
			Operation: "tts",
			Mode:      mode,
			TTS:       req,
		})
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		return driver.StreamFromSession(ctx, sess, req.Input, req.Audio)
	case "tts_long_task":
		return d.synthesizeLongTask(ctx, cfg, req)
	default:
		return d.synthesizeTC3(ctx, cfg, req)
	}
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	switch d.modelProtocol(req.Model) {
	case "asr_flash":
		return d.transcribeFlash(ctx, cfg, req)
	case "asr_rec_task":
		return d.transcribeRecTask(ctx, cfg, req)
	default:
		return d.transcribeSentence(ctx, cfg, req)
	}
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

// mapSpeed converts gateway multiplier [0.6, 2.5] to Tencent Speed [-2, 6] using official piecewise anchors:
// (0.6,-2), (0.8,-1), (1.0,0), (1.2,1), (1.5,2), (2.5,6).
func mapSpeed(s float64) float64 {
	type pt struct{ x, y float64 }
	anchors := []pt{
		{0.6, -2.0},
		{0.8, -1.0},
		{1.0, 0.0},
		{1.2, 1.0},
		{1.5, 2.0},
		{2.5, 6.0},
	}
	if s <= anchors[0].x {
		return anchors[0].y
	}
	last := anchors[len(anchors)-1]
	if s >= last.x {
		return last.y
	}
	for i := 0; i < len(anchors)-1; i++ {
		a, b := anchors[i], anchors[i+1]
		if s >= a.x && s <= b.x {
			ratio := (s - a.x) / (b.x - a.x)
			val := a.y + ratio*(b.y-a.y)
			return math.Round(val*100) / 100
		}
	}
	return 0
}

func formatQueryScalar(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(v)
	}
}

func tencentVoiceFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "opus", "ogg", "ogg-opus":
		return "ogg-opus"
	default:
		return strings.ToLower(strings.TrimSpace(format))
	}
}
