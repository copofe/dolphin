package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	if isWSOnlyTTSModel(req.Model) {
		sess, err := d.openTTSStream(ctx, cfg, driver.StreamStart{
			Operation: "tts",
			Mode:      "stream",
			Model:     req.Model,
			Audio:     req.Audio,
			Language:  req.Language,
			TTS:       req,
			Extra:     req.Extra,
		})
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		return driver.StreamFromSession(ctx, sess, req.Input, req.Audio)
	}

	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	voiceID := strings.TrimSpace(req.Voice)
	if voiceID == "" {
		voiceID = defaultVoiceID
	}

	outFmt, err := resolveOutputFormat(req.Audio, req.Extra)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	path := "/v1/text-to-speech/" + url.PathEscape(voiceID)
	if strings.EqualFold(strings.TrimSpace(req.Mode), "stream") {
		path += "/stream"
	}

	base := d.resolveEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, path)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	q := u.Query()
	q.Set("output_format", outFmt)
	if b, ok := driver.ExtraBool(req.Extra["enable_logging"]); ok {
		q.Set("enable_logging", strconv.FormatBool(b))
	}
	if lat, ok := driver.ExtraInt(req.Extra["optimize_streaming_latency"]); ok {
		q.Set("optimize_streaming_latency", strconv.Itoa(lat))
	}
	u.RawQuery = q.Encode()

	payload := driver.ApplyExtraBase(req.Extra,
		"text", "model_id", "voice_settings",
		"stability", "similarity_boost", "similarity", "clone_strength", "style", "use_speaker_boost", "speed",
		"bitrate", "output_format", "enable_logging", "optimize_streaming_latency", "inactivity_timeout", "sync_alignment",
	)
	payload["text"] = req.Input
	if modelID := strings.TrimSpace(req.Model); modelID != "" {
		payload["model_id"] = modelID
	}
	if lang := strings.TrimSpace(req.Language); lang != "" && supportsLanguageCode(req.Model) {
		if _, exists := payload["language_code"]; !exists {
			payload["language_code"] = lang
		}
	}
	if vs := resolveVoiceSettings(req); len(vs) > 0 {
		payload["voice_settings"] = vs
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", driver.ContentTypeForFormat(req.Audio.Format))
	httpReq.Header.Set("xi-api-key", apiKey)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, parseAPIError(resp.StatusCode, errBody, upstream.ParseRetryAfter(resp.Header), "ELEVENLABS_TTS_ERROR")
	}

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = driver.ContentTypeForFormat(req.Audio.Format)
	}
	return resp.Body, driver.AudioMeta{
		Format:      req.Audio,
		ContentType: ct,
	}, nil
}

func formatScalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}
