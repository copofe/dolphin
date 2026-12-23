package baidu

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func (d Driver) oauthToken(ctx context.Context, cfg driver.ResolvedConfig) (string, error) {
	cid := strings.TrimSpace(cfg.String("client_id"))
	csec := strings.TrimSpace(cfg.String("client_secret"))
	if cid == "" || csec == "" {
		return "", fmt.Errorf("%w: baidu OAuth requires client_id and client_secret", driver.ErrBadConfig)
	}
	issuer := d.OAuthURL
	if issuer == "" {
		issuer = "https://aip.baidubce.com/oauth/2.0/token"
	}
	cacheKey := fmt.Sprintf("%s/%x", cfg.AccountID, sha256.Sum256([]byte(issuer+"|"+cid+":"+csec)))
	return d.Tokens.Get(ctx, cacheKey, func(ctx context.Context) (upstream.Token, error) {
		form := url.Values{"grant_type": {"client_credentials"}, "client_id": {cid}, "client_secret": {csec}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer, strings.NewReader(form.Encode()))
		if err != nil {
			return upstream.Token{}, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		x, err := d.Transport.Do(req, 64<<10)
		if err != nil {
			return upstream.Token{}, driver.MapUpstreamErr(err)
		}
		var v struct {
			Token   string `json:"access_token"`
			Expires int64  `json:"expires_in"`
			ErrDesc string `json:"error_description"`
		}
		if x.Status != 200 || json.Unmarshal(x.Body, &v) != nil || v.Token == "" || v.Expires <= 0 {
			msg := v.ErrDesc
			if msg == "" {
				msg = strings.TrimSpace(string(x.Body))
			}
			return upstream.Token{}, &driver.UpstreamError{Status: http.StatusUnauthorized, Code: "BAIDU_OAUTH_FAILED", Message: "Baidu OAuth token issuance failed: " + msg}
		}
		return upstream.Token{Value: v.Token, Expiry: time.Now().Add(time.Duration(v.Expires) * time.Second)}, nil
	})
}

func (d Driver) resolveModelAuth(modelID string, cfg driver.ResolvedConfig) (string, error) {
	var supported []string
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("baidu", modelID); ok {
			supported = m.AuthModes
		}
	}
	if len(supported) == 0 {
		switch modelID {
		case "text2audio", "80001":
			supported = []string{"oauth", "api_key"}
		case "15372", "15376", "17372":
			supported = []string{"appkey"}
		default:
			supported = []string{"api_key", "oauth"}
		}
	}
	preferred := strings.TrimSpace(cfg.String("auth_mode"))
	if preferred == "auto" {
		preferred = ""
	}
	hasAPIKey := strings.TrimSpace(cfg.String("api_key")) != ""
	hasOAuth := strings.TrimSpace(cfg.String("client_id")) != "" && strings.TrimSpace(cfg.String("client_secret")) != ""
	appID, appErr := strconv.Atoi(strings.TrimSpace(cfg.String("app_id")))
	hasAppKey := appErr == nil && appID > 0 && strings.TrimSpace(cfg.String("client_id")) != ""
	picked, ok := driver.SelectAuthMode(supported, preferred, func(mode string) bool {
		switch mode {
		case "api_key":
			return hasAPIKey
		case "oauth":
			return hasOAuth
		case "appkey":
			return hasAppKey
		default:
			return false
		}
	})
	if !ok {
		if len(supported) == 1 && supported[0] == "appkey" {
			return "", fmt.Errorf("%w: 模型 %s 需要配置数字 App ID 与 client_id (appkey)", driver.ErrBadConfig, modelID)
		}
		return "", fmt.Errorf("%w: 模型 %s 需要配置平台 Bearer API Key 或 OAuth (client_id + client_secret)", driver.ErrBadConfig, modelID)
	}
	return picked, nil
}

func (d Driver) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	cid := strings.TrimSpace(cfg.String("client_id"))
	csec := strings.TrimSpace(cfg.String("client_secret"))
	if cid != "" && csec != "" {
		_, err := d.oauthToken(ctx, cfg)
		return err
	}
	return driver.ErrUnsupported
}

func (d Driver) CheckModelAuth(cfg driver.ResolvedConfig, modelID string) error {
	_, err := d.resolveModelAuth(modelID, cfg)
	return err
}

func (d Driver) applyBearerOrQueryToken(ctx context.Context, cfg driver.ResolvedConfig, modelID, rawURL string) (string, http.Header, error) {
	mode, err := d.resolveModelAuth(modelID, cfg)
	if err != nil {
		return "", nil, err
	}
	if mode == "api_key" {
		return rawURL, driver.Bearer(strings.TrimSpace(cfg.String("api_key"))), nil
	}
	tok, err := d.oauthToken(ctx, cfg)
	if err != nil {
		return "", nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", nil, err
	}
	q := u.Query()
	q.Set("access_token", tok)
	u.RawQuery = q.Encode()
	return u.String(), nil, nil
}
