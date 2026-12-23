package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/secure"
	"dolphin/internal/store"
)

type AccountSlot struct {
	MaxConcurrent, RPMLimit int
	ID                      string
	Fingerprint             string
	Priority                int
	Values                  map[string]any
}

type ResolvedVoice struct {
	driver.VoiceSpec
	IsDefault bool `json:"is_default"`
}

type ResolvedModel struct {
	PublicID      string
	ProviderID    string
	ProviderName  string
	DriverID      string
	Driver        driver.Driver
	ModelID       string
	DisplayName   string
	Operation     string
	Spec          driver.ModelSpec
	Region       string
	BaseURL      string // explicit custom override from provider config
	Settings     map[string]any
	Accounts      []AccountSlot
	OptionalAuth  bool
	DefaultVoice  string
	VoicePolicy   string
	Voices        []ResolvedVoice
	VoiceByID     map[string]*ResolvedVoice
}

type ResolvedRouteTarget struct {
	Model     *ResolvedModel
	AccountID string
	VoiceID   string
	Weight    int
}

func (t ResolvedRouteTarget) Ref() string {
	if t.Model == nil {
		return ""
	}
	return t.Model.ProviderID + "/" + t.Model.ModelID
}

type ResolvedRouteRule struct {
	Name   string
	Match  store.RouteRuleMatch
	Action string // prefer | only
	Target ResolvedRouteTarget
}

type ResolvedRoute struct {
	ID                 string
	Type               string // asr | tts
	Description        string
	Strategy           string // failover | weight | lowest_ttfa
	PinnedTarget       string
	OnUnsupportedParam string // ignore | error
	Targets            []ResolvedRouteTarget
	Rules              []ResolvedRouteRule
}

type Snapshot struct {
	Version          int64
	BuiltAt          time.Time
	Models           map[string]*ResolvedModel
	ModelList        []*ResolvedModel
	Routes           map[string]*ResolvedRoute
	RouteList        []*ResolvedRoute
	APIKeys          map[string]*AuthKey // keyed by key_hash
	KnownDrivers     map[string]bool
	VoicesByProvider map[string][]store.ManagedVoice
}

type Manager struct {
	db       *store.Store
	keys     *secure.Keys
	registry *driver.Registry
	catalog  *driver.CatalogStore

	current   atomic.Pointer[Snapshot]
	version   atomic.Int64
	rebuildMu sync.Mutex

	voiceMu    sync.RWMutex
	voiceCache map[string][]driver.VoiceSpec // key: providerID + "\x00" + modelID

	modelMu    sync.RWMutex
	modelCache map[string][]driver.ModelSpec // key: providerID
}

func NewManager(db *store.Store, keys *secure.Keys, reg *driver.Registry, cat *driver.CatalogStore) *Manager {
	m := &Manager{
		db:         db,
		keys:       keys,
		registry:   reg,
		catalog:    cat,
		voiceCache: map[string][]driver.VoiceSpec{},
		modelCache: map[string][]driver.ModelSpec{},
	}
	m.current.Store(&Snapshot{
		Models:           map[string]*ResolvedModel{},
		Routes:           map[string]*ResolvedRoute{},
		APIKeys:          map[string]*AuthKey{},
		KnownDrivers:     reg.KnownIDs(),
		VoicesByProvider: map[string][]store.ManagedVoice{},
	})
	return m
}

func (m *Manager) Current() *Snapshot {
	return m.current.Load()
}

func (m *Manager) CacheVoices(providerID, modelID string, voices []driver.VoiceSpec) {
	cp := make([]driver.VoiceSpec, len(voices))
	copy(cp, voices)
	m.voiceMu.Lock()
	m.voiceCache[providerID+"\x00"+modelID] = cp
	m.voiceMu.Unlock()
}

func (m *Manager) CachedVoices(providerID, modelID string) ([]driver.VoiceSpec, bool) {
	m.voiceMu.RLock()
	v, ok := m.voiceCache[providerID+"\x00"+modelID]
	m.voiceMu.RUnlock()
	if !ok {
		return nil, false
	}
	cp := make([]driver.VoiceSpec, len(v))
	copy(cp, v)
	return cp, true
}

func (m *Manager) CacheModels(providerID string, models []driver.ModelSpec) {
	cp := make([]driver.ModelSpec, len(models))
	copy(cp, models)
	m.modelMu.Lock()
	m.modelCache[providerID] = cp
	m.modelMu.Unlock()
}

func (m *Manager) CachedModels(providerID string) ([]driver.ModelSpec, bool) {
	m.modelMu.RLock()
	v, ok := m.modelCache[providerID]
	m.modelMu.RUnlock()
	if !ok {
		return nil, false
	}
	cp := make([]driver.ModelSpec, len(v))
	copy(cp, v)
	return cp, true
}

func (m *Manager) DeleteModelCache(providerID string) {
	m.modelMu.Lock()
	delete(m.modelCache, providerID)
	m.modelMu.Unlock()
}

// ClearCatalogModelCache drops cached model lists only for static catalog-backed drivers,
// preserving dynamically discovered models from openai_compat or remote plugins.
func (m *Manager) ClearCatalogModelCache(ctx context.Context) {
	providers, err := m.db.ListProviders(ctx)
	if err != nil {
		return
	}
	m.modelMu.Lock()
	for _, p := range providers {
		drv, ok := m.registry.Get(p.DriverID)
		if !ok {
			continue
		}
		man := drv.Manifest()
		if man.Capabilities.DynamicModels || man.Category == "plugin" {
			continue
		}
		delete(m.modelCache, p.ID)
	}
	m.modelMu.Unlock()
}

func (m *Manager) AccountConfig(k store.Account) (map[string]any, error) {
	plain, err := m.keys.Open(k.ID, k.SecretCiphertext)
	if err != nil {
		return nil, err
	}
	var values map[string]any
	err = json.Unmarshal([]byte(plain), &values)
	return values, err
}

func (m *Manager) ResolveAccounts(pkeys []store.Account) ([]AccountSlot, error) {
	slots := make([]AccountSlot, 0, len(pkeys))
	for _, k := range pkeys {
		if !k.Enabled {
			continue
		}
		secMap, err := m.AccountConfig(k)
		if err != nil {
			return nil, err
		}
		slots = append(slots, AccountSlot{
			ID:            k.ID,
			Fingerprint:   k.Fingerprint,
			Priority:      k.Priority,
			MaxConcurrent: k.MaxConcurrent,
			RPMLimit:      k.RPMLimit,
			Values:        secMap,
		})
	}
	return slots, nil
}

// Rebuild atomically compiles the entire DB + Driver Manifest + Catalog state into an immutable Snapshot (<1ms).
func (m *Manager) Rebuild(ctx context.Context) error {
	m.rebuildMu.Lock()
	defer m.rebuildMu.Unlock()
	data, err := m.db.LoadSnapshotData(ctx)
	if err != nil {
		return err
	}
	knownDrivers := m.registry.KnownIDs()
	keysByProvider := map[string][]store.Account{}
	for _, k := range data.Accounts {
		keysByProvider[k.ProviderID] = append(keysByProvider[k.ProviderID], k)
	}
	providersByID := map[string]store.Provider{}
	for _, p := range data.Providers {
		providersByID[p.ID] = p
	}
	voicesByProvider := map[string][]store.ManagedVoice{}
	for _, v := range data.Voices {
		voicesByProvider[v.ProviderID] = append(voicesByProvider[v.ProviderID], v)
	}

	modelsMap := map[string]*ResolvedModel{}
	modelsByPair := map[string]*ResolvedModel{}
	var modelList []*ResolvedModel

	for _, mc := range data.Models {
		if !mc.Enabled {
			continue
		}
		p, ok := providersByID[mc.ProviderID]
		if !ok || !p.Enabled {
			continue
		}
		drv, ok := m.registry.Get(p.DriverID)
		if !ok {
			continue
		}
		manifest := drv.Manifest()
		slots, err := m.ResolveAccounts(keysByProvider[p.ID])
		if err != nil {
			return err
		}
		if len(slots) == 0 && (!manifest.OptionalAuth || len(keysByProvider[p.ID]) > 0) {
			continue
		}

		spec := m.ResolveModelSpec(p.ID, drv, manifest, mc)
		if !driver.ModelSupportsRegion(spec, p.Region) {
			continue
		}
		displayName := mc.DisplayName
		if displayName == "" {
			displayName = spec.DisplayName
		}
		if displayName == "" {
			displayName = mc.ModelID
		}

		resolved := &ResolvedModel{
			PublicID:     mc.PublicID,
			ProviderID:   p.ID,
			ProviderName: p.Name,
			DriverID:     p.DriverID,
			Driver:       drv,
			ModelID:      mc.ModelID,
			DisplayName:  displayName,
			Operation:    mc.Operation,
			Spec:         spec,
			Region:       p.Region,
			BaseURL:      strings.TrimSpace(p.BaseURL),
			Settings:     maps.Clone(p.Settings),
			Accounts:      slots,
			OptionalAuth:  manifest.OptionalAuth,
			DefaultVoice:  mc.DefaultVoice,
			VoicePolicy:   mc.VoicePolicy,
			VoiceByID:     map[string]*ResolvedVoice{},
		}

		if checker, ok := drv.(driver.AuthChecker); ok && len(slots) > 0 {
			resolved.Accounts = slices.DeleteFunc(slots, func(acct AccountSlot) bool {
				return checker.CheckModelAuth(resolved.ConfigForAccount(&acct), mc.ModelID) != nil
			})
			if len(resolved.Accounts) == 0 {
				continue
			}
		}
		if mc.Operation == "tts" {
			allVoices := m.availableVoicesWithManaged(ctx, drv, p, mc, voicesByProvider[p.ID])
			enabledSet := make(map[string]bool, len(mc.EnabledVoices))
			for _, id := range mc.EnabledVoices {
				enabledSet[id] = true
			}
			for _, v := range allVoices {
				if mc.VoicePolicy == "all" || enabledSet[v.ID] || v.Managed {
					rv := ResolvedVoice{VoiceSpec: v, IsDefault: v.ID == mc.DefaultVoice}
					resolved.Voices = append(resolved.Voices, rv)
				}
			}
			// Auto-pick default voice if unset or disabled
			if resolved.DefaultVoice != "" {
				found := false
				for i := range resolved.Voices {
					if resolved.Voices[i].ID == resolved.DefaultVoice {
						resolved.Voices[i].IsDefault = true
						found = true
						break
					}
				}
				if !found {
					resolved.DefaultVoice = ""
				}
			}
			if resolved.DefaultVoice == "" && len(resolved.Voices) > 0 {
				resolved.DefaultVoice = resolved.Voices[0].ID
				resolved.Voices[0].IsDefault = true
			}
			for i := range resolved.Voices {
				v := resolved.Voices[i]
				resolved.VoiceByID[v.ID] = &resolved.Voices[i]
			}
		}

		modelsMap[resolved.PublicID] = resolved
		modelsByPair[p.ID+"\x00"+mc.ModelID] = resolved
		modelList = append(modelList, resolved)
	}
	sort.Slice(modelList, func(i, j int) bool { return modelList[i].PublicID < modelList[j].PublicID })

	routesMap := map[string]*ResolvedRoute{}
	var routeList []*ResolvedRoute
	for _, r := range data.Routes {
		if !r.Enabled {
			continue
		}
		strategy := r.Strategy
		if strategy == "" {
			strategy = "failover"
		}
		rr := &ResolvedRoute{
			ID:                 r.ID,
			Type:               r.Type,
			Description:        r.Description,
			Strategy:           strategy,
			PinnedTarget:       strings.TrimSpace(r.PinnedTarget),
			OnUnsupportedParam: r.OnUnsupportedParam,
		}
		for _, t := range r.Targets {
			if rm, ok := modelsByPair[t.ProviderID+"\x00"+t.ModelID]; ok && rm.Operation == r.Type {
				w := t.Weight
				if w <= 0 {
					w = 1
				}
				rr.Targets = append(rr.Targets, ResolvedRouteTarget{
					Model:     rm,
					AccountID: strings.TrimSpace(t.AccountID),
					VoiceID:   strings.TrimSpace(t.VoiceID),
					Weight:    w,
				})
			}
		}
		for _, rule := range r.Rules {
			rm, ok := modelsByPair[rule.Target.ProviderID+"\x00"+rule.Target.ModelID]
			if !ok || rm.Operation != r.Type {
				continue
			}
			action := strings.ToLower(strings.TrimSpace(rule.Action))
			if action != "only" {
				action = "prefer"
			}
			w := rule.Target.Weight
			if w <= 0 {
				w = 1
			}
			rr.Rules = append(rr.Rules, ResolvedRouteRule{
				Name:   strings.TrimSpace(rule.Name),
				Match:  rule.Match,
				Action: action,
				Target: ResolvedRouteTarget{
					Model:     rm,
					AccountID: strings.TrimSpace(rule.Target.AccountID),
					VoiceID:   strings.TrimSpace(rule.Target.VoiceID),
					Weight:    w,
				},
			})
		}
		if len(rr.Targets) > 0 {
			routesMap[rr.ID] = rr
			routeList = append(routeList, rr)
		}
	}
	sort.Slice(routeList, func(i, j int) bool { return routeList[i].ID < routeList[j].ID })

	apiKeys := map[string]*AuthKey{}
	now := time.Now().UTC()
	for _, k := range data.APIKeys {
		if k.Status != "active" {
			continue
		}
		if k.ExpiresAt != nil && now.After(*k.ExpiresAt) {
			continue
		}
		scopes := slices.Clone(k.Scopes)
		if len(scopes) == 0 {
			scopes = slices.Clone(DefaultScopes)
		}
		apiKeys[k.KeyHash] = &AuthKey{
			ID:                k.ID,
			Name:              k.Name,
			Scopes:            scopes,
			AllowedModels:     slices.Clone(k.AllowedModels),
			MaxVoices:         k.MaxVoices,
			RPMLimit:          k.RPMLimit,
			MaxConcurrent:     k.MaxConcurrent,
			DailyCharLimit:    k.DailyCharLimit,
			DailyAudioMSLimit: k.DailyAudioMSLimit,
			ExpiresAt:         k.ExpiresAt,
		}
	}

	next := &Snapshot{
		Version:          m.version.Add(1),
		BuiltAt:          now,
		Models:           modelsMap,
		ModelList:        modelList,
		Routes:           routesMap,
		RouteList:        routeList,
		APIKeys:          apiKeys,
		KnownDrivers:     knownDrivers,
		VoicesByProvider: voicesByProvider,
	}
	m.current.Store(next)
	return nil
}

func convertParamSpec(p store.ParamSpecOverride) driver.ParamSpec {
	out := driver.ParamSpec{
		Type:        p.Type,
		Label:       p.Label,
		Description: p.Description,
		Placeholder: p.Placeholder,
		Min:         p.Min,
		Max:         p.Max,
		Enum:        slices.Clone(p.Enum),
		Default:     p.Default,
	}
	if p.Items != nil {
		cp := convertParamSpec(*p.Items)
		out.Items = &cp
	}
	if len(p.Properties) > 0 {
		out.Properties = make(map[string]driver.ParamSpec, len(p.Properties))
		for k, v := range p.Properties {
			out.Properties[k] = convertParamSpec(v)
		}
	}
	return out
}

func applySpecOverride(spec driver.ModelSpec, ov *store.ModelSpecOverride) driver.ModelSpec {
	if ov == nil {
		return spec
	}
	if ov.Description != "" {
		spec.Description = ov.Description
	}
	if len(ov.Modes) > 0 {
		spec.Modes = slices.Clone(ov.Modes)
	}
	if len(ov.InputFormats) > 0 {
		spec.InputFormats = slices.Clone(ov.InputFormats)
	}
	if ov.Languages != nil {
		spec.Languages = slices.Clone(ov.Languages)
	}
	if ov.Audio != nil {
		if ov.Audio.Formats != nil {
			spec.Audio.Formats = slices.Clone(ov.Audio.Formats)
		}
		if ov.Audio.SampleRates != nil {
			spec.Audio.SampleRates = slices.Clone(ov.Audio.SampleRates)
		}
		if ov.Audio.Channels != nil {
			spec.Audio.Channels = slices.Clone(ov.Audio.Channels)
		}
		if ov.Audio.Default != nil {
			if ov.Audio.Default.Format != "" {
				spec.Audio.Default.Format = ov.Audio.Default.Format
			}
			if ov.Audio.Default.SampleRate > 0 {
				spec.Audio.Default.SampleRate = ov.Audio.Default.SampleRate
			}
			if ov.Audio.Default.Channels > 0 {
				spec.Audio.Default.Channels = ov.Audio.Default.Channels
			}
		}
	}
	if ov.Params != nil {
		spec.Params = make(map[string]driver.ParamSpec, len(ov.Params))
		for k, v := range ov.Params {
			spec.Params[k] = convertParamSpec(v)
		}
	}
	if ov.ExtraParams != nil {
		spec.ExtraParams = make(map[string]driver.ParamSpec, len(ov.ExtraParams))
		for k, v := range ov.ExtraParams {
			spec.ExtraParams[k] = convertParamSpec(v)
		}
	}
	if ov.AllowUnknownExtra != nil {
		spec.AllowUnknownExtra = *ov.AllowUnknownExtra
	}
	if ov.VoiceCapabilities != nil {
		vc := &driver.VoiceCapabilities{
			Clone:         ov.VoiceCapabilities.Clone,
			Design:        ov.VoiceCapabilities.Design,
			VoiceIDMode:   ov.VoiceCapabilities.VoiceIDMode,
			CloneFormats:  slices.Clone(ov.VoiceCapabilities.CloneFormats),
			MaxCloneBytes: ov.VoiceCapabilities.MaxCloneBytes,
		}
		if ov.VoiceCapabilities.Preset != nil {
			b := *ov.VoiceCapabilities.Preset
			vc.Preset = &b
		}
		spec.VoiceCapabilities = vc
	}
	return spec
}

func (m *Manager) ResolveModelSpec(providerID string, drv driver.Driver, manifest driver.Manifest, mc store.ModelConfig) driver.ModelSpec {
	var spec driver.ModelSpec
	var found bool
	if s, ok := m.catalog.Model(manifest.ID, mc.ModelID); ok {
		spec, found = s, true
	} else if cached, ok := m.CachedModels(providerID); ok {
		for _, s := range cached {
			if s.ID == mc.ModelID {
				spec, found = s, true
				break
			}
		}
	}
	if !found {
		for _, s := range manifest.StaticModels {
			if s.ID == mc.ModelID {
				spec, found = s, true
				break
			}
		}
	}
	if !found && manifest.Category == "builtin" {
		// Custom model on an official vendor: inherit sibling protocol envelope while clearing deprecated/model-specific fields.
		for _, s := range manifest.StaticModels {
			if s.Operation == mc.Operation {
				spec = s
				spec.ID = mc.ModelID
				spec.DisplayName = mc.DisplayName
				if spec.DisplayName == "" {
					spec.DisplayName = mc.ModelID
				}
				spec.Description = ""
				spec.Status = ""
				spec.SunsetAt = ""
				spec.ReplacedBy = ""
				spec.AllowUnknownExtra = true
				found = true
				break
			}
		}
	}
	if !found {
		spec = driver.ModelSpec{
			ID:                mc.ModelID,
			DisplayName:       mc.DisplayName,
			Operation:         mc.Operation,
			Languages:         []string{"zh", "en"},
			AllowUnknownExtra: true,
		}
		if spec.DisplayName == "" {
			spec.DisplayName = mc.ModelID
		}
		if mc.Operation == "tts" {
			minSpeed, maxSpeed := 0.25, 4.0
			spec.Modes = []string{"sync", "stream"}
			spec.InputFormats = []string{"text"}
			spec.Audio = driver.AudioSpec{
				Formats: []string{"mp3", "wav", "pcm", "opus", "flac", "aac"},
				Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
			}
			spec.Params = map[string]driver.ParamSpec{
				"speed": {Type: "number", Label: "语速", Min: &minSpeed, Max: &maxSpeed, Default: 1.0},
			}
		} else {
			spec.Modes = []string{"file"}
			spec.Audio = driver.AudioSpec{
				Formats: []string{"wav", "mp3", "m4a", "opus", "flac", "ogg", "webm"},
				Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1},
			}
			spec.Params = map[string]driver.ParamSpec{
				"language":   {Type: "string", Label: "识别语言"},
				"prompt":     {Type: "string", Label: "提示词"},
				"timestamps": {Type: "string", Label: "时间戳粒度", Enum: []any{"none", "segment", "word"}},
			}
		}
	}
	return applySpecOverride(spec, mc.Spec)
}

// AvailableVoices returns the union of cached live voices (or catalog/static voices), managed voices, and user custom voices.
func (m *Manager) AvailableVoices(drv driver.Driver, p store.Provider, mc store.ModelConfig) []driver.VoiceSpec {
	snap := m.Current()
	var managed []store.ManagedVoice
	if snap != nil && snap.VoicesByProvider != nil {
		managed = snap.VoicesByProvider[p.ID]
	}
	return m.availableVoicesWithManaged(context.Background(), drv, p, mc, managed)
}

func (m *Manager) availableVoicesWithManaged(ctx context.Context, drv driver.Driver, p store.Provider, mc store.ModelConfig, managed []store.ManagedVoice) []driver.VoiceSpec {
	var base []driver.VoiceSpec
	if cached, ok := m.CachedVoices(p.ID, mc.ModelID); ok && len(cached) > 0 {
		base = cached
	} else if catVoices := m.catalog.Voices(p.DriverID, mc.ModelID); len(catVoices) > 0 {
		base = catVoices
	} else if !drv.Manifest().Capabilities.DynamicVoices {
		if v, err := drv.ListVoices(ctx, driver.ResolvedConfig{ProviderID: p.ID, Region: p.Region, BaseURL: strings.TrimSpace(p.BaseURL), Values: p.Settings}, mc.ModelID); err == nil {
			base = v
		}
	}
	seen := make(map[string]bool, len(base)+len(managed)+len(mc.CustomVoices))
	out := make([]driver.VoiceSpec, 0, len(base)+len(managed)+len(mc.CustomVoices))
	// Managed voices (created via clone/design) come first so they win deduplication and carry exact AccountID/Status/Creator metadata.
	for _, mv := range managed {
		if mv.VoiceID == "" || mv.Status == "failed" {
			continue
		}
		if mv.ModelID != "" && mv.ModelID != mc.ModelID {
			continue
		}
		if seen[mv.VoiceID] {
			continue
		}
		langs := mv.Languages
		if len(langs) == 0 {
			langs = []string{"zh", "en"}
		}
		cat := "cloned"
		tag := "复刻音色"
		if mv.Source == "design" {
			cat = "designed"
			tag = "设计音色"
		}
		name := mv.Name
		if name == "" {
			name = mv.VoiceID
		}
		seen[mv.VoiceID] = true
		out = append(out, driver.VoiceSpec{
			ID:              mv.VoiceID,
			Name:            name,
			AccountID:       mv.AccountID,
			Languages:       langs,
			Category:        cat,
			Status:          mv.Status,
			Prompt:          mv.Prompt,
			Managed:         true,
			CreatorAPIKeyID: mv.CreatorAPIKeyID,
			Tags:            []string{tag},
			PreviewURL:      mv.PreviewURL,
		})
	}
	for _, v := range base {
		if v.ID == "" || seen[v.ID] {
			continue
		}
		if len(v.Languages) == 0 {
			v.Languages = []string{"zh", "en"}
		}
		seen[v.ID] = true
		out = append(out, v)
	}
	for _, cv := range mc.CustomVoices {
		if cv.ID == "" || seen[cv.ID] {
			continue
		}
		langs := cv.Languages
		if len(langs) == 0 {
			langs = []string{"zh", "en"}
		}
		cat := cv.Category
		if cat == "" {
			cat = "custom"
		}
		seen[cv.ID] = true
		out = append(out, driver.VoiceSpec{
			ID:         cv.ID,
			Name:       cv.Name,
			AccountID:  cv.AccountID,
			Languages:  langs,
			Gender:     cv.Gender,
			Category:   cat,
			Tags:       cv.Tags,
			PreviewURL: cv.PreviewURL,
		})
	}
	return out
}

// BuildResolvedConfig merges provider-level settings with an optional account slot's credentials.
func BuildResolvedConfig(providerID, region, baseURL string, settings map[string]any, slot *AccountSlot) driver.ResolvedConfig {
	vals := make(map[string]any, len(settings)+4)
	for k, v := range settings {
		vals[k] = v
	}
	cfg := driver.ResolvedConfig{
		ProviderID: providerID,
		Region:     region,
		BaseURL:    strings.TrimSpace(baseURL),
		Values:     vals,
	}
	if slot != nil {
		cfg.AccountID = slot.ID
		cfg.Fingerprint = slot.Fingerprint
		for k, v := range slot.Values {
			vals[k] = v
		}
	}
	return cfg
}

func (rm *ResolvedModel) ConfigForAccount(slot *AccountSlot) driver.ResolvedConfig {
	return BuildResolvedConfig(rm.ProviderID, rm.Region, rm.BaseURL, rm.Settings, slot)
}
