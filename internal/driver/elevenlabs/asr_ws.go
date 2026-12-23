package elevenlabs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

type asrWSStream struct {
	socket      upstream.Socket
	sampleRate  int
	uncommitted atomic.Bool
	finishing   atomic.Bool
	finished    bool
	segSeq      int
}

func resolveRealtimeAudioFormat(f media.Format) (string, int, error) {
	fmtName := strings.ToLower(strings.TrimSpace(f.Format))
	if fmtName == "" {
		fmtName = "pcm"
	}
	sr := f.SampleRate
	switch fmtName {
	case "pcm":
		if sr == 0 {
			sr = 16000
		}
		switch sr {
		case 8000, 16000, 22050, 24000, 44100, 48000:
			return fmt.Sprintf("pcm_%d", sr), sr, nil
		default:
			return "", 0, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs realtime ASR pcm does not support sample_rate=%d (supported: 8000, 16000, 22050, 24000, 44100, 48000)", sr),
			}
		}
	case "mulaw", "ulaw":
		if sr != 0 && sr != 8000 {
			return "", 0, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("ElevenLabs realtime ASR mulaw only supports sample_rate=8000, got %d", sr),
			}
		}
		return "ulaw_8000", 8000, nil
	default:
		return "", 0, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("ElevenLabs realtime ASR does not support format %q (supported: pcm, mulaw)", f.Format),
		}
	}
}

func (d Driver) openASRStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "realtime" {
		return nil, driver.ErrUnsupported
	}
	modelID := strings.TrimSpace(start.Model)
	if modelID == "" {
		modelID = "scribe_v3_live"
	}
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("elevenlabs", modelID); ok && !slices.Contains(m.Modes, "realtime") {
			return nil, fmt.Errorf("%w: model %s does not support realtime ASR", driver.ErrUnsupported, modelID)
		}
	}

	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return nil, err
	}

	audioFmt, sampleRate, err := resolveRealtimeAudioFormat(start.Audio)
	if err != nil {
		return nil, err
	}

	base := d.resolveEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, "/v1/speech-to-text/realtime")
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if err := driver.ToWSScheme(u); err != nil {
		return nil, err
	}

	q := u.Query()
	q.Set("model_id", modelID)
	q.Set("audio_format", audioFmt)
	if lang := strings.TrimSpace(start.Language); lang != "" {
		q.Set("language_code", lang)
	}
	commitStrategy := "vad"
	if cs, ok := start.Extra["commit_strategy"].(string); ok && strings.TrimSpace(cs) != "" {
		commitStrategy = strings.TrimSpace(cs)
	}
	q.Set("commit_strategy", commitStrategy)

	for _, boolKey := range []string{
		"include_timestamps", "include_language_detection", "enable_logging",
		"multilang_mode", "diarize", "infer_speaker_names", "no_verbatim",
	} {
		if b, ok := driver.ExtraBool(start.Extra[boolKey]); ok {
			q.Set(boolKey, strconv.FormatBool(b))
		}
	}
	if f, ok := driver.ExtraFloat(start.Extra["vad_silence_threshold_secs"]); ok {
		q.Set("vad_silence_threshold_secs", strconv.FormatFloat(f, 'f', -1, 64))
	}
	if f, ok := driver.ExtraFloat(start.Extra["vad_threshold"]); ok {
		q.Set("vad_threshold", strconv.FormatFloat(f, 'f', -1, 64))
	}
	if n, ok := driver.ExtraInt(start.Extra["min_speech_duration_ms"]); ok {
		q.Set("min_speech_duration_ms", strconv.Itoa(n))
	}
	if n, ok := driver.ExtraInt(start.Extra["min_silence_duration_ms"]); ok {
		q.Set("min_silence_duration_ms", strconv.Itoa(n))
	}
	for _, listKey := range []string{"keyterms", "secondary_languages"} {
		if rawList, ok := start.Extra[listKey]; ok && rawList != nil {
			items, err := parseStringSlice(listKey, rawList)
			if err != nil {
				return nil, err
			}
			for _, item := range items {
				if strings.TrimSpace(item) != "" {
					q.Add(listKey, item)
				}
			}
		}
	}
	for k, v := range start.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "model_id", "audio_format", "language_code", "commit_strategy",
			"include_timestamps", "include_language_detection", "enable_logging",
			"multilang_mode", "diarize", "infer_speaker_names", "no_verbatim",
			"vad_silence_threshold_secs", "vad_threshold",
			"min_speech_duration_ms", "min_silence_duration_ms",
			"keyterms", "secondary_languages":
			continue
		}
		q.Set(k, formatScalar(v))
	}
	u.RawQuery = q.Encode()

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), apiHeaders(apiKey))
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}

	// Expect session_started frame on handshake.
	_, raw, err := sock.Read(initCtx)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	var ack struct {
		MessageType string `json:"message_type"`
		Error       string `json:"error"`
		Message     string `json:"message"`
	}
	if err := json.Unmarshal(raw, &ack); err != nil {
		_ = sock.CloseNow()
		return nil, fmt.Errorf("decode ElevenLabs realtime ASR handshake: %w", err)
	}
	if ack.MessageType != "session_started" {
		_ = sock.CloseNow()
		return nil, mapRealtimeASRError(ack.MessageType, ack.Error, ack.Message)
	}

	return &asrWSStream{
		socket:     sock,
		sampleRate: sampleRate,
	}, nil
}

func (s *asrWSStream) writeJSON(ctx context.Context, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, b)
}

func (s *asrWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		s.uncommitted.Store(true)
		return s.writeJSON(ctx, map[string]any{
			"message_type":  "input_audio_chunk",
			"audio_base_64": base64.StdEncoding.EncodeToString(in.Audio),
			"commit":        false,
			"sample_rate":   s.sampleRate,
		})
	case "commit":
		s.uncommitted.Store(false)
		return s.writeJSON(ctx, map[string]any{
			"message_type":  "input_audio_chunk",
			"audio_base_64": "",
			"commit":        true,
			"sample_rate":   s.sampleRate,
		})
	case "finish":
		s.finishing.Store(true)
		if s.uncommitted.Swap(false) {
			return s.writeJSON(ctx, map[string]any{
				"message_type":  "input_audio_chunk",
				"audio_base_64": "",
				"commit":        true,
				"sample_rate":   s.sampleRate,
			})
		}
		// No uncommitted audio pending: close socket cleanly so Recv returns done immediately.
		_ = s.socket.CloseNow()
		return nil
	case "cancel":
		s.finishing.Store(true)
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func (s *asrWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		mt, raw, err := s.socket.Read(ctx)
		if err != nil {
			if s.finishing.Load() {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			return driver.StreamEvent{}, err
		}
		if mt != websocket.MessageText {
			continue
		}
		var msg struct {
			MessageType  string       `json:"message_type"`
			Text         string       `json:"text"`
			LanguageCode string       `json:"language_code"`
			Words        []scribeWord `json:"words"`
			Error        string       `json:"error"`
			Message      string       `json:"message"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode ElevenLabs realtime ASR frame: %w", err)
		}
		switch msg.MessageType {
		case "session_started", "keyterms_updated":
			continue
		case "diarized_transcript":
			// Scribe v3 Live emits an optional follow-up diarized_transcript frame after committed_transcript.
			if msg.Text != "" {
				return driver.StreamEvent{
					Type:      "final",
					SegmentID: strconv.Itoa(max(0, s.segSeq-1)),
					Text:      msg.Text,
					Extra:     map[string]any{"diarized": true},
				}, nil
			}
			continue
		case "partial_transcript":
			return driver.StreamEvent{
				Type:      "partial",
				SegmentID: strconv.Itoa(s.segSeq),
				Text:      msg.Text,
			}, nil
		case "committed_transcript", "committed_transcript_with_timestamps":
			segID := strconv.Itoa(s.segSeq)
			s.segSeq++
			s.uncommitted.Store(false)
			if s.finishing.Load() {
				s.finished = true
			}
			ev := driver.StreamEvent{
				Type:      "final",
				SegmentID: segID,
				Text:      msg.Text,
			}
			if len(msg.Words) > 0 {
				var startMS, endMS int64
				first := true
				words := make([]driver.Word, 0, len(msg.Words))
				for _, w := range msg.Words {
					if w.Type == "spacing" {
						continue
					}
					st := int64(math.Round(w.Start * 1000))
					en := int64(math.Round(w.End * 1000))
					if first {
						startMS = st
						first = false
					}
					if en > endMS {
						endMS = en
					}
					words = append(words, driver.Word{
						StartMS: st,
						EndMS:   en,
						Word:    w.Text,
						Speaker: w.SpeakerID,
					})
				}
				ev.StartMS = startMS
				ev.EndMS = endMS
				if len(words) > 0 {
					ev.Extra = map[string]any{"words": words}
				}
			}
			if msg.LanguageCode != "" {
				if ev.Extra == nil {
					ev.Extra = map[string]any{}
				}
				ev.Extra["language"] = msg.LanguageCode
			}
			return ev, nil
		case "insufficient_audio_activity":
			if s.finishing.Load() {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			continue
		default:
			return driver.StreamEvent{}, mapRealtimeASRError(msg.MessageType, msg.Error, msg.Message)
		}
	}
}

func (s *asrWSStream) Close() error { return s.socket.CloseNow() }

func mapRealtimeASRError(msgType, errText, message string) error {
	text := strings.TrimSpace(errText)
	if text == "" {
		text = strings.TrimSpace(message)
	}
	if text == "" {
		text = fmt.Sprintf("ElevenLabs realtime ASR error (%s)", msgType)
	}
	status := http.StatusBadGateway
	switch msgType {
	case "auth_error", "unaccepted_terms":
		status = http.StatusUnauthorized
	case "quota_exceeded", "rate_limited", "queue_overflow", "resource_exhausted":
		status = http.StatusTooManyRequests
	case "input_error", "chunk_size_exceeded", "invalid_request":
		status = http.StatusUnprocessableEntity
	}
	code := "ELEVENLABS_ASR_WS_ERROR"
	if msgType != "" {
		code = "ELEVENLABS_" + strings.ToUpper(strings.ReplaceAll(msgType, "-", "_"))
	}
	return &driver.UpstreamError{
		Status:  status,
		Code:    code,
		Message: text,
	}
}
