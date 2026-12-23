package elevenlabs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dolphin/internal/driver"
)

const (
	voicesPageSize = 100
	maxVoicePages  = 50
)

type apiVoice struct {
	VoiceID           string            `json:"voice_id"`
	Name              string            `json:"name"`
	Category          string            `json:"category"`
	Description       string            `json:"description"`
	PreviewURL        string            `json:"preview_url"`
	Labels            map[string]string `json:"labels"`
	VerifiedLanguages []struct {
		Language string `json:"language"`
		Locale   string `json:"locale"`
	} `json:"verified_languages"`
}

func (d Driver) fetchVoicesPage(ctx context.Context, cfg driver.ResolvedConfig, apiKey string, pageSize int, pageToken string) ([]apiVoice, string, bool, error) {
	base := d.resolveEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, "/v2/voices")
	if err != nil {
		return nil, "", false, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, "", false, err
	}
	q := u.Query()
	q.Set("page_size", strconv.Itoa(pageSize))
	q.Set("include_total_count", "false")
	if pageToken != "" {
		q.Set("next_page_token", pageToken)
	}
	u.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", false, err
	}
	httpReq.Header.Set("xi-api-key", apiKey)

	res, err := d.Transport.Do(httpReq, 16<<20)
	if err != nil {
		return nil, "", false, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return nil, "", false, parseAPIError(res.Status, res.Body, res.RetryAfter, "ELEVENLABS_VOICES_ERROR")
	}

	var resp struct {
		Voices        []apiVoice `json:"voices"`
		HasMore       bool       `json:"has_more"`
		NextPageToken string     `json:"next_page_token"`
	}
	if err := json.Unmarshal(res.Body, &resp); err != nil {
		return nil, "", false, fmt.Errorf("decode ElevenLabs voices: %w", err)
	}
	return resp.Voices, strings.TrimSpace(resp.NextPageToken), resp.HasMore, nil
}

func (d Driver) ListVoices(ctx context.Context, cfg driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	if modelID != "" {
		if d.Catalog != nil {
			if m, ok := d.Catalog.Model("elevenlabs", modelID); ok && m.Operation != "tts" {
				return nil, nil
			}
		}
		if strings.HasPrefix(strings.ToLower(modelID), "scribe") {
			return nil, nil
		}
	}

	var staticVoices []driver.VoiceSpec
	if d.Catalog != nil {
		staticVoices = d.Catalog.Voices("elevenlabs", modelID)
	}
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return staticVoices, nil
	}

	staticByID := make(map[string]driver.VoiceSpec, len(staticVoices))
	for _, sv := range staticVoices {
		staticByID[sv.ID] = sv
	}

	var all []apiVoice
	token := ""
	for page := 0; page < maxVoicePages; page++ {
		voices, nextToken, hasMore, err := d.fetchVoicesPage(ctx, cfg, apiKey, voicesPageSize, token)
		if err != nil {
			return nil, err
		}
		all = append(all, voices...)
		if !hasMore || nextToken == "" || nextToken == token {
			break
		}
		token = nextToken
	}

	seen := make(map[string]bool, len(all))
	out := make([]driver.VoiceSpec, 0, len(all))
	for _, v := range all {
		vid := strings.TrimSpace(v.VoiceID)
		if vid == "" || seen[vid] {
			continue
		}
		seen[vid] = true

		name := strings.TrimSpace(v.Name)
		if name == "" {
			name = vid
		}

		cat := mapVoiceCategory(v.Category)
		gender := strings.ToLower(strings.TrimSpace(v.Labels["gender"]))
		var tags []string
		for _, k := range []string{"accent", "age", "descriptive", "description", "use_case"} {
			if val := strings.TrimSpace(v.Labels[k]); val != "" {
				tags = append(tags, val)
			}
		}

		langSet := make(map[string]bool)
		var langs []string
		addLang := func(l string) {
			l = strings.TrimSpace(l)
			if l != "" && !langSet[l] {
				langSet[l] = true
				langs = append(langs, l)
			}
		}
		if l := v.Labels["language"]; l != "" {
			addLang(l)
		}
		for _, vl := range v.VerifiedLanguages {
			addLang(vl.Language)
		}

		spec := driver.VoiceSpec{
			ID:         vid,
			Name:       name,
			Category:   cat,
			Gender:     gender,
			Languages:  langs,
			Tags:       tags,
			PreviewURL: strings.TrimSpace(v.PreviewURL),
			Prompt:     strings.TrimSpace(v.Description),
		}
		if cat == "cloned" || cat == "designed" {
			spec.AccountID = cfg.AccountID
			spec.Status = "ready"
		}
		if sv, ok := staticByID[vid]; ok {
			if len(spec.Languages) == 0 {
				spec.Languages = sv.Languages
			}
			if spec.Gender == "" {
				spec.Gender = sv.Gender
			}
			if len(spec.Tags) == 0 {
				spec.Tags = sv.Tags
			}
			if spec.PreviewURL == "" {
				spec.PreviewURL = sv.PreviewURL
			}
			spec.ParamOverrides = sv.ParamOverrides
		}
		out = append(out, spec)
	}
	return out, nil
}

func mapVoiceCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "premade", "famous", "high_quality":
		return "system"
	case "cloned", "professional":
		return "cloned"
	case "generated":
		return "designed"
	default:
		return "custom"
	}
}
