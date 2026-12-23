package huawei

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

const (
	maxShortAudioB64Bytes = 4 << 20
	maxShortAudioMS       = 60000
)

const huaweiDefaultEndpoint = "https://sis-ext.cn-north-4.myhuaweicloud.com"

var huaweiRegions = []driver.RegionOption{
	{ID: "cn-north-4", Label: "华北-北京四", Endpoint: "https://sis-ext.cn-north-4.myhuaweicloud.com"},
	{ID: "cn-east-3", Label: "华东-上海一", Endpoint: "https://sis-ext.cn-east-3.myhuaweicloud.com"},
	{ID: "ap-southeast-3", Label: "亚太-新加坡（国际站）", Endpoint: "https://sis-ext.ap-southeast-3.myhuaweicloud.com"},
	{ID: "me-east-1", Label: "中东-利雅得（国际站）", Endpoint: "https://sis-ext.me-east-1.myhuaweicloud.com"},
}

type Driver struct {
	Transport *upstream.Transport
	Tokens    *upstream.TokenManager
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "huawei",
		Name:            "华为云语音交互 SIS",
		Description:     "华为云 SIS 语音合成（短文本 HTTP / 实时 RTTS）与语音识别（短音频 HTTP / 实时连续流式），支持静态 Token 或 IAM 自动换取",
		Category:        "builtin",
		EndpointMode:    driver.EndpointOptional,
		Homepage:        "https://console.huaweicloud.com/sis",
		DefaultEndpoint: huaweiDefaultEndpoint,
		Regions:         huaweiRegions,
		ConfigSchema: []driver.ConfigField{
			{
				Key: "auth_mode", Scope: "account",
				Label:   "优先鉴权方式",
				Type:    "select",
				Default: "auto",
				Options: []driver.FieldOption{
					{Value: "auto", Label: "自动（优先 IAM 账密自动换票，未填则用静态 Token）"},
					{Value: "iam", Label: "优先 IAM 账密自动换取 Token（推荐生产使用）"},
					{Value: "auth_token", Label: "优先静态 X-Auth-Token（24 小时有效，未填则回退 IAM）"},
				},
			},
			{Key: "project_id", Scope: "account", Label: "项目 ID (project_id)", Type: "string", Required: true, Placeholder: "华为云我的凭证 → 项目列表"},
			{Key: "iam_domain", Scope: "account", Label: "IAM 租户名 (domain)", Type: "string", Placeholder: "使用 IAM 自动换票时填写"},
			{Key: "iam_username", Scope: "account", Label: "IAM 用户名", Type: "string", Placeholder: "使用 IAM 自动换票时填写"},
			{Key: "iam_password", Scope: "account", Label: "IAM 密码", Type: "string", Secret: true, Placeholder: "使用 IAM 自动换票时填写"},
			{Key: "auth_token", Scope: "account", Label: "静态 X-Auth-Token（可选，与 IAM 二选一）", Type: "string", Secret: true, Placeholder: "24h 临时 Token，仅临时调试使用"},
			{Key: "iam_endpoint", Scope: "provider", Label: "IAM 端点（可选覆盖）", Type: "string", Advanced: true, Placeholder: "留空按区域自动推导（利雅得需手动填写）"},
			{Key: "enterprise_project_id", Scope: "account", Label: "企业项目 ID（可选）", Type: "string", Advanced: true, Placeholder: "Enterprise-Project-Id"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			RealtimeASR:  true,
		},
		StaticModels: d.Catalog.Models("huawei"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("huawei"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("huawei", modelID), nil
}

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	switch start.Operation {
	case "tts":
		if start.Mode == "duplex" {
			return nil, driver.ErrUnsupported
		}
		return d.openRTTS(ctx, cfg, start)
	case "asr":
		if start.Mode != "" && start.Mode != "realtime" {
			return nil, driver.ErrUnsupported
		}
		return d.openRASR(ctx, cfg, start)
	default:
		return nil, driver.ErrUnsupported
	}
}

func (d Driver) resolveSISURL(cfg driver.ResolvedConfig, path string, asWS bool) (string, error) {
	projectID := strings.TrimSpace(cfg.String("project_id"))
	if projectID == "" || strings.ContainsAny(projectID, "/?#") {
		return "", fmt.Errorf("%w: invalid Huawei project_id", driver.ErrBadConfig)
	}
	base := driver.ResolveEndpoint(huaweiDefaultEndpoint, huaweiRegions, cfg.Region, cfg.BaseURL, "")
	ep, err := driver.Endpoint(base, "/v1/"+url.PathEscape(projectID)+"/"+strings.TrimLeft(path, "/"))
	if err != nil {
		return "", err
	}
	if !asWS {
		return ep, nil
	}
	u, err := url.Parse(ep)
	if err != nil {
		return "", err
	}
	if err := driver.ToWSScheme(u); err != nil {
		return "", err
	}
	return u.String(), nil
}

func (d Driver) call(ctx context.Context, cfg driver.ResolvedConfig, path string, body, out any) error {
	u, err := d.resolveSISURL(cfg, path, false)
	if err != nil {
		return err
	}
	h, err := d.authHeaders(ctx, cfg)
	if err != nil {
		return err
	}
	req, _, err := upstream.JSONRequest(ctx, u, "", body)
	if err != nil {
		return err
	}
	for k, vals := range h {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	res, err := d.Transport.Do(req, 48<<20)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		code, msg := "HUAWEI_HTTP_ERROR", strings.TrimSpace(string(res.Body))
		var sisErr struct {
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
		}
		if json.Unmarshal(res.Body, &sisErr) == nil && sisErr.ErrorCode != "" {
			code = sisErr.ErrorCode
			if sisErr.ErrorMsg != "" {
				msg = sisErr.ErrorMsg
			}
		}
		return &driver.UpstreamError{Status: res.Status, Code: code, Message: msg, RetryAfter: res.RetryAfter}
	}
	return json.Unmarshal(res.Body, out)
}
