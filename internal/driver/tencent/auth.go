package tencent

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func digestHex(s []byte) string {
	v := sha256.Sum256(s)
	return hex.EncodeToString(v[:])
}

func hmacSHA256(k []byte, s string) []byte {
	h := hmac.New(sha256.New, k)
	h.Write([]byte(s))
	return h.Sum(nil)
}

func hmacSHA1Base64(key, msg string) string {
	h := hmac.New(sha1.New, []byte(key))
	h.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func classifyTC3Error(code, msg string) *driver.UpstreamError {
	httpStatus := http.StatusBadGateway
	switch {
	case strings.HasPrefix(code, "AuthFailure"), strings.HasPrefix(code, "UnauthorizedOperation"):
		httpStatus = http.StatusUnauthorized
	case strings.HasPrefix(code, "RequestLimitExceeded"), strings.HasPrefix(code, "LimitExceeded"):
		httpStatus = http.StatusTooManyRequests
	case strings.HasPrefix(code, "InvalidParameter"), strings.HasPrefix(code, "MissingParameter"),
		strings.HasPrefix(code, "UnsupportedOperation"), strings.HasPrefix(code, "UnsupportedRegion"):
		httpStatus = http.StatusUnprocessableEntity
	}
	return &driver.UpstreamError{Status: httpStatus, Code: code, Message: msg}
}

func (d Driver) resolveModelAuth(modelID string, cfg driver.ResolvedConfig) (string, error) {
	var supported []string
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("tencent", modelID); ok {
			supported = m.AuthModes
		}
	}
	if len(supported) == 0 {
		supported = []string{"tc3"}
	}
	hasTC3 := strings.TrimSpace(cfg.String("secret_id")) != "" && strings.TrimSpace(cfg.String("secret_key")) != ""
	appIDStr := strings.TrimSpace(cfg.String("app_id"))
	_, appErr := strconv.ParseInt(appIDStr, 10, 64)
	hasApp := hasTC3 && appIDStr != "" && appErr == nil
	picked, ok := driver.SelectAuthMode(supported, "", func(mode string) bool {
		switch mode {
		case "tc3":
			return hasTC3
		case "tc3_app":
			return hasApp
		default:
			return false
		}
	})
	if !ok {
		if slices.Contains(supported, "tc3_app") {
			return "", fmt.Errorf("%w: 模型 %s 需要配置 SecretId、SecretKey 和数字 AppId", driver.ErrBadConfig, modelID)
		}
		return "", fmt.Errorf("%w: 模型 %s 需要配置 SecretId 和 SecretKey", driver.ErrBadConfig, modelID)
	}
	return picked, nil
}

func (d Driver) CheckModelAuth(cfg driver.ResolvedConfig, modelID string) error {
	_, err := d.resolveModelAuth(modelID, cfg)
	return err
}

func resolveTencentBase(cfg driver.ResolvedConfig, defaultURL string) string {
	if s := strings.TrimSpace(cfg.BaseURL); s != "" {
		return s
	}
	return defaultURL
}

func (d Driver) resolveTC3Endpoint(cfg driver.ResolvedConfig, defaultURL string) (string, error) {
	base := resolveTencentBase(cfg, defaultURL)
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: invalid tencent endpoint %q", driver.ErrBadConfig, base)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

func (d Driver) call(ctx context.Context, cfg driver.ResolvedConfig, defaultURL, service, version, action string, sendRegion bool, body, out any) error {
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	token := strings.TrimSpace(cfg.String("token"))
	if secretID == "" || secretKey == "" {
		return fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	endpoint, err := d.resolveTC3Endpoint(cfg, defaultURL)
	if err != nil {
		return err
	}
	u, _ := url.Parse(endpoint)
	req, data, err := upstream.JSONRequest(ctx, endpoint, "", body)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	stamp := strconv.FormatInt(now.Unix(), 10)
	date := now.Format("2006-01-02")
	scope := date + "/" + service + "/tc3_request"
	canonicalURI := u.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	contentType := "application/json"
	req.Header.Set("Content-Type", contentType)
	canonical := "POST\n" + canonicalURI + "\n" + u.RawQuery + "\ncontent-type:" + contentType + "\nhost:" + strings.ToLower(u.Host) + "\n\ncontent-type;host\n" + digestHex(data)
	sign := hmacSHA256(hmacSHA256(hmacSHA256([]byte("TC3"+secretKey), date), service), "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(sign, "TC3-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+digestHex([]byte(canonical))))

	req.Header.Set("Authorization", "TC3-HMAC-SHA256 Credential="+secretID+"/"+scope+", SignedHeaders=content-type;host, Signature="+signature)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", version)
	req.Header.Set("X-TC-Timestamp", stamp)
	if sendRegion {
		if region := strings.TrimSpace(cfg.Region); region != "" {
			req.Header.Set("X-TC-Region", region)
		}
	}
	if token != "" {
		req.Header.Set("X-TC-Token", token)
	}

	x, err := d.Transport.Do(req, 64<<20)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	if x.Status/100 != 2 {
		return &driver.UpstreamError{Status: x.Status, Code: "TENCENT_HTTP_ERROR", Message: strings.TrimSpace(string(x.Body)), RetryAfter: x.RetryAfter}
	}
	var env struct {
		Response json.RawMessage `json:"Response"`
	}
	if json.Unmarshal(x.Body, &env) != nil || len(env.Response) == 0 {
		return errors.New("invalid Tencent response")
	}
	var state struct {
		Error     *struct{ Code, Message string } `json:"Error"`
		RequestID string                          `json:"RequestId"`
	}
	if json.Unmarshal(env.Response, &state) != nil || state.RequestID == "" {
		return errors.New("invalid Tencent status payload")
	}
	if state.Error != nil {
		return classifyTC3Error(state.Error.Code, state.Error.Message)
	}
	return json.Unmarshal(env.Response, out)
}

func requireAppID(cfg driver.ResolvedConfig) (string, error) {
	appID := strings.TrimSpace(cfg.String("app_id"))
	if appID == "" {
		return "", fmt.Errorf("%w: tencent streaming/flash API requires app_id", driver.ErrBadConfig)
	}
	if _, err := strconv.ParseInt(appID, 10, 64); err != nil {
		return "", fmt.Errorf("%w: tencent app_id must be an integer, got %q", driver.ErrBadConfig, appID)
	}
	return appID, nil
}

func buildSortedRawQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	return strings.Join(parts, "&")
}

func buildEncodedQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(params[k]))
	}
	return strings.Join(parts, "&")
}

func resolveAppIDEndpoint(cfg driver.ResolvedConfig, defaultTemplate, pathPrefix, appID string) (*url.URL, error) {
	raw := resolveTencentBase(cfg, defaultTemplate)
	if strings.Contains(raw, "<appid>") {
		raw = strings.ReplaceAll(raw, "<appid>", appID)
		return url.Parse(raw)
	}
	ep, err := driver.Endpoint(raw, pathPrefix+"/"+appID)
	if err != nil {
		return nil, err
	}
	return url.Parse(ep)
}
