package volcengine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

const seedASRRealtimePath = "/api/v3/speech-to-text/realtime"

func newASREventID() string {
	return "evt_" + strings.ReplaceAll(uuid.NewString(), "-", "")
}

func normalizeRealtimeASRFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "pcm":
		return "pcm"
	case "opus", "ogg", "ogg-opus", "ogg_opus":
		return "ogg"
	default:
		return strings.ToLower(strings.TrimSpace(format))
	}
}

func boolValue(v any) bool {
	b, _ := v.(bool)
	return b
}

func buildSeedASRRealtimeCreate(start driver.StreamStart) (map[string]any, bool, error) {
	if start.Audio.Channels > 1 {
		return nil, false, driver.ErrUnsupported
	}
	rate := start.Audio.SampleRate
	if rate <= 0 {
		rate = 16000
	}
	audioFmt := normalizeRealtimeASRFormat(start.Audio.Format)

	extra := driver.ApplyExtraBase(start.Extra, "type", "event_id", "session", "audio", "model", "format", "rate")

	delay := "high"
	if v, ok := extra["delay"].(string); ok && strings.TrimSpace(v) != "" {
		delay = strings.TrimSpace(v)
	}
	switch delay {
	case "low", "medium", "high":
	default:
		return nil, false, &driver.ParamError{Field: "extra.delay", Message: "delay 仅支持 low、medium 或 high"}
	}

	turnMode := "server_vad"
	if v, ok := extra["turn_detection_mode"].(string); ok && strings.TrimSpace(v) != "" {
		turnMode = strings.TrimSpace(v)
	}
	var turnDetection any
	manual := false
	switch turnMode {
	case "server_vad":
		vad := map[string]any{
			"type":                "server_vad",
			"silence_duration_ms": 800,
		}
		if v, ok := extra["silence_duration_ms"]; ok && v != nil {
			n, valid := parseInt64Value(v)
			if !valid || n < 100 || n > 5000 {
				return nil, false, &driver.ParamError{Field: "extra.silence_duration_ms", Message: "silence_duration_ms 需在 100~5000 之间"}
			}
			vad["silence_duration_ms"] = int(n)
		}
		if v, ok := extra["initial_forced_speech_duration_ms"]; ok && v != nil {
			n, valid := parseInt64Value(v)
			if !valid || n < 0 {
				return nil, false, &driver.ParamError{Field: "extra.initial_forced_speech_duration_ms", Message: "initial_forced_speech_duration_ms 必须为非负整数"}
			}
			if n > 0 {
				vad["initial_forced_speech_duration_ms"] = int(n)
			}
		}
		turnDetection = vad
	case "manual":
		manual = true
		turnDetection = nil
	default:
		return nil, false, &driver.ParamError{Field: "extra.turn_detection_mode", Message: "turn_detection_mode 仅支持 server_vad 或 manual"}
	}

	if manual {
		for _, k := range []string{"show_volume", "enable_emotion_detection", "enable_gender_detection", "enable_age_detection"} {
			if boolValue(extra[k]) {
				return nil, false, &driver.ParamError{
					Field:   "extra." + k,
					Message: fmt.Sprintf("手动分句模式 (manual) 不支持 extra.%s", k),
				}
			}
		}
	}
	if delay == "low" {
		for _, k := range []string{"enable_speaker_info", "enable_poi_fc", "enable_music_fc"} {
			if boolValue(extra[k]) {
				return nil, false, &driver.ParamError{
					Field:   "extra." + k,
					Message: fmt.Sprintf("识别档位 delay=low 不支持 extra.%s，请使用 medium 或 high", k),
				}
			}
		}
	}

	transcription := map[string]any{
		"model": seedASRRealtime2Model,
		"delay": delay,
	}
	if kw, ok := extra["keywords"]; ok && kw != nil {
		transcription["keywords"] = kw
	}

	extReq := map[string]any{}
	corpus := map[string]any{}
	for k, v := range extra {
		if v == nil {
			continue
		}
		switch k {
		case "delay", "turn_detection_mode", "silence_duration_ms", "initial_forced_speech_duration_ms", "keywords":
			continue
		case "boosting_table_id", "boosting_table_name", "correct_table_id", "correct_table_name",
			"regex_correct_table_id", "regex_correct_table_name":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				corpus[k] = strings.TrimSpace(s)
			}
		case "city_name":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				corpus["context"] = map[string]any{
					"loc_info": map[string]any{"city_name": strings.TrimSpace(s)},
				}
			}
		default:
			extReq[k] = v
		}
	}
	if len(corpus) > 0 {
		extReq["corpus"] = corpus
	}

	payload := map[string]any{
		"type":     "session.create",
		"event_id": newASREventID(),
		"session": map[string]any{
			"id":   uuid.NewString(),
			"type": "transcription",
			"audio": map[string]any{
				"input": map[string]any{
					"format":         map[string]any{"type": audioFmt, "rate": rate},
					"transcription":  transcription,
					"turn_detection": turnDetection,
				},
			},
		},
		"extension": map[string]any{
			"request": extReq,
		},
	}
	return payload, manual, nil
}

type realtimeASRErrorPayload struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param"`
	EventID string `json:"event_id"`
}

func mapRealtimeASRError(e *realtimeASRErrorPayload) error {
	if e == nil {
		return &driver.UpstreamError{Status: http.StatusBadGateway, Code: "DOUBAO_ASR_FAILED", Message: "Doubao realtime ASR session failed"}
	}
	status := http.StatusBadGateway
	switch e.Type {
	case "authentication_error", "authorization_error":
		status = http.StatusUnauthorized
	case "rate_limit_error":
		status = http.StatusTooManyRequests
	case "invalid_request_error":
		switch e.Code {
		case "audio_input_timeout":
			status = http.StatusRequestTimeout
		case "input_audio_buffer_commit_capacity":
			status = http.StatusTooManyRequests
		default:
			status = http.StatusUnprocessableEntity
		}
	case "server_error":
		if e.Code == "server_overloaded" {
			status = http.StatusServiceUnavailable
		} else {
			status = http.StatusBadGateway
		}
	}
	code := e.Code
	if code == "" {
		code = "DOUBAO_ASR_ERROR"
	}
	msg := e.Message
	if e.Param != "" && !strings.Contains(msg, e.Param) {
		msg = fmt.Sprintf("%s (%s)", msg, e.Param)
	}
	return &driver.UpstreamError{Status: status, Code: code, Message: msg}
}

type realtimeASRWord struct {
	Text    string  `json:"text"`
	StartMS float64 `json:"start_ms"`
	EndMS   float64 `json:"end_ms"`
}

type realtimeASRSegment struct {
	StartMS float64 `json:"start_ms"`
	EndMS   float64 `json:"end_ms"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker"`
}

type realtimeASREvent struct {
	Type              string                   `json:"type"`
	EventID           string                   `json:"event_id"`
	ItemID            string                   `json:"item_id"`
	AudioStartMS      int64                    `json:"audio_start_ms"`
	AudioEndMS        int64                    `json:"audio_end_ms"`
	PartialTranscript string                   `json:"partial_transcript"`
	Transcript        string                   `json:"transcript"`
	Words             []realtimeASRWord        `json:"words"`
	Error             *realtimeASRErrorPayload `json:"error"`
	Usage             *struct {
		Type            string `json:"type"`
		AudioDurationMS int64  `json:"audio_duration_ms"`
	} `json:"usage"`
	Extension *struct {
		Segments   []realtimeASRSegment `json:"segments"`
		SpeechRate string               `json:"speech_rate"`
		Volume     string               `json:"volume"`
		Gender     string               `json:"gender"`
		Age        string               `json:"age"`
		Emotion    string               `json:"emotion"`
	} `json:"extension"`
}

func (d Driver) resolveOpenspeechWSURL(cfg driver.ResolvedConfig, path string) (string, error) {
	base := d.resolveOpenspeechEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, path)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: invalid volcengine websocket endpoint", driver.ErrBadConfig)
	}
	if err := driver.ToWSScheme(u); err != nil {
		return "", err
	}
	return u.String(), nil
}

func (d Driver) openSeedASRRealtimeWS(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "realtime" {
		return nil, driver.ErrUnsupported
	}
	mode, _, key, err := d.resolveModelAuth(start.Model, cfg)
	if err != nil {
		return nil, err
	}
	if mode != "api_key" {
		return nil, fmt.Errorf("%w: 模型 %s 仅支持独立 API Key (api_key) 鉴权", driver.ErrBadConfig, start.Model)
	}
	createPayload, manual, err := buildSeedASRRealtimeCreate(start)
	if err != nil {
		return nil, err
	}
	wsURL, err := d.resolveOpenspeechWSURL(cfg, seedASRRealtimePath)
	if err != nil {
		return nil, err
	}

	headers := http.Header{"X-Api-Key": {key}}
	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(handshake, wsURL, headers)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	sess := &seedASRRealtimeSession{socket: sock, manual: manual}
	if err := sess.writeJSON(handshake, createPayload); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	for {
		ev, rerr := sess.readEvent(handshake)
		if rerr != nil {
			_ = sock.CloseNow()
			return nil, rerr
		}
		switch ev.Type {
		case "session.created":
			return sess, nil
		case "error", "session.failed":
			_ = sock.CloseNow()
			return nil, mapRealtimeASRError(ev.Error)
		default:
			_ = sock.CloseNow()
			return nil, fmt.Errorf("unexpected Doubao realtime ASR handshake event %q", ev.Type)
		}
	}
}

type seedASRRealtimeSession struct {
	socket  upstream.Socket
	manual  bool
	writeMu sync.Mutex
	closed  atomic.Bool
}

func (s *seedASRRealtimeSession) writeJSON(ctx context.Context, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.socket.Write(ctx, websocket.MessageText, raw)
}

func (s *seedASRRealtimeSession) readEvent(ctx context.Context) (realtimeASREvent, error) {
	mt, raw, err := s.socket.Read(ctx)
	if err != nil {
		return realtimeASREvent{}, err
	}
	if mt != websocket.MessageText {
		return realtimeASREvent{}, errors.New("Doubao realtime ASR returned non-text frame")
	}
	var ev realtimeASREvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return realtimeASREvent{}, fmt.Errorf("malformed Doubao realtime ASR JSON: %w", err)
	}
	return ev, nil
}

func (s *seedASRRealtimeSession) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		return s.writeJSON(ctx, map[string]any{
			"type":     "input_audio_buffer.append",
			"event_id": newASREventID(),
			"audio":    base64.StdEncoding.EncodeToString(in.Audio),
		})
	case "commit":
		if !s.manual {
			return nil
		}
		return s.writeJSON(ctx, map[string]any{
			"type":     "input_audio_buffer.commit",
			"event_id": newASREventID(),
		})
	case "finish":
		return s.writeJSON(ctx, map[string]any{
			"type":     "session.close",
			"event_id": newASREventID(),
		})
	case "cancel":
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func (s *seedASRRealtimeSession) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.closed.Load() {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		ev, err := s.readEvent(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		switch ev.Type {
		case "input_audio_buffer.speech_started":
			return driver.StreamEvent{
				Type:      "vad_start",
				SegmentID: ev.ItemID,
				StartMS:   ev.AudioStartMS,
			}, nil
		case "input_audio_buffer.speech_stopped":
			return driver.StreamEvent{
				Type:      "vad_end",
				SegmentID: ev.ItemID,
				EndMS:     ev.AudioEndMS,
			}, nil
		case "input_audio_buffer.committed", "conversation.item.added", "conversation.item.done":
			continue
		case "conversation.item.input_audio_transcription.partial":
			out := driver.StreamEvent{
				Type:      "partial",
				SegmentID: ev.ItemID,
				Text:      ev.PartialTranscript,
			}
			extra := map[string]any{}
			if len(ev.Words) > 0 {
				out.StartMS = int64(math.Round(ev.Words[0].StartMS))
				out.EndMS = int64(math.Round(ev.Words[len(ev.Words)-1].EndMS))
				extra["words"] = ev.Words
			}
			if ev.Usage != nil && ev.Usage.AudioDurationMS > 0 {
				extra["audio_duration_ms"] = ev.Usage.AudioDurationMS
			}
			if len(extra) > 0 {
				out.Extra = extra
			}
			return out, nil
		case "conversation.item.input_audio_transcription.completed":
			out := driver.StreamEvent{
				Type:      "final",
				SegmentID: ev.ItemID,
				Text:      ev.Transcript,
			}
			extra := map[string]any{}
			if len(ev.Words) > 0 {
				out.StartMS = int64(math.Round(ev.Words[0].StartMS))
				out.EndMS = int64(math.Round(ev.Words[len(ev.Words)-1].EndMS))
				extra["words"] = ev.Words
			}
			if ev.Extension != nil {
				if len(ev.Extension.Segments) > 0 {
					if out.StartMS == 0 && out.EndMS == 0 {
						out.StartMS = int64(math.Round(ev.Extension.Segments[0].StartMS))
						out.EndMS = int64(math.Round(ev.Extension.Segments[len(ev.Extension.Segments)-1].EndMS))
					}
					if len(ev.Extension.Segments) == 1 && ev.Extension.Segments[0].Speaker != "" {
						out.Speaker = ev.Extension.Segments[0].Speaker
					}
					extra["segments"] = ev.Extension.Segments
				}
				if ev.Extension.SpeechRate != "" {
					extra["speech_rate"] = ev.Extension.SpeechRate
				}
				if ev.Extension.Volume != "" {
					extra["volume"] = ev.Extension.Volume
				}
				if ev.Extension.Gender != "" {
					extra["gender"] = ev.Extension.Gender
				}
				if ev.Extension.Age != "" {
					extra["age"] = ev.Extension.Age
				}
				if ev.Extension.Emotion != "" {
					extra["emotion"] = ev.Extension.Emotion
				}
			}
			if ev.Usage != nil && ev.Usage.AudioDurationMS > 0 {
				extra["audio_duration_ms"] = ev.Usage.AudioDurationMS
			}
			if len(extra) > 0 {
				out.Extra = extra
			}
			return out, nil
		case "session.closed":
			s.closed.Store(true)
			return driver.StreamEvent{Type: "done"}, nil
		case "error":
			// Per Doubao realtime ASR spec, "error" rejects a single request (e.g. manual commit < 300ms) while keeping the session alive.
			continue
		case "session.failed":
			s.closed.Store(true)
			return driver.StreamEvent{}, mapRealtimeASRError(ev.Error)
		}
	}
}

func (s *seedASRRealtimeSession) Close() error {
	s.closed.Store(true)
	return s.socket.CloseNow()
}
