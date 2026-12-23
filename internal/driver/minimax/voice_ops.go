package minimax

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"

	"dolphin/internal/driver"
)

func generateMiniMaxVoiceID(prefix string) string {
	return prefix + driver.RandomHex(6)
}

func decodeMiniMaxAudioField(raw string) (audio []byte, audioURL string, format string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, "", ""
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return nil, s, "mp3"
	}
	if decoded, err := hex.DecodeString(s); err == nil && len(decoded) > 0 {
		return decoded, "", "mp3"
	}
	return nil, "", ""
}

func (d Driver) uploadVoiceFile(ctx context.Context, base, apiKey, purpose, filename string, raw []byte) (int64, error) {
	u, err := driver.Endpoint(base, "/v1/files/upload")
	if err != nil {
		return 0, err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("purpose", purpose); err != nil {
		return 0, err
	}
	if filename == "" {
		filename = "sample.wav"
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return 0, err
	}
	if _, err := fw.Write(raw); err != nil {
		return 0, err
	}
	if err := mw.Close(); err != nil {
		return 0, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &body)
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := d.Transport.Do(httpReq, 4<<20)
	if err != nil {
		return 0, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return 0, &driver.UpstreamError{Status: res.Status, Code: "MINIMAX_UPLOAD_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
	}
	var out struct {
		Base    *status `json:"base_resp"`
		TraceID string  `json:"trace_id"`
		File    struct {
			FileID json.Number `json:"file_id"`
		} `json:"file"`
	}
	dec := json.NewDecoder(bytes.NewReader(res.Body))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return 0, fmt.Errorf("decode minimax file upload: %w", err)
	}
	if err := checkStatus(out.Base, out.TraceID); err != nil {
		return 0, err
	}
	fid, err := out.File.FileID.Int64()
	if err != nil || fid == 0 {
		return 0, &driver.UpstreamError{Status: 502, Code: "MINIMAX_UPLOAD_ERROR", Message: "MiniMax 文件上传未返回有效 file_id"}
	}
	return fid, nil
}

func (d Driver) CloneVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceCloneRequest) (driver.VoiceResult, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return driver.VoiceResult{}, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	if len(req.Audio) == 0 {
		return driver.VoiceResult{}, &driver.ParamError{Field: "file", Message: "MiniMax 音色克隆需要上传参考音频文件（MP3 / M4A / WAV）"}
	}
	base := d.resolveNonTTSEndpoint(cfg)
	filename := req.Filename
	if filename == "" {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.AudioFormat)), ".")
		if ext == "" {
			ext = "wav"
		}
		filename = "sample." + ext
	}
	fileID, err := d.uploadVoiceFile(ctx, base, apiKey, "voice_clone", filename, req.Audio)
	if err != nil {
		return driver.VoiceResult{}, err
	}

	voiceID := strings.TrimSpace(req.VoiceID)
	if voiceID == "" {
		voiceID = generateMiniMaxVoiceID("dolphin_clone_")
	}

	payload := driver.ApplyExtraBase(req.Extra, "file_id", "voice_id")
	payload["file_id"] = fileID
	payload["voice_id"] = voiceID
	if strings.TrimSpace(req.PreviewText) != "" {
		payload["text"] = strings.TrimSpace(req.PreviewText)
		if req.Model != "" {
			payload["model"] = req.Model
		}
	}
	if lang := mapLanguageBoost(req.Language); lang != "" {
		if _, exists := payload["language_boost"]; !exists {
			payload["language_boost"] = lang
		}
	}

	u, err := driver.Endpoint(base, "/v1/voice_clone")
	if err != nil {
		return driver.VoiceResult{}, err
	}
	var out struct {
		Base      *status `json:"base_resp"`
		TraceID   string  `json:"trace_id"`
		DemoAudio string  `json:"demo_audio"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "minimax.voice_clone", driver.Bearer(apiKey), payload, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := checkStatus(out.Base, out.TraceID); err != nil {
		return driver.VoiceResult{}, err
	}

	previewAudio, previewURL, previewFmt := decodeMiniMaxAudioField(out.DemoAudio)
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
		Source:        "clone",
		Status:        "ready",
		ModelScoped:   false,
		PreviewAudio:  previewAudio,
		PreviewFormat: previewFmt,
		PreviewURL:    previewURL,
		Languages:     langs,
		Metadata: map[string]any{
			"file_id":    fileID,
			"voice_type": "voice_cloning",
		},
	}, nil
}

func (d Driver) DesignVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceDesignRequest) (driver.VoiceResult, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return driver.VoiceResult{}, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return driver.VoiceResult{}, &driver.ParamError{Field: "prompt", Message: "MiniMax 音色设计需要填写音色描述 prompt"}
	}
	if strings.TrimSpace(req.PreviewText) == "" {
		return driver.VoiceResult{}, &driver.ParamError{Field: "preview_text", Message: "MiniMax 音色设计需要填写试听文本 preview_text"}
	}

	base := d.resolveNonTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/voice_design")
	if err != nil {
		return driver.VoiceResult{}, err
	}

	payload := driver.ApplyExtraBase(req.Extra, "prompt", "preview_text", "voice_id")
	payload["prompt"] = strings.TrimSpace(req.Prompt)
	payload["preview_text"] = strings.TrimSpace(req.PreviewText)
	if vid := strings.TrimSpace(req.VoiceID); vid != "" {
		payload["voice_id"] = vid
	}

	var out struct {
		Base       *status `json:"base_resp"`
		TraceID    string  `json:"trace_id"`
		VoiceID    string  `json:"voice_id"`
		TrialAudio string  `json:"trial_audio"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "minimax.voice_design", driver.Bearer(apiKey), payload, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := checkStatus(out.Base, out.TraceID); err != nil {
		return driver.VoiceResult{}, err
	}
	voiceID := strings.TrimSpace(out.VoiceID)
	if voiceID == "" {
		voiceID = strings.TrimSpace(req.VoiceID)
	}
	if voiceID == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "MINIMAX_VOICE_DESIGN_ERROR", Message: "MiniMax 音色设计未返回 voice_id"}
	}

	previewAudio, previewURL, previewFmt := decodeMiniMaxAudioField(out.TrialAudio)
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
		Status:        "ready",
		ModelScoped:   false,
		PreviewAudio:  previewAudio,
		PreviewFormat: previewFmt,
		PreviewURL:    previewURL,
		Languages:     langs,
		Metadata: map[string]any{
			"voice_type": "voice_generation",
		},
	}, nil
}

func (d Driver) GetVoiceStatus(_ context.Context, _ driver.ResolvedConfig, _, voiceID string, _ map[string]any) (driver.VoiceResult, error) {
	return driver.VoiceResult{
		VoiceID: voiceID,
		Status:  "ready",
	}, nil
}

func (d Driver) DeleteVoice(ctx context.Context, cfg driver.ResolvedConfig, _, voiceID, source string, meta map[string]any) error {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	voiceType := ""
	if meta != nil {
		if vt, ok := meta["voice_type"].(string); ok {
			voiceType = strings.TrimSpace(vt)
		}
	}
	if voiceType == "" {
		if source == "design" {
			voiceType = "voice_generation"
		} else {
			voiceType = "voice_cloning"
		}
	}
	base := d.resolveNonTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/delete_voice")
	if err != nil {
		return err
	}
	var out struct {
		Base    *status `json:"base_resp"`
		TraceID string  `json:"trace_id"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "minimax.delete_voice", driver.Bearer(apiKey), map[string]any{
		"voice_type": voiceType,
		"voice_id":   voiceID,
	}, &out); err != nil {
		return err
	}
	return checkStatus(out.Base, out.TraceID)
}
