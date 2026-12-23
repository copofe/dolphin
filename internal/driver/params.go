package driver

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"dolphin/internal/media"
)

type ParamError struct {
	Field   string
	Message string
}

func (e *ParamError) Error() string { return e.Message }

// ScopeExtra extracts and deep-clones the request extra map applicable to driverID.
// When requestExtra is namespaced by driver IDs (e.g. {"minimax": {...}, "aliyun": {...}}),
// only the slice matching driverID is extracted so cross-vendor routes never leak vendor params.
func ScopeExtra(requestExtra map[string]any, driverID string, knownDrivers map[string]bool, isRoute bool) map[string]any {
	scoped := extractScopedExtra(requestExtra, driverID, knownDrivers, isRoute)
	if len(scoped) == 0 {
		return map[string]any{}
	}
	return cloneExtraMap(scoped)
}

func extractScopedExtra(extra map[string]any, driverID string, knownDrivers map[string]bool, isRoute bool) map[string]any {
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
	// 3. Flat shorthand: pass directly for direct single-provider calls; on routes, avoid leaking flat vendor params.
	if isRoute {
		return nil
	}
	return extra
}

func cloneExtraMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		if m, ok := v.(map[string]any); ok {
			out[k] = cloneExtraMap(m)
			continue
		}
		out[k] = v
	}
	return out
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

// StripUnsupportedTTSParams clears optional top-level TTS params that the target model/voice does not declare.
// Used when a route sets on_unsupported_param="ignore".
func StripUnsupportedTTSParams(model ModelSpec, voice *VoiceSpec, req *TTSRequest) []string {
	params, _ := EffectiveParams(model, voice)
	var ignored []string
	if req.Speed != nil {
		if _, ok := params["speed"]; !ok {
			req.Speed = nil
			ignored = append(ignored, "speed")
		}
	}
	if strings.TrimSpace(req.Instructions) != "" {
		if _, ok := params["instructions"]; !ok {
			req.Instructions = ""
			ignored = append(ignored, "instructions")
		}
	}
	if strings.TrimSpace(req.Language) != "" {
		if _, ok := params["language"]; !ok {
			req.Language = ""
			ignored = append(ignored, "language")
		}
	}
	return ignored
}

// StripUnsupportedASRParams clears optional top-level ASR params that the target model does not declare.
func StripUnsupportedASRParams(model ModelSpec, req *ASRRequest) []string {
	var ignored []string
	if strings.TrimSpace(req.Language) != "" {
		if _, ok := model.Params["language"]; !ok {
			req.Language = ""
			ignored = append(ignored, "language")
		}
	}
	if strings.TrimSpace(req.Prompt) != "" {
		if _, ok := model.Params["prompt"]; !ok {
			req.Prompt = ""
			ignored = append(ignored, "prompt")
		}
	}
	if req.Timestamps != "" && req.Timestamps != "none" {
		if _, ok := model.Params["timestamps"]; !ok {
			req.Timestamps = "none"
			ignored = append(ignored, "timestamps")
		}
	}
	if req.Diarize {
		if _, ok := model.Params["diarize"]; !ok {
			req.Diarize = false
			ignored = append(ignored, "diarize")
		}
	}
	return ignored
}

// ValidateTTSParams checks input_format, declared core params (speed/instructions/language), and extra params.
func ValidateTTSParams(modelPublicID string, model ModelSpec, voice *VoiceSpec, req TTSRequest) error {
	params, extraSpecs := EffectiveParams(model, voice)

	if f := strings.TrimSpace(req.InputFormat); f != "" {
		allowed := model.InputFormats
		if len(allowed) == 0 {
			allowed = []string{"text"}
		}
		if !slices.Contains(allowed, f) {
			return &ParamError{
				Field:   "input_format",
				Message: fmt.Sprintf("%s 不支持 input_format=%q，可选：%s", modelPublicID, f, strings.Join(allowed, ", ")),
			}
		}
	}
	if req.Speed != nil {
		spec, ok := params["speed"]
		if !ok {
			return &ParamError{Field: "speed", Message: fmt.Sprintf("%s 不支持参数 speed", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "speed", *req.Speed, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	if strings.TrimSpace(req.Instructions) != "" {
		spec, ok := params["instructions"]
		if !ok {
			return &ParamError{Field: "instructions", Message: fmt.Sprintf("%s 不支持参数 instructions", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "instructions", req.Instructions, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	if strings.TrimSpace(req.Language) != "" {
		spec, ok := params["language"]
		if !ok {
			return &ParamError{Field: "language", Message: fmt.Sprintf("%s 不支持参数 language", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "language", strings.TrimSpace(req.Language), spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	for k, v := range req.Extra {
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
		if err := validateValue(modelPublicID, "extra."+k, v, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	return nil
}

// ValidateASRParams validates declared ASR core params (language/prompt/timestamps/diarize) and extra params.
func ValidateASRParams(modelPublicID string, model ModelSpec, req ASRRequest) error {
	if strings.TrimSpace(req.Language) != "" {
		spec, ok := model.Params["language"]
		if !ok {
			return &ParamError{Field: "language", Message: fmt.Sprintf("%s 不支持参数 language", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "language", strings.TrimSpace(req.Language), spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	if strings.TrimSpace(req.Prompt) != "" {
		spec, ok := model.Params["prompt"]
		if !ok {
			return &ParamError{Field: "prompt", Message: fmt.Sprintf("%s 不支持参数 prompt", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "prompt", req.Prompt, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	if req.Timestamps != "" && req.Timestamps != "none" {
		spec, ok := model.Params["timestamps"]
		if !ok {
			return &ParamError{Field: "timestamps", Message: fmt.Sprintf("%s 不支持参数 timestamps", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "timestamps", req.Timestamps, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	if req.Diarize {
		spec, ok := model.Params["diarize"]
		if !ok {
			return &ParamError{Field: "diarize", Message: fmt.Sprintf("%s 不支持参数 diarize", modelPublicID)}
		}
		if err := validateValue(modelPublicID, "diarize", req.Diarize, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	for k, v := range req.Extra {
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
		if err := validateValue(modelPublicID, "extra."+k, v, spec, model.AllowUnknownExtra); err != nil {
			return err
		}
	}
	return nil
}

func validateValue(modelID, field string, val any, spec ParamSpec, allowUnknown bool) error {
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
		rv := reflect.ValueOf(val)
		if rv.Kind() != reflect.Slice {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为数组", modelID, field)}
		}
		if spec.Items != nil {
			for i := 0; i < rv.Len(); i++ {
				if err := validateValue(modelID, fmt.Sprintf("%s[%d]", field, i), rv.Index(i).Interface(), *spec.Items, allowUnknown); err != nil {
					return err
				}
			}
		}
		return nil
	case "object":
		obj, ok := val.(map[string]any)
		if !ok {
			return &ParamError{Field: field, Message: fmt.Sprintf("%s 的参数 %s 必须为对象", modelID, field)}
		}
		if len(spec.Properties) > 0 {
			for subK, subV := range obj {
				subSpec, known := spec.Properties[subK]
				if !known {
					if !allowUnknown {
						return &ParamError{Field: field + "." + subK, Message: fmt.Sprintf("%s 不支持属性 %s.%s", modelID, field, subK)}
					}
					continue
				}
				if err := validateValue(modelID, field+"."+subK, subV, subSpec, allowUnknown); err != nil {
					return err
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

// ExtraBool coerces a JSON/extra value (bool or "true"/"false" string) into a bool.
func ExtraBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}

// ExtraFloat coerces a numeric JSON/extra value into a finite float64.
func ExtraFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		f := float64(x)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

// ExtraInt64 coerces a JSON/extra numeric or integer-string value into an int64.
func ExtraInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(math.Round(x)), true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, true
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(math.Round(f)), true
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

// ExtraInt coerces a JSON/extra numeric or integer-string value into an int.
func ExtraInt(v any) (int, bool) {
	n, ok := ExtraInt64(v)
	return int(n), ok
}

func toFloat(v any) (float64, bool) {
	return ExtraFloat(v)
}

func equalJSONScalar(a, b any) bool {
	if fa, ok1 := toFloat(a); ok1 {
		if fb, ok2 := toFloat(b); ok2 {
			return fa == fb
		}
		return false
	}
	if sa, ok1 := a.(string); ok1 {
		sb, ok2 := b.(string)
		return ok2 && sa == sb
	}
	if ba, ok1 := a.(bool); ok1 {
		bb, ok2 := b.(bool)
		return ok2 && ba == bb
	}
	return reflect.DeepEqual(a, b)
}

func formatAllowedInMode(spec AudioSpec, format, mode string) bool {
	if mode == "" {
		return true
	}
	if rule, ok := spec.FormatRules[format]; ok && len(rule.Modes) > 0 {
		return slices.Contains(rule.Modes, mode)
	}
	return true
}

func allowedSampleRatesForFormat(spec AudioSpec, format string) []int {
	if rule, ok := spec.FormatRules[format]; ok && len(rule.SampleRates) > 0 {
		return rule.SampleRates
	}
	return spec.SampleRates
}

func allowedChannelsForFormat(spec AudioSpec, format string) []int {
	if rule, ok := spec.FormatRules[format]; ok && len(rule.Channels) > 0 {
		return rule.Channels
	}
	return spec.Channels
}

// ResolveAudioFormatForMode selects and validates an upstream-compatible audio tuple for a model and mode.
func ResolveAudioFormatForMode(model ModelSpec, mode string, requested media.Format) (media.Format, error) {
	if requested.SampleRate < 0 {
		return media.Format{}, &ParamError{Field: "audio.sample_rate", Message: "audio.sample_rate 不能为负数"}
	}
	if requested.Channels < 0 {
		return media.Format{}, &ParamError{Field: "audio.channels", Message: "audio.channels 不能为负数"}
	}

	spec := model.Audio
	format := strings.ToLower(strings.TrimSpace(requested.Format))
	if format == "" {
		defFmt := strings.ToLower(strings.TrimSpace(spec.Default.Format))
		if defFmt != "" && formatAllowedInMode(spec, defFmt, mode) {
			format = defFmt
		} else {
			for _, f := range spec.Formats {
				if formatAllowedInMode(spec, f, mode) {
					format = f
					break
				}
			}
		}
		if format == "" {
			if model.Operation == "asr" {
				format = "pcm"
			} else {
				format = "mp3"
			}
		}
	} else {
		if len(spec.Formats) > 0 && !slices.Contains(spec.Formats, format) {
			return media.Format{}, &ParamError{
				Field:   "audio.format",
				Message: fmt.Sprintf("模型 %s 不支持音频格式 %q，可选：%s", model.ID, format, strings.Join(spec.Formats, ", ")),
			}
		}
		if !formatAllowedInMode(spec, format, mode) {
			return media.Format{}, &ParamError{
				Field:   "audio.format",
				Message: fmt.Sprintf("模型 %s 在 %s 模式下不支持音频格式 %q", model.ID, mode, format),
			}
		}
	}

	allowedRates := allowedSampleRatesForFormat(spec, format)
	sampleRate := requested.SampleRate
	if sampleRate == 0 {
		if rule, ok := spec.FormatRules[format]; ok && rule.DefaultSampleRate > 0 {
			sampleRate = rule.DefaultSampleRate
		} else if spec.Default.SampleRate > 0 && (len(allowedRates) == 0 || slices.Contains(allowedRates, spec.Default.SampleRate)) {
			sampleRate = spec.Default.SampleRate
		} else if len(allowedRates) > 0 {
			sampleRate = allowedRates[0]
		} else if model.Operation == "asr" {
			sampleRate = 16000
		} else {
			sampleRate = 24000
		}
	} else if len(allowedRates) > 0 && !slices.Contains(allowedRates, sampleRate) {
		return media.Format{}, &ParamError{
			Field:   "audio.sample_rate",
			Message: fmt.Sprintf("模型 %s 的 %s 格式不支持采样率 %d Hz，可选：%v", model.ID, format, sampleRate, allowedRates),
		}
	}

	allowedChans := allowedChannelsForFormat(spec, format)
	channels := requested.Channels
	if channels == 0 {
		if spec.Default.Channels > 0 && (len(allowedChans) == 0 || slices.Contains(allowedChans, spec.Default.Channels)) {
			channels = spec.Default.Channels
		} else if len(allowedChans) > 0 {
			channels = allowedChans[0]
		} else {
			channels = 1
		}
	} else if len(allowedChans) > 0 && !slices.Contains(allowedChans, channels) {
		return media.Format{}, &ParamError{
			Field:   "audio.channels",
			Message: fmt.Sprintf("模型 %s 的 %s 格式不支持声道数 %d，可选：%v", model.ID, format, channels, allowedChans),
		}
	}

	return media.Format{Format: format, SampleRate: sampleRate, Channels: channels}, nil
}

// NativeAudioFormats builds only valid (format, sample_rate, channels) tuples allowed in the given mode,
// placing the model's default valid tuple first so transcoding chooses the safest native target.
func NativeAudioFormats(spec AudioSpec, mode string) []media.Format {
	fmts := spec.Formats
	if len(fmts) == 0 && spec.Default.Format != "" {
		fmts = []string{spec.Default.Format}
	}
	orderedFmts := make([]string, 0, len(fmts))
	if spec.Default.Format != "" && slices.Contains(fmts, spec.Default.Format) && formatAllowedInMode(spec, spec.Default.Format, mode) {
		orderedFmts = append(orderedFmts, spec.Default.Format)
	}
	for _, f := range fmts {
		if !slices.Contains(orderedFmts, f) && formatAllowedInMode(spec, f, mode) {
			orderedFmts = append(orderedFmts, f)
		}
	}
	var out []media.Format
	for _, f := range orderedFmts {
		rates := allowedSampleRatesForFormat(spec, f)
		if len(rates) == 0 {
			if rule, ok := spec.FormatRules[f]; ok && rule.DefaultSampleRate > 0 {
				rates = []int{rule.DefaultSampleRate}
			} else if spec.Default.SampleRate > 0 {
				rates = []int{spec.Default.SampleRate}
			} else {
				rates = []int{24000}
			}
		}
		orderedRates := make([]int, 0, len(rates))
		prefRate := spec.Default.SampleRate
		if rule, ok := spec.FormatRules[f]; ok && rule.DefaultSampleRate > 0 {
			prefRate = rule.DefaultSampleRate
		}
		if prefRate > 0 && slices.Contains(rates, prefRate) {
			orderedRates = append(orderedRates, prefRate)
		}
		for _, r := range rates {
			if !slices.Contains(orderedRates, r) {
				orderedRates = append(orderedRates, r)
			}
		}
		chans := allowedChannelsForFormat(spec, f)
		if len(chans) == 0 {
			if spec.Default.Channels > 0 {
				chans = []int{spec.Default.Channels}
			} else {
				chans = []int{1}
			}
		}
		for _, r := range orderedRates {
			for _, c := range chans {
				out = append(out, media.Format{Format: f, SampleRate: r, Channels: c})
			}
		}
	}
	return out
}
