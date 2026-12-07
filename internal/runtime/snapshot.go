package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/secure"
	"voice-gateway/internal/store"
)

type KeySlot struct {
	ID          string
	Label       string
	Fingerprint string
	Weight      int
	Priority    int
	Secrets     map[string]any
}

type ResolvedVoice struct {
	driver.VoiceSpec
	IsDefault bool `json:"is_default"`
}

type ResolvedModel struct {
	PublicID     string
	ProviderID   string
	ProviderName string
	DriverID     string
	Driver       driver.Driver
	ModelID      string
	DisplayName  string
	Operation    string
	Spec         driver.ModelSpec
	Region       string
	BaseURL      string
	Settings     map[string]any
	Keys         []KeySlot
	OptionalAuth bool
	DefaultVoice string
	VoicePolicy  string
	Voices       []ResolvedVoice
	VoiceByID    map[string]*ResolvedVoice
	DefaultExtra map[string]any
}

type ResolvedAliasTarget struct {
	Model   *ResolvedModel
	VoiceID string
}

type ResolvedAlias struct {
	ID                 string
	Type               string // asr | tts
	Strategy           string // failover | round_robin | lowest_ttfa
	OnUnsupportedParam string // ignore | error
	Targets            []ResolvedAliasTarget
}

type AuthKey struct {
	ID                string
	Name              string
	OwnerTag          string
	AllowedModels     []string
	RPMLimit          int
	DailyCharLimit    int
	DailyAudioMSLimit int
	ExpiresAt         *time.Time
}

func (k *AuthKey) Allows(model string) bool {
	if len(k.AllowedModels) == 0 {
		return true
	}
	return slices.Contains(k.AllowedModels, model)
}

type Snapshot struct {
	Version      int64
	BuiltAt      time.Time
	Models       map[string]*ResolvedModel
	ModelList    []*ResolvedModel
	Aliases      map[string]*ResolvedAlias
	AliasList    []*ResolvedAlias
	APIKeys      map[string]*AuthKey // keyed by key_hash
	KnownDrivers map[string]bool
}

type Manager struct {
	db       *store.Store
	keys     *secure.Keys
	registry *driver.Registry
	catalog  *driver.CatalogStore

	current atomic.Pointer[Snapshot]
	version atomic.Int64

	voiceMu    sync.RWMutex
	voiceCache map[string][]driver.VoiceSpec // key: providerID + "\x00" + modelID
}

func NewManager(db *store.Store, keys *secure.Keys, reg *driver.Registry, cat *driver.CatalogStore) *Manager {
	m := &Manager{
		db:         db,
		keys:       keys,
		registry:   reg,
		catalog:    cat,
		voiceCache: map[string][]driver.VoiceSpec{},
	}
	m.current.Store(&Snapshot{
		Models:       map[string]*ResolvedModel{},
		Aliases:      map[string]*ResolvedAlias{},
		APIKeys:      map[string]*AuthKey{},
		KnownDrivers: reg.KnownIDs(),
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

func (m *Manager) ResolveProviderConfig(ctx context.Context, p store.Provider, pkeys []store.ProviderKey) ([]KeySlot, error) {
	slots := make([]KeySlot, 0, len(pkeys))
	for _, k := range pkeys {
		if !k.Enabled {
			continue
		}
		plain, err := m.keys.Open(k.ID, k.SecretCiphertext)
		if err != nil {
			continue
		}
		var secMap map[string]any
		if json.Unmarshal([]byte(plain), &secMap) != nil || secMap == nil {
			secMap = map[string]any{"api_key": plain}
		}
		slots = append(slots, KeySlot{
			ID:          k.ID,
			Label:       k.Label,
			Fingerprint: k.Fingerprint,
			Weight:      max(1, k.Weight),
			Priority:    k.Priority,
			Secrets:     secMap,
		})
	}
	return slots, nil
}

// Rebuild atomically compiles the entire DB + Driver Manifest + Catalog state into an immutable Snapshot (<1ms).
func (m *Manager) Rebuild(ctx context.Context) error {
	data, err := m.db.LoadSnapshotData(ctx)
	if err != nil {
		return err
	}
	knownDrivers := m.registry.KnownIDs()
	keysByProvider := map[string][]store.ProviderKey{}
	for _, k := range data.Keys {
		keysByProvider[k.ProviderID] = append(keysByProvider[k.ProviderID], k)
	}
	providersByID := map[string]store.Provider{}
	for _, p := range data.Providers {
		providersByID[p.ID] = p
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
		slots, _ := m.ResolveProviderConfig(ctx, p, keysByProvider[p.ID])
		if !manifest.OptionalAuth && len(slots) == 0 {
			continue
		}

		spec := m.resolveModelSpec(drv, manifest, mc)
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
			BaseURL:      driver.ResolveRegionEndpoint(manifest, p.Region, p.BaseURL, spec.Endpoint),
			Settings:     maps.Clone(p.Settings),
			Keys:         slots,
			OptionalAuth: manifest.OptionalAuth,
			DefaultVoice: mc.DefaultVoice,
			VoicePolicy:  mc.VoicePolicy,
			VoiceByID:    map[string]*ResolvedVoice{},
			DefaultExtra: maps.Clone(mc.DefaultExtra),
		}

		if mc.Operation == "tts" {
			allVoices := m.AvailableVoices(drv, p, mc)
			enabledSet := make(map[string]bool, len(mc.EnabledVoices))
			for _, id := range mc.EnabledVoices {
				enabledSet[id] = true
			}
			for _, v := range allVoices {
				if mc.VoicePolicy == "all" || enabledSet[v.ID] {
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

	aliasesMap := map[string]*ResolvedAlias{}
	var aliasList []*ResolvedAlias
	for _, a := range data.Aliases {
		if !a.Enabled {
			continue
		}
		ra := &ResolvedAlias{
			ID:                 a.ID,
			Type:               a.Type,
			Strategy:           a.Strategy,
			OnUnsupportedParam: a.OnUnsupportedParam,
		}
		for _, t := range a.Targets {
			if rm, ok := modelsByPair[t.ProviderID+"\x00"+t.ModelID]; ok && rm.Operation == a.Type {
				ra.Targets = append(ra.Targets, ResolvedAliasTarget{Model: rm, VoiceID: t.VoiceID})
			}
		}
		if len(ra.Targets) > 0 {
			aliasesMap[ra.ID] = ra
			aliasList = append(aliasList, ra)
		}
	}
	sort.Slice(aliasList, func(i, j int) bool { return aliasList[i].ID < aliasList[j].ID })

	apiKeys := map[string]*AuthKey{}
	now := time.Now().UTC()
	for _, k := range data.APIKeys {
		if k.Status != "active" {
			continue
		}
		if k.ExpiresAt != nil && now.After(*k.ExpiresAt) {
			continue
		}
		apiKeys[k.KeyHash] = &AuthKey{
			ID:                k.ID,
			Name:              k.Name,
			OwnerTag:          k.OwnerTag,
			AllowedModels:     slices.Clone(k.AllowedModels),
			RPMLimit:          k.RPMLimit,
			DailyCharLimit:    k.DailyCharLimit,
			DailyAudioMSLimit: k.DailyAudioMSLimit,
			ExpiresAt:         k.ExpiresAt,
		}
	}

	next := &Snapshot{
		Version:      m.version.Add(1),
		BuiltAt:      now,
		Models:       modelsMap,
		ModelList:    modelList,
		Aliases:      aliasesMap,
		AliasList:    aliasList,
		APIKeys:      apiKeys,
		KnownDrivers: knownDrivers,
	}
	m.current.Store(next)
	return nil
}

func (m *Manager) resolveModelSpec(drv driver.Driver, manifest driver.Manifest, mc store.ModelConfig) driver.ModelSpec {
	if spec, ok := m.catalog.Model(manifest.ID, mc.ModelID); ok {
		return spec
	}
	for _, spec := range manifest.StaticModels {
		if spec.ID == mc.ModelID {
			return spec
		}
	}
	// Custom user-added model: inherit capability envelope from first same-operation model of this driver if available.
	for _, spec := range manifest.StaticModels {
		if spec.Operation == mc.Operation {
			spec.ID = mc.ModelID
			spec.DisplayName = mc.DisplayName
			if spec.DisplayName == "" {
				spec.DisplayName = mc.ModelID
			}
			spec.AllowUnknownExtra = true
			return spec
		}
	}
	def := driver.ModelSpec{
		ID:                mc.ModelID,
		DisplayName:       mc.DisplayName,
		Operation:         mc.Operation,
		Languages:         []string{"zh", "en"},
		AllowUnknownExtra: true,
	}
	if mc.Operation == "tts" {
		def.Modes = []string{"sync", "stream"}
		def.Audio = driver.AudioSpec{Formats: []string{"mp3", "wav", "pcm"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}}
	} else {
		def.Modes = []string{"file"}
		def.Audio = driver.AudioSpec{Formats: []string{"wav", "mp3", "pcm", "m4a", "flac"}, SampleRates: []int{16000}, Channels: []int{1}, Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}}
	}
	return def
}

// AvailableVoices returns the union of cached live voices (or catalog/static voices) plus user custom voices.
func (m *Manager) AvailableVoices(drv driver.Driver, p store.Provider, mc store.ModelConfig) []driver.VoiceSpec {
	var base []driver.VoiceSpec
	if cached, ok := m.CachedVoices(p.ID, mc.ModelID); ok && len(cached) > 0 {
		base = cached
	} else if catVoices := m.catalog.Voices(p.DriverID, mc.ModelID); len(catVoices) > 0 {
		base = catVoices
	} else if !drv.Manifest().Capabilities.DynamicVoices {
		if v, err := drv.ListVoices(context.Background(), driver.ResolvedConfig{ProviderID: p.ID, Region: p.Region, BaseURL: p.BaseURL, Values: p.Settings}, mc.ModelID); err == nil {
			base = v
		}
	}
	seen := make(map[string]bool, len(base)+len(mc.CustomVoices))
	out := make([]driver.VoiceSpec, 0, len(base)+len(mc.CustomVoices))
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
			ID:        cv.ID,
			Name:      cv.Name,
			Languages: langs,
			Gender:    cv.Gender,
			Category:  cat,
			Tags:      cv.Tags,
		})
	}
	return out
}

func (rm *ResolvedModel) ConfigForKey(slot *KeySlot) driver.ResolvedConfig {
	vals := make(map[string]any, len(rm.Settings)+4)
	for k, v := range rm.Settings {
		vals[k] = v
	}
	cfg := driver.ResolvedConfig{
		ProviderID: rm.ProviderID,
		Region:     rm.Region,
		BaseURL:    rm.BaseURL,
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
