package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/runtime"
	"dolphin/internal/secure"
	"dolphin/internal/store"
)

const defaultMaxCloneBytes int64 = 20 << 20

func (a *App) checkVoiceCreationQuota(ctx context.Context, key *runtime.AuthKey, snap *runtime.Snapshot, modelID, voiceID, needScope, forbiddenMsg string) error {
	if key == nil {
		return nil
	}
	if !key.HasScope(needScope) {
		return httpx.Fail(403, "FORBIDDEN", forbiddenMsg)
	}
	if !key.AllowsTarget(snap, modelID) {
		return httpx.Forbidden()
	}
	if key.MaxVoices <= 0 {
		return nil
	}
	if voiceID != "" {
		if rm, ok := snap.Models[modelID]; ok {
			if existing, gerr := a.Store.GetVoice(ctx, rm.ProviderID, rm.ModelID, voiceID); gerr == nil && existing.CreatorAPIKeyID == key.ID {
				return nil
			}
		}
	}
	cnt, cerr := a.Store.CountVoicesByCreator(ctx, key.ID)
	if cerr != nil {
		return httpx.Fail(500, "STORE_ERROR", cerr.Error())
	}
	if cnt >= key.MaxVoices {
		return httpx.Fail(429, "VOICE_LIMIT_EXCEEDED", fmt.Sprintf("当前 API Key 创建音色数已达上限（%d）", key.MaxVoices))
	}
	return nil
}

func (a *App) persistAndRespondVoice(
	w http.ResponseWriter,
	r *http.Request,
	key *runtime.AuthKey,
	source, usageOp, reqName, language, prompt, previewText string,
	res driver.VoiceResult,
	execMeta runtime.ExecutionMeta,
	durMS, chars int,
) error {
	keyID := ""
	if key != nil {
		keyID = key.ID
	}
	persistedModelID := ""
	if res.ModelScoped {
		persistedModelID = execMeta.ModelID
	}
	displayName := strings.TrimSpace(res.Name)
	if displayName == "" {
		displayName = reqName
	}
	if displayName == "" {
		displayName = res.VoiceID
	}
	langs := res.Languages
	if len(langs) == 0 && language != "" {
		langs = []string{language}
	}
	saved, err := a.Store.UpsertVoice(r.Context(), store.ManagedVoice{
		ID:              secure.Random("vc_"),
		ProviderID:      execMeta.ProviderID,
		AccountID:       execMeta.AccountID,
		ModelID:         persistedModelID,
		VoiceID:         res.VoiceID,
		Name:            displayName,
		Source:          source,
		Status:          res.Status,
		StatusMessage:   res.StatusMessage,
		CreatorAPIKeyID: keyID,
		Languages:       langs,
		Prompt:          prompt,
		PreviewText:     previewText,
		PreviewFormat:   res.PreviewFormat,
		PreviewURL:      res.PreviewURL,
		Metadata:        res.Metadata,
	})
	if err != nil {
		if key != nil && chars > 0 {
			a.Scheduler.ReleaseDailyQuota(key.ID, chars, 0)
		}
		a.recordUsage(r, key, execMeta, usageOp, "sync", 500, execMeta.TTFAMs, durMS, 0, 0)
		return httpx.Fail(500, "STORE_ERROR", "保存音色记录失败: "+err.Error())
	}
	a.rebuildRuntime(r.Context())

	httpStatus := http.StatusOK
	mode := "sync"
	if saved.Status == "training" {
		httpStatus = http.StatusAccepted
		mode = "async"
	}
	a.recordUsage(r, key, execMeta, usageOp, mode, httpStatus, execMeta.TTFAMs, durMS, chars, 0)
	return httpx.JSON(w, httpStatus, formatVoiceResultPayload(saved, execMeta.ModelPublicID, res.PreviewAudio, key == nil))
}

func decodeBase64Audio(raw string) ([]byte, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, "", nil
	}
	detectedFmt := ""
	if strings.HasPrefix(strings.ToLower(s), "data:") {
		head, body, ok := strings.Cut(s, ",")
		if !ok {
			return nil, "", httpx.Invalid("audio_base64 Data URL 格式无效")
		}
		hLow := strings.ToLower(head)
		switch {
		case strings.Contains(hLow, "audio/mpeg"), strings.Contains(hLow, "audio/mp3"):
			detectedFmt = "mp3"
		case strings.Contains(hLow, "audio/wav"), strings.Contains(hLow, "audio/x-wav"):
			detectedFmt = "wav"
		case strings.Contains(hLow, "audio/mp4"), strings.Contains(hLow, "audio/m4a"):
			detectedFmt = "m4a"
		case strings.Contains(hLow, "audio/ogg"):
			detectedFmt = "ogg"
		case strings.Contains(hLow, "audio/flac"):
			detectedFmt = "flac"
		}
		s = strings.TrimSpace(body)
	}
	decoded, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, "", httpx.Invalid("audio_base64 解码失败: " + err.Error())
	}
	return decoded, detectedFmt, nil
}

func (a *App) handleVoiceClone(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	var (
		modelID     string
		voiceID     string
		name        string
		audioURL    string
		audioFmt    string
		filename    string
		promptText  string
		previewText string
		language    string
		accountID   string
		extra       map[string]any
		rawAudio    []byte
	)

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, defaultMaxCloneBytes+2<<20)
		if err := r.ParseMultipartForm(defaultMaxCloneBytes); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "参考音频文件超出大小上限（20 MiB）")
			}
			return httpx.Fail(400, "INVALID_MULTIPART", "无法解析克隆表单上传: "+err.Error())
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		modelID = strings.TrimSpace(r.FormValue("model"))
		voiceID = strings.TrimSpace(r.FormValue("voice_id"))
		name = strings.TrimSpace(r.FormValue("name"))
		audioURL = strings.TrimSpace(r.FormValue("audio_url"))
		audioFmt = strings.TrimSpace(r.FormValue("audio_format"))
		promptText = strings.TrimSpace(r.FormValue("prompt_text"))
		previewText = strings.TrimSpace(r.FormValue("preview_text"))
		language = strings.TrimSpace(r.FormValue("language"))
		if key == nil {
			accountID = strings.TrimSpace(r.FormValue("account_id"))
		}
		if rawExtra := strings.TrimSpace(r.FormValue("extra")); rawExtra != "" {
			dec := json.NewDecoder(strings.NewReader(rawExtra))
			dec.UseNumber()
			if err := dec.Decode(&extra); err != nil {
				return httpx.Invalid("extra 字段不是合法 JSON: " + err.Error())
			}
		}
		file, header, ferr := r.FormFile("file")
		if ferr == nil {
			defer file.Close()
			filename = header.Filename
			b, rerr := io.ReadAll(io.LimitReader(file, defaultMaxCloneBytes+1))
			if rerr != nil {
				return httpx.Fail(400, "INVALID_MULTIPART", "读取参考音频失败: "+rerr.Error())
			}
			if int64(len(b)) > defaultMaxCloneBytes {
				return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "参考音频文件超出大小上限（20 MiB）")
			}
			rawAudio = b
		} else if !errors.Is(ferr, http.ErrMissingFile) {
			return httpx.Fail(400, "INVALID_MULTIPART", "读取文件字段失败: "+ferr.Error())
		}
	} else {
		var in struct {
			Model       string         `json:"model"`
			VoiceID     string         `json:"voice_id"`
			Name        string         `json:"name"`
			AudioURL    string         `json:"audio_url"`
			AudioBase64 string         `json:"audio_base64"`
			Filename    string         `json:"filename"`
			AudioFormat string         `json:"audio_format"`
			PromptText  string         `json:"prompt_text"`
			PreviewText string         `json:"preview_text"`
			Language    string         `json:"language"`
			AccountID   string         `json:"account_id"`
			Extra       map[string]any `json:"extra"`
		}
		if err := decodeStrictJSONLimit(w, r, &in, 32<<20); err != nil {
			return err
		}
		modelID = strings.TrimSpace(in.Model)
		voiceID = strings.TrimSpace(in.VoiceID)
		name = strings.TrimSpace(in.Name)
		audioURL = strings.TrimSpace(in.AudioURL)
		filename = strings.TrimSpace(in.Filename)
		audioFmt = strings.TrimSpace(in.AudioFormat)
		promptText = strings.TrimSpace(in.PromptText)
		previewText = strings.TrimSpace(in.PreviewText)
		language = strings.TrimSpace(in.Language)
		extra = in.Extra
		if key == nil {
			accountID = strings.TrimSpace(in.AccountID)
		}
		if strings.TrimSpace(in.AudioBase64) != "" {
			b, detected, derr := decodeBase64Audio(in.AudioBase64)
			if derr != nil {
				return derr
			}
			rawAudio = b
			if audioFmt == "" {
				audioFmt = detected
			}
		}
	}

	if modelID == "" {
		return httpx.Invalid("model 为必填参数")
	}
	if len(rawAudio) == 0 && audioURL == "" {
		return httpx.Invalid("请上传参考音频 file（或提供 audio_url / audio_base64）")
	}
	if audioURL != "" && !strings.HasPrefix(strings.ToLower(audioURL), "http://") && !strings.HasPrefix(strings.ToLower(audioURL), "https://") {
		return httpx.Invalid("audio_url 必须以 http:// 或 https:// 开头")
	}

	snap := a.Runtime.Current()
	if err := a.checkVoiceCreationQuota(r.Context(), key, snap, modelID, voiceID, runtime.ScopeVoiceClone, "当前 API Key 未授权音色复刻能力 (voice:clone)"); err != nil {
		return err
	}
	if rm, ok := snap.Models[modelID]; ok && rm.Spec.VoiceCapabilities != nil && rm.Spec.VoiceCapabilities.MaxCloneBytes > 0 {
		if int64(len(rawAudio)) > rm.Spec.VoiceCapabilities.MaxCloneBytes {
			return httpx.Fail(413, "PAYLOAD_TOO_LARGE", fmt.Sprintf("参考音频超出该模型限制（%d 字节）", rm.Spec.VoiceCapabilities.MaxCloneBytes))
		}
	}
	if audioFmt == "" && filename != "" {
		audioFmt = fileExtFormat(filename)
	}
	if audioFmt == "" && len(rawAudio) > 0 {
		if info, ierr := a.Inspector.File(r.Context(), rawAudio); ierr == nil && info.Format.Format != "" {
			audioFmt = info.Format.Format
		}
	}
	if audioFmt == "" {
		audioFmt = "wav"
	}

	chars := utf8.RuneCountInString(previewText)
	if err := a.Scheduler.ReserveQuota(key, "tts", chars, 0); err != nil {
		return err
	}
	defer a.Scheduler.ReleaseRequest(key)

	keyID := ""
	if key != nil {
		keyID = key.ID
	}

	started := time.Now()
	res, execMeta, err := a.Scheduler.ExecuteVoiceClone(r.Context(), modelID, accountID, driver.VoiceCloneRequest{
		Model:       modelID,
		VoiceID:     voiceID,
		Name:        name,
		Audio:       rawAudio,
		Filename:    filename,
		AudioFormat: audioFmt,
		AudioURL:    audioURL,
		PromptText:  promptText,
		PreviewText: previewText,
		Language:    language,
		Extra:       extra,
	})
	durMS := int(time.Since(started).Milliseconds())
	if err != nil {
		a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
		a.recordUsage(r, key, execMeta, "voice_clone", "sync", statusFromErr(err), 0, durMS, 0, 0)
		return err
	}
	return a.persistAndRespondVoice(w, r, key, "clone", "voice_clone", name, language, promptText, previewText, res, execMeta, durMS, chars)
}

func (a *App) handleVoiceDesign(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	var in struct {
		Model       string         `json:"model"`
		VoiceID     string         `json:"voice_id"`
		Name        string         `json:"name"`
		Prompt      string         `json:"prompt"`
		PreviewText string         `json:"preview_text"`
		Language    string         `json:"language"`
		AccountID   string         `json:"account_id"`
		Extra       map[string]any `json:"extra"`
	}
	if err := decodeStrictJSON(w, r, &in); err != nil {
		return err
	}
	in.Model = strings.TrimSpace(in.Model)
	in.VoiceID = strings.TrimSpace(in.VoiceID)
	in.Name = strings.TrimSpace(in.Name)
	in.Prompt = strings.TrimSpace(in.Prompt)
	in.PreviewText = strings.TrimSpace(in.PreviewText)
	in.Language = strings.TrimSpace(in.Language)
	if in.Model == "" {
		return httpx.Invalid("model 为必填参数")
	}
	if in.Prompt == "" {
		return httpx.Invalid("prompt 为必填参数（请描述期望的音色特征）")
	}
	if in.PreviewText == "" {
		return httpx.Invalid("preview_text 为必填参数（用于生成音色试听音频）")
	}

	snap := a.Runtime.Current()
	if err := a.checkVoiceCreationQuota(r.Context(), key, snap, in.Model, in.VoiceID, runtime.ScopeVoiceDesign, "当前 API Key 未授权音色设计能力 (voice:design)"); err != nil {
		return err
	}

	accountID := ""
	if key == nil {
		accountID = strings.TrimSpace(in.AccountID)
	}

	chars := utf8.RuneCountInString(in.PreviewText)
	if err := a.Scheduler.ReserveQuota(key, "tts", chars, 0); err != nil {
		return err
	}
	defer a.Scheduler.ReleaseRequest(key)

	keyID := ""
	if key != nil {
		keyID = key.ID
	}

	started := time.Now()
	res, execMeta, err := a.Scheduler.ExecuteVoiceDesign(r.Context(), in.Model, accountID, driver.VoiceDesignRequest{
		Model:       in.Model,
		VoiceID:     in.VoiceID,
		Name:        in.Name,
		Prompt:      in.Prompt,
		PreviewText: in.PreviewText,
		Language:    in.Language,
		Extra:       in.Extra,
	})
	durMS := int(time.Since(started).Milliseconds())
	if err != nil {
		a.Scheduler.ReleaseDailyQuota(keyID, chars, 0)
		a.recordUsage(r, key, execMeta, "voice_design", "sync", statusFromErr(err), 0, durMS, 0, 0)
		return err
	}
	return a.persistAndRespondVoice(w, r, key, "design", "voice_design", in.Name, in.Language, in.Prompt, in.PreviewText, res, execMeta, durMS, chars)
}

func (a *App) lookupManagedVoice(r *http.Request, key *runtime.AuthKey) (store.ManagedVoice, string, error) {
	rawVoiceID := chi.URLParam(r, "voice_id")
	if unescaped, err := url.PathUnescape(rawVoiceID); err == nil && unescaped != "" {
		rawVoiceID = unescaped
	}
	voiceID := strings.TrimSpace(rawVoiceID)
	if voiceID == "" {
		return store.ManagedVoice{}, "", httpx.Invalid("缺少 voice_id")
	}
	modelPublicID := strings.TrimSpace(r.URL.Query().Get("model"))
	if modelPublicID == "" {
		return store.ManagedVoice{}, "", httpx.Invalid("缺少必填查询参数 model")
	}
	snap := a.Runtime.Current()
	if key != nil && !key.AllowsTarget(snap, modelPublicID) {
		return store.ManagedVoice{}, "", httpx.Forbidden()
	}
	rm, ok := snap.Models[modelPublicID]
	if !ok {
		return store.ManagedVoice{}, "", httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelPublicID)
	}
	rec, err := a.Store.GetVoice(r.Context(), rm.ProviderID, rm.ModelID, voiceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.ManagedVoice{}, "", httpx.Fail(404, "VOICE_NOT_FOUND", "音色不存在或非网关托管音色: "+voiceID)
		}
		return store.ManagedVoice{}, "", httpx.Fail(500, "STORE_ERROR", err.Error())
	}
	return rec, modelPublicID, nil
}

func (a *App) handleVoiceStatus(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	if key != nil && !key.HasAnyScope(runtime.ScopeTTS, runtime.ScopeVoiceClone, runtime.ScopeVoiceDesign) {
		return httpx.Forbidden()
	}
	rec, modelPublicID, err := a.lookupManagedVoice(r, key)
	if err != nil {
		return err
	}
	refresh := r.URL.Query().Get("refresh") == "true" || r.URL.Query().Get("refresh") == "1"
	if rec.Status == "training" || refresh {
		if res, serr := a.Scheduler.ExecuteVoiceStatus(r.Context(), rec, modelPublicID); serr == nil {
			nextStatus := res.Status
			if nextStatus == "" {
				nextStatus = rec.Status
			}
			metaChanged := len(res.Metadata) > 0
			if nextStatus != rec.Status || res.StatusMessage != rec.StatusMessage || (res.PreviewURL != "" && res.PreviewURL != rec.PreviewURL) || metaChanged {
				mergedMeta := rec.Metadata
				if metaChanged {
					mergedMeta = make(map[string]any, len(rec.Metadata)+len(res.Metadata))
					for k, v := range rec.Metadata {
						mergedMeta[k] = v
					}
					for k, v := range res.Metadata {
						mergedMeta[k] = v
					}
				}
				_ = a.Store.UpdateVoiceStatus(r.Context(), rec.ID, nextStatus, res.StatusMessage, res.PreviewURL, mergedMeta)
				rec.Status = nextStatus
				rec.StatusMessage = res.StatusMessage
				if res.PreviewURL != "" {
					rec.PreviewURL = res.PreviewURL
				}
				rec.Metadata = mergedMeta
				a.rebuildRuntime(r.Context())
			}
		} else if refresh {
			return serr
		}
	}
	out := formatVoiceResultPayload(rec, modelPublicID, nil, key == nil)
	if key != nil {
		out["created_by_me"] = rec.CreatorAPIKeyID != "" && rec.CreatorAPIKeyID == key.ID
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (a *App) handleVoiceDelete(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	rec, modelPublicID, err := a.lookupManagedVoice(r, key)
	if err != nil {
		return err
	}
	if key != nil {
		needScope := runtime.ScopeVoiceClone
		if rec.Source == "design" {
			needScope = runtime.ScopeVoiceDesign
		}
		if !key.HasScope(needScope) || rec.CreatorAPIKeyID == "" || rec.CreatorAPIKeyID != key.ID {
			return httpx.Fail(403, "FORBIDDEN", "仅拥有对应权限且创建该音色的 API Key 或管理员可删除")
		}
	}
	if err := a.Scheduler.ExecuteVoiceDelete(r.Context(), rec, modelPublicID); err != nil {
		return err
	}
	if err := a.Store.DeleteVoice(r.Context(), rec.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return httpx.Fail(500, "STORE_ERROR", "删除音色记录失败: "+err.Error())
	}
	a.rebuildRuntime(r.Context())
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"deleted":  true,
		"id":       rec.ID,
		"voice_id": rec.VoiceID,
		"model":    modelPublicID,
	})
}

func formatVoiceResultPayload(rec store.ManagedVoice, modelPublicID string, previewAudio []byte, isAdmin bool) map[string]any {
	out := map[string]any{
		"id":             rec.ID,
		"voice_id":       rec.VoiceID,
		"name":           rec.Name,
		"model":          modelPublicID,
		"provider":       rec.ProviderID,
		"source":         rec.Source,
		"status":         rec.Status,
		"model_scoped":   rec.ModelID != "",
		"languages":      rec.Languages,
		"created_at":     rec.CreatedAt,
	}
	if isAdmin && rec.AccountID != "" {
		out["account_id"] = rec.AccountID
	}
	if rec.StatusMessage != "" {
		out["status_message"] = rec.StatusMessage
	}
	if rec.Prompt != "" {
		out["prompt"] = rec.Prompt
	}
	if rec.PreviewText != "" {
		out["preview_text"] = rec.PreviewText
	}
	if rec.PreviewFormat != "" {
		out["preview_format"] = rec.PreviewFormat
	}
	if rec.PreviewURL != "" {
		out["preview_url"] = rec.PreviewURL
	}
	if len(previewAudio) > 0 {
		out["preview_audio"] = base64.StdEncoding.EncodeToString(previewAudio)
	}
	return out
}
