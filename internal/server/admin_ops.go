package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/config"
	"dolphin/internal/httpx"
	"dolphin/internal/plugin"
	"dolphin/internal/runtime"
	"dolphin/internal/store"
)

func (a *App) handleConcurrency(w http.ResponseWriter, r *http.Request) error {
	keys, err := a.Store.ListAccounts(r.Context(), "")
	if err != nil {
		return err
	}
	status := make(map[string]runtime.AccountRuntimeStatus, len(keys))
	for _, k := range keys {
		status[k.ID] = a.Scheduler.AccountStatus(k.ID)
	}
	return httpx.JSON(w, 200, struct {
		runtime.Concurrency
		Accounts []store.Account                         `json:"accounts"`
		Status   map[string]runtime.AccountRuntimeStatus `json:"status"`
	}{a.Scheduler.Concurrency(), keys, status})
}

func (a *App) handleUsageOverview(w http.ResponseWriter, r *http.Request) error {
	hours := 24
	if raw := r.URL.Query().Get("hours"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 720 {
			hours = n
		}
	}
	overview, err := a.Store.QueryUsageOverview(r.Context(), hours)
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, overview)
}

func (a *App) handleAuditLogs(w http.ResponseWriter, r *http.Request) error {
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			if n > 500 {
				n = 500
			}
			limit = n
		}
	}
	logs, err := a.Store.ListAuditLogs(r.Context(), limit)
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, map[string]any{"data": logs})
}

func (a *App) handleReloadCatalog(w http.ResponseWriter, r *http.Request) error {
	if err := a.Catalog.Reload(); err != nil {
		return httpx.Fail(500, "CATALOG_RELOAD_FAILED", err.Error())
	}
	a.Runtime.ClearCatalogModelCache(r.Context())
	if err := a.Runtime.Rebuild(r.Context()); err != nil {
		return err
	}
	a.audit(r.Context(), adminUser(r.Context()), "reload", "catalog", "all", nil)
	return httpx.JSON(w, 200, map[string]any{"ok": true, "snapshot_version": a.Runtime.Current().Version})
}

func (a *App) handleListPlugins(w http.ResponseWriter, _ *http.Request) error {
	var list []plugin.Info
	if a.Plugins != nil {
		list = a.Plugins.List()
	}
	if list == nil {
		list = []plugin.Info{}
	}
	return httpx.JSON(w, 200, map[string]any{"data": list})
}

func (a *App) handleReloadPlugins(w http.ResponseWriter, r *http.Request) error {
	if a.Plugins == nil {
		return httpx.JSON(w, 200, map[string]any{"ok": true, "data": []plugin.Info{}})
	}
	if err := a.Plugins.Reload(r.Context()); err != nil {
		return httpx.Fail(500, "PLUGIN_RELOAD_FAILED", err.Error())
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "reload", "plugins", "all", nil)
	return httpx.JSON(w, 200, map[string]any{"ok": true, "data": a.Plugins.List()})
}

func (a *App) handleAddRemotePlugin(w http.ResponseWriter, r *http.Request) error {
	if a.Plugins == nil {
		return httpx.Fail(503, "PLUGINS_DISABLED", "插件宿主未启用")
	}
	var in config.RemotePluginConfig
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	id, err := a.Plugins.AddRemote(r.Context(), in)
	if err != nil {
		return httpx.Invalid(err.Error())
	}
	var tokenCipher string
	if tok := strings.TrimSpace(in.Token); tok != "" {
		tokenCipher = a.Keys.Seal("plugin:"+id, tok)
	}
	timeoutMS := in.TimeoutSec * 1000
	if timeoutMS <= 0 {
		timeoutMS = 30000
		for _, p := range a.Plugins.List() {
			if p.ID == id && p.TimeoutMS > 0 {
				timeoutMS = p.TimeoutMS
				break
			}
		}
	}
	if err := a.Store.UpsertPlugin(r.Context(), store.PluginRecord{
		ID:              id,
		Source:          "ui",
		Transport:       "remote",
		Enabled:         true,
		Priority:        100,
		Endpoint:        strings.TrimSpace(in.URL),
		TokenCiphertext: tokenCipher,
		TimeoutMS:       timeoutMS,
		FailPolicy:      "open",
		Options:         map[string]any{},
	}); err != nil {
		_ = a.Plugins.RemoveRemote(r.Context(), id)
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "add_remote", "plugin", id, map[string]any{"url": in.URL})
	return httpx.JSON(w, 201, map[string]any{"ok": true, "id": id, "data": a.Plugins.List()})
}

func (a *App) handleUpdatePlugin(w http.ResponseWriter, r *http.Request) error {
	if a.Plugins == nil {
		return httpx.Fail(503, "PLUGINS_DISABLED", "插件宿主未启用")
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		return httpx.Invalid("plugin id is required")
	}
	var in struct {
		Enabled    *bool          `json:"enabled"`
		Priority   *int           `json:"priority"`
		TimeoutMS  *int           `json:"timeout_ms"`
		FailPolicy *string        `json:"fail_policy"`
		Options    map[string]any `json:"options"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	if in.Priority != nil && (*in.Priority < 0 || *in.Priority > 10000) {
		return httpx.Invalid("priority 需在 0 至 10000 之间")
	}
	if in.TimeoutMS != nil && (*in.TimeoutMS < 10 || *in.TimeoutMS > 300000) {
		return httpx.Invalid("timeout_ms 需在 10 至 300000 毫秒之间")
	}
	if in.FailPolicy != nil && *in.FailPolicy != "open" && *in.FailPolicy != "closed" {
		return httpx.Invalid("fail_policy 仅支持 open 或 closed")
	}
	info, err := a.Plugins.UpdatePlugin(r.Context(), id, plugin.Update{
		Enabled:    in.Enabled,
		Priority:   in.Priority,
		TimeoutMS:  in.TimeoutMS,
		FailPolicy: in.FailPolicy,
		Options:    in.Options,
	})
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return httpx.Missing()
		}
		return httpx.Invalid(err.Error())
	}
	// Preserve stored endpoint/token for UI remote plugins when persisting state overrides.
	rec := store.PluginRecord{
		ID:         info.ID,
		Source:     info.Source,
		Transport:  info.Transport,
		Enabled:    info.Enabled,
		Priority:   info.Priority,
		Endpoint:   info.Endpoint,
		TimeoutMS:  info.TimeoutMS,
		FailPolicy: info.FailPolicy,
		Options:    info.Options,
	}
	if existing, gerr := a.Store.GetPlugin(r.Context(), info.ID); gerr == nil {
		rec.TokenCiphertext = existing.TokenCiphertext
		if rec.Source == "ui" && existing.Endpoint != "" {
			rec.Endpoint = existing.Endpoint
		}
	}
	if info.Transport == "process" {
		rec.Endpoint = "" // UDS path is ephemeral per launch
	}
	if err := a.Store.UpsertPlugin(r.Context(), rec); err != nil {
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "update", "plugin", info.ID, map[string]any{"enabled": info.Enabled})
	return httpx.JSON(w, 200, map[string]any{"ok": true, "plugin": info, "data": a.Plugins.List()})
}

func (a *App) handleRemoveRemotePlugin(w http.ResponseWriter, r *http.Request) error {
	if a.Plugins == nil {
		return httpx.Missing()
	}
	id := chi.URLParam(r, "id")
	if err := a.Plugins.RemoveRemote(r.Context(), id); err != nil {
		if strings.Contains(err.Error(), "gateway.yaml") {
			return httpx.Invalid(err.Error())
		}
		return httpx.Missing()
	}
	if err := a.Store.DeletePlugin(r.Context(), id); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "remove_remote", "plugin", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
