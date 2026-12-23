package huawei

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func (d Driver) selectAuthMode(cfg driver.ResolvedConfig, supported []string, modelID string) (string, error) {
	staticTok := strings.TrimSpace(cfg.String("auth_token"))
	domain := strings.TrimSpace(cfg.String("iam_domain"))
	username := strings.TrimSpace(cfg.String("iam_username"))
	password := strings.TrimSpace(cfg.String("iam_password"))
	preferred := strings.TrimSpace(cfg.String("auth_mode"))
	switch preferred {
	case "", "auto":
		preferred = ""
	case "iam", "auth_token":
	default:
		return "", fmt.Errorf("%w: unsupported huawei auth_mode %q", driver.ErrBadConfig, preferred)
	}
	if len(supported) == 0 {
		supported = []string{"iam", "auth_token"}
	}
	iamBlockedMeEast := strings.TrimSpace(cfg.Region) == "me-east-1" && strings.TrimSpace(cfg.String("iam_endpoint")) == ""
	hasIAMCreds := domain != "" && username != "" && password != ""
	picked, ok := driver.SelectAuthMode(supported, preferred, func(m string) bool {
		switch m {
		case "iam":
			return hasIAMCreds && !iamBlockedMeEast
		case "auth_token":
			return staticTok != ""
		default:
			return false
		}
	})
	if !ok {
		if hasIAMCreds && iamBlockedMeEast {
			return "", fmt.Errorf("%w: huawei me-east-1 requires explicit iam_endpoint or static auth_token", driver.ErrBadConfig)
		}
		if modelID != "" {
			return "", fmt.Errorf("%w: 模型 %s 需要配置 IAM 账密或静态 X-Auth-Token", driver.ErrBadConfig, modelID)
		}
		return "", fmt.Errorf("%w: huawei requires IAM credentials (iam_domain/iam_username/iam_password) or auth_token", driver.ErrBadConfig)
	}
	return picked, nil
}

func (d Driver) CheckModelAuth(cfg driver.ResolvedConfig, modelID string) error {
	if strings.TrimSpace(cfg.String("project_id")) == "" {
		return fmt.Errorf("%w: huawei requires project_id", driver.ErrBadConfig)
	}
	var supported []string
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("huawei", modelID); ok {
			supported = m.AuthModes
		}
	}
	_, err := d.selectAuthMode(cfg, supported, modelID)
	return err
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	picked, err := d.selectAuthMode(cfg, nil, "")
	if err != nil {
		return err
	}
	if picked == "iam" {
		_, err := d.token(ctx, cfg)
		return err
	}
	return driver.ErrUnsupported
}

func (d Driver) token(ctx context.Context, cfg driver.ResolvedConfig) (string, error) {
	picked, err := d.selectAuthMode(cfg, nil, "")
	if err != nil {
		return "", err
	}
	if picked == "auth_token" {
		return strings.TrimSpace(cfg.String("auth_token")), nil
	}
	domain := strings.TrimSpace(cfg.String("iam_domain"))
	username := strings.TrimSpace(cfg.String("iam_username"))
	password := strings.TrimSpace(cfg.String("iam_password"))
	projectID := strings.TrimSpace(cfg.String("project_id"))
	iamEndpoint := strings.TrimSpace(cfg.String("iam_endpoint"))
	if iamEndpoint == "" {
		region := strings.TrimSpace(cfg.Region)
		if region == "" {
			region = "cn-north-4"
		}
		if region == "me-east-1" {
			return "", fmt.Errorf("%w: huawei me-east-1 requires explicit iam_endpoint or static auth_token", driver.ErrBadConfig)
		}
		iamEndpoint = "https://iam." + region + ".myhuaweicloud.com"
	}
	endpoint, err := driver.Endpoint(iamEndpoint, "/v3/auth/tokens")
	if err != nil {
		return "", err
	}
	cacheKey := fmt.Sprintf("%s/%x/%s", cfg.AccountID, sha256.Sum256([]byte(endpoint+"|"+domain+":"+username+":"+password)), projectID)
	return d.Tokens.Get(ctx, cacheKey, func(ctx context.Context) (upstream.Token, error) {
		payload := map[string]any{
			"auth": map[string]any{
				"identity": map[string]any{
					"methods":  []string{"password"},
					"password": map[string]any{"user": map[string]any{"name": username, "password": password, "domain": map[string]string{"name": domain}}},
				},
				"scope": map[string]any{"project": map[string]string{"id": projectID}},
			},
		}
		req, _, err := upstream.JSONRequest(ctx, endpoint, "", payload)
		if err != nil {
			return upstream.Token{}, err
		}
		res, err := d.Transport.Do(req, 1<<20)
		if err != nil {
			return upstream.Token{}, driver.MapUpstreamErr(err)
		}
		val := res.Header.Get("X-Subject-Token")
		if res.Status/100 != 2 {
			return upstream.Token{}, &driver.UpstreamError{Status: res.Status, Code: "HUAWEI_IAM_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
		}
		var out struct {
			Token struct {
				ExpiresAt time.Time `json:"expires_at"`
			} `json:"token"`
		}
		if json.Unmarshal(res.Body, &out) != nil || val == "" || out.Token.ExpiresAt.IsZero() {
			return upstream.Token{}, errors.New("malformed Huawei IAM response (missing token or expires_at)")
		}
		return upstream.Token{Value: val, Expiry: out.Token.ExpiresAt}, nil
	})
}

func (d Driver) authHeaders(ctx context.Context, cfg driver.ResolvedConfig) (http.Header, error) {
	tok, err := d.token(ctx, cfg)
	if err != nil {
		return nil, err
	}
	h := http.Header{"X-Auth-Token": {tok}}
	if epID := strings.TrimSpace(cfg.String("enterprise_project_id")); epID != "" {
		h.Set("Enterprise-Project-Id", epID)
	}
	return h, nil
}
