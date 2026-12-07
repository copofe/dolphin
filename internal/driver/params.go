package driver

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"voice-gateway/internal/media"
)

type ParamError struct {
	Field   string
	Message string
}

func (e *ParamError) Error() string { return e.Message }

// MergeExtra performs 3-level merge: driverDefaults < modelDefaults < requestExtra.
// When requestExtra is namespaced by driver IDs (e.g. {"minimax": {...}, "aliyun": {...}}),
// only the slice matching driverID is extracted so cross-vendor fallback never leaks vendor params.
func MergeExtra(modelDefaults, requestExtra map[string]any, driverID string, knownDrivers map[string]bool, isFallbackAlias bool) map[string]any {
	out := map[string]any{}
	deepMerge(out, modelDefaults)

	scoped := extractScopedExtra(requestExtra, driverID, knownDrivers, isFallbackAlias)
	deepMerge(out, scoped)
	return out
}

func extractScopedExtra(extra map[string]any, driverID string, knownDrivers map[string]bool, isFallbackAlias bool) map[string]any {
	if len(extra) == 0 {
		return nil
	}
	// 1. Explicit namespace for current driver
	if sub, ok := extra[driverID]; ok {
		if m, ok := sub.(map[string]any); ok {
			return m
		}
	}
	// 2. Check if all top-level keys are known driver namespaces
	allNamespaces := len(knownDrivers) > 0
	for k, v := range extra {
		if _, isMap := v.(map[string]any); !isMap || !knownDrivers[k] {
			allNamespaces = false
			break
		}
	}
	if allNamespaces {
		// Caller used multi-vendor namespaces, just omitted current fallback driver -> safely drop.
		return nil
	}
	// 3. Flat shorthand: pass directly for direct single-provider calls; on cross-vendor fallback aliases, avoid leaking flat vendor params.
	if isFallbackAlias {
		return nil
	}
	return extra
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if vMap, ok := v.(map[string]any); ok {
			if existing, ok := dst[k].(map[string]any); ok {
				cloned := maps.Clone(existing)
				deepMerge(cloned, vMap)
				dst[k] = cloned
				continue
			}
			cloned := map[string]any{}
			deepMerge(cloned, vMap)
			dst[k] = cloned
			continue
		}
		dst[k] = v
	}
}

// EffectiveParams merges model-level params with optional voice-level param overrides.
func EffectiveParams(model ModelSpec, voice *VoiceSpec) (params map[string]ParamSpec, extra map[string]ParamSpec) {
	params = maps.Clone(model.Params)
	if params == nil {
		params = map[string]ParamSpec{}
	}
	extra = maps.Clone(model.ExtraParams)
	if extra == nil {
		extra = map[string]ParamSpec{}
	}
	if voice != nil && voice.ParamOverrides != nil {
		for k, v := range voice.ParamOverrides.Params {
			params[k] = v
		}
		for k, v := range voice.ParamOverrides.ExtraParams {
			extra[k] = v
		}
	}
	return params, extra
}

// ValidateTTSParams checks known core & extra parameters against declared specs,
// producing human-readable 422 errors while still allowing unknown extra fields when AllowUnknownExtra is true.
func ValidateTTSParams(modelPublicID string, model ModelSpec, voice *VoiceSpec, speed *float64, instructions string, extra map[string]any) error {
	params, extraSpecs := EffectiveParams(model, voice)

	if speed != nil {
		if spec, ok := params["speed"]; ok {
			if err := validateValue(modelPublicID, "speed", *speed, spec); err != nil {
				return err
			}
		}
	}
	if instructions != "" {
		if spec, ok := params["instructions"]; ok {
			if err := validateValue(modelPublicID, "instructions", instructions, spec); err != nil {
				return err
			}
		}
	}
	for k, v := range extra {
		spec, known := extraSpecs[k]
		if !known {
			if !model.AllowUnknownExtra {
				return &ParamError{
					Field:   "extra." + k,
					Message: fmt.Sprintf("%s 不支持私有参数 extra.%s", modelPublicID, k),
				}
			}
			continue
		}
		if err := validateValue(modelPublicID, "extra."+k, v, spec); err != nil {
			return err
		}
	}
	return nil
}

// ValidateASRParams validates known ASR extra parameters.
func ValidateASRParams(modelPublicID string, model ModelSpec, extra map[string]any) error {
	for k, v := range extra {
		spec, known := model.ExtraParams[k]
		if !known {
			if !model.AllowUnknownExtra {
				return &ParamError{
					Field:   "extra." + k,
					Message: fmt.Sprintf("%s 不支持私有参数 extra.%s", modelPublicID, k),
				}
			}
			continue
		}
		if err := validateValue(modelPublicID, "extra."+k, v, spec); err != nil {
			return err
		}
	}
	return nil
}

func validateValue(modelID, field string, val any, spec ParamSpec) error {
	if val == nil {
		return nil
	}
	switch spec.Type {
	case "number", "integer":
		f, ok := toFloat(val)
		if !ok {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为数字", modelID, field)}
		}
		if spec.Type == "integer" && math.Trunc(f) != f {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为整数", modelID, field)}
		}
		if spec.Min != nil && f < *spec.Min {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s=%v 低于最小值 %v", modelID, field, val, *spec.Min)}
		}
		if spec.Max != nil && f > *spec.Max {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s=%v 超过最大值 %v", modelID, field, val, *spec.Max)}
		}
	case "string":
		if _, ok := val.(string); !ok {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为字符串", modelID, field)}
		}
	case "boolean":
		if _, ok := val.(bool); !ok {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为布尔值", modelID, field)}
		}
	case "array":
		switch arr := val.(type) {
		case []any:
			if spec.Items != nil {
				for i, item := range arr {
					if err := validateValue(modelID, fmt.Sprintf("%s[%d]", field, i), item, *spec.Items); err != nil {
						return err
					}
				}
			}
		case []string:
			if spec.Items != nil {
				for i, item := range arr {
					if err := validateValue(modelID, fmt.Sprintf("%s[%d]", field, i), item, *spec.Items); err != nil {
						return err
					}
				}
			}
		default:
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为数组", modelID, field)}
		}
		return nil
	case "object":
		obj, ok := val.(map[string]any)
		if !ok {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为对象", modelID, field)}
		}
		if len(spec.Properties) > 0 {
			for subK, subV := range obj {
				if subSpec, known := spec.Properties[subK]; known {
					if err := validateValue(modelID, field+"."+subK, subV, subSpec); err != nil {
						return err
					}
				}
			}
		}
		return nil
	case "json":
		return nil
	}
	if len(spec.Enum) > 0 {
		matched := false
		for _, allowed := range spec.Enum {
			if equalJSONScalar(val, allowed) {
				matched = true
				break
			}
		}
		if !matched {
			opts := make([]string, len(spec.Enum))
			for i, o := range spec.Enum {
				opts[i] = fmt.Sprint(o)
			}
			return &ParamError{
				Field:   field,
				Message: fmt.Sprintf("%s 不支持 %s=%v，可选值：%s", modelID, field, val, strings.Join(opts, ", ")),
			}
		}
	}
	return nil
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func equalJSONScalar(a, b any) bool {
	if fa, ok1 := toFloat(a); ok1 {
		if fb, ok2 := toFloat(b); ok2 {
			return fa == fb
		}
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

// ResolveAudioFormat selects an upstream-compatible format for a model, falling back to the model's default.
func ResolveAudioFormat(model ModelSpec, requested media.Format) (media.Format, bool) {
	f := model.Audio.Default
	if f.Format == "" {
		f = media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}
	}
	if requested.Format != "" {
		if len(model.Audio.Formats) > 0 && !slices.Contains(model.Audio.Formats, requested.Format) {
			return media.Format{}, false
		}
		f.Format = requested.Format
	}
	if requested.SampleRate > 0 {
		if len(model.Audio.SampleRates) > 0 && !slices.Contains(model.Audio.SampleRates, requested.SampleRate) {
			return media.Format{}, false
		}
		f.SampleRate = requested.SampleRate
	}
	if requested.Channels > 0 {
		if len(model.Audio.Channels) > 0 && !slices.Contains(model.Audio.Channels, requested.Channels) {
			return media.Format{}, false
		}
		f.Channels = requested.Channels
	}
	if f.SampleRate == 0 {
		f.SampleRate = 24000
	}
	if f.Channels == 0 {
		f.Channels = 1
	}
	return f, true
}
