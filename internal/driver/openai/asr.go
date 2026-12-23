package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"sort"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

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
			out = append(out, fmt.Sprint(item))
		}
		return out, nil
	default:
		return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.%s must be a string array", name)}
	}
}

func writeChunkingStrategy(mw *multipart.Writer, raw any) error {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil
		}
		if s == "auto" {
			return mw.WriteField("chunking_strategy", "auto")
		}
		if strings.HasPrefix(s, "{") {
			var obj map[string]any
			if err := json.Unmarshal([]byte(s), &obj); err != nil {
				return &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("extra.chunking_strategy invalid JSON: %v", err)}
			}
			return writeBracketedObject(mw, "chunking_strategy", obj)
		}
		return mw.WriteField("chunking_strategy", s)
	case map[string]any:
		return writeBracketedObject(mw, "chunking_strategy", v)
	default:
		return &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "extra.chunking_strategy must be \"auto\" or an object"}
	}
}

func writeBracketedObject(mw *multipart.Writer, prefix string, obj map[string]any) error {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		val := obj[k]
		if val == nil {
			continue
		}
		if err := mw.WriteField(fmt.Sprintf("%s[%s]", prefix, k), fmt.Sprint(val)); err != nil {
			return err
		}
	}
	return nil
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	if err := d.requireOfficialKey(cfg); err != nil {
		return driver.Transcript{}, err
	}
	limit := int64(media.MaxFile)
	if !d.Compat && openAIMaxUploadBytes < limit {
		limit = openAIMaxUploadBytes
	}
	raw, err := driver.ReadLimitedAudio(req.Reader, limit, fmt.Sprintf("audio upload exceeds %d MB limit", limit>>20))
	if err != nil {
		return driver.Transcript{}, err
	}

	isGPTTranscribe := !d.Compat && req.Model == "gpt-transcribe"
	isDiarize := !d.Compat && req.Model == "gpt-4o-transcribe-diarize"
	isWhisper := !d.Compat && req.Model == "whisper-1"
	isGPT4oStandard := !d.Compat && !isDiarize && (strings.HasPrefix(req.Model, "gpt-4o-transcribe") || strings.HasPrefix(req.Model, "gpt-4o-mini-transcribe"))

	if isDiarize && strings.TrimSpace(req.Prompt) != "" {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: "gpt-4o-transcribe-diarize does not support prompt",
		}
	}

	// Negotiate response_format according to model capabilities.
	extraGrans, err := parseStringSlice("timestamp_granularities", req.Extra["timestamp_granularities"])
	if err != nil {
		return driver.Transcript{}, err
	}
	wantTimestamps := req.Timestamps == "segment" || req.Timestamps == "word" || len(extraGrans) > 0
	respFmt := ""
	if v, ok := req.Extra["response_format"]; ok && v != nil {
		respFmt = strings.TrimSpace(fmt.Sprint(v))
	}
	if respFmt == "" {
		switch {
		case isDiarize && (req.Diarize || wantTimestamps):
			respFmt = "diarized_json"
		case (isWhisper || d.Compat) && wantTimestamps:
			respFmt = "verbose_json"
		default:
			respFmt = "json"
		}
	} else {
		if isDiarize && (req.Diarize || req.Timestamps == "segment" || req.Timestamps == "word") && respFmt != "diarized_json" {
			return driver.Transcript{}, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("diarize/timestamps requires response_format=diarized_json, got %q", respFmt),
			}
		}
		if (isWhisper || d.Compat) && wantTimestamps && respFmt != "verbose_json" {
			return driver.Transcript{}, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("timestamps/timestamp_granularities requires response_format=verbose_json, got %q", respFmt),
			}
		}
	}
	if !d.Compat {
		switch {
		case isGPTTranscribe || isGPT4oStandard:
			if respFmt != "json" {
				return driver.Transcript{}, &driver.UpstreamError{
					Status:  http.StatusUnprocessableEntity,
					Code:    "INVALID_PARAMS",
					Message: fmt.Sprintf("model %q only supports response_format=json", req.Model),
				}
			}
		case isDiarize:
			if respFmt != "json" && respFmt != "text" && respFmt != "diarized_json" {
				return driver.Transcript{}, &driver.UpstreamError{
					Status:  http.StatusUnprocessableEntity,
					Code:    "INVALID_PARAMS",
					Message: fmt.Sprintf("model %q does not support response_format=%q", req.Model, respFmt),
				}
			}
		}
	}

	path := "/audio/transcriptions"
	if d.Compat {
		if custom := strings.TrimSpace(cfg.String("transcription_path")); custom != "" {
			path = custom
		}
	}
	base := d.resolveEndpoint(cfg)
	u, err := driver.Endpoint(base, path)
	if err != nil {
		return driver.Transcript{}, err
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("model", req.Model); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.WriteField("response_format", respFmt); err != nil {
		return driver.Transcript{}, err
	}

	// Language handling: gpt-transcribe uses repeated languages[]; compat also forwards explicit extra.languages[] when provided.
	if isGPTTranscribe || (d.Compat && req.Extra["languages"] != nil) {
		langs, err := parseStringSlice("languages", req.Extra["languages"])
		if err != nil {
			return driver.Transcript{}, err
		}
		if len(langs) == 0 && strings.TrimSpace(req.Language) != "" {
			langs = []string{strings.TrimSpace(req.Language)}
		}
		for _, l := range langs {
			if l != "" {
				if err := mw.WriteField("languages[]", l); err != nil {
					return driver.Transcript{}, err
				}
			}
		}
		if d.Compat && !isGPTTranscribe && strings.TrimSpace(req.Language) != "" {
			if err := mw.WriteField("language", strings.TrimSpace(req.Language)); err != nil {
				return driver.Transcript{}, err
			}
		}
	} else if strings.TrimSpace(req.Language) != "" {
		if err := mw.WriteField("language", strings.TrimSpace(req.Language)); err != nil {
			return driver.Transcript{}, err
		}
	}

	if strings.TrimSpace(req.Prompt) != "" && !isDiarize {
		if err := mw.WriteField("prompt", req.Prompt); err != nil {
			return driver.Transcript{}, err
		}
	}
	if d.Compat && req.Diarize && req.Extra["diarize"] == nil {
		if err := mw.WriteField("diarize", "true"); err != nil {
			return driver.Transcript{}, err
		}
	}

	// Array fields encoded as repeated foo[] parts.
	for _, field := range []string{"keywords", "include", "known_speaker_names", "known_speaker_references"} {
		if rawVal, ok := req.Extra[field]; ok && rawVal != nil {
			items, err := parseStringSlice(field, rawVal)
			if err != nil {
				return driver.Transcript{}, err
			}
			for _, item := range items {
				if err := mw.WriteField(field+"[]", item); err != nil {
					return driver.Transcript{}, err
				}
			}
		}
	}

	// Timestamp granularities (Whisper / compat verbose_json only).
	if respFmt == "verbose_json" {
		grans := extraGrans
		if len(grans) == 0 && (req.Timestamps == "segment" || req.Timestamps == "word") {
			grans = []string{req.Timestamps}
		}
		for _, g := range grans {
			if err := mw.WriteField("timestamp_granularities[]", g); err != nil {
				return driver.Transcript{}, err
			}
		}
	}

	// Chunking strategy (auto or bracketed server_vad object; required for Diarize >30s or unknown duration).
	if rawCS, ok := req.Extra["chunking_strategy"]; ok && rawCS != nil && strings.TrimSpace(fmt.Sprint(rawCS)) != "" {
		if err := writeChunkingStrategy(mw, rawCS); err != nil {
			return driver.Transcript{}, err
		}
	} else if isDiarize && (req.AudioInfo.Duration == 0 || req.AudioInfo.Duration > 30*time.Second) {
		if err := mw.WriteField("chunking_strategy", "auto"); err != nil {
			return driver.Transcript{}, err
		}
	}

	wantStream, _ := driver.ExtraBool(req.Extra["stream"])
	if wantStream && !isWhisper {
		if err := mw.WriteField("stream", "true"); err != nil {
			return driver.Transcript{}, err
		}
	}

	// Pass through remaining unknown extra keys cleanly.
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "file", "model", "language", "languages", "prompt", "response_format",
			"keywords", "include", "known_speaker_names", "known_speaker_references",
			"timestamp_granularities", "chunking_strategy", "stream":
			continue
		}
		switch val := v.(type) {
		case string:
			if err := mw.WriteField(k, val); err != nil {
				return driver.Transcript{}, err
			}
		case []any:
			for _, item := range val {
				if err := mw.WriteField(k+"[]", fmt.Sprint(item)); err != nil {
					return driver.Transcript{}, err
				}
			}
		case []string:
			for _, item := range val {
				if err := mw.WriteField(k+"[]", item); err != nil {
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
		ext := req.AudioInfo.Format.Format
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

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &buf)
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	d.applyHeaders(httpReq.Header, cfg)
	res, err := d.Transport.Do(httpReq, 16<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:     res.Status,
			Code:       "OPENAI_ASR_ERROR",
			Message:    strings.TrimSpace(string(res.Body)),
			RetryAfter: res.RetryAfter,
		}
	}

	ct := strings.ToLower(res.ContentType)
	if strings.Contains(ct, "text/event-stream") || (wantStream && !isWhisper && bytes.Contains(res.Body, []byte("data:"))) {
		return parseTranscriptionSSE(res.Body, req.AudioInfo.Duration.Milliseconds())
	}
	if respFmt == "text" || respFmt == "srt" || respFmt == "vtt" || (strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json")) {
		return driver.Transcript{
			Text:       strings.TrimSpace(string(res.Body)),
			DurationMS: req.AudioInfo.Duration.Milliseconds(),
			Extra:      map[string]any{"format": respFmt},
		}, nil
	}

	var parsed struct {
		Text      string `json:"text"`
		Language  string `json:"language"`
		Languages []struct {
			Code string `json:"code"`
		} `json:"languages"`
		Duration float64 `json:"duration"`
		Segments []struct {
			Start   float64 `json:"start"`
			End     float64 `json:"end"`
			Text    string  `json:"text"`
			Speaker string  `json:"speaker"`
		} `json:"segments"`
		Words []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Word  string  `json:"word"`
		} `json:"words"`
		Logprobs any `json:"logprobs"`
		Usage    any `json:"usage"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode OpenAI transcript: %w", err)
	}
	lang := parsed.Language
	if lang == "" && len(parsed.Languages) > 0 {
		lang = parsed.Languages[0].Code
	}
	out := driver.Transcript{
		Text:       parsed.Text,
		Language:   lang,
		DurationMS: int64(parsed.Duration * 1000),
	}
	if out.DurationMS == 0 {
		out.DurationMS = req.AudioInfo.Duration.Milliseconds()
	}
	for _, s := range parsed.Segments {
		out.Segments = append(out.Segments, driver.Segment{
			StartMS: int64(s.Start * 1000),
			EndMS:   int64(s.End * 1000),
			Text:    s.Text,
			Speaker: s.Speaker,
		})
	}
	for _, w := range parsed.Words {
		out.Words = append(out.Words, driver.Word{
			StartMS: int64(w.Start * 1000),
			EndMS:   int64(w.End * 1000),
			Word:    w.Word,
		})
	}
	extra := map[string]any{}
	if len(parsed.Languages) > 0 {
		extra["languages"] = parsed.Languages
	}
	if parsed.Logprobs != nil {
		extra["logprobs"] = parsed.Logprobs
	}
	if parsed.Usage != nil {
		extra["usage"] = parsed.Usage
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out, nil
}

func parseTranscriptionSSE(body []byte, fallbackDurationMS int64) (driver.Transcript, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 32*1024), 8*1024*1024)
	var deltaBuf strings.Builder
	var doneText string
	var lang string
	var durMS int64
	var segs []driver.Segment
	var extra map[string]any
	sawDone := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			sawDone = true
			continue
		}
		var ev struct {
			Type      string  `json:"type"`
			Delta     string  `json:"delta"`
			Text      string  `json:"text"`
			Start     float64 `json:"start"`
			End       float64 `json:"end"`
			Speaker   string  `json:"speaker"`
			Duration  float64 `json:"duration"`
			Logprobs  any     `json:"logprobs"`
			Languages []struct {
				Code string `json:"code"`
			} `json:"languages"`
			Usage any `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return driver.Transcript{}, fmt.Errorf("decode OpenAI transcription SSE: %w", err)
		}
		switch ev.Type {
		case "transcript.text.delta":
			deltaBuf.WriteString(ev.Delta)
		case "transcript.text.segment":
			segs = append(segs, driver.Segment{
				StartMS: int64(ev.Start * 1000),
				EndMS:   int64(ev.End * 1000),
				Text:    ev.Text,
				Speaker: ev.Speaker,
			})
		case "transcript.text.done":
			sawDone = true
			doneText = ev.Text
			if ev.Duration > 0 {
				durMS = int64(ev.Duration * 1000)
			}
			if len(ev.Languages) > 0 {
				lang = ev.Languages[0].Code
				if extra == nil {
					extra = map[string]any{}
				}
				extra["languages"] = ev.Languages
			}
			if ev.Logprobs != nil {
				if extra == nil {
					extra = map[string]any{}
				}
				extra["logprobs"] = ev.Logprobs
			}
			if ev.Usage != nil {
				if extra == nil {
					extra = map[string]any{}
				}
				extra["usage"] = ev.Usage
				if durMS == 0 {
					if um, ok := ev.Usage.(map[string]any); ok {
						if secs, ok := um["seconds"].(float64); ok && secs > 0 {
							durMS = int64(secs * 1000)
						}
					}
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return driver.Transcript{}, err
	}
	if !sawDone {
		return driver.Transcript{}, io.ErrUnexpectedEOF
	}
	finalText := doneText
	if finalText == "" {
		finalText = deltaBuf.String()
	}
	if durMS == 0 {
		durMS = fallbackDurationMS
	}
	return driver.Transcript{
		Text:       finalText,
		Language:   lang,
		DurationMS: durMS,
		Segments:   segs,
		Extra:      extra,
	}, nil
}
