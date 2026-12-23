package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/media"
	"dolphin/internal/plugin"
	"dolphin/internal/runtime"
	"dolphin/internal/store"
)

const maxSyncTTSBytes = 48 << 20

func (a *App) handleOpenAIModels(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	snap := a.Runtime.Current()
	data := make([]map[string]any, 0, len(snap.ModelList)+len(snap.RouteList))
	for _, m := range snap.ModelList {
		if !key.AllowsModelDiscovery(m) {
			continue
		}
		data = append(data, map[string]any{
			"id":       m.PublicID,
			"object":   "model",
			"owned_by": m.ProviderID,
			"type":     m.Operation,
		})
	}
	for _, rt := range snap.RouteList {
		if !key.AllowsRouteDiscovery(rt) {
			continue
		}
		data = append(data, map[string]any{
			"id":       rt.ID,
			"object":   "model",
			"owned_by": "route",
			"type":     rt.Type,
		})
	}
	return httpx.JSON(w, 200, map[string]any{"object": "list", "data": data})
}

func routeEffectiveModes(rt *runtime.ResolvedRoute) []string {
	if rt == nil || len(rt.Targets) == 0 {
		return nil
	}
	if rt.PinnedTarget != "" {
		for _, t := range rt.Targets {
			if t.Ref() == rt.PinnedTarget || t.Model.PublicID == rt.PinnedTarget {
				return slices.Clone(t.Model.Spec.Modes)
			}
		}
	}
	if len(rt.Rules) > 0 {
		seen := map[string]bool{}
		var union []string
		add := func(modes []string) {
			for _, m := range modes {
				if !seen[m] {
					seen[m] = true
					union = append(union, m)
				}
			}
		}
		for _, t := range rt.Targets {
			add(t.Model.Spec.Modes)
		}
		for _, rule := range rt.Rules {
			add(rule.Target.Model.Spec.Modes)
		}
		return union
	}
	inter := slices.Clone(rt.Targets[0].Model.Spec.Modes)
	for _, t := range rt.Targets[1:] {
		next := inter[:0]
		for _, m := range inter {
			if slices.Contains(t.Model.Spec.Modes, m) {
				next = append(next, m)
			}
		}
		inter = next
	}
	if len(inter) > 0 {
		return inter
	}
	return slices.Clone(rt.Targets[0].Model.Spec.Modes)
}

func routePrimaryTarget(rt *runtime.ResolvedRoute) runtime.ResolvedRouteTarget {
	if rt.PinnedTarget != "" {
		for _, t := range rt.Targets {
			if t.Ref() == rt.PinnedTarget || t.Model.PublicID == rt.PinnedTarget {
				return t
			}
		}
	}
	return rt.Targets[0]
}

func (a *App) handleAudioModels(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	snap := a.Runtime.Current()
	filterType := r.URL.Query().Get("type")
	if filterType != "" && filterType != "tts" && filterType != "asr" {
		return httpx.Invalid("type 仅支持 tts 或 asr")
	}

	items := make([]map[string]any, 0, len(snap.ModelList)+len(snap.RouteList))
	for _, m := range snap.ModelList {
		if key != nil && !key.AllowsModelDiscovery(m) {
			continue
		}
		if filterType != "" && m.Operation != filterType {
			continue
		}
		entry := map[string]any{
			"id":                  m.PublicID,
			"model_id":            m.ModelID,
			"provider":            m.ProviderID,
			"provider_name":       m.ProviderName,
			"driver":              m.DriverID,
			"type":                m.Operation,
			"display_name":        m.DisplayName,
			"description":         m.Spec.Description,
			"modes":               m.Spec.Modes,
			"auth_modes":          m.Spec.AuthModes,
			"audio":               m.Spec.Audio,
			"languages":           m.Spec.Languages,
			"input_formats":       m.Spec.InputFormats,
			"max_audio_ms":        m.Spec.MaxAudioMS,
			"params":              m.Spec.Params,
			"extra_params":        m.Spec.ExtraParams,
			"allow_unknown_extra": m.Spec.AllowUnknownExtra,
			"default_voice":       m.DefaultVoice,
			"recommended":         m.Spec.Recommended,
			"voice_count":         len(m.Voices),
		}
		if m.Spec.MaxRealtimeAudioMS > 0 {
			entry["max_realtime_audio_ms"] = m.Spec.MaxRealtimeAudioMS
		}
		if m.Spec.VoiceCapabilities != nil {
			entry["voice_capabilities"] = m.Spec.VoiceCapabilities
		}
		if m.Spec.Status != "" && m.Spec.Status != "active" {
			entry["status"] = m.Spec.Status
		}
		if m.Spec.SunsetAt != "" {
			entry["sunset_at"] = m.Spec.SunsetAt
		}
		if m.Spec.ReplacedBy != "" {
			entry["replaced_by"] = m.Spec.ReplacedBy
		}
		items = append(items, entry)
	}
	for _, rt := range snap.RouteList {
		if key != nil && !key.AllowsRouteDiscovery(rt) {
			continue
		}
		if filterType != "" && rt.Type != filterType {
			continue
		}
		primaryTarget := routePrimaryTarget(rt)
		primary := primaryTarget.Model
		defaultVoice := primaryTarget.VoiceID
		if defaultVoice == "" {
			defaultVoice = primary.DefaultVoice
		}
		targetRefs := make([]map[string]any, 0, len(rt.Targets))
		for _, t := range rt.Targets {
			ref := map[string]any{
				"model":    t.Model.PublicID,
				"provider": t.Model.ProviderID,
				"driver":   t.Model.DriverID,
				"model_id": t.Model.ModelID,
				"modes":    t.Model.Spec.Modes,
				"weight":   t.Weight,
			}
			if t.AccountID != "" {
				ref["account_id"] = t.AccountID
			}
			if t.VoiceID != "" {
				ref["voice_id"] = t.VoiceID
			}
			targetRefs = append(targetRefs, ref)
		}
		routeEntry := map[string]any{
			"id":                   rt.ID,
			"provider":             "route",
			"provider_name":        "模型路由",
			"driver":               "route",
			"extra_driver":         primary.DriverID,
			"type":                 rt.Type,
			"display_name":         rt.ID,
			"description":          rt.Description,
			"modes":                routeEffectiveModes(rt),
			"audio":                primary.Spec.Audio,
			"languages":            primary.Spec.Languages,
			"input_formats":        primary.Spec.InputFormats,
			"max_audio_ms":         primary.Spec.MaxAudioMS,
			"params":               primary.Spec.Params,
			"extra_params":         primary.Spec.ExtraParams,
			"allow_unknown_extra":  primary.Spec.AllowUnknownExtra,
			"default_voice":        defaultVoice,
			"voice_count":          len(primary.Voices),
			"is_route":             true,
			"strategy":             rt.Strategy,
			"pinned_target":        rt.PinnedTarget,
			"rules_count":          len(rt.Rules),
			"on_unsupported_param": rt.OnUnsupportedParam,
			"targets":              targetRefs,
		}
		if primary.Spec.MaxRealtimeAudioMS > 0 {
			routeEntry["max_realtime_audio_ms"] = primary.Spec.MaxRealtimeAudioMS
		}
		items = append(items, routeEntry)
	}
	return httpx.JSON(w, 200, map[string]any{
		"snapshot_version": snap.Version,
		"data":             items,
	})
}

func (a *App) handleAudioVoices(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	modelID := strings.TrimSpace(r.URL.Query().Get("model"))
	if modelID == "" {
		return httpx.Invalid("缺少必填查询参数 model")
	}
	snap := a.Runtime.Current()
	if key != nil && (!key.AllowsTarget(snap, modelID) || !key.HasAnyScope(runtime.ScopeTTS, runtime.ScopeVoiceClone, runtime.ScopeVoiceDesign)) {
		return httpx.Forbidden()
	}
	rm, ok := snap.Models[modelID]
	defaultVoice := ""
	allowUnknownExtra := false
	var modes []string
	var fixedVoice string
	if ok {
		defaultVoice = rm.DefaultVoice
		allowUnknownExtra = rm.Spec.AllowUnknownExtra
		modes = rm.Spec.Modes
	} else if rt, ok := snap.Routes[modelID]; ok && len(rt.Targets) > 0 {
		if rt.Type != "tts" {
			return httpx.Invalid("只有 TTS 模型包含音色列表")
		}
		primary := routePrimaryTarget(rt)
		rm = primary.Model
		fixedVoice = primary.VoiceID
		defaultVoice = fixedVoice
		if defaultVoice == "" {
			defaultVoice = rm.DefaultVoice
		}
		allowUnknownExtra = rm.Spec.AllowUnknownExtra
		modes = routeEffectiveModes(rt)
	} else {
		return httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelID)
	}
	if rm.Operation != "tts" {
		return httpx.Invalid("只有 TTS 模型包含音色列表")
	}

	lang := strings.TrimSpace(r.URL.Query().Get("language"))
	sourceFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
	list := make([]map[string]any, 0, len(rm.Voices))
	foundFixed := false
	for _, v := range rm.Voices {
		if fixedVoice != "" && v.ID != fixedVoice {
			continue
		}
		if fixedVoice != "" && v.ID == fixedVoice {
			foundFixed = true
		}
		if lang != "" && len(v.Languages) > 0 && !containsIgnoreCase(v.Languages, lang) {
			continue
		}
		if sourceFilter != "" && !strings.EqualFold(v.Category, sourceFilter) {
			continue
		}
		status := v.Status
		if status == "" {
			status = "ready"
		}
		item := map[string]any{
			"id":           v.ID,
			"display_name": v.Name,
			"languages":    v.Languages,
			"gender":       v.Gender,
			"category":     v.Category,
			"status":       status,
			"tags":         v.Tags,
			"is_default":   v.ID == defaultVoice,
		}
		if v.Managed {
			item["managed"] = true
			if key != nil {
				item["created_by_me"] = v.CreatorAPIKeyID != "" && v.CreatorAPIKeyID == key.ID
			} else {
				item["created_by_me"] = true
				if v.AccountID != "" {
					item["account_id"] = v.AccountID
				}
			}
		}
		if v.Prompt != "" {
			item["prompt"] = v.Prompt
		}
		if v.PreviewURL != "" {
			item["preview_url"] = v.PreviewURL
		}
		if v.ParamOverrides != nil {
			item["param_overrides"] = v.ParamOverrides
		}
		list = append(list, item)
	}
	if fixedVoice != "" && !foundFixed && lang == "" {
		list = append(list, map[string]any{
			"id":           fixedVoice,
			"display_name": fixedVoice,
			"is_default":   true,
		})
	}
	resp := map[string]any{
		"model":               modelID,
		"default_voice":       defaultVoice,
		"voice_policy":        rm.VoicePolicy,
		"modes":               modes,
		"input_formats":       rm.Spec.InputFormats,
		"audio":               rm.Spec.Audio,
		"params":              rm.Spec.Params,
		"extra_params":        rm.Spec.ExtraParams,
		"allow_unknown_extra": allowUnknownExtra,
		"snapshot_version":    snap.Version,
		"data":                list,
	}
	if rm.Spec.VoiceCapabilities != nil {
		resp["voice_capabilities"] = rm.Spec.VoiceCapabilities
	}
	return httpx.JSON(w, 200, resp)
}

type speechHTTPRequest struct {
	Model          string         `json:"model"`
	Input          string         `json:"input"`
	Voice          string         `json:"voice"`
	InputFormat    string         `json:"input_format"`
	Stream         *bool          `json:"stream"`
	Encoding       string         `json:"encoding"` // binary (default) | json
	Audio          *media.Format  `json:"audio"`
	Speed          *float64       `json:"speed"`
	Language       string         `json:"language"`
	Instructions   string         `json:"instructions"`
	AllowTranscode bool           `json:"allow_transcoding"`
	Extra          map[string]any `json:"extra"`
}

func allowsEmptyTTSInput(snap *runtime.Snapshot, modelID string, extra map[string]any) bool {
	isEnabledFlag := func(m map[string]any) bool {
		if m == nil {
			return false
		}
		b, ok := driver.ExtraBool(m["optimize_text_preview"])
		return ok && b
	}
	if rm, ok := snap.Models[modelID]; ok {
		if _, declared := rm.Spec.ExtraParams["optimize_text_preview"]; !declared && !rm.Spec.AllowUnknownExtra {
			return false
		}
		if isEnabledFlag(extra) {
			return true
		}
		if sub, ok := extra[rm.DriverID].(map[string]any); ok && isEnabledFlag(sub) {
			return true
		}
		return false
	}
	return isEnabledFlag(extra)
}

func (a *App) handleSpeech(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	var in speechHTTPRequest
	if err := decodeStrictJSONLimit(w, r, &in, 16<<20); err != nil {
		return err
	}
	in.Model = strings.TrimSpace(in.Model)
	if in.Model == "" {
		return httpx.Invalid("model 为必填参数")
	}

	encoding := strings.ToLower(strings.TrimSpace(in.Encoding))
	if encoding == "" {
		encoding = "binary"
	}
	if encoding != "binary" && encoding != "json" {
		return httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("不支持 encoding=%q，可选：binary, json", encoding))
	}
	if in.Stream != nil && *in.Stream && encoding == "json" {
		return httpx.Fail(422, "INVALID_PARAMETER", "encoding=json 为非流式整包返回，不能与 stream=true 同时使用")
	}

	mode := "sync"
	if in.Stream != nil {
		if *in.Stream {
			mode = "stream"
		}
	} else if encoding == "binary" {
		mode = a.Scheduler.DefaultTTSMode(in.Model)
	}

	keyID := ""
	if key != nil {
		keyID = key.ID
	}

	mwOut, err := a.runBeforeRoute(r.Context(), plugin.BeforeRouteInput{
		RequestID:    requestID(r.Context()),
		APIKeyID:     keyID,
		Operation:    "tts",
		Mode:         mode,
		Model:        in.Model,
		Voice:        in.Voice,
		Input:        in.Input,
		InputFormat:  strings.TrimSpace(in.InputFormat),
		Speed:        in.Speed,
		Language:     strings.TrimSpace(in.Language),
		Instructions: in.Instructions,
		Extra:        in.Extra,
	})
	if err != nil {
		return err
	}
	in.Model = mwOut.Model
	in.Voice = mwOut.Voice
	in.Input = mwOut.Input
	in.InputFormat = mwOut.InputFormat
	in.Speed = mwOut.Speed
	in.Language = mwOut.Language
	in.Instructions = mwOut.Instructions
	in.Extra = mwOut.Extra
	if in.Stream == nil && encoding == "binary" {
		mode = a.Scheduler.DefaultTTSMode(in.Model)
	}

	snap := a.Runtime.Current()
	if in.Input == "" && !allowsEmptyTTSInput(snap, in.Model, in.Extra) {
		return httpx.Invalid("input 为必填参数")
	}
	if key != nil {
		if !key.AllowsTarget(snap, in.Model) {
			return httpx.Forbidden()
		}
		if !key.AllowsSpeechTarget(snap, in.Model) {
			return httpx.Fail(403, "FORBIDDEN", "当前 API Key 未授权该语音合成能力（请检查 scopes 权限）")
		}
	}

	chars := utf8.RuneCountInString(in.Input)
	if err := a.Scheduler.ReserveQuota(key, "tts", chars, 0); err != nil {
		return err
	}
	defer a.Scheduler.ReleaseRequest(key)

	var reqAudio media.Format
	if in.Audio != nil {
		reqAudio = *in.Audio
	}

	started := time.Now()
	routeCtx := r.Context()
	if key != nil {
		routeCtx = runtime.WithRouteContext(routeCtx, runtime.RouteContext{
			APIKeyID: key.ID,
		})
	}
	rc, meta, execMeta, err := a.Scheduler.ExecuteTTS(routeCtx, in.Model, driver.TTSRequest{
		Model:          in.Model,
		Voice:          in.Voice,
		Input:          in.Input,
		InputFormat:    strings.TrimSpace(in.InputFormat),
		Mode:           mode,
		Audio:          reqAudio,
		Speed:          in.Speed,
		Language:       strings.TrimSpace(in.Language),
		Instructions:   in.Instructions,
		AllowTranscode: in.AllowTranscode,
		Extra:          in.Extra,
	})
	if err != nil {
		a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
		a.recordUsage(r, key, execMeta, "tts", mode, statusFromErr(err), 0, int(time.Since(started).Milliseconds()), 0, 0)
		return err
	}
	defer rc.Close()

	setVoiceHeaders(w, execMeta, mode, -1)

	ct := meta.ContentType
	if ct == "" {
		ct = driver.ContentTypeForFormat(meta.Format.Format)
	}

	// Non-streaming (sync): collect complete audio first, verify size bound, then return JSON or Content-Length binary.
	if mode == "sync" {
		raw, err := io.ReadAll(io.LimitReader(rc, maxSyncTTSBytes+1))
		if err != nil {
			a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
			a.recordUsage(r, key, execMeta, "tts", "sync", 502, execMeta.TTFAMs, int(time.Since(started).Milliseconds()), 0, 0)
			return httpx.Fail(502, "UPSTREAM_STREAM_ERROR", err.Error())
		}
		if len(raw) == 0 {
			a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
			a.recordUsage(r, key, execMeta, "tts", "sync", 502, execMeta.TTFAMs, int(time.Since(started).Milliseconds()), 0, 0)
			return httpx.Fail(502, "UPSTREAM_STREAM_ERROR", "上游返回空音频")
		}
		if len(raw) > maxSyncTTSBytes {
			a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
			a.recordUsage(r, key, execMeta, "tts", "sync", 502, execMeta.TTFAMs, int(time.Since(started).Milliseconds()), 0, 0)
			return httpx.Fail(502, "AUDIO_TOO_LARGE", "单次同步合成音频超出 48 MiB 上限，请改用 stream=true")
		}
		durMS := int(time.Since(started).Milliseconds())
		w.Header().Set("X-Voice-TTFA-MS", strconv.Itoa(execMeta.TTFAMs))
		a.recordUsage(r, key, execMeta, "tts", "sync", 200, execMeta.TTFAMs, durMS, chars, 0)

		if encoding == "json" {
			return httpx.JSON(w, 200, map[string]any{
				"model":        execMeta.ModelPublicID,
				"provider":     execMeta.ProviderID,
				"voice":        execMeta.VoiceID,
				"mode":         "sync",
				"content_type": ct,
				"audio_format": meta.Format,
				"ttfa_ms":      execMeta.TTFAMs,
				"audio":        base64.StdEncoding.EncodeToString(raw),
			})
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return nil
	}

	// Unidirectional HTTP streaming (stream + binary):
	// Read the first audio chunk BEFORE committing HTTP 200 headers so pre-first-byte failures or empty EOF return 502 JSON
	// and X-Voice-TTFA-MS measures true time-to-first-audio!
	buf := make([]byte, 16<<10)
	firstN, firstErr := rc.Read(buf)
	for firstN == 0 && firstErr == nil {
		firstN, firstErr = rc.Read(buf)
	}
	if firstN == 0 {
		a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
		msg := "上游返回空音频流"
		if firstErr != nil && !errors.Is(firstErr, io.EOF) {
			msg = firstErr.Error()
		}
		a.recordUsage(r, key, execMeta, "tts", "stream", 502, int(time.Since(started).Milliseconds()), int(time.Since(started).Milliseconds()), 0, 0)
		return httpx.Fail(502, "UPSTREAM_STREAM_ERROR", msg)
	}

	ttfa := int(time.Since(started).Milliseconds())
	w.Header().Set("X-Voice-TTFA-MS", strconv.Itoa(ttfa))
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	rcCtrl := http.NewResponseController(w)
	status := 200
	if _, writeErr := w.Write(buf[:firstN]); writeErr != nil {
		status = 499
	} else {
		_ = rcCtrl.Flush()
	}
	if status == 200 && firstErr == nil {
		for {
			n, readErr := rc.Read(buf)
			if n > 0 {
				if _, writeErr := w.Write(buf[:n]); writeErr != nil {
					status = 499
					break
				}
				_ = rcCtrl.Flush()
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					status = 502
				}
				break
			}
		}
	} else if firstErr != nil && !errors.Is(firstErr, io.EOF) {
		status = 502
	}
	a.recordUsage(r, key, execMeta, "tts", "stream", status, ttfa, int(time.Since(started).Milliseconds()), chars, 0)
	if status == 502 {
		// Abort the committed HTTP response so the client observes an unexpected EOF instead of a clean 200 completion.
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (a *App) handleTranscriptions(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	maxBytes := a.Config.Limits.MaxFileMiB << 20
	if maxBytes <= 0 {
		maxBytes = media.MaxFile
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1<<20)
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "音频文件超出大小上限")
		}
		return httpx.Fail(400, "INVALID_MULTIPART", "无法解析音频表单上传: "+err.Error())
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	// Enforce Style A strict multipart field whitelist (reject legacy response_format/response_mode/provider_options even if empty).
	allowedFields := map[string]bool{
		"model": true, "language": true, "prompt": true, "timestamps": true, "diarize": true, "extra": true,
	}
	if r.MultipartForm != nil {
		for field := range r.MultipartForm.Value {
			if !allowedFields[field] {
				return httpx.Fail(400, "INVALID_PARAMETER", fmt.Sprintf("转写接口不支持表单字段 %q", field))
			}
		}
		for field := range r.MultipartForm.File {
			if field != "file" {
				return httpx.Fail(400, "INVALID_PARAMETER", fmt.Sprintf("转写接口不支持文件字段 %q", field))
			}
		}
	}

	modelID := strings.TrimSpace(r.FormValue("model"))
	if modelID == "" {
		return httpx.Invalid("缺少必填字段 model")
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		return httpx.Invalid("缺少必填音频文件字段 file")
	}
	defer file.Close()
	rawAudio, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return httpx.Fail(400, "INVALID_MULTIPART", "读取上传音频失败: "+err.Error())
	}
	if len(rawAudio) == 0 {
		return httpx.Invalid("上传音频不能为空")
	}
	if int64(len(rawAudio)) > maxBytes {
		return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "音频文件超出大小上限")
	}

	maxDuration := time.Duration(a.Config.Limits.MaxAudioSec) * time.Second
	if maxDuration <= 0 {
		maxDuration = media.MaxDuration
	}
	maxMiB := maxBytes >> 20
	var info media.Info
	ext := fileExtFormat(header.Filename)
	if ext == "pcm" || ext == "alaw" || ext == "mulaw" {
		// Explicitly declared headerless raw audio bypasses container sniffing (avoids 0xFF μ-law silence being mis-sniffed as MP3).
		sr := a.defaultASRSampleRate(modelID)
		info, err = media.Raw(media.Format{Format: ext, SampleRate: sr, Channels: 1}, rawAudio)
		if err != nil {
			return httpx.Fail(422, "INVALID_AUDIO", "无法解析裸音频文件: "+err.Error())
		}
		if info.Duration > maxDuration {
			return httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("音频时长超过 %d 秒上限", int(maxDuration/time.Second)))
		}
	} else {
		info, err = a.Inspector.File(r.Context(), rawAudio)
		if err != nil {
			switch {
			case errors.Is(err, media.ErrTooLarge):
				return httpx.Fail(413, "PAYLOAD_TOO_LARGE", fmt.Sprintf("音频文件超出 %d MiB 限制", maxMiB))
			case errors.Is(err, media.ErrTooLong):
				return httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("音频时长超过 %d 秒上限", int(maxDuration/time.Second)))
			case errors.Is(err, media.ErrUnrecognizedFormat):
				info = media.Info{Format: media.Format{Format: ext, SampleRate: a.defaultASRSampleRate(modelID), Channels: 1}}
			default:
				return httpx.Fail(422, "INVALID_AUDIO", "无法解析音频文件: "+err.Error())
			}
		}
	}

	var extra map[string]any
	if rawExtra := strings.TrimSpace(r.FormValue("extra")); rawExtra != "" {
		dec := json.NewDecoder(strings.NewReader(rawExtra))
		dec.UseNumber()
		if err := dec.Decode(&extra); err != nil {
			return httpx.Invalid("extra 字段不是合法 JSON: " + err.Error())
		}
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return httpx.Invalid("extra 字段包含多余的 JSON 数据")
		}
	}

	timestamps := strings.ToLower(strings.TrimSpace(r.FormValue("timestamps")))
	switch timestamps {
	case "", "none":
		timestamps = "none"
	case "segment", "word":
	default:
		return httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("不支持 timestamps=%q，可选：none, segment, word", timestamps))
	}

	diarize := false
	if rawDiarize := strings.ToLower(strings.TrimSpace(r.FormValue("diarize"))); rawDiarize != "" {
		switch rawDiarize {
		case "true", "1":
			diarize = true
		case "false", "0":
			diarize = false
		default:
			return httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("diarize 必须为布尔值，收到 %q", rawDiarize))
		}
	}

	keyID := ""
	if key != nil {
		keyID = key.ID
	}

	language := strings.TrimSpace(r.FormValue("language"))
	prompt := r.FormValue("prompt")
	mwIn, err := a.runBeforeRoute(r.Context(), plugin.BeforeRouteInput{
		RequestID: requestID(r.Context()),
		APIKeyID:  keyID,
		Operation: "asr",
		Mode:      "file",
		Model:     modelID,
		Language:  language,
		Prompt:    prompt,
		Extra:     extra,
	})
	if err != nil {
		return err
	}
	modelID = mwIn.Model
	language = mwIn.Language
	prompt = mwIn.Prompt
	extra = mwIn.Extra
	if key != nil {
		if !key.HasScope(runtime.ScopeASR) {
			return httpx.Fail(403, "FORBIDDEN", "当前 API Key 未授权语音识别能力 (asr)")
		}
		if !key.AllowsTarget(a.Runtime.Current(), modelID) {
			return httpx.Forbidden()
		}
	}

	estAudioMS := int(info.Duration.Milliseconds())
	if err := a.Scheduler.ReserveQuota(key, "asr", 0, estAudioMS); err != nil {
		return err
	}
	defer a.Scheduler.ReleaseRequest(key)

	started := time.Now()
	routeCtx := r.Context()
	if key != nil {
		routeCtx = runtime.WithRouteContext(routeCtx, runtime.RouteContext{
			APIKeyID: key.ID,
		})
	}
	tr, execMeta, err := a.Scheduler.ExecuteASR(routeCtx, modelID, driver.ASRRequest{
		Model:      modelID,
		Filename:   header.Filename,
		AudioInfo:  info,
		Language:   language,
		Prompt:     prompt,
		Timestamps: timestamps,
		Diarize:    diarize,
		Extra:      extra,
	}, rawAudio)
	if err != nil {
		a.Scheduler.ReleaseDailyQuota(keyID, 0, estAudioMS)
		a.recordUsage(r, key, execMeta, "asr", "file", statusFromErr(err), 0, int(time.Since(started).Milliseconds()), 0, 0)
		return err
	}

	audioMS := int(tr.DurationMS)
	if audioMS == 0 {
		audioMS = estAudioMS
	}
	if audioMS > estAudioMS {
		a.Scheduler.AddUsageQuota(keyID, 0, audioMS-estAudioMS)
	} else if audioMS < estAudioMS {
		a.Scheduler.ReleaseDailyQuota(keyID, 0, estAudioMS-audioMS)
	}

	afterASR, err := a.runAfterASR(r.Context(), plugin.AfterASRInput{
		RequestID:  requestID(r.Context()),
		APIKeyID:   keyID,
		ProviderID: execMeta.ProviderID,
		Model:      execMeta.ModelPublicID,
		Text:       tr.Text,
		Language:   tr.Language,
		DurationMS: audioMS,
		Segments:   tr.Segments,
	})
	if err != nil {
		a.recordUsage(r, key, execMeta, "asr", "file", statusFromErr(err), execMeta.TTFAMs, int(time.Since(started).Milliseconds()), 0, audioMS)
		return err
	}
	tr.Text = afterASR.Text
	tr.Language = afterASR.Language
	tr.Segments = afterASR.Segments
	durMS := int(time.Since(started).Milliseconds())
	a.recordUsage(r, key, execMeta, "asr", "file", 200, execMeta.TTFAMs, durMS, 0, audioMS)

	setVoiceHeaders(w, execMeta, "file", execMeta.TTFAMs)

	out := map[string]any{
		"model":    execMeta.ModelPublicID,
		"provider": execMeta.ProviderID,
		"text":     tr.Text,
	}
	if tr.Language != "" {
		out["language"] = tr.Language
	}
	if audioMS > 0 {
		out["duration_ms"] = audioMS
	}
	if len(tr.Segments) > 0 {
		out["segments"] = tr.Segments
	}
	if len(tr.Words) > 0 {
		out["words"] = tr.Words
	}
	if len(tr.Extra) > 0 {
		out["extra"] = tr.Extra
	}
	return httpx.JSON(w, 200, out)
}

func setVoiceHeaders(w http.ResponseWriter, meta runtime.ExecutionMeta, mode string, ttfaMS int) {
	w.Header().Set("X-Voice-Model", meta.ModelPublicID)
	w.Header().Set("X-Voice-Provider", meta.ProviderID)
	w.Header().Set("X-Voice-Mode", mode)
	if ttfaMS >= 0 {
		w.Header().Set("X-Voice-TTFA-MS", strconv.Itoa(ttfaMS))
	}
	if meta.RouteID != "" {
		w.Header().Set("X-Voice-Route", meta.RouteID)
	}
	if meta.MatchedRule != "" {
		w.Header().Set("X-Voice-Route-Rule", meta.MatchedRule)
	}
	if len(meta.Attempts) > 1 {
		w.Header().Set("X-Voice-Route-Attempts", strconv.Itoa(len(meta.Attempts)))
	}
	if len(meta.IgnoredParams) > 0 {
		w.Header().Set("X-Voice-Ignored-Params", strings.Join(meta.IgnoredParams, ","))
	}
}

func (a *App) recordUsage(r *http.Request, key *runtime.AuthKey, meta runtime.ExecutionMeta, op, mode string, status, ttfa, dur, chars, audioMS int) {
	keyID := ""
	if key != nil {
		keyID = key.ID
	}
	attempts := len(meta.Attempts)
	if attempts <= 0 {
		attempts = 1
	}
	ev := store.UsageEvent{
		RequestID:     requestID(r.Context()),
		APIKeyID:      keyID,
		ProviderID:    meta.ProviderID,
		ModelPublicID: meta.ModelPublicID,
		RouteID:       meta.RouteID,
		RouteAttempts: attempts,
		Operation:     op,
		Mode:          mode,
		StatusCode:    status,
		TTFAMs:        ttfa,
		DurationMS:    dur,
		Chars:         chars,
		AudioMS:       audioMS,
		CreatedAt:     time.Now().UTC(),
	}
	a.Usage.Record(ev)
	a.emitHookEvent("usage", ev)
}

func statusFromErr(err error) int {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he.Status
	}
	if errors.Is(err, driver.ErrUnsupported) {
		return 422
	}
	return 500
}

func containsIgnoreCase(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}

func (a *App) defaultASRSampleRate(modelID string) int {
	snap := a.Runtime.Current()
	if rm, ok := snap.Models[modelID]; ok && rm.Spec.Audio.Default.SampleRate > 0 {
		return rm.Spec.Audio.Default.SampleRate
	}
	if rt, ok := snap.Routes[modelID]; ok && len(rt.Targets) > 0 {
		primary := routePrimaryTarget(rt)
		if primary.Model.Spec.Audio.Default.SampleRate > 0 {
			return primary.Model.Spec.Audio.Default.SampleRate
		}
	}
	return 16000
}

func fileExtFormat(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, ext := range []string{
		"wav", "mp3", "pcm", "m4a", "opus", "flac", "ogg", "webm",
		"amr", "alaw", "mulaw", "speex", "silk", "aac", "mp4", "flv", "wma", "3gp",
	} {
		if strings.HasSuffix(lower, "."+ext) {
			return ext
		}
	}
	return ""
}
