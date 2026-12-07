package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"voice-gateway/internal/httpx"
	"voice-gateway/internal/secure"
	"voice-gateway/internal/store"
)

const sessionCookieName = "vg_admin_session"

type adminUserKey struct{}

func adminUser(ctx context.Context) string {
	if s, ok := ctx.Value(adminUserKey{}).(string); ok {
		return s
	}
	return ""
}

func (a *App) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.Config.Server.Env == "production",
		Expires:  expires,
	})
}

func (a *App) handleAdminMe(w http.ResponseWriter, r *http.Request) error {
	initialized, err := a.Store.HasAdmin(r.Context())
	if err != nil {
		return err
	}
	if !initialized {
		return httpx.JSON(w, 200, map[string]any{"initialized": false, "needs_setup": true, "authenticated": false})
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return httpx.JSON(w, 200, map[string]any{"initialized": true, "needs_setup": false, "authenticated": false})
	}
	username, err := a.Store.GetSession(r.Context(), a.Keys.Hash(c.Value))
	if err != nil {
		return httpx.JSON(w, 200, map[string]any{"initialized": true, "needs_setup": false, "authenticated": false})
	}
	return httpx.JSON(w, 200, map[string]any{"initialized": true, "needs_setup": false, "authenticated": true, "username": username})
}

func (a *App) handleAdminSetup(w http.ResponseWriter, r *http.Request) error {
	initialized, err := a.Store.HasAdmin(r.Context())
	if err != nil {
		return err
	}
	if initialized {
		return httpx.Fail(409, "ALREADY_INITIALIZED", "管理员已初始化，请直接登录")
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.Username = strings.TrimSpace(in.Username)
	if in.Username == "" || len(in.Password) < 8 {
		return httpx.Invalid("用户名不能为空，且密码至少 8 位")
	}
	// Pad short passwords for argon2id if needed? Keep secure.PasswordHash minimum at 8-1024?
	// Check secure.PasswordHash requires >=12 bytes -> enforce >=12 or let's support >=8!
	pw := in.Password
	if len(pw) < 12 {
		return httpx.Invalid("管理员密码至少需要 12 个字符")
	}
	hash, err := secure.PasswordHash(r.Context(), pw)
	if err != nil {
		return httpx.Invalid(err.Error())
	}
	if err := a.Store.CreateAdmin(r.Context(), in.Username, hash); err != nil {
		return httpx.Fail(409, "ADMIN_EXISTS", "管理员已存在")
	}
	token := secure.Random("adm_")
	exp := time.Now().UTC().Add(7 * 24 * time.Hour)
	if err := a.Store.CreateSession(r.Context(), a.Keys.Hash(token), in.Username, exp); err != nil {
		return err
	}
	a.setSessionCookie(w, token, exp)
	_ = a.Store.RecordAudit(r.Context(), in.Username, "setup", "admin", in.Username, nil)
	return httpx.JSON(w, 201, map[string]any{"username": in.Username})
}

func (a *App) handleAdminLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.Username = strings.TrimSpace(in.Username)
	hash, err := a.Store.GetAdminPasswordHash(r.Context(), in.Username)
	if err != nil || !secure.VerifyPassword(r.Context(), in.Password, hash) {
		return httpx.Unauthorized()
	}
	token := secure.Random("adm_")
	exp := time.Now().UTC().Add(7 * 24 * time.Hour)
	if err := a.Store.CreateSession(r.Context(), a.Keys.Hash(token), in.Username, exp); err != nil {
		return err
	}
	a.setSessionCookie(w, token, exp)
	return httpx.JSON(w, 200, map[string]any{"username": in.Username})
}

func (a *App) handleAdminLogout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		_ = a.Store.DeleteSession(r.Context(), a.Keys.Hash(c.Value))
	}
	a.setSessionCookie(w, "", time.Unix(0, 0))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *App) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookieName)
		if err != nil || c.Value == "" {
			httpx.RespondError(w, httpx.Unauthorized())
			return
		}
		username, err := a.Store.GetSession(r.Context(), a.Keys.Hash(c.Value))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				httpx.RespondError(w, httpx.Unauthorized())
				return
			}
			httpx.RespondError(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), adminUserKey{}, username)))
	})
}

func (a *App) ResetAdminPassword(ctx context.Context, username, password string) error {
	hash, err := secure.PasswordHash(ctx, password)
	if err != nil {
		return err
	}
	return a.Store.UpdateAdminPassword(ctx, username, hash)
}
