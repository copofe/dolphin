package volcengine

import (
	"fmt"
	"slices"
	"strings"

	"dolphin/internal/driver"
)

func (d Driver) modelAuthModes(modelID string) []string {
	if d.Catalog != nil {
		if spec, ok := d.Catalog.Model("volcengine", modelID); ok && len(spec.AuthModes) > 0 {
			return spec.AuthModes
		}
	}
	if modelID == seedTTS3Model || modelID == seedASRRealtime2Model {
		return []string{"api_key"}
	}
	return []string{"api_key", "access_token"}
}

func (d Driver) resolveModelAuth(modelID string, cfg driver.ResolvedConfig) (mode, appID, secret string, err error) {
	supported := d.modelAuthModes(modelID)
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	appID = strings.TrimSpace(cfg.String("app_id"))
	accessToken := strings.TrimSpace(cfg.String("access_token"))

	preferred := strings.TrimSpace(cfg.String("auth_mode"))
	switch preferred {
	case "", "auto":
		preferred = ""
	case "api_key", "access_token":
	default:
		return "", "", "", fmt.Errorf("%w: unsupported volcengine auth_mode %q", driver.ErrBadConfig, preferred)
	}

	picked, ok := driver.SelectAuthMode(supported, preferred, func(m string) bool {
		switch m {
		case "api_key":
			return apiKey != ""
		case "access_token":
			return appID != "" && accessToken != ""
		default:
			return false
		}
	})
	if ok {
		if picked == "api_key" {
			return "api_key", "", apiKey, nil
		}
		return "access_token", appID, accessToken, nil
	}

	supportsToken := slices.Contains(supported, "access_token")
	if supportsToken && accessToken != "" && appID == "" {
		return "", "", "", fmt.Errorf("%w: volcengine access_token 鉴权需要同时填写 app_id（或填写独立 API Key）", driver.ErrBadConfig)
	}
	if supportsToken && appID != "" && accessToken == "" {
		return "", "", "", fmt.Errorf("%w: volcengine 已填写 app_id，但未填写 Access Token（或填写独立 API Key）", driver.ErrBadConfig)
	}
	if len(supported) == 1 && supported[0] == "api_key" {
		return "", "", "", fmt.Errorf("%w: 模型 %s 仅支持独立 API Key (api_key) 鉴权，请在火山引擎渠道配置中填写「独立 API Key」", driver.ErrBadConfig, modelID)
	}
	return "", "", "", fmt.Errorf("%w: 模型 %s 需要填写独立 API Key 或 App ID + Access Token", driver.ErrBadConfig, modelID)
}

func (d Driver) CheckModelAuth(cfg driver.ResolvedConfig, modelID string) error {
	_, _, _, err := d.resolveModelAuth(modelID, cfg)
	return err
}
