package aliyun

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"dolphin/internal/driver"
)

func (d Driver) resolveCustomizationEndpoint(cfg driver.ResolvedConfig) (string, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		if cfg.Region == "ap-southeast-1" {
			base = "https://dashscope-intl.aliyuncs.com"
		} else {
			base = "https://dashscope.aliyuncs.com"
		}
	} else {
		if u, err := url.Parse(base); err == nil && u.Host != "" {
			switch strings.ToLower(u.Scheme) {
			case "wss":
				u.Scheme = "https"
			case "ws":
				u.Scheme = "http"
			}
			// Strip websocket inference path if user set a full WS URL as BaseURL.
			if strings.Contains(u.Path, "/api-ws/") {
				u.Path = ""
			}
			base = u.String()
		}
	}
	return driver.Endpoint(base, "/api/v1/services/audio/tts/customization")
}

func (d Driver) customizationHeaders(cfg driver.ResolvedConfig) (http.Header, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, fmt.Errorf("%w: missing aliyun api_key", driver.ErrBadConfig)
	}
	h := driver.Bearer(apiKey)
	if wsID := strings.TrimSpace(cfg.String("workspace_id")); wsID != "" {
		h.Set("X-DashScope-WorkSpace", wsID)
	}
	return h, nil
}

func sanitizeAliyunPrefix(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() >= 10 {
				break
			}
		}
	}
	s := b.String()
	if s == "" || !unicode.IsLetter(rune(s[0])) {
		if len(s) > 8 {
			s = s[:8]
		}
		s = "vg" + s
	}
	return s
}

func mapAliyunVoiceStatus(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", "OK", "READY", "SUCCESS":
		return "ready"
	case "DEPLOYING", "INIT", "PENDING", "PROCESSING", "RUNNING":
		return "training"
	case "UNDEPLOYED", "FAILED", "ERROR":
		return "failed"
	default:
		return "training"
	}
}

func mimeForAudioFormat(fmtName string) string {
	ct := driver.ContentTypeForFormat(fmtName)
	if ct == "application/octet-stream" {
		return "audio/wav"
	}
	return ct
}

type dashScopeCustomResp struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Output  struct {
		VoiceID         string `json:"voice_id"`
		Voice           string `json:"voice"`
		Status          string `json:"status"`
		PreviewAudioURL string `json:"preview_audio_url"`
		PreviewAudio    *struct {
			Data   string `json:"data"`
			URL    string `json:"url"`
			Format string `json:"format"`
		} `json:"preview_audio"`
	} `json:"output"`
}

func (r dashScopeCustomResp) checkErr() error {
	if r.Code != "" && r.Code != "200" && !strings.EqualFold(r.Code, "Success") {
		return &driver.UpstreamError{Status: classifyDashScopeStatus(r.Code), Code: r.Code, Message: r.Message}
	}
	return nil
}

func (r dashScopeCustomResp) extractPreview() ([]byte, string, string) {
	if r.Output.PreviewAudio != nil {
		fmtName := strings.TrimSpace(r.Output.PreviewAudio.Format)
		if fmtName == "" {
			fmtName = "wav"
		}
		if raw := strings.TrimSpace(r.Output.PreviewAudio.Data); raw != "" {
			if idx := strings.Index(raw, ","); idx > 0 && strings.HasPrefix(strings.ToLower(raw), "data:") {
				raw = raw[idx+1:]
			}
			if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) > 0 {
				return b, fmtName, r.Output.PreviewAudio.URL
			}
		}
		if u := strings.TrimSpace(r.Output.PreviewAudio.URL); u != "" {
			return nil, fmtName, u
		}
	}
	if u := strings.TrimSpace(r.Output.PreviewAudioURL); u != "" {
		return nil, "wav", u
	}
	return nil, "", ""
}

func (d Driver) CloneVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceCloneRequest) (driver.VoiceResult, error) {
	headers, err := d.customizationHeaders(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	u, err := d.resolveCustomizationEndpoint(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	audioURL := strings.TrimSpace(req.AudioURL)
	if audioURL == "" && len(req.Audio) == 0 {
		return driver.VoiceResult{}, &driver.ParamError{Field: "file", Message: "阿里云百炼声音复刻需要上传音频文件或提供 audio_url"}
	}

	enrollmentModel := "voice-enrollment"
	if m, ok := req.Extra["enrollment_model"].(string); ok && strings.TrimSpace(m) != "" {
		enrollmentModel = strings.TrimSpace(m)
	}
	prefix := sanitizeAliyunPrefix(req.Name)
	if p, ok := req.Extra["prefix"].(string); ok && strings.TrimSpace(p) != "" {
		prefix = sanitizeAliyunPrefix(p)
	}

	input := driver.ApplyExtraBase(req.Extra, "action", "target_model", "prefix", "url", "audio", "enrollment_model")
	input["action"] = "create_voice"
	input["target_model"] = req.Model
	input["prefix"] = prefix
	if audioURL != "" {
		input["url"] = audioURL
	} else {
		dataURI := "data:" + mimeForAudioFormat(req.AudioFormat) + ";base64," + base64.StdEncoding.EncodeToString(req.Audio)
		input["audio"] = dataURI
	}
	if strings.TrimSpace(req.Language) != "" {
		if _, exists := input["language_hints"]; !exists {
			input["language_hints"] = []string{strings.TrimSpace(req.Language)}
		}
	}

	payload := map[string]any{
		"model": enrollmentModel,
		"input": input,
	}
	var out dashScopeCustomResp
	if err := driver.JSONPost(ctx, d.Transport, u, "aliyun.voice_clone", headers, payload, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := out.checkErr(); err != nil {
		return driver.VoiceResult{}, err
	}
	voiceID := strings.TrimSpace(out.Output.VoiceID)
	if voiceID == "" {
		voiceID = strings.TrimSpace(out.Output.Voice)
	}
	if voiceID == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "ALIYUN_VOICE_ERROR", Message: "阿里云百炼声音复刻未返回 voice_id"}
	}
	status := "training"
	if out.Output.Status != "" {
		status = mapAliyunVoiceStatus(out.Output.Status)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = voiceID
	}
	var langs []string
	if strings.TrimSpace(req.Language) != "" {
		langs = []string{strings.TrimSpace(req.Language)}
	}
	return driver.VoiceResult{
		VoiceID:     voiceID,
		Name:        name,
		Source:      "clone",
		Status:      status,
		ModelScoped: true,
		Languages:   langs,
		Metadata: map[string]any{
			"enrollment_model": enrollmentModel,
			"target_model":     req.Model,
		},
	}, nil
}

func (d Driver) DesignVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceDesignRequest) (driver.VoiceResult, error) {
	headers, err := d.customizationHeaders(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	u, err := d.resolveCustomizationEndpoint(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return driver.VoiceResult{}, &driver.ParamError{Field: "prompt", Message: "阿里云百炼音色设计需要填写音色描述 prompt"}
	}
	if strings.TrimSpace(req.PreviewText) == "" {
		return driver.VoiceResult{}, &driver.ParamError{Field: "preview_text", Message: "阿里云百炼音色设计需要填写试听文本 preview_text"}
	}

	designModel := "voice-enrollment"
	if m, ok := req.Extra["design_model"].(string); ok && strings.TrimSpace(m) != "" {
		designModel = strings.TrimSpace(m)
	}
	prefix := sanitizeAliyunPrefix(req.Name)
	if p, ok := req.Extra["prefix"].(string); ok && strings.TrimSpace(p) != "" {
		prefix = sanitizeAliyunPrefix(p)
	} else if req.VoiceID != "" {
		prefix = sanitizeAliyunPrefix(req.VoiceID)
	}

	input := driver.ApplyExtraBase(req.Extra, "action", "target_model", "prefix", "voice_prompt", "preview_text", "design_model", "parameters")
	input["action"] = "create_voice"
	input["target_model"] = req.Model
	input["prefix"] = prefix
	input["voice_prompt"] = strings.TrimSpace(req.Prompt)
	input["preview_text"] = strings.TrimSpace(req.PreviewText)
	if strings.TrimSpace(req.Language) != "" {
		if _, exists := input["language_hints"]; !exists {
			input["language_hints"] = []string{strings.TrimSpace(req.Language)}
		}
	}

	params := map[string]any{"sample_rate": 24000, "response_format": "wav"}
	if rawParams, ok := req.Extra["parameters"].(map[string]any); ok {
		for k, v := range rawParams {
			params[k] = v
		}
	}
	payload := map[string]any{
		"model":      designModel,
		"input":      input,
		"parameters": params,
	}
	var out dashScopeCustomResp
	if err := driver.JSONPost(ctx, d.Transport, u, "aliyun.voice_design", headers, payload, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := out.checkErr(); err != nil {
		return driver.VoiceResult{}, err
	}
	voiceID := strings.TrimSpace(out.Output.VoiceID)
	if voiceID == "" {
		voiceID = strings.TrimSpace(out.Output.Voice)
	}
	if voiceID == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "ALIYUN_VOICE_ERROR", Message: "阿里云百炼音色设计未返回 voice_id"}
	}
	previewAudio, previewFmt, previewURL := out.extractPreview()
	status := "ready"
	if out.Output.Status != "" {
		status = mapAliyunVoiceStatus(out.Output.Status)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = voiceID
	}
	var langs []string
	if strings.TrimSpace(req.Language) != "" {
		langs = []string{strings.TrimSpace(req.Language)}
	}
	return driver.VoiceResult{
		VoiceID:       voiceID,
		Name:          name,
		Source:        "design",
		Status:        status,
		ModelScoped:   true,
		PreviewAudio:  previewAudio,
		PreviewFormat: previewFmt,
		PreviewURL:    previewURL,
		Languages:     langs,
		Metadata: map[string]any{
			"enrollment_model": designModel,
			"target_model":     req.Model,
		},
	}, nil
}

func (d Driver) GetVoiceStatus(ctx context.Context, cfg driver.ResolvedConfig, _, voiceID string, meta map[string]any) (driver.VoiceResult, error) {
	headers, err := d.customizationHeaders(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	u, err := d.resolveCustomizationEndpoint(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	model := "voice-enrollment"
	if meta != nil {
		if m, ok := meta["enrollment_model"].(string); ok && strings.TrimSpace(m) != "" {
			model = strings.TrimSpace(m)
		}
	}
	var out dashScopeCustomResp
	if err := driver.JSONPost(ctx, d.Transport, u, "aliyun.voice_status", headers, map[string]any{
		"model": model,
		"input": map[string]any{
			"action":   "query_voice",
			"voice_id": voiceID,
		},
	}, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := out.checkErr(); err != nil {
		return driver.VoiceResult{}, err
	}
	return driver.VoiceResult{
		VoiceID:    voiceID,
		Status:     mapAliyunVoiceStatus(out.Output.Status),
		PreviewURL: out.Output.PreviewAudioURL,
	}, nil
}

func (d Driver) DeleteVoice(ctx context.Context, cfg driver.ResolvedConfig, _, voiceID, _ string, meta map[string]any) error {
	headers, err := d.customizationHeaders(cfg)
	if err != nil {
		return err
	}
	u, err := d.resolveCustomizationEndpoint(cfg)
	if err != nil {
		return err
	}
	model := "voice-enrollment"
	if meta != nil {
		if m, ok := meta["enrollment_model"].(string); ok && strings.TrimSpace(m) != "" {
			model = strings.TrimSpace(m)
		}
	}
	var out dashScopeCustomResp
	if err := driver.JSONPost(ctx, d.Transport, u, "aliyun.voice_delete", headers, map[string]any{
		"model": model,
		"input": map[string]any{
			"action":   "delete_voice",
			"voice_id": voiceID,
		},
	}, &out); err != nil {
		return err
	}
	return out.checkErr()
}
