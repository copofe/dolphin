package minimax

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

const (
	defaultCNEndpoint = "https://api.minimax.cn"
	cnBJTTSEndpoint   = "https://api-bj.minimaxi.com"
	maxASRBytes       = 50 << 20
	maxASRDurationMS  = 500000
)

var minimaxRegions = []driver.RegionOption{
	{ID: "cn", Label: "中国内地 (api.minimax.cn)", Endpoint: defaultCNEndpoint},
	{ID: "cn-bj", Label: "华北专线 (api-bj.minimaxi.com · 仅 TTS)", Endpoint: cnBJTTSEndpoint},
	{ID: "global", Label: "海外国际 (api.minimax.io)", Endpoint: "https://api.minimax.io"},
}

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
		EndpointMode:    driver.EndpointOptional,
		Homepage:        "https://platform.minimax.cn",
		DefaultEndpoint: defaultCNEndpoint,
		Regions:         minimaxRegions,
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Scope: "account", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "eyJ...", Hint: "在 MiniMax 开放平台获取 API Key"},
		},
		Capabilities: driver.Capabilities{
			DynamicVoices: true,
			StreamingTTS:  true,
			DuplexTTS:     true,
			VoiceClone:    true,
			VoiceDesign:   true,
		},
		StaticModels: d.Catalog.Models("minimax"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("minimax"), nil
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	if strings.TrimSpace(cfg.String("api_key")) == "" {
		return fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	_, err := d.ListVoices(ctx, cfg, "")
	return err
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

func (d Driver) resolveTTSEndpoint(cfg driver.ResolvedConfig) string {
	return driver.ResolveEndpoint(defaultCNEndpoint, minimaxRegions, cfg.Region, cfg.BaseURL, "")
}

func (d Driver) resolveNonTTSEndpoint(cfg driver.ResolvedConfig) string {
	// api-bj.minimaxi.com is only documented for TTS; fall back to api.minimax.cn for ASR/voice/health APIs unless BaseURL is explicitly overridden.
	if s := strings.TrimSpace(cfg.BaseURL); s != "" {
		return s
	}
	if cfg.Region == "cn-bj" {
		return defaultCNEndpoint
	}
	return driver.ResolveEndpoint(defaultCNEndpoint, minimaxRegions, cfg.Region, "", "")
}

func toFloat64(v any) (float64, bool) {
	if f, ok := driver.ExtraFloat(v); ok {
		return f, true
	}
	if s, ok := v.(string); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return f, err == nil
	}
	return 0, false
}
