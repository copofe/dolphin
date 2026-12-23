package builtin

import (
	"slices"
	"testing"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

// TestAllBuiltinCatalogContracts enforces cross-layer architectural invariants across EVERY
// built-in driver and EVERY model in catalog/*.yaml so catalog/driver drift fails immediately in CI.
func TestAllBuiltinCatalogContracts(t *testing.T) {
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatalf("NewCatalogStore: %v", err)
	}
	tr := upstream.NewTransport()
	reg := driver.NewRegistry()
	RegisterAll(reg, tr, upstream.NewTokenManager(), cat)

	multiAuthDrivers := map[string]bool{
		"volcengine": true,
		"baidu":      true,
		"huawei":     true,
		"tencent":    true,
	}
	multiProtocolDrivers := map[string]bool{
		"baidu":      true,
		"tencent":    true,
		"volcengine": true,
		"mimo":       true,
	}

	validTTSModes := map[string]bool{"sync": true, "stream": true, "duplex": true}
	validASRModes := map[string]bool{"file": true, "realtime": true}

	for _, drv := range reg.List() {
		m := drv.Manifest()
		if m.ID == "" || m.Name == "" {
			t.Fatalf("driver manifest missing ID or Name: %+v", m)
		}
		switch m.EndpointMode {
		case driver.EndpointFixed, driver.EndpointOptional, driver.EndpointRequired:
		default:
			t.Errorf("driver %s has invalid EndpointMode %q", m.ID, m.EndpointMode)
		}
		regionIDs := make(map[string]bool, len(m.Regions))
		for _, r := range m.Regions {
			regionIDs[r.ID] = true
		}
		if m.Category == "builtin" && len(m.StaticModels) == 0 {
			t.Errorf("builtin driver %s has zero StaticModels", m.ID)
			continue
		}
		if multiAuthDrivers[m.ID] {
			if _, ok := drv.(driver.AuthChecker); !ok {
				t.Errorf("multi-auth driver %s must implement driver.AuthChecker", m.ID)
			}
		}

		var anyStreamTTS, anyDuplexTTS, anyRealtimeASR bool
		for _, spec := range m.StaticModels {
			prefix := m.ID + "/" + spec.ID
			if spec.Operation != "tts" && spec.Operation != "asr" {
				t.Errorf("%s: invalid operation %q", prefix, spec.Operation)
			}
			if len(spec.Modes) == 0 {
				t.Errorf("%s: modes must not be empty", prefix)
			}
			if multiAuthDrivers[m.ID] && len(spec.AuthModes) == 0 {
				t.Errorf("%s: multi-auth driver model must declare auth_modes", prefix)
			}
			if multiProtocolDrivers[m.ID] && spec.Protocol == "" {
				t.Errorf("%s: multi-protocol driver model must declare protocol", prefix)
			}
			for _, reg := range spec.Regions {
				if !regionIDs[reg] {
					t.Errorf("%s: model region %q does not exist in manifest regions", prefix, reg)
				}
			}

			if spec.Operation == "tts" {
				for _, mode := range spec.Modes {
					if !validTTSModes[mode] {
						t.Errorf("%s: invalid TTS mode %q", prefix, mode)
					}
				}
				// TTS capability lattice monotonicity: duplex -> stream -> sync.
				if slices.Contains(spec.Modes, "duplex") {
					anyDuplexTTS = true
					if !slices.Contains(spec.Modes, "stream") || !slices.Contains(spec.Modes, "sync") {
						t.Errorf("%s: duplex TTS model must also declare stream and sync in modes, got %v", prefix, spec.Modes)
					}
				}
				if slices.Contains(spec.Modes, "stream") {
					anyStreamTTS = true
					if !slices.Contains(spec.Modes, "sync") {
						t.Errorf("%s: stream TTS model must also declare sync in modes, got %v", prefix, spec.Modes)
					}
				}
			} else {
				for _, mode := range spec.Modes {
					if !validASRModes[mode] {
						t.Errorf("%s: invalid ASR mode %q", prefix, mode)
					}
					if mode == "realtime" {
						anyRealtimeASR = true
					}
				}
			}

			// AudioSpec invariant: every declared mode must resolve a default format cleanly,
			// and NativeAudioFormats(mode) must produce non-empty valid tuples.
			for _, mode := range spec.Modes {
				resolved, rerr := driver.ResolveAudioFormatForMode(spec, mode, media.Format{})
				if rerr != nil {
					t.Errorf("%s (mode=%s): default ResolveAudioFormatForMode failed: %v", prefix, mode, rerr)
				}
				if resolved.Format == "" {
					t.Errorf("%s (mode=%s): resolved empty format", prefix, mode)
				}
				if native := driver.NativeAudioFormats(spec.Audio, mode); len(native) == 0 {
					t.Errorf("%s (mode=%s): NativeAudioFormats returned empty", prefix, mode)
				}
				// Every declared format in spec.Audio.Formats that allows this mode must resolve cleanly with default sample rate.
				for _, fmtName := range spec.Audio.Formats {
					if rule, ok := spec.Audio.FormatRules[fmtName]; ok && len(rule.Modes) > 0 && !slices.Contains(rule.Modes, mode) {
						// Must be rejected for disallowed mode!
						if _, err := driver.ResolveAudioFormatForMode(spec, mode, media.Format{Format: fmtName}); err == nil {
							t.Errorf("%s (mode=%s): format %q should be rejected by format_rules", prefix, mode, fmtName)
						}
						continue
					}
					if _, err := driver.ResolveAudioFormatForMode(spec, mode, media.Format{Format: fmtName}); err != nil {
						t.Errorf("%s (mode=%s): format %q failed ResolveAudioFormatForMode: %v", prefix, mode, fmtName, err)
					}
				}
			}

			// Verify ALL model default params + extra_params (for both TTS and ASR) pass self-validation.
			if spec.Operation == "tts" {
				baseReq := driver.TTSRequest{Extra: map[string]any{}}
				if ps, ok := spec.Params["speed"]; ok && ps.Default != nil {
					if f, ok := toFloat(ps.Default); ok {
						baseReq.Speed = &f
					}
				}
				if ps, ok := spec.Params["language"]; ok && ps.Default != nil {
					if s, ok := ps.Default.(string); ok {
						baseReq.Language = s
					}
				}
				for k, ps := range spec.ExtraParams {
					if ps.Default != nil {
						baseReq.Extra[k] = ps.Default
					}
				}
				if perr := driver.ValidateTTSParams(prefix, spec, nil, baseReq); perr != nil {
					t.Errorf("%s: default model params/extra_params failed ValidateTTSParams: %v", prefix, perr)
				}
				voices := cat.Voices(m.ID, spec.ID)
				for _, v := range voices {
					if v.ParamOverrides == nil {
						continue
					}
					paramSpecs, extraSpecs := driver.EffectiveParams(spec, &v)
					vReq := driver.TTSRequest{Extra: map[string]any{}}
					if ps, ok := paramSpecs["speed"]; ok && ps.Default != nil {
						if f, ok := toFloat(ps.Default); ok {
							vReq.Speed = &f
						}
					}
					for k, ps := range extraSpecs {
						if ps.Default != nil {
							vReq.Extra[k] = ps.Default
						}
					}
					if len(vReq.Extra) > 0 || vReq.Speed != nil {
						if perr := driver.ValidateTTSParams(prefix, spec, &v, vReq); perr != nil {
							t.Errorf("%s voice=%s: default params/extra_params failed ValidateTTSParams: %v", prefix, v.ID, perr)
						}
					}
				}
			} else {
				asrReq := driver.ASRRequest{Extra: map[string]any{}}
				if ps, ok := spec.Params["language"]; ok && ps.Default != nil {
					if s, ok := ps.Default.(string); ok {
						asrReq.Language = s
					}
				}
				if ps, ok := spec.Params["timestamps"]; ok && ps.Default != nil {
					if s, ok := ps.Default.(string); ok {
						asrReq.Timestamps = s
					}
				}
				for k, ps := range spec.ExtraParams {
					if ps.Default != nil {
						asrReq.Extra[k] = ps.Default
					}
				}
				if perr := driver.ValidateASRParams(prefix, spec, asrReq); perr != nil {
					t.Errorf("%s: default model params/extra_params failed ValidateASRParams: %v", prefix, perr)
				}
			}
		}

		// Driver Manifest.Capabilities must match declared model modes!
		if anyStreamTTS && !m.Capabilities.StreamingTTS {
			t.Errorf("driver %s declares stream TTS models but Capabilities.StreamingTTS=false", m.ID)
		}
		if anyDuplexTTS && !m.Capabilities.DuplexTTS {
			t.Errorf("driver %s declares duplex TTS models but Capabilities.DuplexTTS=false", m.ID)
		}
		if anyRealtimeASR && !m.Capabilities.RealtimeASR {
			t.Errorf("driver %s declares realtime ASR models but Capabilities.RealtimeASR=false", m.ID)
		}
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}
