package elevenlabs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dolphin/internal/driver"
)

func (d Driver) CloneVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceCloneRequest) (driver.VoiceResult, error) {
	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if len(req.Audio) == 0 {
		return driver.VoiceResult{}, &driver.ParamError{Field: "file", Message: "ElevenLabs 音色克隆需要上传参考音频文件（MP3 / WAV / M4A / OGG / FLAC）"}
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "dolphin_clone_" + driver.RandomHex(4)
	}
	filename := strings.TrimSpace(req.Filename)
	if filename == "" {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.AudioFormat)), ".")
		if ext == "" {
			ext = "mp3"
		}
		filename = "sample." + ext
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("name", name); err != nil {
		return driver.VoiceResult{}, err
	}
	if desc := strings.TrimSpace(req.PromptText); desc != "" {
		if err := mw.WriteField("description", desc); err != nil {
			return driver.VoiceResult{}, err
		}
	} else if desc, ok := req.Extra["description"].(string); ok && strings.TrimSpace(desc) != "" {
		if err := mw.WriteField("description", strings.TrimSpace(desc)); err != nil {
			return driver.VoiceResult{}, err
		}
	}
	if b, ok := driver.ExtraBool(req.Extra["remove_background_noise"]); ok {
		if err := mw.WriteField("remove_background_noise", strconv.FormatBool(b)); err != nil {
			return driver.VoiceResult{}, err
		}
	}
	if labels, ok := req.Extra["labels"]; ok && labels != nil {
		if s, isStr := labels.(string); isStr {
			if err := mw.WriteField("labels", s); err != nil {
				return driver.VoiceResult{}, err
			}
		} else if b, err := json.Marshal(labels); err == nil {
			if err := mw.WriteField("labels", string(b)); err != nil {
				return driver.VoiceResult{}, err
			}
		}
	}

	fw, err := mw.CreateFormFile("files", filename)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if _, err := fw.Write(req.Audio); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := mw.Close(); err != nil {
		return driver.VoiceResult{}, err
	}

	base := d.resolveEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/voices/add")
	if err != nil {
		return driver.VoiceResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &buf)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("xi-api-key", apiKey)

	res, err := d.Transport.Do(httpReq, 4<<20)
	if err != nil {
		return driver.VoiceResult{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.VoiceResult{}, parseAPIError(res.Status, res.Body, res.RetryAfter, "ELEVENLABS_VOICE_CLONE_ERROR")
	}

	var out struct {
		VoiceID              string `json:"voice_id"`
		RequiresVerification bool   `json:"requires_verification"`
	}
	if err := json.Unmarshal(res.Body, &out); err != nil {
		return driver.VoiceResult{}, fmt.Errorf("decode ElevenLabs voice clone: %w", err)
	}
	voiceID := strings.TrimSpace(out.VoiceID)
	if voiceID == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "ELEVENLABS_VOICE_CLONE_ERROR", Message: "ElevenLabs 音色克隆未返回 voice_id"}
	}

	var langs []string
	if strings.TrimSpace(req.Language) != "" {
		langs = []string{strings.TrimSpace(req.Language)}
	}
	return driver.VoiceResult{
		VoiceID:     voiceID,
		Name:        name,
		Source:      "clone",
		Status:      "ready",
		ModelScoped: false,
		Languages:   langs,
		Metadata: map[string]any{
			"requires_verification": out.RequiresVerification,
		},
	}, nil
}

func (d Driver) DesignVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceDesignRequest) (driver.VoiceResult, error) {
	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return driver.VoiceResult{}, &driver.ParamError{Field: "prompt", Message: "ElevenLabs 音色设计需要填写音色描述 prompt（20~1000 字符）"}
	}

	base := d.resolveEndpoint(cfg)
	designURL, err := driver.Endpoint(base, "/v1/text-to-voice/design")
	if err != nil {
		return driver.VoiceResult{}, err
	}

	designPayload := driver.ApplyExtraBase(req.Extra, "voice_description", "text", "auto_generate_text", "voice_name", "generated_voice_id")
	designPayload["voice_description"] = prompt
	if _, exists := designPayload["model_id"]; !exists {
		designPayload["model_id"] = "eleven_ttv_v3"
	}
	previewText := strings.TrimSpace(req.PreviewText)
	if previewText != "" {
		designPayload["text"] = previewText
	} else {
		designPayload["auto_generate_text"] = true
	}

	var designOut struct {
		Previews []struct {
			AudioBase64      string `json:"audio_base_64"`
			GeneratedVoiceID string `json:"generated_voice_id"`
			MediaType        string `json:"media_type"`
		} `json:"previews"`
		Text string `json:"text"`
	}
	if err := d.postJSON(ctx, designURL, apiKey, designPayload, &designOut, "ELEVENLABS_VOICE_DESIGN_ERROR"); err != nil {
		return driver.VoiceResult{}, err
	}
	if len(designOut.Previews) == 0 || strings.TrimSpace(designOut.Previews[0].GeneratedVoiceID) == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "ELEVENLABS_VOICE_DESIGN_ERROR", Message: "ElevenLabs 音色设计未返回可用预览音色"}
	}
	chosen := designOut.Previews[0]

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "dolphin_design_" + driver.RandomHex(4)
	}

	createURL, err := driver.Endpoint(base, "/v1/text-to-voice")
	if err != nil {
		return driver.VoiceResult{}, err
	}
	createPayload := map[string]any{
		"voice_name":         name,
		"voice_description":  prompt,
		"generated_voice_id": chosen.GeneratedVoiceID,
	}
	if labels, ok := req.Extra["labels"]; ok && labels != nil {
		createPayload["labels"] = labels
	}

	var createOut struct {
		VoiceID    string `json:"voice_id"`
		Name       string `json:"name"`
		PreviewURL string `json:"preview_url"`
	}
	if err := d.postJSON(ctx, createURL, apiKey, createPayload, &createOut, "ELEVENLABS_VOICE_CREATE_ERROR"); err != nil {
		return driver.VoiceResult{}, err
	}
	voiceID := strings.TrimSpace(createOut.VoiceID)
	if voiceID == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "ELEVENLABS_VOICE_CREATE_ERROR", Message: "ElevenLabs 保存设计音色未返回 voice_id"}
	}

	var previewAudio []byte
	previewFmt := ""
	if chosen.AudioBase64 != "" {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(chosen.AudioBase64)); err == nil && len(decoded) > 0 {
			previewAudio = decoded
			previewFmt = "mp3"
			if strings.Contains(strings.ToLower(chosen.MediaType), "wav") {
				previewFmt = "wav"
			}
		}
	}

	var langs []string
	if strings.TrimSpace(req.Language) != "" {
		langs = []string{strings.TrimSpace(req.Language)}
	}
	if createOut.Name != "" {
		name = createOut.Name
	}
	return driver.VoiceResult{
		VoiceID:       voiceID,
		Name:          name,
		Source:        "design",
		Status:        "ready",
		ModelScoped:   false,
		PreviewAudio:  previewAudio,
		PreviewFormat: previewFmt,
		PreviewURL:    strings.TrimSpace(createOut.PreviewURL),
		Languages:     langs,
		Metadata: map[string]any{
			"generated_voice_id": chosen.GeneratedVoiceID,
		},
	}, nil
}

func (d Driver) GetVoiceStatus(ctx context.Context, cfg driver.ResolvedConfig, _, voiceID string, _ map[string]any) (driver.VoiceResult, error) {
	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	base := d.resolveEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/voices/"+url.PathEscape(voiceID))
	if err != nil {
		return driver.VoiceResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	httpReq.Header.Set("xi-api-key", apiKey)

	res, err := d.Transport.Do(httpReq, 4<<20)
	if err != nil {
		return driver.VoiceResult{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.VoiceResult{}, parseAPIError(res.Status, res.Body, res.RetryAfter, "ELEVENLABS_VOICE_GET_ERROR")
	}
	var out struct {
		VoiceID    string `json:"voice_id"`
		Name       string `json:"name"`
		PreviewURL string `json:"preview_url"`
	}
	if err := json.Unmarshal(res.Body, &out); err != nil {
		return driver.VoiceResult{}, fmt.Errorf("decode ElevenLabs get voice: %w", err)
	}
	id := strings.TrimSpace(out.VoiceID)
	if id == "" {
		id = voiceID
	}
	return driver.VoiceResult{
		VoiceID:    id,
		Name:       strings.TrimSpace(out.Name),
		Status:     "ready",
		PreviewURL: strings.TrimSpace(out.PreviewURL),
	}, nil
}

func (d Driver) DeleteVoice(ctx context.Context, cfg driver.ResolvedConfig, _, voiceID, _ string, _ map[string]any) error {
	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return err
	}
	base := d.resolveEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/voices/"+url.PathEscape(voiceID))
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	httpReq.Header.Set("xi-api-key", apiKey)

	res, err := d.Transport.Do(httpReq, 4<<20)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return parseAPIError(res.Status, res.Body, res.RetryAfter, "ELEVENLABS_VOICE_DELETE_ERROR")
	}
	return nil
}

func (d Driver) postJSON(ctx context.Context, endpoint, apiKey string, payload, dst any, errCode string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("xi-api-key", apiKey)

	res, err := d.Transport.Do(httpReq, 48<<20)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return parseAPIError(res.Status, res.Body, res.RetryAfter, errCode)
	}
	if dst == nil {
		return nil
	}
	return json.Unmarshal(res.Body, dst)
}
