package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/runtime"
	"dolphin/internal/secure"
	"dolphin/internal/store"
)

func (a *App) loadProviderWithDriver(ctx context.Context, providerID string) (store.Provider, driver.Driver, error) {
	p, err := a.Store.GetProvider(ctx, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Provider{}, nil, httpx.Missing()
		}
		return store.Provider{}, nil, err
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return store.Provider{}, nil, httpx.Missing()
	}
	return p, drv, nil
}

func (a *App) discoveryConfig(r *http.Request, p store.Provider, m driver.Manifest) (driver.ResolvedConfig, error) {
	accounts, err := a.Store.ListAccounts(r.Context(), p.ID)
	if err != nil {
		return driver.ResolvedConfig{}, err
	}
	slots, err := a.Runtime.ResolveAccounts(accounts)
	if err != nil {
		return driver.ResolvedConfig{}, err
	}
	if len(slots) == 0 && (!m.OptionalAuth || len(accounts) > 0) {
		return driver.ResolvedConfig{}, httpx.Invalid("没有启用的账号")
	}
	ordered := a.Scheduler.OrderAccountSlots(slots)
	if len(ordered) == 0 {
		return driver.ResolvedConfig{}, httpx.Invalid("账号冷却中")
	}
	return runtime.BuildResolvedConfig(p.ID, p.Region, p.BaseURL, p.Settings, ordered[0]), nil
}

func sanitizeModelSlug(modelID string) string {
	if idx := strings.LastIndex(modelID, "/"); idx >= 0 && idx+1 < len(modelID) {
		return modelID[idx+1:]
	}
	return modelID
}

func (a *App) handleListDrivers(w http.ResponseWriter, _ *http.Request) error {
	list := a.Registry.List()
	out := make([]driver.Manifest, 0, len(list))
	for _, d := range list {
		out = append(out, d.Manifest())
	}
	return httpx.JSON(w, 200, map[string]any{"data": out})
}

func (a *App) handleListProviders(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providers, err := a.Store.ListProviders(ctx)
	if err != nil {
		return err
	}
	keys, err := a.Store.ListAccounts(ctx, "")
	if err != nil {
		return err
	}
	models, err := a.Store.ListModelConfigs(ctx, "")
	if err != nil {
		return err
	}

	accountsByProvider := map[string][]store.Account{}
	for _, k := range keys {
		accountsByProvider[k.ProviderID] = append(accountsByProvider[k.ProviderID], k)
	}
	modelsByProvider := map[string][]store.ModelConfig{}
	for _, m := range models {
		modelsByProvider[m.ProviderID] = append(modelsByProvider[m.ProviderID], m)
	}

	snap := a.Runtime.Current()
	items := make([]map[string]any, 0, len(providers))
	for _, p := range providers {
		providerAccounts := accountsByProvider[p.ID]
		activeAccounts, coolingAccounts := 0, 0
		for _, k := range providerAccounts {
			if k.Enabled {
				activeAccounts++
				if a.Scheduler.AccountStatus(k.ID).Cooling {
					coolingAccounts++
				}
			}
		}
		enabledModels, enabledTTS, enabledASR, enabledVoices, warningModels := 0, 0, 0, 0, 0
		drv, hasDriver := a.Registry.Get(p.DriverID)
		staticByID := map[string]driver.ModelSpec{}
		if hasDriver {
			for _, sm := range drv.Manifest().StaticModels {
				staticByID[sm.ID] = sm
			}
		}
		providerModels := modelsByProvider[p.ID]
		for _, mc := range providerModels {
			if !mc.Enabled {
				continue
			}
			enabledModels++
			if mc.Operation == "tts" {
				enabledTTS++
			} else if mc.Operation == "asr" {
				enabledASR++
			}
			if rm, ok := snap.Models[mc.PublicID]; ok {
				enabledVoices += len(rm.Voices)
			}
			if hasDriver {
				if sm, inCatalog := staticByID[mc.ModelID]; inCatalog {
					if sm.Status == "deprecated" || sm.Status == "retired" {
						warningModels++
					}
				} else if !mc.IsCustom {
					warningModels++
				}
			}
		}
		configured := activeAccounts > 0 || (hasDriver && drv.Manifest().OptionalAuth && len(providerAccounts) == 0)
		items = append(items, map[string]any{
			"provider":           p,
			"configured":         configured,
			"account_count":      len(providerAccounts),
			"active_accounts":    activeAccounts,
			"cooling_accounts":   coolingAccounts,
			"total_models":       len(providerModels),
			"enabled_models":     enabledModels,
			"enabled_tts_models": enabledTTS,
			"enabled_asr_models": enabledASR,
			"enabled_voices":     enabledVoices,
			"warning_models":     warningModels,
			"driver_loaded":      hasDriver,
		})
	}
	return httpx.JSON(w, 200, map[string]any{
		"snapshot_version": snap.Version,
		"data":             items,
	})
}

func buildModelView(
	p store.Provider,
	spec driver.ModelSpec,
	mc *store.ModelConfig,
	catalogMissing bool,
	authReady bool,
	authMessage string,
	voices []driver.VoiceSpec,
	savedProvider bool,
) map[string]any {
	enabled := mc != nil && mc.Enabled
	publicID := p.ID + "/" + sanitizeModelSlug(spec.ID)
	displayName := spec.DisplayName
	voicePolicy := "selected"
	defaultVoice := ""
	var enabledVoices []string
	var customVoices []store.CustomVoice
	isCustom := false
	var customSpec *store.ModelSpecOverride
	if mc != nil {
		if mc.PublicID != "" {
			publicID = mc.PublicID
		}
		if mc.DisplayName != "" {
			displayName = mc.DisplayName
		}
		voicePolicy = mc.VoicePolicy
		defaultVoice = mc.DefaultVoice
		enabledVoices = mc.EnabledVoices
		customVoices = mc.CustomVoices
		isCustom = mc.IsCustom
		customSpec = mc.Spec
	}

	var voiceViews []map[string]any
	if spec.Operation == "tts" {
		enabledSet := make(map[string]bool, len(enabledVoices))
		for _, vid := range enabledVoices {
			enabledSet[vid] = true
		}
		for _, v := range voices {
			vStatus := v.Status
			if vStatus == "" {
				vStatus = "ready"
			}
			voiceViews = append(voiceViews, map[string]any{
				"id":              v.ID,
				"name":            v.Name,
				"account_id":      v.AccountID,
				"languages":       v.Languages,
				"gender":          v.Gender,
				"category":        v.Category,
				"status":          vStatus,
				"prompt":          v.Prompt,
				"managed":         v.Managed,
				"tags":            v.Tags,
				"preview_url":     v.PreviewURL,
				"param_overrides": v.ParamOverrides,
				"enabled":         savedProvider && (voicePolicy == "all" || enabledSet[v.ID] || v.Managed),
				"is_default":      savedProvider && v.ID == defaultVoice,
			})
		}
	}

	status := spec.Status
	if status == "" {
		status = "active"
	}
	view := map[string]any{
		"model_id":                 spec.ID,
		"public_id":                publicID,
		"display_name":             displayName,
		"description":              spec.Description,
		"operation":                spec.Operation,
		"regions":                  spec.Regions,
		"region_supported":         driver.ModelSupportsRegion(spec, p.Region),
		"status":                   status,
		"recommended":              spec.Recommended,
		"sunset_at":                spec.SunsetAt,
		"replaced_by":              spec.ReplacedBy,
		"catalog_missing":          catalogMissing,
		"is_custom":                isCustom,
		"enabled":                  enabled,
		"modes":                    spec.Modes,
		"voice_capabilities":       spec.VoiceCapabilities,
		"auth_modes":               spec.AuthModes,
		"auth_ready":               authReady,
		"auth_message":             authMessage,
		"audio":                    spec.Audio,
		"languages":                spec.Languages,
		"input_formats":            spec.InputFormats,
		"max_audio_ms":             spec.MaxAudioMS,
		"max_realtime_audio_ms":    spec.MaxRealtimeAudioMS,
		"supports_voice_discovery": spec.SupportsVoiceDiscovery,
		"allow_unknown_extra":      spec.AllowUnknownExtra,
		"params":                   spec.Params,
		"extra_params":             spec.ExtraParams,
		"voice_policy":             voicePolicy,
		"voices":                   voiceViews,
	}
	if savedProvider {
		view["default_voice"] = defaultVoice
		view["enabled_voices"] = enabledVoices
		view["custom_voices"] = customVoices
		view["spec"] = customSpec
		view["has_custom_spec"] = customSpec != nil
	}
	return view
}

func (a *App) handleGetProvider(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, id)
	if err != nil {
		// Allow querying an unconfigured built-in driver directly by its driver ID for zero-friction UI.
		if errors.Is(err, store.ErrNotFound) {
			if drv, ok := a.Registry.Get(id); ok {
				return a.renderUnconfiguredDriverDetail(w, r, drv)
			}
			return httpx.Missing()
		}
		return err
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return httpx.Fail(404, "DRIVER_NOT_LOADED", "驱动或插件未加载: "+p.DriverID)
	}
	manifest := drv.Manifest()
	keys, err := a.Store.ListAccounts(ctx, p.ID)
	if err != nil {
		return err
	}
	configs, err := a.Store.ListModelConfigs(ctx, p.ID)
	if err != nil {
		return err
	}
	cfgByModel := make(map[string]store.ModelConfig, len(configs))
	for _, mc := range configs {
		cfgByModel[mc.ModelID] = mc
	}

	activeAccounts := 0
	for _, k := range keys {
		if k.Enabled {
			activeAccounts++
		}
	}
	configured := activeAccounts > 0 || (manifest.OptionalAuth && len(keys) == 0)
	slots, err := a.Runtime.ResolveAccounts(keys)
	if err != nil {
		return err
	}
	authChecker, hasAuthChecker := drv.(driver.AuthChecker)
	checkAnySlotAuth := func(modelID string) (bool, string) {
		if !hasAuthChecker {
			return configured, ""
		}
		if len(slots) == 0 {
			if !configured {
				return false, "请先启用账号"
			}
			if err := authChecker.CheckModelAuth(runtime.BuildResolvedConfig(p.ID, p.Region, p.BaseURL, p.Settings, nil), modelID); err != nil {
				return false, err.Error()
			}
			return true, ""
		}
		var firstErr string
		for i := range slots {
			err := authChecker.CheckModelAuth(runtime.BuildResolvedConfig(p.ID, p.Region, p.BaseURL, p.Settings, &slots[i]), modelID)
			if err == nil {
				return true, ""
			}
			if firstErr == "" {
				firstErr = err.Error()
			}
		}
		return false, firstErr
	}

	seen := map[string]bool{}
	modelViews := []map[string]any{}
	addModel := func(spec driver.ModelSpec, mc *store.ModelConfig, catalogMissing bool) {
		seen[spec.ID] = true
		var voices []driver.VoiceSpec
		if spec.Operation == "tts" {
			var customVoices []store.CustomVoice
			if mc != nil {
				customVoices = mc.CustomVoices
			}
			voices = a.Runtime.AvailableVoices(drv, p, store.ModelConfig{ModelID: spec.ID, CustomVoices: customVoices})
		}
		authReady, authMsg := checkAnySlotAuth(spec.ID)
		modelViews = append(modelViews, buildModelView(p, spec, mc, catalogMissing, authReady, authMsg, voices, true))
	}

	for _, spec := range manifest.StaticModels {
		if mc, ok := cfgByModel[spec.ID]; ok {
			if mc.Spec != nil {
				spec = a.Runtime.ResolveModelSpec(p.ID, drv, manifest, mc)
			}
			addModel(spec, &mc, false)
		} else {
			addModel(spec, nil, false)
		}
	}
	if cached, ok := a.Runtime.CachedModels(p.ID); ok {
		for _, spec := range cached {
			if seen[spec.ID] {
				continue
			}
			if mc, ok := cfgByModel[spec.ID]; ok {
				if mc.Spec != nil {
					spec = a.Runtime.ResolveModelSpec(p.ID, drv, manifest, mc)
				}
				addModel(spec, &mc, false)
			} else {
				addModel(spec, nil, false)
			}
		}
	}
	for _, mc := range configs {
		if seen[mc.ModelID] {
			continue
		}
		catalogMissing := !mc.IsCustom
		spec := a.Runtime.ResolveModelSpec(p.ID, drv, manifest, mc)
		if catalogMissing {
			spec.Status = "retired"
			spec.Description = "已从官方目录移除（可能已下线），建议停用、迁移至替代模型或直接删除。"
		}
		addModel(spec, &mc, catalogMissing)
	}

	accounts := make([]accountView, 0, len(keys))
	for _, k := range keys {
		cfgVals, err := a.Runtime.AccountConfig(k)
		if err != nil {
			return err
		}
		accounts = append(accounts, a.viewAccount(k, cfgVals, manifest))
	}
	return httpx.JSON(w, 200, map[string]any{
		"configured": configured,
		"manifest":   manifest,
		"provider":   p,
		"accounts":   accounts,
		"saved":      true,
		"models":     modelViews,
	})
}

func (a *App) renderUnconfiguredDriverDetail(w http.ResponseWriter, r *http.Request, drv driver.Driver) error {
	manifest := drv.Manifest()
	region := ""
	if len(manifest.Regions) > 0 {
		region = manifest.Regions[0].ID
	}
	defaultProvider := store.Provider{
		ID:       manifest.ID,
		DriverID: manifest.ID,
		Name:     manifest.Name,
		Enabled:  true,
		Region:   region,
		Settings: map[string]any{},
	}
	models := make([]map[string]any, 0, len(manifest.StaticModels))
	for _, spec := range manifest.StaticModels {
		var voices []driver.VoiceSpec
		if spec.Operation == "tts" {
			voices = a.Catalog.Voices(manifest.ID, spec.ID)
			if len(voices) == 0 && manifest.OptionalAuth {
				if lv, err := drv.ListVoices(r.Context(), runtime.BuildResolvedConfig(defaultProvider.ID, defaultProvider.Region, defaultProvider.BaseURL, defaultProvider.Settings, nil), spec.ID); err == nil {
					voices = lv
				}
			}
		}
		models = append(models, buildModelView(defaultProvider, spec, nil, false, false, "", voices, false))
	}
	return httpx.JSON(w, 200, map[string]any{
		"configured": false,
		"manifest":   manifest,
		"provider":   defaultProvider,
		"accounts":   []accountView{},
		"saved":      false,
		"models":     models,
	})
}

func (a *App) handleUpsertProvider(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" || len(id) > 64 || strings.ContainsAny(id, "/\\?# ") {
		return httpx.Invalid("provider id 非法")
	}
	var in struct {
		DriverID string         `json:"driver_id"`
		Name     string         `json:"name"`
		Enabled  *bool          `json:"enabled"`
		Region   string         `json:"region"`
		BaseURL  string         `json:"base_url"`
		Settings map[string]any `json:"settings"`
	}
	if err := decodeStrictJSON(w, r, &in); err != nil {
		return err
	}
	if in.DriverID == "" {
		in.DriverID = id
	}
	drv, ok := a.Registry.Get(in.DriverID)
	if !ok {
		return httpx.Invalid("未知驱动或插件: " + in.DriverID)
	}
	manifest := drv.Manifest()
	if in.Name == "" {
		in.Name = manifest.Name
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.Settings == nil {
		in.Settings = map[string]any{}
	}
	if in.Region == "" && len(manifest.Regions) > 0 {
		in.Region = manifest.Regions[0].ID
	}

	if err := validateFields(manifest, "provider", in.Settings); err != nil {
		return err
	}
	prevProv, prevErr := a.Store.GetProvider(ctx, id)
	if prevErr == nil && prevProv.DriverID != in.DriverID {
		return httpx.Invalid("供应商类型不可更改")
	}
	if _, reserved := a.Registry.Get(id); reserved && id != in.DriverID {
		return httpx.Invalid("供应商 ID 已被内置标识占用")
	}
	newBaseURL := strings.TrimSpace(in.BaseURL)
	switch manifest.EndpointMode {
	case driver.EndpointFixed:
		if newBaseURL != "" {
			return httpx.Invalid("该供应商使用官方固定地址接入，不支持自定义 Base URL")
		}
	case driver.EndpointRequired:
		if newBaseURL == "" {
			return httpx.Invalid("该服务需要配置 Base URL")
		}
	}
	if err := a.Store.UpsertProvider(ctx, store.Provider{
		ID:       id,
		DriverID: in.DriverID,
		Name:     in.Name,
		Enabled:  enabled,
		Region:   in.Region,
		BaseURL:  newBaseURL,
		Settings: in.Settings,
	}); err != nil {
		return err
	}
	if prevErr == nil && (prevProv.DriverID != in.DriverID || prevProv.BaseURL != newBaseURL) {
		a.Runtime.DeleteModelCache(id)
	}
	if err := a.Runtime.Rebuild(ctx); err != nil {
		return err
	}
	a.audit(ctx, adminUser(ctx), "upsert", "provider", id, map[string]any{"driver": in.DriverID, "region": in.Region})
	return a.handleGetProvider(w, r)
}

func (a *App) handleDeleteProvider(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	if err := a.Store.DeleteProvider(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	a.Runtime.DeleteModelCache(id)
	a.rebuildRuntime(ctx)
	a.audit(ctx, adminUser(ctx), "delete", "provider", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *App) handleTestAccount(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, drv, err := a.loadProviderWithDriver(ctx, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	account, err := a.getAccount(r)
	if err != nil {
		return err
	}
	values, err := a.Runtime.AccountConfig(account)
	if err != nil {
		return err
	}
	slot := &runtime.AccountSlot{ID: account.ID, Fingerprint: account.Fingerprint, Values: values}
	cfg := runtime.BuildResolvedConfig(p.ID, p.Region, p.BaseURL, p.Settings, slot)
	started := time.Now()
	if hc, ok := drv.(driver.HealthChecker); ok {
		if err := hc.HealthCheck(ctx, cfg); err != nil {
			if errors.Is(err, driver.ErrUnsupported) {
				return httpx.JSON(w, 200, map[string]any{
					"ok":         true,
					"probed":     false,
					"latency_ms": int(time.Since(started).Milliseconds()),
					"message":    "插件进程可达，但未实现独立密钥探测接口，可前往工作台发起一次调用直接验证",
				})
			}
			return httpx.Fail(502, "HEALTH_CHECK_FAILED", err.Error())
		}
		a.Scheduler.ClearAccountCooldown(account.ID)
		return httpx.JSON(w, 200, map[string]any{
			"ok":         true,
			"probed":     true,
			"latency_ms": int(time.Since(started).Milliseconds()),
			"message":    "账号连接测试通过",
		})
	}
	a.Scheduler.ClearAccountCooldown(account.ID)
	return httpx.JSON(w, 200, map[string]any{
		"ok":         true,
		"probed":     false,
		"latency_ms": int(time.Since(started).Milliseconds()),
		"message":    "配置已保存（该供应商无独立探测接口，可前往工作台发起一次调用直接验证）",
	})
}

func cleanConfigValues(raw map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range raw {
		if str, ok := v.(string); ok {
			v = strings.TrimSpace(str)
		}
		if v == nil || v == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func defaultCustomSpec(operation string) *store.ModelSpecOverride {
	allowUnknown := true
	if operation == "asr" {
		return &store.ModelSpecOverride{
			Modes: []string{"file"},
			Audio: &store.AudioSpecOverride{
				Formats:     []string{"mp3", "wav", "m4a", "ogg", "flac"},
				SampleRates: []int{16000},
				Default:     &store.AudioFormatSpec{Format: "wav", SampleRate: 16000, Channels: 1},
			},
			Params: map[string]store.ParamSpecOverride{
				"language": {Type: "string", Label: "语言"},
				"prompt":   {Type: "string", Label: "提示词 / 热词"},
			},
			ExtraParams:       map[string]store.ParamSpecOverride{},
			AllowUnknownExtra: &allowUnknown,
		}
	}
	minSpd, maxSpd := 0.25, 4.0
	return &store.ModelSpecOverride{
		Modes: []string{"sync", "stream"},
		Audio: &store.AudioSpecOverride{
			Formats:     []string{"mp3", "wav", "pcm", "opus"},
			SampleRates: []int{24000, 16000, 44100},
			Default:     &store.AudioFormatSpec{Format: "mp3", SampleRate: 24000, Channels: 1},
		},
		Params: map[string]store.ParamSpecOverride{
			"speed": {Type: "number", Label: "语速", Min: &minSpd, Max: &maxSpd, Default: 1.0},
		},
		ExtraParams:       map[string]store.ParamSpecOverride{},
		AllowUnknownExtra: &allowUnknown,
	}
}

func (a *App) verifyDraftCredentials(
	ctx context.Context,
	drv driver.Driver,
	manifest driver.Manifest,
	providerID, region, baseURL string,
	settings, accountCfg map[string]any,
	probeModels bool,
) (probed bool, latencyMS int, message string, discovered []driver.DiscoveredModel, err error) {
	if err = validateFields(manifest, "provider", settings); err != nil {
		return false, 0, "", nil, err
	}
	hasAccountInput := len(accountCfg) > 0 || !manifest.OptionalAuth
	if hasAccountInput {
		if err = validateFields(manifest, "account", accountCfg); err != nil {
			return false, 0, "", nil, err
		}
		if !manifest.OptionalAuth {
			hasSecret := false
			for _, f := range manifest.ConfigSchema {
				if f.Secret && accountCfg[f.Key] != nil {
					hasSecret = true
					break
				}
			}
			if !hasSecret {
				return false, 0, "", nil, httpx.Invalid("请填写账号凭据")
			}
		}
	}
	switch manifest.EndpointMode {
	case driver.EndpointFixed:
		if baseURL != "" {
			return false, 0, "", nil, httpx.Invalid("该供应商使用官方固定地址接入，不支持自定义 Base URL")
		}
	case driver.EndpointRequired:
		if baseURL == "" {
			return false, 0, "", nil, httpx.Invalid("请填写服务 Base URL")
		}
	}

	var slot *runtime.AccountSlot
	if len(accountCfg) > 0 {
		slot = &runtime.AccountSlot{ID: "verify-draft", Values: accountCfg}
	}
	cfg := runtime.BuildResolvedConfig(providerID, region, baseURL, settings, slot)

	if ac, ok := drv.(driver.AuthChecker); ok && len(manifest.StaticModels) > 0 {
		anyMatched := false
		var firstAuthErr error
		for _, m := range manifest.StaticModels {
			if m.Status == "retired" || !driver.ModelSupportsRegion(m, region) {
				continue
			}
			if aerr := ac.CheckModelAuth(cfg, m.ID); aerr == nil {
				anyMatched = true
				break
			} else if firstAuthErr == nil {
				firstAuthErr = aerr
			}
		}
		if !anyMatched && firstAuthErr != nil {
			return false, 0, "", nil, httpx.Invalid("凭据与当前所选鉴权方式不完整: " + firstAuthErr.Error())
		}
	}

	started := time.Now()
	if hc, ok := drv.(driver.HealthChecker); ok {
		if herr := hc.HealthCheck(ctx, cfg); herr != nil {
			if !errors.Is(herr, driver.ErrUnsupported) {
				return false, int(time.Since(started).Milliseconds()), "", nil, httpx.Fail(502, "HEALTH_CHECK_FAILED", herr.Error())
			}
			message = "凭据格式校验通过（上游未提供独立探活接口）"
		} else {
			probed = true
			message = "连接与凭据验证通过"
		}
	} else {
		message = "凭据格式校验通过（该供应商无独立探活接口，启用后可直接试听验证）"
	}

	if probeModels {
		if prober, ok := drv.(driver.ModelProber); ok {
			if found, perr := prober.ProbeModels(ctx, cfg); perr == nil && len(found) > 0 {
				discovered = found
				probed = true
			}
		}
	}
	return probed, int(time.Since(started).Milliseconds()), message, discovered, nil
}

func (a *App) handleVerifyProvider(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		DriverID      string         `json:"driver_id"`
		Region        string         `json:"region"`
		BaseURL       string         `json:"base_url"`
		Settings      map[string]any `json:"settings"`
		AccountConfig map[string]any `json:"account_config"`
		ProbeModels   bool           `json:"probe_models"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	drv, ok := a.Registry.Get(strings.TrimSpace(in.DriverID))
	if !ok {
		return httpx.Invalid("未知驱动或插件: " + in.DriverID)
	}
	manifest := drv.Manifest()
	region := strings.TrimSpace(in.Region)
	if region == "" && len(manifest.Regions) > 0 {
		region = manifest.Regions[0].ID
	}
	settings := cleanConfigValues(in.Settings)
	accountCfg := cleanConfigValues(in.AccountConfig)
	baseURL := strings.TrimSpace(in.BaseURL)
	if manifest.EndpointMode == driver.EndpointFixed {
		baseURL = ""
	}
	probed, latencyMS, msg, discovered, err := a.verifyDraftCredentials(
		r.Context(), drv, manifest, manifest.ID, region, baseURL, settings, accountCfg, in.ProbeModels,
	)
	if err != nil {
		return err
	}
	if discovered == nil {
		discovered = []driver.DiscoveredModel{}
	}
	return httpx.JSON(w, 200, map[string]any{
		"ok":                true,
		"probed":            probed,
		"latency_ms":        latencyMS,
		"message":           msg,
		"discovered_models": discovered,
	})
}

func (a *App) handleSetupProvider(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var in struct {
		ID                    string         `json:"id"`
		DriverID              string         `json:"driver_id"`
		Name                  string         `json:"name"`
		Region                string         `json:"region"`
		BaseURL               string         `json:"base_url"`
		Settings              map[string]any `json:"settings"`
		AccountName           string         `json:"account_name"`
		AccountConfig         map[string]any `json:"account_config"`
		SkipVerify            bool           `json:"skip_verify"`
		AutoEnableRecommended *bool          `json:"auto_enable_recommended"`
		SelectedModels        []struct {
			ModelID     string `json:"model_id"`
			Operation   string `json:"operation"`
			DisplayName string `json:"display_name"`
		} `json:"selected_models"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" || len(id) > 64 || strings.ContainsAny(id, "/\\?# ") {
		return httpx.Invalid("供应商 ID 长度为 1 至 64 字符，且不能包含 / \\ ? # 或空白字符")
	}
	driverID := strings.TrimSpace(in.DriverID)
	if driverID == "" {
		driverID = id
	}
	drv, ok := a.Registry.Get(driverID)
	if !ok {
		return httpx.Invalid("未知驱动或插件: " + driverID)
	}
	if _, err := a.Store.GetProvider(ctx, id); err == nil {
		return httpx.Fail(409, "DUPLICATE_PROVIDER", "供应商 ID 已存在: "+id)
	}
	if _, reserved := a.Registry.Get(id); reserved && id != driverID {
		return httpx.Invalid("供应商 ID 已被内置标识占用")
	}
	manifest := drv.Manifest()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if manifest.Category == "compat" {
			name = id
		} else {
			name = manifest.Name
		}
	}
	region := strings.TrimSpace(in.Region)
	if region == "" && len(manifest.Regions) > 0 {
		region = manifest.Regions[0].ID
	}
	baseURL := strings.TrimSpace(in.BaseURL)
	if manifest.EndpointMode == driver.EndpointFixed {
		baseURL = ""
	}
	settings := cleanConfigValues(in.Settings)
	accountCfg := cleanConfigValues(in.AccountConfig)

	if err := validateFields(manifest, "provider", settings); err != nil {
		return err
	}
	if manifest.EndpointMode == driver.EndpointRequired && baseURL == "" {
		return httpx.Invalid("请填写服务 Base URL")
	}

	var (
		probed    bool
		latencyMS int
		verifyMsg string
	)
	if !in.SkipVerify {
		var verr error
		probed, latencyMS, verifyMsg, _, verr = a.verifyDraftCredentials(
			ctx, drv, manifest, id, region, baseURL, settings, accountCfg, false,
		)
		if verr != nil {
			return verr
		}
	} else {
		if len(accountCfg) > 0 {
			if err := validateFields(manifest, "account", accountCfg); err != nil {
				return err
			}
		}
		verifyMsg = "已跳过在线验证并保存配置"
	}

	prov := store.Provider{
		ID:       id,
		DriverID: driverID,
		Name:     name,
		Enabled:  true,
		Region:   region,
		BaseURL:  baseURL,
		Settings: settings,
	}
	if err := a.Store.UpsertProvider(ctx, prov); err != nil {
		return err
	}

	var tempSlot *runtime.AccountSlot
	accountCreated := false
	if len(accountCfg) > 0 {
		acctName := strings.TrimSpace(in.AccountName)
		if acctName == "" {
			acctName = "主账号"
		}
		raw, err := json.Marshal(accountCfg)
		if err != nil {
			return err
		}
		acct := store.Account{
			ID:         secure.Random("acct_"),
			ProviderID: id,
			AccountSettings: store.AccountSettings{
				Name:     acctName,
				Priority: 1,
				Enabled:  true,
			},
			Fingerprint: secretFingerprint(string(raw)),
		}
		acct.SecretCiphertext = a.Keys.Seal(acct.ID, string(raw))
		if err := a.Store.AddAccount(ctx, acct); err != nil {
			return err
		}
		tempSlot = &runtime.AccountSlot{ID: acct.ID, Fingerprint: acct.Fingerprint, Values: accountCfg}
		accountCreated = true
	}

	autoEnable := false
	if in.AutoEnableRecommended != nil {
		autoEnable = *in.AutoEnableRecommended
	}
	resolvedCfg := runtime.BuildResolvedConfig(id, region, baseURL, settings, tempSlot)
	authChecker, hasAuthChecker := drv.(driver.AuthChecker)
	modelAuthOK := func(modelID string) bool {
		if !accountCreated && !manifest.OptionalAuth {
			return false
		}
		if !hasAuthChecker {
			return true
		}
		return authChecker.CheckModelAuth(resolvedCfg, modelID) == nil
	}

	enabledModels := make([]map[string]any, 0)
	if len(in.SelectedModels) > 0 {
		for _, sel := range in.SelectedModels {
			mid := strings.TrimSpace(sel.ModelID)
			if mid == "" {
				continue
			}
			op := strings.TrimSpace(sel.Operation)
			if op != "tts" && op != "asr" {
				op = "tts"
			}
			disp := strings.TrimSpace(sel.DisplayName)
			if disp == "" {
				disp = mid
			}
			mc := store.ModelConfig{
				ProviderID:    id,
				ModelID:       mid,
				IsCustom:      true,
				Operation:     op,
				DisplayName:   disp,
				PublicID:      id + "/" + sanitizeModelSlug(mid),
				Enabled:       true,
				VoicePolicy:   "all",
				EnabledVoices: []string{},
				CustomVoices:  []store.CustomVoice{},
				Spec:          defaultCustomSpec(op),
			}
			if err := a.Store.UpsertModelConfig(ctx, mc); err != nil {
				continue
			}
			enabledModels = append(enabledModels, map[string]any{
				"model_id":      mc.ModelID,
				"public_id":     mc.PublicID,
				"display_name":  mc.DisplayName,
				"operation":     mc.Operation,
				"default_voice": mc.DefaultVoice,
			})
		}
	} else if autoEnable && len(manifest.StaticModels) > 0 && (accountCreated || manifest.OptionalAuth) {
		var picked []driver.ModelSpec
		for _, m := range manifest.StaticModels {
			if !m.Recommended || m.Status == "retired" || !driver.ModelSupportsRegion(m, region) {
				continue
			}
			if modelAuthOK(m.ID) {
				picked = append(picked, m)
			}
		}
		// Fallback: if no recommended models match the chosen auth/region, enable up to 1 active TTS + 1 active ASR.
		if len(picked) == 0 {
			hasTTS, hasASR := false, false
			for _, m := range manifest.StaticModels {
				if m.Status == "retired" || m.Status == "deprecated" || !driver.ModelSupportsRegion(m, region) || !modelAuthOK(m.ID) {
					continue
				}
				if m.Operation == "tts" && !hasTTS {
					picked = append(picked, m)
					hasTTS = true
				} else if m.Operation == "asr" && !hasASR {
					picked = append(picked, m)
					hasASR = true
				}
				if hasTTS && hasASR {
					break
				}
			}
		}

		for _, m := range picked {
			defaultVoice := ""
			if m.Operation == "tts" {
				voices := a.Catalog.Voices(manifest.ID, m.ID)
				if len(voices) == 0 && manifest.Capabilities.DynamicVoices && manifest.Category != "compat" && !in.SkipVerify {
					if liveVoices, verr := drv.ListVoices(ctx, resolvedCfg, m.ID); verr == nil && len(liveVoices) > 0 {
						a.Runtime.CacheVoices(id, m.ID, liveVoices)
						voices = liveVoices
					}
				}
				if len(voices) > 0 {
					defaultVoice = voices[0].ID
				}
			}
			mc := store.ModelConfig{
				ProviderID:    id,
				ModelID:       m.ID,
				IsCustom:      false,
				Operation:     m.Operation,
				DisplayName:   m.DisplayName,
				PublicID:      id + "/" + sanitizeModelSlug(m.ID),
				Enabled:       true,
				DefaultVoice:  defaultVoice,
				VoicePolicy:   "all",
				EnabledVoices: []string{},
				CustomVoices:  []store.CustomVoice{},
			}
			if err := a.Store.UpsertModelConfig(ctx, mc); err != nil {
				continue
			}
			enabledModels = append(enabledModels, map[string]any{
				"model_id":      mc.ModelID,
				"public_id":     mc.PublicID,
				"display_name":  mc.DisplayName,
				"operation":     mc.Operation,
				"default_voice": mc.DefaultVoice,
			})
		}
	}

	if err := a.Runtime.Rebuild(ctx); err != nil {
		return err
	}
	a.audit(ctx, adminUser(ctx), "setup_provider", "provider", id, map[string]any{
		"driver":         driverID,
		"region":         region,
		"account_added":  accountCreated,
		"enabled_models": len(enabledModels),
	})
	return httpx.JSON(w, 201, map[string]any{
		"provider":       prov,
		"verified":       !in.SkipVerify,
		"probed":         probed,
		"latency_ms":     latencyMS,
		"verify_message": verifyMsg,
		"account_added":  accountCreated,
		"enabled_models": enabledModels,
	})
}

func (a *App) handleDeleteAccount(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	keyID := chi.URLParam(r, "account_id")
	if err := a.Store.DeleteAccount(ctx, providerID, keyID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	a.rebuildRuntime(ctx)
	a.audit(ctx, adminUser(ctx), "delete_account", "provider", providerID, map[string]any{"account_id": keyID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
