package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/store"
)

func (a *App) handleUpsertModelConfig(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, drv, err := a.loadProviderWithDriver(ctx, providerID)
	if err != nil {
		return err
	}
	manifest := drv.Manifest()

	var in struct {
		ModelID       string                   `json:"model_id"`
		IsCustom      *bool                    `json:"is_custom"`
		Operation     string                   `json:"operation"`
		DisplayName   string                   `json:"display_name"`
		PublicID      string                   `json:"public_id"`
		Enabled       *bool                    `json:"enabled"`
		DefaultVoice  *string                  `json:"default_voice"`
		VoicePolicy   string                   `json:"voice_policy"`
		EnabledVoices []string                 `json:"enabled_voices"`
		CustomVoices  []store.CustomVoice      `json:"custom_voices"`
		Spec          *store.ModelSpecOverride `json:"spec"`
		ClearSpec     bool                     `json:"clear_spec"`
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
		defaultPolicy := "selected"
		if preset == nil {
			defaultPolicy = "all"
		}
		mc = store.ModelConfig{
			ProviderID:    providerID,
			ModelID:       in.ModelID,
			IsCustom:      preset == nil,
			PublicID:      providerID + "/" + sanitizeModelSlug(in.ModelID),
			Enabled:       true,
			VoicePolicy:   defaultPolicy,
			EnabledVoices: []string{},
			CustomVoices:  []store.CustomVoice{},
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
		if preset != nil && in.Operation != preset.Operation {
			return httpx.Invalid("预置模型不支持修改 operation（应为 " + preset.Operation + "）")
		}
		mc.Operation = in.Operation
	}
	if mc.Operation != "tts" && mc.Operation != "asr" {
		return httpx.Invalid("operation 必须为 tts 或 asr")
	}
	if in.DisplayName != "" {
		mc.DisplayName = in.DisplayName
	}
	if in.PublicID != "" {
		trimmed := strings.TrimSpace(in.PublicID)
		if trimmed == "" || len(trimmed) > 128 || strings.ContainsAny(trimmed, "\\?# ") {
			return httpx.Invalid("public_id 非法，不能为空白或包含 \\?# 空格")
		}
		mc.PublicID = trimmed
	}
	if in.Enabled != nil {
		mc.Enabled = *in.Enabled
	}
	if in.VoicePolicy != "" {
		if in.VoicePolicy != "all" && in.VoicePolicy != "selected" {
			return httpx.Invalid("voice_policy 仅支持 all 或 selected")
		}
		mc.VoicePolicy = in.VoicePolicy
	}
	if in.EnabledVoices != nil {
		mc.EnabledVoices = in.EnabledVoices
	}
	if in.CustomVoices != nil {
		for i := range in.CustomVoices {
			in.CustomVoices[i].AccountID = strings.TrimSpace(in.CustomVoices[i].AccountID)
			cat := strings.TrimSpace(in.CustomVoices[i].Category)
			switch cat {
			case "", "system", "cloned", "designed", "custom":
				in.CustomVoices[i].Category = cat
			default:
				return httpx.Invalid("音色类型仅支持 cloned、designed 或 system")
			}
			u := strings.TrimSpace(in.CustomVoices[i].PreviewURL)
			lower := strings.ToLower(u)
			if u != "" && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
				return httpx.Invalid("音色试听音频地址必须以 http:// 或 https:// 开头")
			}
			in.CustomVoices[i].PreviewURL = u
		}
		mc.CustomVoices = in.CustomVoices
	}
	if in.ClearSpec {
		mc.Spec = nil
	} else if in.Spec != nil {
		if verr := validateModelSpecOverride(manifest, mc.Operation, in.Spec); verr != nil {
			return verr
		}
		mc.Spec = in.Spec
	}
	if in.DefaultVoice != nil {
		mc.DefaultVoice = *in.DefaultVoice
	}

	// Ensure default_voice stays valid within enabled_voices when policy is selected.
	if mc.Operation == "tts" && mc.VoicePolicy == "selected" {
		if mc.DefaultVoice != "" && !slices.Contains(mc.EnabledVoices, mc.DefaultVoice) {
			mc.DefaultVoice = ""
		}
		if mc.DefaultVoice == "" && len(mc.EnabledVoices) > 0 {
			mc.DefaultVoice = mc.EnabledVoices[0]
		}
	}

	// Prevent public_id collision with model routes.
	if routes, rerr := a.Store.ListRoutes(ctx); rerr == nil {
		for _, rt := range routes {
			if rt.ID == mc.PublicID {
				return httpx.Fail(409, "DUPLICATE_PUBLIC_ID", "对外模型 ID 与现有模型路由冲突: "+mc.PublicID)
			}
		}
	}

	// Enforce region compatibility when enabling a model.
	spec := a.Runtime.ResolveModelSpec(providerID, drv, manifest, mc)
	if mc.Enabled && !driver.ModelSupportsRegion(spec, p.Region) {
		return httpx.Invalid("模型 " + in.ModelID + " 不支持当前区域 " + p.Region)
	}

	// On first-time enabling a TTS model, automatically fetch live voices (e.g. MiniMax) if supported.
	var syncWarning string
	if mc.Enabled && mc.Operation == "tts" && manifest.Capabilities.DynamicVoices && manifest.Category != "compat" {
		if _, cached := a.Runtime.CachedVoices(providerID, mc.ModelID); !cached {
			cfg, err := a.discoveryConfig(r, p, manifest)
			if err != nil {
				return err
			}
			if voices, verr := drv.ListVoices(ctx, cfg, mc.ModelID); verr == nil && len(voices) > 0 {
				a.Runtime.CacheVoices(providerID, mc.ModelID, voices)
			} else if verr != nil && !errors.Is(verr, driver.ErrUnsupported) {
				syncWarning = "实时拉取上游音色失败（已回退内置参考音色，可检查密钥后点击刷新）: " + verr.Error()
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
	a.audit(ctx, adminUser(ctx), "upsert_model", "model", mc.PublicID, map[string]any{"enabled": mc.Enabled, "voice_policy": mc.VoicePolicy, "voices": len(mc.EnabledVoices)})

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
	a.rebuildRuntime(ctx)
	a.audit(ctx, adminUser(ctx), "delete_model", "model", providerID+"/"+modelID, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *App) handleSyncModels(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, drv, err := a.loadProviderWithDriver(ctx, providerID)
	if err != nil {
		return err
	}
	cfg, err := a.discoveryConfig(r, p, drv.Manifest())
	if err != nil {
		return err
	}
	models, err := drv.ListModels(ctx, cfg)
	if err != nil {
		return httpx.Fail(502, "MODEL_SYNC_FAILED", err.Error())
	}
	a.Runtime.CacheModels(providerID, models)
	if err := a.Runtime.Rebuild(ctx); err != nil {
		return err
	}
	return httpx.JSON(w, 200, map[string]any{
		"discovered": len(models),
		"models":     models,
		"data":       models,
	})
}

func (a *App) handleProbeModels(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, drv, err := a.loadProviderWithDriver(ctx, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	manifest := drv.Manifest()
	cfg, err := a.discoveryConfig(r, p, manifest)
	if err != nil {
		return err
	}

	existingConfigs, err := a.Store.ListModelConfigs(ctx, p.ID)
	if err != nil {
		return err
	}
	added := make(map[string]bool, len(existingConfigs))
	for _, mc := range existingConfigs {
		added[mc.ModelID] = true
	}

	var discovered []driver.DiscoveredModel
	if prober, ok := drv.(driver.ModelProber); ok {
		discovered, err = prober.ProbeModels(ctx, cfg)
		if err != nil {
			if errors.Is(err, driver.ErrUnsupported) {
				return httpx.JSON(w, 200, map[string]any{
					"supported": false,
					"message":   "该服务未提供 /models 探测接口，请直接手动添加模型",
					"models":    []any{},
				})
			}
			return httpx.Fail(502, "MODEL_PROBE_FAILED", err.Error())
		}
	} else if manifest.Capabilities.DynamicModels {
		specs, lerr := drv.ListModels(ctx, cfg)
		if lerr != nil {
			if errors.Is(lerr, driver.ErrUnsupported) {
				return httpx.JSON(w, 200, map[string]any{
					"supported": false,
					"message":   "该服务未提供动态模型发现接口，请直接手动添加模型",
					"models":    []any{},
				})
			}
			return httpx.Fail(502, "MODEL_PROBE_FAILED", lerr.Error())
		}
		for _, s := range specs {
			discovered = append(discovered, driver.DiscoveredModel{
				ID:                 s.ID,
				SuggestedOperation: s.Operation,
			})
		}
	} else {
		return httpx.JSON(w, 200, map[string]any{
			"supported": false,
			"message":   "该驱动不支持动态探测上游模型",
			"models":    []any{},
		})
	}

	out := make([]map[string]any, 0, len(discovered))
	for _, item := range discovered {
		out = append(out, map[string]any{
			"id":                  item.ID,
			"suggested_operation": item.SuggestedOperation,
			"owned_by":            item.OwnedBy,
			"already_added":       added[item.ID],
		})
	}
	return httpx.JSON(w, 200, map[string]any{
		"supported": true,
		"models":    out,
	})
}

func (a *App) handleSyncVoices(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	providerID := chi.URLParam(r, "id")
	p, drv, err := a.loadProviderWithDriver(ctx, providerID)
	if err != nil {
		return err
	}
	var in struct {
		ModelID string `json:"model_id"`
	}
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	cfg, err := a.discoveryConfig(r, p, drv.Manifest())
	if err != nil {
		return err
	}
	voices, err := drv.ListVoices(ctx, cfg, in.ModelID)
	if err != nil {
		if errors.Is(err, driver.ErrUnsupported) {
			return httpx.JSON(w, 200, map[string]any{
				"supported":  false,
				"discovered": 0,
				"message":    "该服务未提供音色探测接口，可手动登记常用音色或保持「透传任意音色」模式",
				"voices":     []any{},
			})
		}
		return httpx.Fail(502, "VOICE_SYNC_FAILED", err.Error())
	}
	a.Runtime.CacheVoices(providerID, in.ModelID, voices)
	a.rebuildRuntime(ctx)
	return httpx.JSON(w, 200, map[string]any{"supported": true, "discovered": len(voices), "voices": voices})
}

func validateModelSpecOverride(manifest driver.Manifest, operation string, spec *store.ModelSpecOverride) error {
	if spec == nil {
		return nil
	}
	for _, mode := range spec.Modes {
		if operation == "tts" {
			switch mode {
			case "sync":
			case "stream":
				if !manifest.Capabilities.StreamingTTS {
					return httpx.Invalid("当前驱动不支持 stream 语音合成模式")
				}
			case "duplex":
				if !manifest.Capabilities.DuplexTTS {
					return httpx.Invalid("当前驱动不支持 duplex 双向流语音合成模式")
				}
			default:
				return httpx.Invalid("TTS 不支持调用模式: " + mode)
			}
		} else {
			switch mode {
			case "file":
			case "realtime":
				if !manifest.Capabilities.RealtimeASR {
					return httpx.Invalid("当前驱动不支持 realtime 实时识别模式")
				}
			default:
				return httpx.Invalid("ASR 不支持调用模式: " + mode)
			}
		}
	}
	if spec.Audio != nil {
		for _, sr := range spec.Audio.SampleRates {
			if sr <= 0 {
				return httpx.Invalid("音频采样率必须为正整数")
			}
		}
		for _, ch := range spec.Audio.Channels {
			if ch <= 0 {
				return httpx.Invalid("音频声道数必须为正整数")
			}
		}
		if spec.Audio.Default != nil {
			if spec.Audio.Default.SampleRate < 0 || spec.Audio.Default.Channels < 0 {
				return httpx.Invalid("默认音频采样率与声道数不能为负数")
			}
		}
	}
	validateParamMap := func(scope string, m map[string]store.ParamSpecOverride) error {
		for k, p := range m {
			if strings.TrimSpace(k) == "" {
				return httpx.Invalid(scope + " 中存在空参数名")
			}
			switch p.Type {
			case "string", "number", "integer", "boolean", "array", "object", "json":
			default:
				return httpx.Invalid("参数 " + k + " 类型非法: " + p.Type)
			}
			if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
				return httpx.Invalid("参数 " + k + " 的最小值不能大于最大值")
			}
		}
		return nil
	}
	if err := validateParamMap("params", spec.Params); err != nil {
		return err
	}
	if err := validateParamMap("extra_params", spec.ExtraParams); err != nil {
		return err
	}
	return nil
}
