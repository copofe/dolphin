package volcengine

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"dolphin/internal/driver"
)

func (d Driver) resolveMegaTTSAuth(cfg driver.ResolvedConfig, modelID string, extra map[string]any) (endpointBase string, headers http.Header, appID string, err error) {
	mode, aid, secret, err := d.resolveModelAuth(modelID, cfg)
	if err != nil {
		return "", nil, "", err
	}
	base := d.resolveOpenspeechEndpoint(cfg)
	resourceID := "seed-icl-2.0"
	if r := strings.TrimSpace(cfg.String("resource_id")); r != "" {
		resourceID = r
	}
	if extra != nil {
		if r, ok := extra["resource_id"].(string); ok && strings.TrimSpace(r) != "" {
			resourceID = strings.TrimSpace(r)
		}
	}
	h := http.Header{
		"Resource-Id": {resourceID},
	}
	if mode == "api_key" {
		h.Set("X-Api-Key", secret)
		h.Set("X-Api-Resource-Id", resourceID)
	} else {
		h.Set("Authorization", "Bearer;"+secret)
		h.Set("X-Api-App-Id", aid)
		h.Set("X-Api-Access-Key", secret)
		h.Set("X-Api-Resource-Id", resourceID)
	}
	return base, h, aid, nil
}

func mapVolcLanguageCode(lang string) int {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "zh", "zh-cn":
		return 0
	case "en", "en-us":
		return 1
	case "ja", "jp":
		return 2
	case "es":
		return 3
	case "id":
		return 4
	case "pt":
		return 5
	default:
		return 0
	}
}

func mapVolcTrainStatus(code int) string {
	switch code {
	case 2, 4: // Success / Active
		return "ready"
	case 3: // Failed
		return "failed"
	default: // 0 NotFound / 1 Training
		return "training"
	}
}

type megaTTSBaseResp struct {
	StatusCode    int    `json:"StatusCode"`
	StatusMessage string `json:"StatusMessage"`
}

func (b *megaTTSBaseResp) checkErr() error {
	if b == nil || b.StatusCode == 0 {
		return nil
	}
	status := http.StatusBadGateway
	switch b.StatusCode {
	case 1101, 1102, 1103:
		status = http.StatusUnauthorized
	case 1106, 1109, 1111, 1112:
		status = http.StatusUnprocessableEntity
	case 1122:
		status = http.StatusTooManyRequests
	}
	return &driver.UpstreamError{
		Status:  status,
		Code:    fmt.Sprintf("VOLC_ICL_%d", b.StatusCode),
		Message: strings.TrimSpace(b.StatusMessage),
	}
}

func (d Driver) CloneVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceCloneRequest) (driver.VoiceResult, error) {
	speakerID := strings.TrimSpace(req.VoiceID)
	if speakerID == "" {
		return driver.VoiceResult{}, &driver.ParamError{Field: "voice_id", Message: "火山引擎声音复刻必须传入控制台已分配的 speaker_id（如 S_xxxxxx）"}
	}
	if len(req.Audio) == 0 {
		return driver.VoiceResult{}, &driver.ParamError{Field: "file", Message: "火山引擎声音复刻需要上传参考音频文件"}
	}
	base, headers, appID, err := d.resolveMegaTTSAuth(cfg, req.Model, req.Extra)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	u, err := driver.Endpoint(base, "/api/v1/mega_tts/audio/upload")
	if err != nil {
		return driver.VoiceResult{}, err
	}

	audioFmt := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.AudioFormat)), ".")
	if audioFmt == "" {
		audioFmt = "wav"
	}
	audioItem := map[string]any{
		"audio_bytes":  base64.StdEncoding.EncodeToString(req.Audio),
		"audio_format": audioFmt,
	}
	if strings.TrimSpace(req.PromptText) != "" {
		audioItem["text"] = strings.TrimSpace(req.PromptText)
	}

	payload := driver.ApplyExtraBase(req.Extra, "appid", "speaker_id", "audios", "resource_id")
	if appID != "" {
		payload["appid"] = appID
	}
	payload["speaker_id"] = speakerID
	payload["audios"] = []map[string]any{audioItem}
	if _, ok := payload["source"]; !ok {
		payload["source"] = 2
	}
	if _, ok := payload["language"]; !ok {
		payload["language"] = mapVolcLanguageCode(req.Language)
	}
	if _, ok := payload["model_type"]; !ok {
		payload["model_type"] = 5 // ICL 2.0
	}

	var out struct {
		BaseResp  *megaTTSBaseResp `json:"BaseResp"`
		SpeakerID string           `json:"speaker_id"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "volcengine.voice_clone", headers, payload, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := out.BaseResp.checkErr(); err != nil {
		return driver.VoiceResult{}, err
	}
	if strings.TrimSpace(out.SpeakerID) != "" {
		speakerID = strings.TrimSpace(out.SpeakerID)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = speakerID
	}
	var langs []string
	if strings.TrimSpace(req.Language) != "" {
		langs = []string{strings.TrimSpace(req.Language)}
	}
	return driver.VoiceResult{
		VoiceID:     speakerID,
		Name:        name,
		Source:      "clone",
		Status:      "training",
		ModelScoped: true,
		Languages:   langs,
		Metadata: map[string]any{
			"resource_id": headers.Get("Resource-Id"),
		},
	}, nil
}

func (d Driver) GetVoiceStatus(ctx context.Context, cfg driver.ResolvedConfig, modelID, voiceID string, meta map[string]any) (driver.VoiceResult, error) {
	base, headers, appID, err := d.resolveMegaTTSAuth(cfg, modelID, meta)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	u, err := driver.Endpoint(base, "/api/v1/mega_tts/status")
	if err != nil {
		return driver.VoiceResult{}, err
	}
	body := map[string]any{"speaker_id": voiceID}
	if appID != "" {
		body["appid"] = appID
	}
	var out struct {
		BaseResp  *megaTTSBaseResp `json:"BaseResp"`
		SpeakerID string           `json:"speaker_id"`
		Status    int              `json:"status"`
		DemoAudio string           `json:"demo_audio"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "volcengine.voice_status", headers, body, &out); err != nil {
		return driver.VoiceResult{}, err
	}
	if err := out.BaseResp.checkErr(); err != nil {
		return driver.VoiceResult{}, err
	}
	return driver.VoiceResult{
		VoiceID:    voiceID,
		Status:     mapVolcTrainStatus(out.Status),
		PreviewURL: strings.TrimSpace(out.DemoAudio),
	}, nil
}

func (d Driver) DeleteVoice(_ context.Context, _ driver.ResolvedConfig, _, _, _ string, _ map[string]any) error {
	// Volcengine speaker slots are managed in the console and cannot be deleted via API.
	return driver.ErrUnsupported
}
