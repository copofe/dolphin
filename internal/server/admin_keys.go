package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/httpx"
	"dolphin/internal/runtime"
	"dolphin/internal/secure"
	"dolphin/internal/store"
)

func normalizeAllowedModels(raw []string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	hasWildcardAll := false
	for _, item := range raw {
		rule := strings.TrimSpace(item)
		if rule == "" {
			continue
		}
		if len(rule) > 128 || strings.ContainsAny(rule, "\\?# \t\r\n") {
			return nil, httpx.Invalid("allowed_models 包含非法规则: " + rule)
		}
		if rule == "*" {
			hasWildcardAll = true
			continue
		}
		if strings.Contains(rule, "*") {
			if !strings.HasSuffix(rule, "/*") {
				return nil, httpx.Invalid("allowed_models 通配符仅支持 * 或 供应商ID/* 格式: " + rule)
			}
			prefix := strings.TrimSuffix(rule, "/*")
			if prefix == "" || strings.ContainsAny(prefix, "/*") {
				return nil, httpx.Invalid("allowed_models 通配符仅支持 * 或 供应商ID/* 格式: " + rule)
			}
		}
		if !seen[rule] {
			seen[rule] = true
			out = append(out, rule)
		}
	}
	if hasWildcardAll {
		return []string{"*"}, nil
	}
	return out, nil
}

func normalizeAPIKeyScopes(raw []string, defaultIfNil bool) ([]string, error) {
	if raw == nil {
		if defaultIfNil {
			return append([]string(nil), runtime.DefaultScopes...), nil
		}
		return nil, nil
	}
	if len(raw) == 0 {
		return nil, httpx.Invalid("scopes 不能为空，请至少选择一项能力权限（如 tts / asr）")
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(item)
		if !runtime.IsValidScope(s) {
			return nil, httpx.Invalid("不支持的权限 scope: " + s + "（可选：tts, asr, voice:clone, voice:design）")
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

func (a *App) handleListAPIKeys(w http.ResponseWriter, r *http.Request) error {
	keys, err := a.Store.ListAPIKeys(r.Context())
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, map[string]any{"data": keys})
}

func (a *App) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name              string     `json:"name"`
		Scopes            []string   `json:"scopes"`
		AllowedModels     []string   `json:"allowed_models"`
		MaxVoices         int        `json:"max_voices"`
		MaxConcurrent     int        `json:"max_concurrent"`
		RPMLimit          int        `json:"rpm_limit"`
		DailyCharLimit    int        `json:"daily_char_limit"`
		DailyAudioMSLimit int        `json:"daily_audio_ms_limit"`
		ExpiresAt         *time.Time `json:"expires_at"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return httpx.Invalid("密钥名称不能为空")
	}
	scopes, err := normalizeAPIKeyScopes(in.Scopes, true)
	if err != nil {
		return err
	}
	allowedModels, err := normalizeAllowedModels(in.AllowedModels)
	if err != nil {
		return err
	}
	if allowedModels == nil {
		allowedModels = []string{}
	}
	id := secure.Random("key_")
	plain := secure.Random("sk-dolphin-")
	prefix := plain
	if len(prefix) > 17 {
		prefix = prefix[:17] + "..."
	}
	k := store.APIKey{
		ID:                id,
		Name:              in.Name,
		KeyHash:           a.Keys.Hash(plain),
		KeyPrefix:         prefix,
		KeyCiphertext:     a.Keys.Seal("api_key:"+id, plain),
		HasSecret:         true,
		Scopes:            scopes,
		AllowedModels:     allowedModels,
		MaxVoices:         max(0, in.MaxVoices),
		MaxConcurrent:     max(0, in.MaxConcurrent),
		RPMLimit:          max(0, in.RPMLimit),
		DailyCharLimit:    max(0, in.DailyCharLimit),
		DailyAudioMSLimit: max(0, in.DailyAudioMSLimit),
		Status:            "active",
		ExpiresAt:         in.ExpiresAt,
	}
	if err := a.Store.CreateAPIKey(r.Context(), k); err != nil {
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "create", "api_key", k.ID, map[string]any{"name": k.Name, "scopes": k.Scopes})
	return httpx.JSON(w, 201, map[string]any{
		"key":     k,
		"api_key": plain,
	})
}

func (a *App) handleRevealAPIKey(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "id")
	k, err := a.Store.GetAPIKey(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	if k.KeyCiphertext == "" {
		return httpx.Fail(404, "SECRET_UNAVAILABLE", "该密钥为旧版本签发，未保存可还原内容，请重新签发")
	}
	plain, err := a.Keys.Open("api_key:"+k.ID, k.KeyCiphertext)
	if err != nil {
		return httpx.Fail(500, "SECRET_DECRYPT_FAILED", "解密密钥失败，请检查主密钥配置")
	}
	return httpx.JSON(w, 200, map[string]any{
		"api_key": plain,
	})
}

func (a *App) handleUpdateAPIKey(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "id")
	cur, err := a.Store.GetAPIKey(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	var in struct {
		Name              *string  `json:"name"`
		Scopes            []string `json:"scopes"`
		AllowedModels     []string `json:"allowed_models"`
		MaxVoices         *int     `json:"max_voices"`
		MaxConcurrent     *int     `json:"max_concurrent"`
		RPMLimit          *int     `json:"rpm_limit"`
		DailyCharLimit    *int     `json:"daily_char_limit"`
		DailyAudioMSLimit *int     `json:"daily_audio_ms_limit"`
		Status            *string  `json:"status"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.Scopes != nil {
		scopes, err := normalizeAPIKeyScopes(in.Scopes, false)
		if err != nil {
			return err
		}
		cur.Scopes = scopes
	}
	if in.AllowedModels != nil {
		allowedModels, err := normalizeAllowedModels(in.AllowedModels)
		if err != nil {
			return err
		}
		cur.AllowedModels = allowedModels
	}
	if in.MaxVoices != nil {
		cur.MaxVoices = max(0, *in.MaxVoices)
	}
	if in.MaxConcurrent != nil {
		cur.MaxConcurrent = max(0, *in.MaxConcurrent)
	}
	if in.RPMLimit != nil {
		cur.RPMLimit = max(0, *in.RPMLimit)
	}
	if in.DailyCharLimit != nil {
		cur.DailyCharLimit = max(0, *in.DailyCharLimit)
	}
	if in.DailyAudioMSLimit != nil {
		cur.DailyAudioMSLimit = max(0, *in.DailyAudioMSLimit)
	}
	if in.Status != nil && (*in.Status == "active" || *in.Status == "revoked") {
		cur.Status = *in.Status
	}
	if err := a.Store.UpdateAPIKey(r.Context(), id, cur.Name, cur.Scopes, cur.AllowedModels, cur.MaxVoices, cur.MaxConcurrent, cur.RPMLimit, cur.DailyCharLimit, cur.DailyAudioMSLimit, cur.Status); err != nil {
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "update", "api_key", id, map[string]any{"status": cur.Status})
	return httpx.JSON(w, 200, cur)
}

func (a *App) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "id")
	if err := a.Store.DeleteAPIKey(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "delete", "api_key", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
