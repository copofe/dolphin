package minimax

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return driver.Transcript{}, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	if req.AudioInfo.Duration.Milliseconds() > maxASRDurationMS {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "AUDIO_TOO_LONG",
			Message: "MiniMax ASR audio exceeds 500s limit",
		}
	}
	limit := int64(maxASRBytes)
	if media.MaxFile < limit {
		limit = media.MaxFile
	}
	raw, err := driver.ReadLimitedAudio(req.Reader, limit, fmt.Sprintf("MiniMax ASR audio exceeds %d MB limit", limit>>20))
	if err != nil {
		return driver.Transcript{}, err
	}

	respFmt := strings.TrimSpace(fmt.Sprint(req.Extra["response_format"]))
	if req.Extra["response_format"] == nil {
		respFmt = ""
	}
	tsLevel := strings.TrimSpace(fmt.Sprint(req.Extra["timestamp_level"]))
	if req.Extra["timestamp_level"] == nil {
		tsLevel = ""
	}
	wantStream := false
	if v, ok := req.Extra["stream"]; ok {
		if b, ok := driver.ExtraBool(v); ok {
			wantStream = b
		}
	}
	if respFmt == "" {
		if !wantStream && (req.Diarize || req.Timestamps == "segment" || req.Timestamps == "word") {
			respFmt = "verbose_json"
		} else {
			respFmt = "json"
		}
	}
	if tsLevel == "" {
		switch req.Timestamps {
		case "word":
			tsLevel = "word"
		case "segment":
			tsLevel = "sentence"
		}
	}
	if wantStream && respFmt != "json" {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: "MiniMax ASR stream=true only supports response_format=json",
		}
	}

	base := d.resolveNonTTSEndpoint(cfg)
	u, err := driver.Endpoint(base, "/v1/speech_to_text")
	if err != nil {
		return driver.Transcript{}, err
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	model := req.Model
	if model == "" {
		model = "asr-1.0"
	}
	if err := mw.WriteField("model", model); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.WriteField("response_format", respFmt); err != nil {
		return driver.Transcript{}, err
	}
	if tsLevel != "" {
		if err := mw.WriteField("timestamp_level", tsLevel); err != nil {
			return driver.Transcript{}, err
		}
	}
	if wantStream {
		if err := mw.WriteField("stream", "true"); err != nil {
			return driver.Transcript{}, err
		}
	}
	for k, v := range req.Extra {
		switch k {
		case "model", "file", "response_format", "timestamp_level", "stream", "language":
			continue
		}
		if v == nil {
			continue
		}
		if err := mw.WriteField(k, fmt.Sprint(v)); err != nil {
			return driver.Transcript{}, err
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
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	if lang := strings.TrimSpace(req.Language); lang != "" {
		httpReq.Header.Set("language", lang)
	}

	res, err := d.Transport.Do(httpReq, 16<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		msg := strings.TrimSpace(string(res.Body))
		var errWrap struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(res.Body, &errWrap) == nil && errWrap.Error != nil && errWrap.Error.Message != "" {
			msg = errWrap.Error.Message
		}
		return driver.Transcript{}, &driver.UpstreamError{
			Status:     res.Status,
			Code:       "MINIMAX_ASR_ERROR",
			Message:    msg,
			RetryAfter: res.RetryAfter,
		}
	}

	ct := strings.ToLower(res.ContentType)
	if wantStream || strings.Contains(ct, "text/event-stream") {
		return parseASRSSE(res.Body, req.AudioInfo.Duration.Milliseconds(), strings.TrimSpace(req.Language))
	}
	if respFmt == "srt" || respFmt == "vtt" || (strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json")) {
		return driver.Transcript{
			Text:       strings.TrimSpace(string(res.Body)),
			DurationMS: req.AudioInfo.Duration.Milliseconds(),
			Extra:      map[string]any{"format": respFmt},
		}, nil
	}

	var parsed struct {
		Text      string  `json:"text"`
		Duration  float64 `json:"duration"`
		TraceID   string  `json:"trace_id"`
		NSpeakers int     `json:"n_speakers"`
		Segments  []struct {
			Start   float64 `json:"start"`
			End     float64 `json:"end"`
			Text    string  `json:"text"`
			Speaker any     `json:"speaker"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode MiniMax ASR response: %w", err)
	}
	out := driver.Transcript{
		Text:       parsed.Text,
		Language:   req.Language,
		DurationMS: int64(parsed.Duration * 1000),
	}
	if out.DurationMS == 0 {
		out.DurationMS = req.AudioInfo.Duration.Milliseconds()
	}
	for _, seg := range parsed.Segments {
		speaker := ""
		if seg.Speaker != nil {
			speaker = fmt.Sprint(seg.Speaker)
		}
		if tsLevel == "word" {
			out.Words = append(out.Words, driver.Word{
				StartMS: int64(seg.Start * 1000),
				EndMS:   int64(seg.End * 1000),
				Word:    seg.Text,
				Speaker: speaker,
			})
		} else {
			out.Segments = append(out.Segments, driver.Segment{
				StartMS: int64(seg.Start * 1000),
				EndMS:   int64(seg.End * 1000),
				Text:    seg.Text,
				Speaker: speaker,
			})
		}
	}
	extra := map[string]any{}
	if parsed.TraceID != "" {
		extra["trace_id"] = parsed.TraceID
	}
	if parsed.NSpeakers > 0 {
		extra["n_speakers"] = parsed.NSpeakers
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out, nil
}

func parseASRSSE(body []byte, fallbackDurationMS int64, language string) (driver.Transcript, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 32*1024), 8*1024*1024)
	var text strings.Builder
	var durationMS int64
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
			Delta    string  `json:"delta"`
			Finish   bool    `json:"finish"`
			Duration float64 `json:"duration"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return driver.Transcript{}, fmt.Errorf("decode MiniMax ASR SSE: %w", err)
		}
		text.WriteString(ev.Delta)
		if ev.Finish {
			sawDone = true
			if ev.Duration > 0 {
				durationMS = int64(ev.Duration * 1000)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return driver.Transcript{}, err
	}
	if !sawDone {
		return driver.Transcript{}, io.ErrUnexpectedEOF
	}
	if durationMS == 0 {
		durationMS = fallbackDurationMS
	}
	return driver.Transcript{
		Text:       text.String(),
		Language:   language,
		DurationMS: durationMS,
	}, nil
}
