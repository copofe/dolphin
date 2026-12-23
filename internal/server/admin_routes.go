package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/runtime"
	"dolphin/internal/store"
)

func (a *App) handleListRoutes(w http.ResponseWriter, r *http.Request) error {
	list, err := a.Store.ListRoutes(r.Context())
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, map[string]any{"data": list})
}

func (a *App) validateRouteTarget(ctx context.Context, routeType string, enabled bool, t *store.RouteTarget) (driver.ModelSpec, error) {
	t.ProviderID = strings.TrimSpace(t.ProviderID)
	t.ModelID = strings.TrimSpace(t.ModelID)
	t.AccountID = strings.TrimSpace(t.AccountID)
	t.VoiceID = strings.TrimSpace(t.VoiceID)
	if t.Weight <= 0 {
		t.Weight = 1
	}
	if t.ProviderID == "" || t.ModelID == "" {
		return driver.ModelSpec{}, httpx.Invalid("每个目标必须指定 provider_id 和 model_id")
	}
	if !enabled {
		return driver.ModelSpec{}, nil
	}
	p, perr := a.Store.GetProvider(ctx, t.ProviderID)
	if perr != nil {
		return driver.ModelSpec{}, httpx.Invalid("目标供应商不存在: " + t.ProviderID)
	}
	if !p.Enabled {
		return driver.ModelSpec{}, httpx.Invalid("目标供应商已停用: " + t.ProviderID)
	}
	mc, mcerr := a.Store.GetModelConfig(ctx, t.ProviderID, t.ModelID)
	if mcerr != nil {
		return driver.ModelSpec{}, httpx.Invalid("目标模型未配置: " + t.ProviderID + "/" + t.ModelID)
	}
	if !mc.Enabled {
		return driver.ModelSpec{}, httpx.Invalid("目标模型未启用: " + t.ProviderID + "/" + t.ModelID)
	}
	if mc.Operation != routeType {
		return driver.ModelSpec{}, httpx.Invalid("目标模型类型不匹配（期望 " + routeType + "，实际 " + mc.Operation + "）: " + t.ProviderID + "/" + t.ModelID)
	}
	if t.AccountID != "" {
		acct, aerr := a.Store.GetAccount(ctx, t.ProviderID, t.AccountID)
		if aerr != nil || !acct.Enabled {
			return driver.ModelSpec{}, httpx.Invalid("目标绑定的账号不存在或已停用: " + t.AccountID)
		}
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return driver.ModelSpec{}, httpx.Invalid("目标驱动未加载: " + p.DriverID)
	}
	return a.Runtime.ResolveModelSpec(p.ID, drv, drv.Manifest(), mc), nil
}

func hasRuleCondition(m store.RouteRuleMatch) bool {
	return len(m.Languages) > 0 ||
		len(m.Modes) > 0 ||
		m.MinChars > 0 ||
		m.MaxChars > 0 ||
		m.Diarize != nil ||
		m.Timestamps != nil ||
		len(m.APIKeyIDs) > 0
}

func normalizeStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (a *App) handleUpsertRoute(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ID                 string              `json:"id"`
		Type               string              `json:"type"`
		Description        string              `json:"description"`
		Strategy           string              `json:"strategy"`
		PinnedTarget       string              `json:"pinned_target"`
		OnUnsupportedParam string              `json:"on_unsupported_param"`
		Targets            []store.RouteTarget `json:"targets"`
		Rules              []store.RouteRule   `json:"rules"`
		Enabled            *bool               `json:"enabled"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.ID = strings.TrimSpace(in.ID)
	in.Description = strings.TrimSpace(in.Description)
	in.PinnedTarget = strings.TrimSpace(in.PinnedTarget)
	if in.ID == "" || len(in.ID) > 128 || strings.ContainsAny(in.ID, "\\?# ") || (in.Type != "asr" && in.Type != "tts") || len(in.Targets) == 0 {
		return httpx.Invalid("id（不含 \\?# 空格）、type (asr/tts) 和至少 1 个目标为必填项")
	}
	if in.Strategy == "" {
		in.Strategy = "failover"
	}
	if in.Strategy != "failover" && in.Strategy != "weight" && in.Strategy != "lowest_ttfa" {
		return httpx.Invalid("strategy 仅支持 failover / weight / lowest_ttfa")
	}
	if in.OnUnsupportedParam == "" {
		in.OnUnsupportedParam = "ignore"
	}
	if in.OnUnsupportedParam != "ignore" && in.OnUnsupportedParam != "error" {
		return httpx.Invalid("on_unsupported_param 仅支持 ignore / error")
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	// Prevent route ID colliding with existing model public_id.
	if allModels, merr := a.Store.ListModelConfigs(r.Context(), ""); merr == nil {
		for _, m := range allModels {
			if m.PublicID == in.ID {
				return httpx.Fail(409, "DUPLICATE_ROUTE_ID", "模型路由 ID 与现有模型对外 ID 冲突: "+in.ID)
			}
		}
	}
	var commonModes []string
	targetRefs := make(map[string]bool, len(in.Targets))
	for i := range in.Targets {
		spec, err := a.validateRouteTarget(r.Context(), in.Type, enabled, &in.Targets[i])
		if err != nil {
			return err
		}
		ref := in.Targets[i].ProviderID + "/" + in.Targets[i].ModelID
		targetRefs[ref] = true
		if !enabled {
			continue
		}
		if i == 0 {
			commonModes = append([]string(nil), spec.Modes...)
		} else {
			var next []string
			for _, m := range commonModes {
				if slices.Contains(spec.Modes, m) {
					next = append(next, m)
				}
			}
			commonModes = next
		}
	}
	if in.PinnedTarget != "" && !targetRefs[in.PinnedTarget] {
		return httpx.Invalid("pinned_target 必须是已配置的目标之一（格式：provider_id/model_id）: " + in.PinnedTarget)
	}
	for i := range in.Rules {
		rule := &in.Rules[i]
		rule.Name = strings.TrimSpace(rule.Name)
		rule.Match.Languages = normalizeStringSlice(rule.Match.Languages)
		rule.Match.Modes = normalizeStringSlice(rule.Match.Modes)
		rule.Match.APIKeyIDs = normalizeStringSlice(rule.Match.APIKeyIDs)
		if rule.Match.MinChars < 0 || rule.Match.MaxChars < 0 {
			return httpx.Invalid("规则字符数区间不能为负数")
		}
		if rule.Match.MinChars > 0 && rule.Match.MaxChars > 0 && rule.Match.MinChars > rule.Match.MaxChars {
			return httpx.Invalid("规则最小字符数不能大于最大字符数")
		}
		if !hasRuleCondition(rule.Match) {
			return httpx.Invalid(fmt.Sprintf("第 %d 条路由规则至少需要配置一个匹配条件", i+1))
		}
		rule.Action = strings.ToLower(strings.TrimSpace(rule.Action))
		if rule.Action == "" {
			rule.Action = "prefer"
		}
		if rule.Action != "prefer" && rule.Action != "only" {
			return httpx.Invalid("规则 action 仅支持 prefer / only")
		}
		if _, err := a.validateRouteTarget(r.Context(), in.Type, enabled, &rule.Target); err != nil {
			return err
		}
	}
	// Require common modes across targets only for pure multi-target pools without conditional rules or manual pin.
	if enabled && len(in.Targets) > 1 && len(in.Rules) == 0 && in.PinnedTarget == "" && len(commonModes) == 0 {
		return httpx.Invalid("所选目标模型之间没有共同支持的调用模式（如 sync/stream/duplex 或 file/realtime）；若需按模式分流，请配置条件规则")
	}
	route := store.Route{
		ID:                 in.ID,
		Type:               in.Type,
		Description:        in.Description,
		Strategy:           in.Strategy,
		PinnedTarget:       in.PinnedTarget,
		OnUnsupportedParam: in.OnUnsupportedParam,
		Targets:            in.Targets,
		Rules:              in.Rules,
		Enabled:            enabled,
	}
	if err := a.Store.UpsertRoute(r.Context(), route); err != nil {
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "upsert", "route", route.ID, map[string]any{
		"type":          route.Type,
		"strategy":      route.Strategy,
		"pinned_target": route.PinnedTarget,
		"targets":       len(route.Targets),
		"rules":         len(route.Rules),
	})
	return httpx.JSON(w, 200, route)
}

func (a *App) handlePinRoute(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ID           string `json:"id"`
		PinnedTarget string `json:"pinned_target"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = strings.TrimSpace(r.URL.Query().Get("id"))
	}
	if id == "" {
		return httpx.Invalid("缺少路由 ID")
	}
	in.PinnedTarget = strings.TrimSpace(in.PinnedTarget)
	cur, err := a.Store.GetRoute(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	if in.PinnedTarget != "" {
		found := false
		for _, t := range cur.Targets {
			if t.ProviderID+"/"+t.ModelID == in.PinnedTarget {
				found = true
				break
			}
		}
		if !found {
			return httpx.Invalid("锁定的目标不在当前路由目标列表中: " + in.PinnedTarget)
		}
	}
	if err := a.Store.SetRoutePin(r.Context(), id, in.PinnedTarget); err != nil {
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "pin", "route", id, map[string]any{"pinned_target": in.PinnedTarget})
	cur.PinnedTarget = in.PinnedTarget
	return httpx.JSON(w, 200, cur)
}

func (a *App) handleSimulateRoute(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		RouteID    string `json:"route_id"`
		Voice      string `json:"voice"`
		Language   string `json:"language"`
		Mode       string `json:"mode"`
		Chars      int    `json:"chars"`
		Diarize    bool   `json:"diarize"`
		Timestamps bool   `json:"timestamps"`
		APIKeyID   string `json:"api_key_id"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.RouteID = strings.TrimSpace(in.RouteID)
	if in.RouteID == "" {
		return httpx.Invalid("route_id 为必填项")
	}
	sim, err := a.Scheduler.SimulateRoute(in.RouteID, strings.TrimSpace(in.Voice), runtime.RouteContext{
		APIKeyID:   strings.TrimSpace(in.APIKeyID),
		Language:   strings.TrimSpace(in.Language),
		Mode:       strings.TrimSpace(in.Mode),
		Chars:      in.Chars,
		Diarize:    in.Diarize,
		Timestamps: in.Timestamps,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, sim)
}

func (a *App) handleDeleteRoute(w http.ResponseWriter, r *http.Request) error {
	id := strings.TrimPrefix(chi.URLParam(r, "*"), "/")
	if id == "" {
		id = strings.TrimSpace(r.URL.Query().Get("id"))
	}
	if err := a.Store.DeleteRoute(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	a.rebuildRuntime(r.Context())
	a.audit(r.Context(), adminUser(r.Context()), "delete", "route", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
