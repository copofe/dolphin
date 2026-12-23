package minimax

import (
	"context"
	"strings"

	"dolphin/internal/driver"
)

func (d Driver) ListVoices(ctx context.Context, cfg driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	if modelID != "" {
		if d.Catalog != nil {
			if m, ok := d.Catalog.Model("minimax", modelID); ok && m.Operation != "tts" {
				return nil, nil
			}
		}
		if strings.HasPrefix(strings.ToLower(modelID), "asr") {
			return nil, nil
		}
	}
	var staticVoices []driver.VoiceSpec
	if d.Catalog != nil {
		staticVoices = d.Catalog.Voices("minimax", modelID)
	}
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return staticVoices, nil
	}
	base := d.resolveNonTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/get_voice")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Base    *status `json:"base_resp"`
		TraceID string  `json:"trace_id"`
		System  []struct {
			ID   string `json:"voice_id"`
			Name string `json:"voice_name"`
		} `json:"system_voice"`
		Cloned []struct {
			ID          string   `json:"voice_id"`
			Name        string   `json:"voice_name"`
			Description []string `json:"description"`
		} `json:"voice_cloning"`
		Generated []struct {
			ID          string   `json:"voice_id"`
			Name        string   `json:"voice_name"`
			Description []string `json:"description"`
		} `json:"voice_generation"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "minimax.voices", driver.Bearer(apiKey), map[string]string{"voice_type": "all"}, &resp); err != nil {
		return nil, err
	}
	if err := checkStatus(resp.Base, resp.TraceID); err != nil {
		return nil, err
	}
	staticByID := make(map[string]driver.VoiceSpec, len(staticVoices))
	for _, sv := range staticVoices {
		staticByID[sv.ID] = sv
	}
	out := make([]driver.VoiceSpec, 0, len(resp.System)+len(resp.Cloned)+len(resp.Generated))
	for _, v := range resp.System {
		spec := driver.VoiceSpec{
			ID:       v.ID,
			Name:     v.Name,
			Category: "system",
		}
		if sv, ok := staticByID[v.ID]; ok {
			if spec.Name == "" {
				spec.Name = sv.Name
			}
			spec.Languages = sv.Languages
			spec.Gender = sv.Gender
			spec.Tags = sv.Tags
			spec.PreviewURL = sv.PreviewURL
			spec.ParamOverrides = sv.ParamOverrides
		}
		if spec.Name == "" {
			spec.Name = v.ID
		}
		out = append(out, spec)
	}
	for _, v := range resp.Cloned {
		if strings.TrimSpace(v.ID) == "" {
			continue
		}
		name := strings.TrimSpace(v.Name)
		if name == "" {
			name = v.ID
		}
		out = append(out, driver.VoiceSpec{
			ID:        v.ID,
			Name:      name,
			AccountID: cfg.AccountID,
			Category:  "cloned",
			Status:    "ready",
			Tags:      []string{"复刻音色"},
		})
	}
	for _, v := range resp.Generated {
		if strings.TrimSpace(v.ID) == "" {
			continue
		}
		name := strings.TrimSpace(v.Name)
		if name == "" {
			name = v.ID
		}
		out = append(out, driver.VoiceSpec{
			ID:        v.ID,
			Name:      name,
			AccountID: cfg.AccountID,
			Category:  "designed",
			Status:    "ready",
			Prompt:    strings.Join(v.Description, " "),
			Tags:      []string{"设计音色"},
		})
	}
	return out, nil
}
