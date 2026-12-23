package server

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/runtime"
)

type playgroundProviderFacet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type playgroundModelFacet struct {
	ID           string `json:"id"`
	DisplayName  string `json:"display_name"`
	Provider     string `json:"provider"`
	ProviderName string `json:"provider_name"`
}

type playgroundVoiceCatalogFacets struct {
	Providers []playgroundProviderFacet `json:"providers"`
	Models    []playgroundModelFacet    `json:"models"`
}

type playgroundVoiceCatalogItem struct {
	ID               string   `json:"id"`
	DisplayName      string   `json:"display_name"`
	Model            string   `json:"model"`
	ModelID          string   `json:"model_id"`
	ModelDisplayName string   `json:"model_display_name"`
	Provider         string   `json:"provider"`
	ProviderName     string   `json:"provider_name"`
	Driver           string   `json:"driver"`
	Modes            []string `json:"modes"`
	VoicePolicy      string   `json:"voice_policy"`
	SupportsDuplex   bool     `json:"supports_duplex"`
	SupportsStream   bool     `json:"supports_stream"`
	SupportsSSML     bool     `json:"supports_ssml"`
	SupportsEmotion  bool     `json:"supports_emotion"`
	Languages        []string `json:"languages"`
	Gender           string   `json:"gender"`
	Category         string   `json:"category"`
	Status           string   `json:"status"`
	Tags             []string `json:"tags"`
	IsDefault        bool     `json:"is_default"`
	Managed          bool     `json:"managed,omitempty"`
	Prompt           string   `json:"prompt,omitempty"`
	PreviewURL       string   `json:"preview_url,omitempty"`
}

type playgroundVoiceCatalogResponse struct {
	SnapshotVersion int64                        `json:"snapshot_version"`
	Total           int                          `json:"total"`
	Offset          int                          `json:"offset"`
	Limit           int                          `json:"limit"`
	HasMore         bool                         `json:"has_more"`
	NextOffset      int                          `json:"next_offset"`
	Facets          playgroundVoiceCatalogFacets `json:"facets"`
	Data            []playgroundVoiceCatalogItem `json:"data"`
}

type voiceCapabilityTarget struct {
	ID                string                    `json:"id"`
	ModelID           string                    `json:"model_id"`
	DisplayName       string                    `json:"display_name"`
	Provider          string                    `json:"provider"`
	ProviderName      string                    `json:"provider_name"`
	Driver            string                    `json:"driver"`
	Enabled           bool                      `json:"enabled"`
	Recommended       bool                      `json:"recommended"`
	VoiceCapabilities *driver.VoiceCapabilities `json:"voice_capabilities"`
}

type voiceCapabilitiesResponse struct {
	Clone  []voiceCapabilityTarget `json:"clone"`
	Design []voiceCapabilityTarget `json:"design"`
}

func normalizeVoiceGender(g string) string {
	low := strings.ToLower(strings.TrimSpace(g))
	switch {
	case low == "":
		return ""
	case strings.Contains(low, "female") || strings.Contains(low, "女") || low == "f":
		return "female"
	case strings.Contains(low, "male") || strings.Contains(low, "男") || low == "m":
		return "male"
	case strings.Contains(low, "neutral") || strings.Contains(low, "中性"):
		return "neutral"
	default:
		return low
	}
}

func voiceMatchesLang(langs []string, filter string) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	if f == "" {
		return true
	}
	for _, l := range langs {
		low := strings.ToLower(strings.TrimSpace(l))
		switch f {
		case "zh":
			if strings.HasPrefix(low, "zh") || strings.Contains(low, "中文") || strings.Contains(low, "普通话") {
				return true
			}
		case "en":
			if strings.HasPrefix(low, "en") || strings.Contains(low, "英") {
				return true
			}
		case "ja":
			if strings.HasPrefix(low, "ja") || strings.Contains(low, "日") {
				return true
			}
		case "ko":
			if strings.HasPrefix(low, "ko") || strings.Contains(low, "韩") {
				return true
			}
		default:
			if strings.Contains(low, f) {
				return true
			}
		}
	}
	return false
}

func voiceMatchesSearch(rm *runtime.ResolvedModel, v *runtime.ResolvedVoice, q string) bool {
	if strings.Contains(strings.ToLower(v.Name), q) ||
		strings.Contains(strings.ToLower(v.ID), q) ||
		strings.Contains(strings.ToLower(rm.ProviderName), q) ||
		strings.Contains(strings.ToLower(rm.DisplayName), q) ||
		strings.Contains(strings.ToLower(rm.PublicID), q) {
		return true
	}
	for _, t := range v.Tags {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	for _, l := range v.Languages {
		if strings.Contains(strings.ToLower(l), q) {
			return true
		}
	}
	return false
}

func (a *App) handlePlaygroundVoicesCatalog(w http.ResponseWriter, r *http.Request) error {
	snap := a.Runtime.Current()
	q := r.URL.Query()
	filterProvider := strings.TrimSpace(q.Get("provider"))
	filterModel := strings.TrimSpace(q.Get("model"))
	filterLang := strings.TrimSpace(q.Get("lang"))
	filterGender := normalizeVoiceGender(q.Get("gender"))
	filterCapability := strings.ToLower(strings.TrimSpace(q.Get("capability")))
	filterQuery := strings.ToLower(strings.TrimSpace(q.Get("q")))

	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = min(n, 200)
		}
	}

	seenProviders := map[string]bool{}
	seenModels := map[string]bool{}
	providerFacets := make([]playgroundProviderFacet, 0, 8)
	modelFacets := make([]playgroundModelFacet, 0, 16)

	// Collect lightweight match references first so only the requested page slice allocates response items.
	type matchedVoiceRef struct {
		rm              *runtime.ResolvedModel
		voice           *runtime.ResolvedVoice
		hasDuplex       bool
		hasStream       bool
		hasSSML         bool
		supportsEmotion bool
	}
	matched := make([]matchedVoiceRef, 0, 128)

	for _, rm := range snap.ModelList {
		if rm.Operation != "tts" {
			continue
		}
		if len(rm.Voices) > 0 {
			if !seenProviders[rm.ProviderID] {
				seenProviders[rm.ProviderID] = true
				providerFacets = append(providerFacets, playgroundProviderFacet{
					ID:   rm.ProviderID,
					Name: rm.ProviderName,
				})
			}
			if !seenModels[rm.PublicID] {
				seenModels[rm.PublicID] = true
				modelFacets = append(modelFacets, playgroundModelFacet{
					ID:           rm.PublicID,
					DisplayName:  rm.DisplayName,
					Provider:     rm.ProviderID,
					ProviderName: rm.ProviderName,
				})
			}
		}
		if filterProvider != "" && rm.ProviderID != filterProvider {
			continue
		}
		if filterModel != "" && rm.PublicID != filterModel {
			continue
		}
		hasDuplex := slices.Contains(rm.Spec.Modes, "duplex")
		hasStream := slices.Contains(rm.Spec.Modes, "stream")
		hasSSML := slices.Contains(rm.Spec.InputFormats, "ssml")
		hasEmotion := false
		if _, ok := rm.Spec.Params["instructions"]; ok {
			hasEmotion = true
		} else if _, ok := rm.Spec.ExtraParams["emotion"]; ok {
			hasEmotion = true
		}

		for i := range rm.Voices {
			v := &rm.Voices[i]
			supportsEmotion := hasEmotion || (v.ParamOverrides != nil && (v.ParamOverrides.ExtraParams["emotion"].Type != "" || v.ParamOverrides.Params["instructions"].Type != ""))
			isCustom := v.Managed || v.Category == "cloned" || v.Category == "designed" || v.Category == "custom"

			if filterGender != "" && normalizeVoiceGender(v.Gender) != filterGender {
				continue
			}
			if filterLang != "" && !voiceMatchesLang(v.Languages, filterLang) {
				continue
			}
			switch filterCapability {
			case "duplex":
				if !hasDuplex {
					continue
				}
			case "emotion":
				if !supportsEmotion {
					continue
				}
			case "custom":
				if !isCustom {
					continue
				}
			case "preset":
				if isCustom {
					continue
				}
			}
			if filterQuery != "" && !voiceMatchesSearch(rm, v, filterQuery) {
				continue
			}

			matched = append(matched, matchedVoiceRef{
				rm:              rm,
				voice:           v,
				hasDuplex:       hasDuplex,
				hasStream:       hasStream,
				hasSSML:         hasSSML,
				supportsEmotion: supportsEmotion,
			})
		}
	}

	total := len(matched)
	var window []matchedVoiceRef
	if offset < total {
		if limit > 0 {
			window = matched[offset:min(offset+limit, total)]
		} else {
			window = matched[offset:]
		}
	}

	page := make([]playgroundVoiceCatalogItem, 0, len(window))
	for _, m := range window {
		status := m.voice.Status
		if status == "" {
			status = "ready"
		}
		page = append(page, playgroundVoiceCatalogItem{
			ID:               m.voice.ID,
			DisplayName:      m.voice.Name,
			Model:            m.rm.PublicID,
			ModelID:          m.rm.ModelID,
			ModelDisplayName: m.rm.DisplayName,
			Provider:         m.rm.ProviderID,
			ProviderName:     m.rm.ProviderName,
			Driver:           m.rm.DriverID,
			Modes:            m.rm.Spec.Modes,
			VoicePolicy:      m.rm.VoicePolicy,
			SupportsDuplex:   m.hasDuplex,
			SupportsStream:   m.hasStream,
			SupportsSSML:     m.hasSSML,
			SupportsEmotion:  m.supportsEmotion,
			Languages:        m.voice.Languages,
			Gender:           m.voice.Gender,
			Category:         m.voice.Category,
			Status:           status,
			Tags:             m.voice.Tags,
			IsDefault:        m.voice.ID == m.rm.DefaultVoice,
			Managed:          m.voice.Managed,
			Prompt:           m.voice.Prompt,
			PreviewURL:       m.voice.PreviewURL,
		})
	}

	nextOffset := min(offset+len(page), total)
	return httpx.JSON(w, 200, playgroundVoiceCatalogResponse{
		SnapshotVersion: snap.Version,
		Total:           total,
		Offset:          offset,
		Limit:           limit,
		HasMore:         nextOffset < total,
		NextOffset:      nextOffset,
		Facets: playgroundVoiceCatalogFacets{
			Providers: providerFacets,
			Models:    modelFacets,
		},
		Data: page,
	})
}

func (a *App) handlePlaygroundVoiceCapabilities(w http.ResponseWriter, _ *http.Request) error {
	snap := a.Runtime.Current()
	cloneTargets := make([]voiceCapabilityTarget, 0)
	designTargets := make([]voiceCapabilityTarget, 0)

	for _, rm := range snap.ModelList {
		if rm.Operation != "tts" || rm.Spec.Status == "retired" || rm.Spec.VoiceCapabilities == nil {
			continue
		}
		entry := voiceCapabilityTarget{
			ID:                rm.PublicID,
			ModelID:           rm.ModelID,
			DisplayName:       rm.DisplayName,
			Provider:          rm.ProviderID,
			ProviderName:      rm.ProviderName,
			Driver:            rm.DriverID,
			Enabled:           true,
			Recommended:       rm.Spec.Recommended,
			VoiceCapabilities: rm.Spec.VoiceCapabilities,
		}
		if rm.Spec.VoiceCapabilities.Clone == "asset" {
			cloneTargets = append(cloneTargets, entry)
		}
		if rm.Spec.VoiceCapabilities.Design == "asset" {
			designTargets = append(designTargets, entry)
		}
	}
	return httpx.JSON(w, 200, voiceCapabilitiesResponse{
		Clone:  cloneTargets,
		Design: designTargets,
	})
}
