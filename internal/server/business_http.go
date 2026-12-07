package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/httpx"
	"voice-gateway/internal/media"
	"voice-gateway/internal/runtime"
	"voice-gateway/internal/store"
)

func (a *App) handleOpenAIModels(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	snap := a.Runtime.Current()
	data := make([]map[string]any, 0, len(snap.ModelList)+len(snap.AliasList))
	for _, m := range snap.ModelList {
		if !key.Allows(m.PublicID) {
			continue
		}
		data = append(data, map[string]any{
			"id":       m.PublicID,
			"object":   "model",
			"owned_by": m.ProviderID,
			"type":     m.Operation,
		})
	}
	for _, al := range snap.AliasList {
		if !key.Allows(al.ID) {
			continue
		}
		data = append(data, map[string]any{
			"id":       al.ID,
			"object":   "model",
			"owned_by": "fallback-alias",
			"type":     al.Type,
		})
	}
	return httpx.JSON(w, 200, map[string]any{"object": "list", "data": data})
}

func (a *App) handleAudioModels(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	return a.serveAudioModels(w, r, key)
}

func (a *App) serveAudioModels(w http.ResponseWriter, r *http.Request, key *runtime.AuthKey) error {
	snap := a.Runtime.Current()
	filterType := r.URL.Query().Get("type")
	if filterType != "" && filterType != "tts" && filterType != "asr" {
		return httpx.Invalid("type 仅支持 tts 或 asr")
	}

	items := make([]map[string]any, 0, len(snap.ModelList)+len(snap.AliasList))
	for _, m := range snap.ModelList {
		if key != nil && !key.Allows(m.PublicID) {
			continue
		}
		if filterType != "" && m.Operation != filterType {
			continue
		}
		entry := map[string]any{
			"id":                  m.PublicID,
			"provider":            m.ProviderID,
			"provider_name":       m.ProviderName,
			"driver":              m.DriverID,
			"type":                m.Operation,
			"display_name":        m.DisplayName,
			"description":         m.Spec.Description,
			"modes":               m.Spec.Modes,
			"audio":               m.Spec.Audio,
			"languages":           m.Spec.Languages,
			"input_formats":       m.Spec.InputFormats,
			"max_audio_ms":        m.Spec.MaxAudioMS,
			"params":              m.Spec.Params,
			"extra_params":        m.Spec.ExtraParams,
			"allow_unknown_extra": m.Spec.AllowUnknownExtra,
			"default_voice":       m.DefaultVoice,
			"voice_count":         len(m.Voices),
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
	for _, al := range snap.AliasList {
		if key != nil && !key.Allows(al.ID) {
			continue
		}
		if filterType != "" && al.Type != filterType {
			continue
		}
		primary := al.Targets[0].Model
		items = append(items, map[string]any{
			"id":                  al.ID,
			"provider":            "fallback-alias",
			"provider_name":       "容灾兜底别名",
			"driver":              "alias",
			"type":                al.Type,
			"display_name":        al.ID,
			"modes":               primary.Spec.Modes,
			"audio":               primary.Spec.Audio,
			"languages":           primary.Spec.Languages,
			"params":              primary.Spec.Params,
			"extra_params":        primary.Spec.ExtraParams,
			"allow_unknown_extra": true,
			"default_voice":       al.Targets[0].VoiceID,
			"is_alias":            true,
			"strategy":            al.Strategy,
		})
	}
	return httpx.JSON(w, 200, map[string]any{
		"snapshot_version": snap.Version,
		"data":             items,
	})
}

func (a *App) handleAudioVoices(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	return a.serveAudioVoices(w, r, key)
}

func (a *App) serveAudioVoices(w http.ResponseWriter, r *http.Request, key *runtime.AuthKey) error {
	modelID := strings.TrimSpace(r.URL.Query().Get("model"))
	if modelID == "" {
		return httpx.Invalid("缺少必填查询参数 model")
	}
	if key != nil && !key.Allows(modelID) {
		return httpx.Forbidden()
	}
	snap := a.Runtime.Current()
	rm, ok := snap.Models[modelID]
	if !ok {
		if al, ok := snap.Aliases[modelID]; ok && al.Type == "tts" && len(al.Targets) > 0 {
			rm = al.Targets[0].Model
		} else {
			return httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelID)
		}
	}
	if rm.Operation != "tts" {
		return httpx.Invalid("只有 TTS 模型包含音色列表")
	}

	lang := strings.TrimSpace(r.URL.Query().Get("language"))
	list := make([]map[string]any, 0, len(rm.Voices))
	for _, v := range rm.Voices {
		if lang != "" && len(v.Languages) > 0 && !containsIgnoreCase(v.Languages, lang) {
			continue
		}
		item := map[string]any{
			"id":           v.ID,
			"display_name": v.Name,
			"languages":    v.Languages,
			"gender":       v.Gender,
			"category":     v.Category,
			"tags":         v.Tags,
			"is_default":   v.IsDefault,
		}
		if v.PreviewURL != "" {
			item["preview_url"] = v.PreviewURL
		}
		if v.ParamOverrides != nil {
			item["param_overrides"] = v.ParamOverrides
		}
		list = append(list, item)
	}
	return httpx.JSON(w, 200, map[string]any{
		"model":            modelID,
		"default_voice":    rm.DefaultVoice,
		"snapshot_version": snap.Version,
		"data":             list,
	})
}

type speechHTTPRequest struct {
	Model           string         `json:"model"`
	Input           string         `json:"input"`
	Voice           string         `json:"voice"`
	InputFormat     string         `json:"input_format"`
	ResponseFormat  string         `json:"response_format"`
	ResponseMode    string         `json:"response_mode"` // binary (default, streamed) | json (base64)
	SampleRate      int            `json:"sample_rate"`
	Channels        int            `json:"channels"`
	Audio           *media.Format  `json:"audio"`
	Speed           *float64       `json:"speed"`
	Language        string         `json:"language"`
	Instructions    string         `json:"instructions"`
	AllowTranscode  bool           `json:"allow_transcoding"`
	Extra           map[string]any `json:"extra"`
	ProviderOptions map[string]any `json:"provider_options"` // compatibility alias for extra
}

func (a *App) handleSpeech(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	return a.serveSpeech(w, r, key)
}

func (a *App) serveSpeech(w http.ResponseWriter, r *http.Request, key *runtime.AuthKey) error {
	var in speechHTTPRequest
	if err := decodeLooseJSON(w, r, &in); err != nil {
		return err
	}
	allowEmptyInput := false
	if in.Extra != nil {
		if b, ok := in.Extra["optimize_text_preview"].(bool); ok && b {
			allowEmptyInput = true
		}
	}
	if strings.TrimSpace(in.Model) == "" || (in.Input == "" && !allowEmptyInput) {
		return httpx.Invalid("model 和 input 为必填参数")
	}
	if key != nil && !key.Allows(in.Model) {
		return httpx.Forbidden()
	}
	chars := utf8.RuneCountInString(in.Input)
	if err := a.Scheduler.CheckQuota(key, chars); err != nil {
		return err
	}

	reqAudio := media.Format{Format: in.ResponseFormat, SampleRate: in.SampleRate, Channels: in.Channels}
	if in.Audio != nil {
		if in.Audio.Format != "" {
			reqAudio.Format = in.Audio.Format
		}
		if in.Audio.SampleRate > 0 {
			reqAudio.SampleRate = in.Audio.SampleRate
		}
		if in.Audio.Channels > 0 {
			reqAudio.Channels = in.Audio.Channels
		}
	}

	extra := in.Extra
	if len(extra) == 0 && len(in.ProviderOptions) > 0 {
		extra = in.ProviderOptions
	}

	started := time.Now()
	rc, meta, execMeta, err := a.Scheduler.ExecuteTTS(r.Context(), in.Model, driver.TTSRequest{
		Model:          in.Model,
		Voice:          in.Voice,
		Input:          in.Input,
		InputFormat:    in.InputFormat,
		Audio:          reqAudio,
		Speed:          in.Speed,
		Language:       in.Language,
		Instructions:   in.Instructions,
		AllowTranscode: in.AllowTranscode,
		Extra:          extra,
	})
	if err != nil {
		a.recordUsage(r, key, execMeta, "tts", "sync", statusFromErr(err), 0, int(time.Since(started).Milliseconds()), chars, 0)
		return err
	}
	defer rc.Close()

	keyID := ""
	if key != nil {
		keyID = key.ID
	}

	w.Header().Set("X-Voice-Model", execMeta.ModelPublicID)
	w.Header().Set("X-Voice-Provider", execMeta.ProviderID)
	w.Header().Set("X-Voice-TTFA-MS", strconv.Itoa(execMeta.TTFAMs))
	if len(execMeta.IgnoredParams) > 0 {
		w.Header().Set("X-Voice-Ignored-Params", strings.Join(execMeta.IgnoredParams, ","))
	}

	// JSON Base64 response mode
	if in.ResponseMode == "json" {
		raw, err := io.ReadAll(io.LimitReader(rc, 48<<20))
		if err != nil {
			return httpx.Fail(502, "UPSTREAM_STREAM_ERROR", err.Error())
		}
		a.Scheduler.AddUsageQuota(keyID, chars, 0)
		a.recordUsage(r, key, execMeta, "tts", "sync", 200, execMeta.TTFAMs, int(time.Since(started).Milliseconds()), chars, 0)
		return httpx.JSON(w, 200, map[string]any{
			"model":        execMeta.ModelPublicID,
			"provider":     execMeta.ProviderID,
			"voice":        execMeta.VoiceID,
			"content_type": meta.ContentType,
			"audio_format": meta.Format,
			"ttfa_ms":      execMeta.TTFAMs,
			"audio":        base64.StdEncoding.EncodeToString(raw),
		})
	}

	// True low-latency HTTP streaming response (OpenAI SDK compatible!)
	ct := meta.ContentType
	if ct == "" {
		ct = driver.ContentTypeForFormat(meta.Format.Format)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 16<<10)
	firstChunk := true
	ttfa := execMeta.TTFAMs
	for {
		n, readErr := rc.Read(buf)
		if n > 0 {
			if firstChunk {
				ttfa = int(time.Since(started).Milliseconds())
				firstChunk = false
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				break
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			break
		}
	}
	a.Scheduler.AddUsageQuota(keyID, chars, 0)
	a.recordUsage(r, key, execMeta, "tts", "stream", 200, ttfa, int(time.Since(started).Milliseconds()), chars, 0)
	return nil
}

func (a *App) handleTranscriptions(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	return a.serveTranscriptions(w, r, key)
}

func (a *App) serveTranscriptions(w http.ResponseWriter, r *http.Request, key *runtime.AuthKey) error {
	maxBytes := a.Config.Limits.MaxFileMiB << 20
	if maxBytes <= 0 {
		maxBytes = media.MaxFile
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1<<20)
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		return httpx.Fail(400, "INVALID_MULTIPART", "无法解析音频表单上传: "+err.Error())
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	modelID := strings.TrimSpace(r.FormValue("model"))
	if modelID == "" {
		return httpx.Invalid("缺少必填字段 model")
	}
	if key != nil && !key.Allows(modelID) {
		return httpx.Forbidden()
	}
	if err := a.Scheduler.CheckQuota(key, 0); err != nil {
		return err
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		return httpx.Invalid("缺少必填音频文件字段 file")
	}
	defer file.Close()
	rawAudio, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(rawAudio)) > maxBytes {
		return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "音频文件超出大小上限")
	}

	info, err := a.Inspector.File(r.Context(), rawAudio)
	if err != nil {
		// Graceful fallback for container formats when ffprobe isn't installed in dev
		ext := fileExtFormat(header.Filename)
		info = media.Info{Format: media.Format{Format: ext, SampleRate: 16000, Channels: 1}}
	}

	var extra map[string]any
	if rawExtra := strings.TrimSpace(r.FormValue("extra")); rawExtra != "" {
		if err := json.Unmarshal([]byte(rawExtra), &extra); err != nil {
			return httpx.Invalid("extra 字段不是合法 JSON: " + err.Error())
		}
	}
	timestamps := "none"
	for _, g := range r.MultipartForm.Value["timestamp_granularities[]"] {
		if g == "word" {
			timestamps = "word"
		} else if g == "segment" && timestamps == "none" {
			timestamps = "segment"
		}
	}
	if ts := r.FormValue("timestamps"); ts == "word" || ts == "segment" {
		timestamps = ts
	}
	diarize := strings.EqualFold(r.FormValue("diarize"), "true") || r.FormValue("diarize") == "1"

	started := time.Now()
	tr, execMeta, err := a.Scheduler.ExecuteASR(r.Context(), modelID, driver.ASRRequest{
		Model:      modelID,
		Filename:   header.Filename,
		AudioInfo:  info,
		Language:   strings.TrimSpace(r.FormValue("language")),
		Prompt:     r.FormValue("prompt"),
		Timestamps: timestamps,
		Diarize:    diarize,
		Extra:      extra,
	}, rawAudio)
	if err != nil {
		a.recordUsage(r, key, execMeta, "asr", "file", statusFromErr(err), 0, int(time.Since(started).Milliseconds()), 0, int(info.Duration.Milliseconds()))
		return err
	}

	audioMS := int(tr.DurationMS)
	if audioMS == 0 {
		audioMS = int(info.Duration.Milliseconds())
	}
	if key != nil {
		a.Scheduler.AddUsageQuota(key.ID, 0, audioMS)
	}
	a.recordUsage(r, key, execMeta, "asr", "file", 200, execMeta.TTFAMs, int(time.Since(started).Milliseconds()), 0, audioMS)

	w.Header().Set("X-Voice-Model", execMeta.ModelPublicID)
	w.Header().Set("X-Voice-Provider", execMeta.ProviderID)

	respFormat := strings.ToLower(strings.TrimSpace(r.FormValue("response_format")))
	switch respFormat {
	case "text":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(tr.Text))
		return nil
	case "srt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(formatSRT(tr)))
		return nil
	case "vtt":
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(formatVTT(tr)))
		return nil
	case "verbose_json":
		return httpx.JSON(w, 200, map[string]any{
			"task":     "transcribe",
			"model":    execMeta.ModelPublicID,
			"language": tr.Language,
			"duration": float64(tr.DurationMS) / 1000.0,
			"text":     tr.Text,
			"segments": tr.Segments,
			"words":    tr.Words,
			"extra":    tr.Extra,
		})
	default:
		out := map[string]any{
			"text":  tr.Text,
			"model": execMeta.ModelPublicID,
		}
		if tr.Language != "" {
			out["language"] = tr.Language
		}
		if tr.DurationMS > 0 {
			out["duration"] = float64(tr.DurationMS) / 1000.0
		}
		if len(tr.Segments) > 0 {
			out["segments"] = tr.Segments
		}
		if len(tr.Words) > 0 {
			out["words"] = tr.Words
		}
		return httpx.JSON(w, 200, out)
	}
}

func (a *App) recordUsage(r *http.Request, key *runtime.AuthKey, meta runtime.ExecutionMeta, op, mode string, status, ttfa, dur, chars, audioMS int) {
	keyID := ""
	if key != nil {
		keyID = key.ID
	}
	a.Usage.Record(store.UsageEvent{
		RequestID:     requestID(r.Context()),
		APIKeyID:      keyID,
		ProviderID:    meta.ProviderID,
		ModelPublicID: meta.ModelPublicID,
		Operation:     op,
		Mode:          mode,
		StatusCode:    status,
		TTFAMs:        ttfa,
		DurationMS:    dur,
		Chars:         chars,
		AudioMS:       audioMS,
	})
}

func statusFromErr(err error) int {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he.Status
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

func fileExtFormat(name string) string {
	lower := strings.ToLower(name)
	for _, ext := range []string{"wav", "mp3", "pcm", "m4a", "opus", "flac", "ogg", "webm"} {
		if strings.HasSuffix(lower, "."+ext) {
			return ext
		}
	}
	return "wav"
}

func formatSRT(tr driver.Transcript) string {
	if len(tr.Segments) == 0 {
		return fmt.Sprintf("1\n00:00:00,000 --> %s\n%s\n", srtTime(max(1000, tr.DurationMS)), tr.Text)
	}
	var b bytes.Buffer
	for i, s := range tr.Segments {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, srtTime(s.StartMS), srtTime(s.EndMS), s.Text)
	}
	return b.String()
}

func formatVTT(tr driver.Transcript) string {
	var b bytes.Buffer
	b.WriteString("WEBVTT\n\n")
	if len(tr.Segments) == 0 {
		fmt.Fprintf(&b, "00:00:00.000 --> %s\n%s\n", vttTime(max(1000, tr.DurationMS)), tr.Text)
		return b.String()
	}
	for _, s := range tr.Segments {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", vttTime(s.StartMS), vttTime(s.EndMS), s.Text)
	}
	return b.String()
}

func srtTime(ms int64) string {
	h := ms / 3600000
	m := (ms % 3600000) / 60000
	s := (ms % 60000) / 1000
	rem := ms % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, rem)
}

func vttTime(ms int64) string {
	return strings.ReplaceAll(srtTime(ms), ",", ".")
}
