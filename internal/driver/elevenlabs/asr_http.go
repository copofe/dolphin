package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

type scribeWord struct {
	Text      string  `json:"text"`
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	Type      string  `json:"type"`
	SpeakerID string  `json:"speaker_id"`
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return driver.Transcript{}, err
	}

	raw, err := driver.ReadLimitedAudio(req.Reader, media.MaxFile, fmt.Sprintf("audio upload exceeds %d MB limit", media.MaxFile>>20))
	if err != nil {
		return driver.Transcript{}, err
	}

	base := d.resolveEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, "/v1/speech-to-text")
	if err != nil {
		return driver.Transcript{}, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return driver.Transcript{}, err
	}
	if b, ok := driver.ExtraBool(req.Extra["enable_logging"]); ok {
		q := u.Query()
		q.Set("enable_logging", strconv.FormatBool(b))
		u.RawQuery = q.Encode()
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	modelID := strings.TrimSpace(req.Model)
	if modelID == "" {
		modelID = "scribe_v3"
	}
	if err := mw.WriteField("model_id", modelID); err != nil {
		return driver.Transcript{}, err
	}
	if lang := strings.TrimSpace(req.Language); lang != "" {
		if err := mw.WriteField("language_code", lang); err != nil {
			return driver.Transcript{}, err
		}
	}
	if req.Diarize {
		if err := mw.WriteField("diarize", "true"); err != nil {
			return driver.Transcript{}, err
		}
	}
	tsGran := ""
	if v, ok := req.Extra["timestamps_granularity"]; ok && v != nil {
		tsGran = strings.TrimSpace(fmt.Sprint(v))
	}
	if tsGran == "" {
		switch req.Timestamps {
		case "word", "segment":
			tsGran = "word"
		case "none":
			if req.Diarize {
				tsGran = "word"
			} else {
				tsGran = "none"
			}
		}
	}
	if tsGran != "" {
		if err := mw.WriteField("timestamps_granularity", tsGran); err != nil {
			return driver.Transcript{}, err
		}
	}

	for _, listField := range []string{"keyterms", "secondary_language_codes"} {
		if rawList, ok := req.Extra[listField]; ok && rawList != nil {
			items, err := parseStringSlice(listField, rawList)
			if err != nil {
				return driver.Transcript{}, err
			}
			for _, item := range items {
				if strings.TrimSpace(item) != "" {
					if err := mw.WriteField(listField, item); err != nil {
						return driver.Transcript{}, err
					}
				}
			}
		}
	}

	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "file", "model_id", "language_code", "diarize", "timestamps_granularity", "keyterms", "secondary_language_codes", "enable_logging":
			continue
		}
		switch val := v.(type) {
		case string:
			if err := mw.WriteField(k, val); err != nil {
				return driver.Transcript{}, err
			}
		case []string:
			for _, item := range val {
				if err := mw.WriteField(k, item); err != nil {
					return driver.Transcript{}, err
				}
			}
		case []any:
			for _, item := range val {
				if err := mw.WriteField(k, formatScalar(item)); err != nil {
					return driver.Transcript{}, err
				}
			}
		default:
			if b, err := json.Marshal(val); err == nil {
				if err := mw.WriteField(k, string(b)); err != nil {
					return driver.Transcript{}, err
				}
			}
		}
	}

	filename := req.Filename
	if filename == "" {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.AudioInfo.Format.Format)), ".")
		if ext == "" {
			ext = "wav"
		}
		filename = "audio." + ext
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return driver.Transcript{}, err
	}
	if _, err := part.Write(raw); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.Close(); err != nil {
		return driver.Transcript{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &buf)
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("xi-api-key", apiKey)

	res, err := d.Transport.Do(httpReq, 16<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.Transcript{}, parseAPIError(res.Status, res.Body, res.RetryAfter, "ELEVENLABS_ASR_ERROR")
	}

	var parsed struct {
		Text                string            `json:"text"`
		LanguageCode        string            `json:"language_code"`
		LanguageProbability float64           `json:"language_probability"`
		AudioDurationSecs   float64           `json:"audio_duration_secs"`
		Words               []scribeWord      `json:"words"`
		TranscriptionID     string            `json:"transcription_id"`
		SpeakerNames        map[string]string `json:"speaker_names"`
		EditedTranscript    any               `json:"edited_transcript"`
		Entities            any               `json:"entities"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode ElevenLabs transcript: %w", err)
	}

	out := driver.Transcript{
		Text:       parsed.Text,
		Language:   parsed.LanguageCode,
		DurationMS: int64(math.Round(parsed.AudioDurationSecs * 1000)),
	}

	var maxEndMS int64
	for _, w := range parsed.Words {
		startMS := int64(math.Round(w.Start * 1000))
		endMS := int64(math.Round(w.End * 1000))
		if endMS > maxEndMS {
			maxEndMS = endMS
		}
		if w.Type == "spacing" {
			continue
		}
		out.Words = append(out.Words, driver.Word{
			StartMS: startMS,
			EndMS:   endMS,
			Word:    w.Text,
			Speaker: w.SpeakerID,
		})
	}
	if len(parsed.Words) > 0 && (req.Diarize || req.Timestamps == "segment") {
		out.Segments = groupScribeSegments(parsed.Words)
	}
	if out.DurationMS == 0 {
		if maxEndMS > 0 {
			out.DurationMS = maxEndMS
		} else {
			out.DurationMS = req.AudioInfo.Duration.Milliseconds()
		}
	}

	extra := map[string]any{}
	if parsed.LanguageProbability > 0 {
		extra["language_probability"] = parsed.LanguageProbability
	}
	if parsed.TranscriptionID != "" {
		extra["transcription_id"] = parsed.TranscriptionID
	}
	if len(parsed.SpeakerNames) > 0 {
		extra["speaker_names"] = parsed.SpeakerNames
	}
	if parsed.EditedTranscript != nil {
		extra["edited_transcript"] = parsed.EditedTranscript
	}
	if parsed.Entities != nil {
		extra["entities"] = parsed.Entities
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out, nil
}

func groupScribeSegments(words []scribeWord) []driver.Segment {
	var segs []driver.Segment
	var cur *driver.Segment
	var textBuf strings.Builder

	flush := func() {
		if cur == nil {
			return
		}
		txt := strings.TrimSpace(textBuf.String())
		if txt != "" {
			cur.Text = txt
			segs = append(segs, *cur)
		}
		cur = nil
		textBuf.Reset()
	}

	for _, w := range words {
		if w.Type == "spacing" {
			if cur != nil {
				textBuf.WriteString(w.Text)
			}
			continue
		}
		startMS := int64(math.Round(w.Start * 1000))
		endMS := int64(math.Round(w.End * 1000))
		if cur != nil && cur.Speaker != w.SpeakerID {
			flush()
		}
		if cur == nil {
			cur = &driver.Segment{
				StartMS: startMS,
				EndMS:   endMS,
				Speaker: w.SpeakerID,
			}
		} else if endMS > cur.EndMS {
			cur.EndMS = endMS
		}
		textBuf.WriteString(w.Text)
	}
	flush()
	return segs
}

func parseStringSlice(name string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, nil
		}
		if strings.HasPrefix(s, "[") {
			var arr []string
			if err := json.Unmarshal([]byte(s), &arr); err != nil {
				return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.%s must be a JSON string array: %v", name, err)}
			}
			return arr, nil
		}
		return []string{s}, nil
	case []string:
		return v, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, formatScalar(item))
		}
		return out, nil
	default:
		return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.%s must be a string array", name)}
	}
}
