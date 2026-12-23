package runtime

import (
	"slices"
	"strings"
	"time"
)

const (
	ScopeTTS         = "tts"
	ScopeASR         = "asr"
	ScopeVoiceClone  = "voice:clone"
	ScopeVoiceDesign = "voice:design"
)

var DefaultScopes = []string{ScopeTTS, ScopeASR}

func IsValidScope(s string) bool {
	switch s {
	case ScopeTTS, ScopeASR, ScopeVoiceClone, ScopeVoiceDesign:
		return true
	default:
		return false
	}
}

type AuthKey struct {
	MaxConcurrent     int
	MaxVoices         int
	ID                string
	Name              string
	Scopes            []string
	AllowedModels     []string
	RPMLimit          int
	DailyCharLimit    int
	DailyAudioMSLimit int
	ExpiresAt         *time.Time
}

func (k *AuthKey) HasScope(scope string) bool {
	if k == nil {
		return true
	}
	return slices.Contains(k.Scopes, scope)
}

func (k *AuthKey) HasAnyScope(scopes ...string) bool {
	if k == nil {
		return true
	}
	for _, s := range scopes {
		if slices.Contains(k.Scopes, s) {
			return true
		}
	}
	return false
}

// AllowsSpeechModel reports whether this API key has the required capability scope to invoke /v1/audio/speech on m.
// Stateless inline clone/design models require voice:clone / voice:design rather than generic tts.
func (k *AuthKey) AllowsSpeechModel(m *ResolvedModel) bool {
	if k == nil || m == nil {
		return true
	}
	vc := m.Spec.VoiceCapabilities
	if vc != nil && !vc.SupportsPreset() {
		if vc.Clone == "inline" && !k.HasScope(ScopeVoiceClone) {
			return false
		}
		if vc.Design == "inline" && !k.HasScope(ScopeVoiceDesign) {
			return false
		}
		if vc.Clone == "inline" || vc.Design == "inline" {
			return true
		}
	}
	return k.HasScope(ScopeTTS)
}

func (k *AuthKey) allowsRouteSpeech(rt *ResolvedRoute) bool {
	if len(rt.Targets) == 0 {
		return false
	}
	for _, t := range rt.Targets {
		if !k.AllowsSpeechModel(t.Model) {
			return false
		}
	}
	for _, rule := range rt.Rules {
		if !k.AllowsSpeechModel(rule.Target.Model) {
			return false
		}
	}
	return true
}

func (k *AuthKey) AllowsSpeechTarget(snap *Snapshot, target string) bool {
	if k == nil {
		return true
	}
	if snap != nil {
		if rm, ok := snap.Models[target]; ok {
			return k.AllowsSpeechModel(rm)
		}
		if rt, ok := snap.Routes[target]; ok && len(rt.Targets) > 0 {
			return k.allowsRouteSpeech(rt)
		}
	}
	return k.HasScope(ScopeTTS)
}

func (k *AuthKey) AllowsModelDiscovery(m *ResolvedModel) bool {
	if k == nil {
		return true
	}
	if !k.AllowsModel(m) {
		return false
	}
	if m.Operation == "asr" {
		return k.HasScope(ScopeASR)
	}
	vc := m.Spec.VoiceCapabilities
	if vc == nil || vc.SupportsPreset() {
		if k.HasScope(ScopeTTS) {
			return true
		}
	}
	if vc != nil {
		if vc.Clone != "" && k.HasScope(ScopeVoiceClone) {
			return true
		}
		if vc.Design != "" && k.HasScope(ScopeVoiceDesign) {
			return true
		}
	}
	return false
}

func (k *AuthKey) AllowsRouteDiscovery(rt *ResolvedRoute) bool {
	if k == nil {
		return true
	}
	if !k.AllowsRoute(rt.ID) {
		return false
	}
	if rt.Type == "asr" {
		return k.HasScope(ScopeASR)
	}
	return k.allowsRouteSpeech(rt)
}

func (k *AuthKey) Allows(model string) bool {
	providerID := ""
	if idx := strings.IndexByte(model, '/'); idx > 0 {
		providerID = model[:idx]
	}
	return k.allows(model, providerID, providerID != "")
}

func (k *AuthKey) AllowsModel(m *ResolvedModel) bool {
	if m == nil {
		return false
	}
	return k.allows(m.PublicID, m.ProviderID, true)
}

func (k *AuthKey) AllowsRoute(routeID string) bool {
	return k.allows(routeID, "", false)
}

func (k *AuthKey) AllowsTarget(snap *Snapshot, target string) bool {
	if snap != nil {
		if rm, ok := snap.Models[target]; ok {
			return k.AllowsModel(rm)
		}
		if _, ok := snap.Routes[target]; ok {
			return k.AllowsRoute(target)
		}
	}
	return k.Allows(target)
}

func (k *AuthKey) allows(target, providerID string, isProviderModel bool) bool {
	if len(k.AllowedModels) == 0 {
		return true
	}
	for _, raw := range k.AllowedModels {
		rule := strings.TrimSpace(raw)
		if rule == "" {
			continue
		}
		if rule == "*" || rule == target {
			return true
		}
		if isProviderModel && providerID != "" && strings.HasSuffix(rule, "/*") {
			prefix := strings.TrimSuffix(rule, "/*")
			if prefix != "" && prefix == providerID {
				return true
			}
		}
	}
	return false
}
