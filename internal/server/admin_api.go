package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"voice-gateway/internal/config"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/httpx"
	"voice-gateway/internal/media"
	"voice-gateway/internal/runtime"
	"voice-gateway/internal/secure"
	"voice-gateway/internal/store"
)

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
	keys, err := a.Store.ListKeys(ctx, "")
	if err != nil {
		return err
	}
	models, err := a.Store.ListModelConfigs(ctx, "")
	if err != nil {
		return err
	}

	keysByProvider := map[string][]store.ProviderKey{}
	for _, k := range keys {
		keysByProvider[k.ProviderID] = append(keysByProvider[k.ProviderID], k)
	}
	modelsByProvider := map[string][]store.ModelConfig{}
	for _, m := range models {
		modelsByProvider[m.ProviderID] = append(modelsByProvider[m.ProviderID], m)
	}

	snap := a.Runtime.Current()
	items := make([]map[string]any, 0, len(providers))
	for _, p := range providers {
		pkeys := keysByProvider[p.ID]
		activeKeys := 0
		for _, k := range pkeys {
			if k.Enabled {
				activeKeys++
			}
		}
		enabledModels := 0
		enabledVoices := 0
		warningModels := 0
		drv, hasDriver := a.Registry.Get(p.DriverID)
		staticByID := map[string]driver.ModelSpec{}
		if hasDriver {
			for _, sm := range drv.Manifest().StaticModels {
				staticByID[sm.ID] = sm
			}
		}
		for _, mc := range modelsByProvider[p.ID] {
			if mc.Enabled {
				enabledModels++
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
		}
		configured := activeKeys > 0
		if hasDriver && drv.Manifest().OptionalAuth {
			configured = true
		}
		items = append(items, map[string]any{
			"provider":       p,
			"configured":     configured,
			"key_count":      len(pkeys),
			"active_keys":    activeKeys,
			"enabled_models": enabledModels,
			"enabled_voices": enabledVoices,
			"warning_models": warningModels,
			"driver_loaded":  hasDriver,
		})
	}
	return httpx.JSON(w, 200, map[string]any{
		"snapshot_version": snap.Version,
		"data":             items,
	})
}

func (a *App) handleGetProvider(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, id)
	if err != nil {
		// Allow querying an unconfigured built-in driver directly by its driver ID for zero-friction UI!
		if errors.Is(err, store.ErrNotFound) {
			if drv, ok := a.Registry.Get(id); ok {
				return a.renderUnconfiguredDriverDetail(w, drv)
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
	keys, err := a.Store.ListKeys(ctx, p.ID)
	if err != nil {
		return err
	}
	configs, err := a.Store.ListModelConfigs(ctx, p.ID)
	if err != nil {
		return err
	}
	cfgByModel := map[string]store.ModelConfig{}
	for _, mc := range configs {
		cfgByModel[mc.ModelID] = mc
	}

	// Combine catalog/manifest preset models + custom / catalog-removed DB models
	seen := map[string]bool{}
	var modelViews []map[string]any
	addModelView := func(spec driver.ModelSpec, mc *store.ModelConfig, catalogMissing bool) {
		seen[spec.ID] = true
		enabled := mc != nil && mc.Enabled
		publicID := p.ID + "/" + sanitizeModelSlug(spec.ID)
		displayName := spec.DisplayName
		voicePolicy := "selected"
		defaultVoice := ""
		var enabledVoices []string
		var customVoices []store.CustomVoice
		defaultExtra := map[string]any{}
		isCustom := false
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
			defaultExtra = mc.DefaultExtra
			isCustom = mc.IsCustom
		}

		var voiceViews []map[string]any
		if spec.Operation == "tts" {
			fakeMC := store.ModelConfig{ModelID: spec.ID, CustomVoices: customVoices}
			allVoices := a.Runtime.AvailableVoices(drv, p, fakeMC)
			enabledSet := map[string]bool{}
			for _, vid := range enabledVoices {
				enabledSet[vid] = true
			}
			for _, v := range allVoices {
				voiceViews = append(voiceViews, map[string]any{
					"id":              v.ID,
					"name":            v.Name,
					"languages":       v.Languages,
					"gender":          v.Gender,
					"category":        v.Category,
					"tags":            v.Tags,
					"param_overrides": v.ParamOverrides,
					"enabled":         voicePolicy == "all" || enabledSet[v.ID],
					"is_default":      v.ID == defaultVoice,
				})
			}
		}

		status := spec.Status
		if status == "" {
			status = "active"
		}
		modelViews = append(modelViews, map[string]any{
			"model_id":        spec.ID,
			"public_id":       publicID,
			"display_name":    displayName,
			"description":     spec.Description,
			"operation":       spec.Operation,
			"status":          status,
			"sunset_at":       spec.SunsetAt,
			"replaced_by":     spec.ReplacedBy,
			"catalog_missing": catalogMissing,
			"is_custom":       isCustom,
			"enabled":         enabled,
			"modes":           spec.Modes,
			"audio":           spec.Audio,
			"languages":       spec.Languages,
			"input_formats":   spec.InputFormats,
			"max_audio_ms":    spec.MaxAudioMS,
			"params":          spec.Params,
			"extra_params":    spec.ExtraParams,
			"voice_policy":    voicePolicy,
			"default_voice":   defaultVoice,
			"enabled_voices":  enabledVoices,
			"custom_voices":   customVoices,
			"default_extra":   defaultExtra,
			"voices":          voiceViews,
		})
	}

	for _, spec := range manifest.StaticModels {
		if mc, ok := cfgByModel[spec.ID]; ok {
			addModelView(spec, &mc, false)
		} else {
			addModelView(spec, nil, false)
		}
	}
	for _, mc := range configs {
		if seen[mc.ModelID] {
			continue
		}
		catalogMissing := !mc.IsCustom
		spec := driver.ModelSpec{
			ID:                mc.ModelID,
			DisplayName:       mc.DisplayName,
			Operation:         mc.Operation,
			Languages:         []string{"zh", "en"},
			AllowUnknownExtra: true,
		}
		if catalogMissing {
			spec.Status = "retired"
			spec.Description = "已从官方目录移除（可能已下线），建议停用、迁移至替代模型或直接删除。"
		}
		if mc.Operation == "tts" {
			spec.Modes = []string{"sync", "stream"}
			spec.Audio = driver.AudioSpec{Formats: []string{"mp3", "wav", "pcm"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}}
		} else {
			spec.Modes = []string{"file"}
			spec.Audio = driver.AudioSpec{Formats: []string{"wav", "mp3", "pcm", "m4a", "flac"}, SampleRates: []int{16000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}}
		}
		addModelView(spec, &mc, catalogMissing)
	}

	activeKeys := 0
	for _, k := range keys {
		if k.Enabled {
			activeKeys++
		}
	}
	return httpx.JSON(w, 200, map[string]any{
		"configured": activeKeys > 0 || manifest.OptionalAuth,
		"manifest":   manifest,
		"provider":   p,
		"keys":       keys,
		"models":     modelViews,
	})
}

func (a *App) renderUnconfiguredDriverDetail(w http.ResponseWriter, drv driver.Driver) error {
	manifest := drv.Manifest()
	models := make([]map[string]any, 0, len(manifest.StaticModels))
	for _, spec := range manifest.StaticModels {
		var voices []map[string]any
		if spec.Operation == "tts" {
			for _, v := range a.Catalog.Voices(manifest.ID, spec.ID) {
				voices = append(voices, map[string]any{
					"id": v.ID, "name": v.Name, "languages": v.Languages, "gender": v.Gender,
					"category": v.Category, "tags": v.Tags, "param_overrides": v.ParamOverrides,
					"enabled": false, "is_default": false,
				})
			}
		}
		status := spec.Status
		if status == "" {
			status = "active"
		}
		models = append(models, map[string]any{
			"model_id":        spec.ID,
			"public_id":       manifest.ID + "/" + sanitizeModelSlug(spec.ID),
			"display_name":    spec.DisplayName,
			"description":     spec.Description,
			"operation":       spec.Operation,
			"status":          status,
			"sunset_at":       spec.SunsetAt,
			"replaced_by":     spec.ReplacedBy,
			"catalog_missing": false,
			"is_custom":       false,
			"enabled":         false,
			"modes":         spec.Modes,
			"audio":         spec.Audio,
			"languages":     spec.Languages,
			"input_formats": spec.InputFormats,
			"max_audio_ms":  spec.MaxAudioMS,
			"params":        spec.Params,
			"extra_params":  spec.ExtraParams,
			"voice_policy":  "selected",
			"voices":        voices,
		})
	}
	region := ""
	if len(manifest.Regions) > 0 {
		region = manifest.Regions[0].ID
	}
	return httpx.JSON(w, 200, map[string]any{
		"configured": false,
		"manifest":   manifest,
		"provider": store.Provider{
			ID:       manifest.ID,
			DriverID: manifest.ID,
			Name:     manifest.Name,
			Enabled:  true,
			Region:   region,
			BaseURL:  "",
			Settings: map[string]any{},
		},
		"keys":   []store.ProviderKey{},
		"models": models,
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
		Secrets  map[string]any `json:"secrets"` // optional primary secret update in the same single call!
		KeyLabel string         `json:"key_label"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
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

	if err := a.Store.UpsertProvider(ctx, store.Provider{
		ID:       id,
		DriverID: in.DriverID,
		Name:     in.Name,
		Enabled:  enabled,
		Region:   in.Region,
		BaseURL:  strings.TrimSpace(in.BaseURL),
		Settings: in.Settings,
	}); err != nil {
		return err
	}

	// If secrets were supplied, create or replace the primary key cleanly in one round-trip!
	if len(in.Secrets) > 0 {
		cleanSecrets := map[string]any{}
		for k, v := range in.Secrets {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					cleanSecrets[k] = s
				}
			} else if v != nil {
				cleanSecrets[k] = v
			}
		}
		if len(cleanSecrets) > 0 {
			rawBytes, _ := json.Marshal(cleanSecrets)
			fp := secretFingerprint(string(rawBytes))
			existingKeys, _ := a.Store.ListKeys(ctx, id)
			if len(existingKeys) == 0 {
				kid := secure.Random("pkey_")
				sealed := a.Keys.Seal(kid, string(rawBytes))
				label := in.KeyLabel
				if label == "" {
					label = "主密钥"
				}
				if err := a.Store.AddKey(ctx, store.ProviderKey{
					ID: kid, ProviderID: id, Label: label, SecretCiphertext: sealed, Fingerprint: fp, Weight: 100, Priority: 1, Enabled: true,
				}); err != nil {
					return err
				}
			} else {
				// Update the first key slot (merging with existing secrets for partial edits)
				primary := existingKeys[0]
				merged := map[string]any{}
				if oldPlain, err := a.Keys.Open(primary.ID, primary.SecretCiphertext); err == nil {
					_ = json.Unmarshal([]byte(oldPlain), &merged)
				}
				for k, v := range cleanSecrets {
					merged[k] = v
				}
				mergedBytes, _ := json.Marshal(merged)
				primary.SecretCiphertext = a.Keys.Seal(primary.ID, string(mergedBytes))
				primary.Fingerprint = secretFingerprint(string(mergedBytes))
				primary.Enabled = true
				if in.KeyLabel != "" {
					primary.Label = in.KeyLabel
				}
				if err := a.Store.UpdateKey(ctx, primary); err != nil {
					return err
				}
			}
		}
	}

	if err := a.Runtime.Rebuild(ctx); err != nil {
		return err
	}
	_ = a.Store.RecordAudit(ctx, adminUser(ctx), "upsert", "provider", id, map[string]any{"driver": in.DriverID, "region": in.Region})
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
	_ = a.Runtime.Rebuild(ctx)
	_ = a.Store.RecordAudit(ctx, adminUser(ctx), "delete", "provider", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *App) handleTestProvider(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, id)
	if err != nil {
		return httpx.Missing()
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return httpx.Missing()
	}
	keys, _ := a.Store.ListKeys(ctx, id)
	slots, _ := a.Runtime.ResolveProviderConfig(ctx, p, keys)
	if !drv.Manifest().OptionalAuth && len(slots) == 0 {
		return httpx.Invalid("尚未配置有效密钥")
	}
	var slot *runtime.KeySlot
	if len(slots) > 0 {
		slot = &slots[0]
	}
	cfg := buildResolvedConfig(p, drv.Manifest(), "", slot)
	started := time.Now()
	if hc, ok := drv.(driver.HealthChecker); ok {
		if err := hc.HealthCheck(ctx, cfg); err != nil {
			return httpx.Fail(502, "HEALTH_CHECK_FAILED", err.Error())
		}
		return httpx.JSON(w, 200, map[string]any{
			"ok":         true,
			"latency_ms": int(time.Since(started).Milliseconds()),
			"message":    "密钥连通性检测通过",
		})
	}
	return httpx.JSON(w, 200, map[string]any{
		"ok":         true,
		"latency_ms": int(time.Since(started).Milliseconds()),
		"message":    "配置已保存（该厂商无独立探测接口，可通过试听任意音色直接验证）",
	})
}

func (a *App) handleAddProviderKey(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	if _, err := a.Store.GetProvider(ctx, providerID); err != nil {
		return httpx.Missing()
	}
	var in struct {
		Label    string         `json:"label"`
		Secrets  map[string]any `json:"secrets"`
		Weight   int            `json:"weight"`
		Priority int            `json:"priority"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Secrets) == 0 {
		return httpx.Invalid("secrets 不能为空")
	}
	raw, _ := json.Marshal(in.Secrets)
	kid := secure.Random("pkey_")
	k := store.ProviderKey{
		ID:               kid,
		ProviderID:       providerID,
		Label:            in.Label,
		SecretCiphertext: a.Keys.Seal(kid, string(raw)),
		Fingerprint:      secretFingerprint(string(raw)),
		Weight:           max(1, in.Weight),
		Priority:         max(0, in.Priority),
		Enabled:          true,
	}
	if err := a.Store.AddKey(ctx, k); err != nil {
		return err
	}
	_ = a.Runtime.Rebuild(ctx)
	_ = a.Store.RecordAudit(ctx, adminUser(ctx), "add_key", "provider", providerID, map[string]any{"key_id": kid, "label": k.Label})
	return httpx.JSON(w, 201, k)
}

func (a *App) handleUpdateProviderKey(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	keyID := chi.URLParam(r, "key_id")
	keys, err := a.Store.ListKeys(ctx, providerID)
	if err != nil {
		return err
	}
	var current *store.ProviderKey
	for i := range keys {
		if keys[i].ID == keyID {
			current = &keys[i]
			break
		}
	}
	if current == nil {
		return httpx.Missing()
	}
	var in struct {
		Label    *string        `json:"label"`
		Secrets  map[string]any `json:"secrets"`
		Weight   *int           `json:"weight"`
		Priority *int           `json:"priority"`
		Enabled  *bool          `json:"enabled"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	if in.Label != nil {
		current.Label = *in.Label
	}
	if in.Weight != nil && *in.Weight > 0 {
		current.Weight = *in.Weight
	}
	if in.Priority != nil && *in.Priority >= 0 {
		current.Priority = *in.Priority
	}
	if in.Enabled != nil {
		current.Enabled = *in.Enabled
	}
	current.SecretCiphertext = ""
	if len(in.Secrets) > 0 {
		raw, _ := json.Marshal(in.Secrets)
		current.SecretCiphertext = a.Keys.Seal(keyID, string(raw))
		current.Fingerprint = secretFingerprint(string(raw))
	}
	if err := a.Store.UpdateKey(ctx, *current); err != nil {
		return err
	}
	_ = a.Runtime.Rebuild(ctx)
	return httpx.JSON(w, 200, current)
}

func (a *App) handleDeleteProviderKey(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	keyID := chi.URLParam(r, "key_id")
	if err := a.Store.DeleteKey(ctx, providerID, keyID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	_ = a.Runtime.Rebuild(ctx)
	_ = a.Store.RecordAudit(ctx, adminUser(ctx), "delete_key", "provider", providerID, map[string]any{"key_id": keyID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *App) handleUpsertModelConfig(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, providerID)
	if err != nil {
		return httpx.Missing()
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return httpx.Missing()
	}
	manifest := drv.Manifest()

	var in struct {
		ModelID       string              `json:"model_id"`
		IsCustom      *bool               `json:"is_custom"`
		Operation     string              `json:"operation"`
		DisplayName   string              `json:"display_name"`
		PublicID      string              `json:"public_id"`
		Enabled       *bool               `json:"enabled"`
		DefaultVoice  *string             `json:"default_voice"`
		VoicePolicy   string              `json:"voice_policy"`
		EnabledVoices []string            `json:"enabled_voices"`
		CustomVoices  []store.CustomVoice `json:"custom_voices"`
		DefaultExtra  map[string]any      `json:"default_extra"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.ModelID = strings.TrimSpace(in.ModelID)
	if in.ModelID == "" {
		return httpx.Invalid("model_id 为必填项")
	}

	existing, err := a.Store.GetModelConfig(ctx, providerID, in.ModelID)
	exists := err == nil

	var preset *driver.ModelSpec
	for _, m := range manifest.StaticModels {
		if m.ID == in.ModelID {
			cp := m
			preset = &cp
			break
		}
	}

	mc := existing
	if !exists {
		mc = store.ModelConfig{
			ProviderID:    providerID,
			ModelID:       in.ModelID,
			IsCustom:      preset == nil,
			PublicID:      providerID + "/" + sanitizeModelSlug(in.ModelID),
			Enabled:       true,
			VoicePolicy:   "selected",
			EnabledVoices: []string{},
			CustomVoices:  []store.CustomVoice{},
			DefaultExtra:  map[string]any{},
		}
		if preset != nil {
			mc.Operation = preset.Operation
			mc.DisplayName = preset.DisplayName
		}
	}
	if in.IsCustom != nil {
		mc.IsCustom = *in.IsCustom
	}
	if in.Operation != "" {
		mc.Operation = in.Operation
	}
	if mc.Operation != "tts" && mc.Operation != "asr" {
		return httpx.Invalid("operation 必须为 tts 或 asr")
	}
	if in.DisplayName != "" {
		mc.DisplayName = in.DisplayName
	}
	if in.PublicID != "" {
		mc.PublicID = strings.TrimSpace(in.PublicID)
	}
	if in.Enabled != nil {
		mc.Enabled = *in.Enabled
	}
	if in.VoicePolicy == "all" || in.VoicePolicy == "selected" {
		mc.VoicePolicy = in.VoicePolicy
	}
	if in.EnabledVoices != nil {
		mc.EnabledVoices = in.EnabledVoices
	}
	if in.CustomVoices != nil {
		mc.CustomVoices = in.CustomVoices
	}
	if in.DefaultExtra != nil {
		mc.DefaultExtra = in.DefaultExtra
	}
	if in.DefaultVoice != nil {
		mc.DefaultVoice = *in.DefaultVoice
	}

	// On first-time enabling a TTS model, automatically fetch live voices (e.g. MiniMax) if supported!
	var syncWarning string
	if mc.Enabled && mc.Operation == "tts" && manifest.Capabilities.DynamicVoices {
		if _, cached := a.Runtime.CachedVoices(providerID, mc.ModelID); !cached {
			keys, _ := a.Store.ListKeys(ctx, providerID)
			slots, _ := a.Runtime.ResolveProviderConfig(ctx, p, keys)
			var slot *runtime.KeySlot
			if len(slots) > 0 {
				slot = &slots[0]
			}
			if voices, verr := drv.ListVoices(ctx, buildResolvedConfig(p, manifest, "", slot), mc.ModelID); verr == nil && len(voices) > 0 {
				a.Runtime.CacheVoices(providerID, mc.ModelID, voices)
			} else if verr != nil {
				syncWarning = "实时拉取上游音色失败（已回退内置参考音色，可检查密钥后点击刷新）: " + verr.Error()
			}
		}
	}

	// Ensure default_voice stays valid when voices change
	if mc.Operation == "tts" {
		if mc.VoicePolicy == "selected" {
			if mc.DefaultVoice != "" && !slices.Contains(mc.EnabledVoices, mc.DefaultVoice) {
				mc.DefaultVoice = ""
			}
			if mc.DefaultVoice == "" && len(mc.EnabledVoices) > 0 {
				mc.DefaultVoice = mc.EnabledVoices[0]
			}
		}
	}

	if err := a.Store.UpsertModelConfig(ctx, mc); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return httpx.Fail(409, "DUPLICATE_PUBLIC_ID", "对外模型 ID 已被占用: "+mc.PublicID)
		}
		return err
	}
	if err := a.Runtime.Rebuild(ctx); err != nil {
		return err
	}
	_ = a.Store.RecordAudit(ctx, adminUser(ctx), "upsert_model", "model", mc.PublicID, map[string]any{"enabled": mc.Enabled, "voice_policy": mc.VoicePolicy, "voices": len(mc.EnabledVoices)})

	snap := a.Runtime.Current()
	return httpx.JSON(w, 200, map[string]any{
		"model":            mc,
		"snapshot_version": snap.Version,
		"sync_warning":     syncWarning,
	})
}

func (a *App) handleDeleteModelConfig(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	modelID := strings.TrimSpace(r.URL.Query().Get("model_id"))
	if modelID == "" {
		return httpx.Invalid("缺少 model_id 参数")
	}
	if err := a.Store.DeleteModelConfig(ctx, providerID, modelID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	_ = a.Runtime.Rebuild(ctx)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *App) handleSyncModels(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, providerID)
	if err != nil {
		return httpx.Missing()
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return httpx.Missing()
	}
	keys, _ := a.Store.ListKeys(ctx, providerID)
	slots, _ := a.Runtime.ResolveProviderConfig(ctx, p, keys)
	var slot *runtime.KeySlot
	if len(slots) > 0 {
		slot = &slots[0]
	}
	models, err := drv.ListModels(ctx, buildResolvedConfig(p, drv.Manifest(), "", slot))
	if err != nil {
		return httpx.Fail(502, "MODEL_SYNC_FAILED", err.Error())
	}
	return httpx.JSON(w, 200, map[string]any{"data": models})
}

func (a *App) handleSyncVoices(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, providerID)
	if err != nil {
		return httpx.Missing()
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return httpx.Missing()
	}
	var in struct {
		ModelID string `json:"model_id"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	keys, _ := a.Store.ListKeys(ctx, providerID)
	slots, _ := a.Runtime.ResolveProviderConfig(ctx, p, keys)
	var slot *runtime.KeySlot
	if len(slots) > 0 {
		slot = &slots[0]
	}
	voices, err := drv.ListVoices(ctx, buildResolvedConfig(p, drv.Manifest(), "", slot), in.ModelID)
	if err != nil {
		return httpx.Fail(502, "VOICE_SYNC_FAILED", err.Error())
	}
	a.Runtime.CacheVoices(providerID, in.ModelID, voices)
	_ = a.Runtime.Rebuild(ctx)
	return httpx.JSON(w, 200, map[string]any{"discovered": len(voices), "voices": voices})
}

// handlePreviewVoice lets the admin audition ANY voice right inside the vendor page (even before enabling it!).
func (a *App) handlePreviewVoice(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, err := a.Store.GetProvider(ctx, providerID)
	if err != nil {
		return httpx.Missing()
	}
	drv, ok := a.Registry.Get(p.DriverID)
	if !ok {
		return httpx.Missing()
	}
	var in struct {
		ModelID string `json:"model_id"`
		VoiceID string `json:"voice_id"`
		Text    string `json:"text"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	if in.ModelID == "" || in.VoiceID == "" {
		return httpx.Invalid("model_id 和 voice_id 为必填项")
	}
	if strings.TrimSpace(in.Text) == "" {
		in.Text = "你好，这是语音网关的实时音色试听。"
	}
	keys, _ := a.Store.ListKeys(ctx, providerID)
	slots, _ := a.Runtime.ResolveProviderConfig(ctx, p, keys)
	manifest := drv.Manifest()
	if !manifest.OptionalAuth && len(slots) == 0 {
		return httpx.Invalid("请先保存该厂商的密钥再试听")
	}
	audioFmt := media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}
	modelEndpoint := ""
	for _, m := range manifest.StaticModels {
		if m.ID == in.ModelID {
			if m.Audio.Default.Format != "" {
				audioFmt = m.Audio.Default
			}
			modelEndpoint = m.Endpoint
			break
		}
	}
	var defaultExtra map[string]any
	if mc, merr := a.Store.GetModelConfig(ctx, providerID, in.ModelID); merr == nil {
		defaultExtra = mc.DefaultExtra
	}
	var rc io.ReadCloser
	var meta driver.AudioMeta
	var lastErr error
	for _, slot := range a.Scheduler.OrderKeySlots(slots) {
		r, m, serr := drv.Synthesize(ctx, buildResolvedConfig(p, manifest, modelEndpoint, slot), driver.TTSRequest{
			Model: in.ModelID,
			Voice: in.VoiceID,
			Input: in.Text,
			Audio: audioFmt,
			Extra: defaultExtra,
		})
		if serr == nil {
			rc, meta, lastErr = r, m, nil
			break
		}
		lastErr = serr
		var ue *driver.UpstreamError
		if errors.As(serr, &ue) && ue.Status == 429 && slot != nil {
			a.Scheduler.MarkKeyCooldown(slot.ID, ue.RetryAfter)
			continue
		}
		if errors.As(serr, &ue) && ue.IsRetryable() {
			continue
		}
		break
	}
	if lastErr != nil || rc == nil {
		msg := "试听失败"
		if lastErr != nil {
			msg = lastErr.Error()
		}
		return httpx.Fail(502, "PREVIEW_FAILED", msg)
	}
	defer rc.Close()

	raw, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return httpx.Fail(502, "PREVIEW_READ_FAILED", err.Error())
	}
	ct := meta.ContentType
	if meta.Format.Format == "pcm" {
		raw = wrapPCMAsWAV(meta.Format, raw)
		ct = "audio/wav"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write(raw)
	return nil
}

// Zero-prerequisite Admin Playground handlers (bypass business API key requirement using admin cookie)
func (a *App) handleAdminPlaygroundModels(w http.ResponseWriter, r *http.Request) error {
	return a.serveAudioModels(w, r, nil)
}
func (a *App) handleAdminPlaygroundVoices(w http.ResponseWriter, r *http.Request) error {
	return a.serveAudioVoices(w, r, nil)
}
func (a *App) handleAdminPlaygroundSpeech(w http.ResponseWriter, r *http.Request) error {
	return a.serveSpeech(w, r, nil)
}
func (a *App) handleAdminPlaygroundTranscribe(w http.ResponseWriter, r *http.Request) error {
	return a.serveTranscriptions(w, r, nil)
}
func (a *App) handleAdminSpeechStream(w http.ResponseWriter, r *http.Request) error {
	return a.serveSpeechStream(w, r, nil)
}
func (a *App) handleAdminASRStream(w http.ResponseWriter, r *http.Request) error {
	return a.serveASRStream(w, r, nil)
}

// API Keys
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
		OwnerTag          string     `json:"owner_tag"`
		AllowedModels     []string   `json:"allowed_models"`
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
	plain := secure.Random("vg_")
	prefix := plain
	if len(prefix) > 12 {
		prefix = prefix[:12] + "..."
	}
	k := store.APIKey{
		ID:                secure.Random("key_"),
		Name:              in.Name,
		OwnerTag:          strings.TrimSpace(in.OwnerTag),
		KeyHash:           a.Keys.Hash(plain),
		KeyPrefix:         prefix,
		AllowedModels:     in.AllowedModels,
		RPMLimit:          max(0, in.RPMLimit),
		DailyCharLimit:    max(0, in.DailyCharLimit),
		DailyAudioMSLimit: max(0, in.DailyAudioMSLimit),
		Status:            "active",
		ExpiresAt:         in.ExpiresAt,
	}
	if err := a.Store.CreateAPIKey(r.Context(), k); err != nil {
		return err
	}
	_ = a.Runtime.Rebuild(r.Context())
	_ = a.Store.RecordAudit(r.Context(), adminUser(r.Context()), "create", "api_key", k.ID, map[string]any{"name": k.Name})
	return httpx.JSON(w, 201, map[string]any{
		"key":     k,
		"api_key": plain, // returned only once!
	})
}

func (a *App) handleUpdateAPIKey(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "id")
	keys, err := a.Store.ListAPIKeys(r.Context())
	if err != nil {
		return err
	}
	var cur *store.APIKey
	for i := range keys {
		if keys[i].ID == id {
			cur = &keys[i]
			break
		}
	}
	if cur == nil {
		return httpx.Missing()
	}
	var in struct {
		Name              *string  `json:"name"`
		OwnerTag          *string  `json:"owner_tag"`
		AllowedModels     []string `json:"allowed_models"`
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
	if in.OwnerTag != nil {
		cur.OwnerTag = strings.TrimSpace(*in.OwnerTag)
	}
	if in.AllowedModels != nil {
		cur.AllowedModels = in.AllowedModels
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
	if err := a.Store.UpdateAPIKey(r.Context(), id, cur.Name, cur.OwnerTag, cur.AllowedModels, cur.RPMLimit, cur.DailyCharLimit, cur.DailyAudioMSLimit, cur.Status); err != nil {
		return err
	}
	_ = a.Runtime.Rebuild(r.Context())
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
	_ = a.Runtime.Rebuild(r.Context())
	_ = a.Store.RecordAudit(r.Context(), adminUser(r.Context()), "delete", "api_key", id, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Fallback Aliases (optional ASR cross-vendor failover / TTS role fallback)
func (a *App) handleListAliases(w http.ResponseWriter, r *http.Request) error {
	list, err := a.Store.ListFallbackAliases(r.Context())
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, map[string]any{"data": list})
}

func (a *App) handleUpsertAlias(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ID                 string                 `json:"id"`
		Type               string                 `json:"type"`
		Strategy           string                 `json:"strategy"`
		OnUnsupportedParam string                 `json:"on_unsupported_param"`
		Targets            []store.FallbackTarget `json:"targets"`
		Enabled            *bool                  `json:"enabled"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" || (in.Type != "asr" && in.Type != "tts") || len(in.Targets) == 0 {
		return httpx.Invalid("id、type (asr/tts) 和至少 1 个 target 为必填项")
	}
	if in.Strategy == "" {
		in.Strategy = "failover"
	}
	if in.Strategy != "failover" && in.Strategy != "round_robin" && in.Strategy != "lowest_ttfa" {
		return httpx.Invalid("strategy 仅支持 failover / round_robin / lowest_ttfa")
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
	alias := store.FallbackAlias{
		ID:                 in.ID,
		Type:               in.Type,
		Strategy:           in.Strategy,
		OnUnsupportedParam: in.OnUnsupportedParam,
		Targets:            in.Targets,
		Enabled:            enabled,
	}
	if err := a.Store.UpsertFallbackAlias(r.Context(), alias); err != nil {
		return err
	}
	_ = a.Runtime.Rebuild(r.Context())
	_ = a.Store.RecordAudit(r.Context(), adminUser(r.Context()), "upsert", "alias", alias.ID, map[string]any{"type": alias.Type, "targets": len(alias.Targets)})
	return httpx.JSON(w, 200, alias)
}

func (a *App) handleDeleteAlias(w http.ResponseWriter, r *http.Request) error {
	id := strings.TrimPrefix(chi.URLParam(r, "*"), "/")
	if id == "" {
		id = strings.TrimSpace(r.URL.Query().Get("id"))
	}
	if err := a.Store.DeleteFallbackAlias(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Missing()
		}
		return err
	}
	_ = a.Runtime.Rebuild(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Usage, Audit, Catalog & Plugins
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
	logs, err := a.Store.ListAuditLogs(r.Context(), 100)
	if err != nil {
		return err
	}
	return httpx.JSON(w, 200, map[string]any{"data": logs})
}

func (a *App) handleReloadCatalog(w http.ResponseWriter, r *http.Request) error {
	if err := a.Catalog.Reload(); err != nil {
		return httpx.Fail(500, "CATALOG_RELOAD_FAILED", err.Error())
	}
	if err := a.Runtime.Rebuild(r.Context()); err != nil {
		return err
	}
	_ = a.Store.RecordAudit(r.Context(), adminUser(r.Context()), "reload", "catalog", "all", nil)
	return httpx.JSON(w, 200, map[string]any{"ok": true, "snapshot_version": a.Runtime.Current().Version})
}

func (a *App) handleListPlugins(w http.ResponseWriter, _ *http.Request) error {
	var list []PluginInfo
	if a.Plugins != nil {
		list = a.Plugins.List()
	}
	if list == nil {
		list = []PluginInfo{}
	}
	return httpx.JSON(w, 200, map[string]any{"data": list})
}

func (a *App) handleReloadPlugins(w http.ResponseWriter, r *http.Request) error {
	if a.Plugins == nil {
		return httpx.JSON(w, 200, map[string]any{"ok": true, "data": []PluginInfo{}})
	}
	if err := a.Plugins.Reload(r.Context()); err != nil {
		return httpx.Fail(500, "PLUGIN_RELOAD_FAILED", err.Error())
	}
	_ = a.Runtime.Rebuild(r.Context())
	_ = a.Store.RecordAudit(r.Context(), adminUser(r.Context()), "reload", "plugins", "all", nil)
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
	if err := a.Plugins.AddRemote(r.Context(), in); err != nil {
		return httpx.Invalid(err.Error())
	}
	_ = a.Runtime.Rebuild(r.Context())
	_ = a.Store.RecordAudit(r.Context(), adminUser(r.Context()), "add_remote", "plugin", in.ID, map[string]any{"url": in.URL})
	return httpx.JSON(w, 201, map[string]any{"ok": true, "data": a.Plugins.List()})
}

func (a *App) handleRemoveRemotePlugin(w http.ResponseWriter, r *http.Request) error {
	if a.Plugins == nil {
		return httpx.Missing()
	}
	id := chi.URLParam(r, "id")
	if err := a.Plugins.RemoveRemote(r.Context(), id); err != nil {
		return httpx.Missing()
	}
	_ = a.Runtime.Rebuild(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func buildResolvedConfig(p store.Provider, m driver.Manifest, modelEndpoint string, slot *runtime.KeySlot) driver.ResolvedConfig {
	vals := map[string]any{}
	for k, v := range p.Settings {
		vals[k] = v
	}
	cfg := driver.ResolvedConfig{
		ProviderID: p.ID,
		Region:     p.Region,
		BaseURL:    driver.ResolveRegionEndpoint(m, p.Region, p.BaseURL, modelEndpoint),
		Values:     vals,
	}
	if slot != nil {
		cfg.KeyID = slot.ID
		cfg.Fingerprint = slot.Fingerprint
		for k, v := range slot.Secrets {
			vals[k] = v
		}
	}
	return cfg
}

func sanitizeModelSlug(modelID string) string {
	if idx := strings.LastIndex(modelID, "/"); idx >= 0 && idx+1 < len(modelID) {
		return modelID[idx+1:]
	}
	return modelID
}

func wrapPCMAsWAV(f media.Format, pcm []byte) []byte {
	sr := f.SampleRate
	if sr <= 0 {
		sr = 24000
	}
	ch := f.Channels
	if ch <= 0 {
		ch = 1
	}
	hdr := make([]byte, 44+len(pcm))
	copy(hdr[0:4], "RIFF")
	putU32LE(hdr[4:8], uint32(36+len(pcm)))
	copy(hdr[8:16], "WAVEfmt ")
	putU32LE(hdr[16:20], 16)
	putU16LE(hdr[20:22], 1)
	putU16LE(hdr[22:24], uint16(ch))
	putU32LE(hdr[24:28], uint32(sr))
	putU32LE(hdr[28:32], uint32(sr*ch*2))
	putU16LE(hdr[32:34], uint16(ch*2))
	putU16LE(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	putU32LE(hdr[40:44], uint32(len(pcm)))
	copy(hdr[44:], pcm)
	return hdr
}

func putU16LE(b []byte, v uint16) {
	b[0], b[1] = byte(v), byte(v>>8)
}

func putU32LE(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}
