package elevenlabs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

type ttsWSStream struct {
	socket   upstream.Socket
	dialogue bool
	voiceID  string
	newTurn  bool
	eosSent  atomic.Bool
	finished bool
	pending  []driver.StreamEvent
}

type wsAlignment struct {
	Chars               []string `json:"chars"`
	CharStartTimeMS     []int64  `json:"charStartTimesMs"`
	CharStartTimeMSSnk  []int64  `json:"char_start_times_ms"`
	CharDurationMS      []int64  `json:"charDurationsMs"`
	CharDurationMSSnk   []int64  `json:"char_durations_ms"`
}

func (a *wsAlignment) startTimes() []int64 {
	if len(a.CharStartTimeMS) > 0 {
		return a.CharStartTimeMS
	}
	return a.CharStartTimeMSSnk
}

func (a *wsAlignment) durations() []int64 {
	if len(a.CharDurationMS) > 0 {
		return a.CharDurationMS
	}
	return a.CharDurationMSSnk
}

type ttsWSFrame struct {
	Audio               string       `json:"audio"`
	IsFinal             bool         `json:"isFinal"`
	IsFinalSnake        bool         `json:"is_final"`
	NormalizedAlignment *wsAlignment `json:"normalizedAlignment"`
	NormalizedAlignSnk  *wsAlignment `json:"normalized_alignment"`
	Alignment           *wsAlignment `json:"alignment"`
	Error               string       `json:"error"`
	Message             string       `json:"message"`
	Code                int          `json:"code"`
}

func (d Driver) openTTSStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "stream" && start.Mode != "duplex" {
		return nil, driver.ErrUnsupported
	}
	modelID := strings.TrimSpace(start.TTS.Model)
	if modelID == "" {
		modelID = strings.TrimSpace(start.Model)
	}
	if d.Catalog != nil && modelID != "" {
		if m, ok := d.Catalog.Model("elevenlabs", modelID); ok {
			if start.Mode == "duplex" && !slices.Contains(m.Modes, "duplex") {
				return nil, fmt.Errorf("%w: model %s does not support duplex WebSocket TTS", driver.ErrUnsupported, modelID)
			}
		}
	}

	apiKey, err := requireAPIKey(cfg)
	if err != nil {
		return nil, err
	}

	ttsReq := start.TTS
	if ttsReq.Model == "" {
		ttsReq.Model = modelID
	}
	if ttsReq.Audio.Format == "" {
		ttsReq.Audio = start.Audio
	}
	if ttsReq.Language == "" {
		ttsReq.Language = start.Language
	}
	if len(ttsReq.Extra) == 0 && len(start.Extra) > 0 {
		ttsReq.Extra = start.Extra
	}

	voiceID := strings.TrimSpace(ttsReq.Voice)
	if voiceID == "" {
		voiceID = defaultVoiceID
	}
	outFmt, err := resolveOutputFormat(ttsReq.Audio, ttsReq.Extra)
	if err != nil {
		return nil, err
	}

	useDialogue := isDialogueWSModel(modelID)
	wsPath := "/v1/text-to-speech/" + url.PathEscape(voiceID) + "/stream-input"
	if useDialogue {
		wsPath = "/v1/text-to-dialogue/stream-input"
	}

	base := d.resolveEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, wsPath)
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
	if modelID != "" {
		q.Set("model_id", modelID)
	}
	q.Set("output_format", outFmt)
	if lang := strings.TrimSpace(ttsReq.Language); lang != "" && supportsLanguageCode(modelID) {
		q.Set("language_code", lang)
	}
	if b, ok := driver.ExtraBool(ttsReq.Extra["enable_logging"]); ok {
		q.Set("enable_logging", strconv.FormatBool(b))
	}
	if useDialogue {
		if b, ok := driver.ExtraBool(ttsReq.Extra["sync_alignment"]); ok {
			q.Set("sync_alignment", strconv.FormatBool(b))
		}
		if seed, ok := driver.ExtraInt64(ttsReq.Extra["seed"]); ok && seed > 0 {
			q.Set("seed", strconv.FormatInt(seed, 10))
		}
	} else {
		if timeout, ok := driver.ExtraInt(ttsReq.Extra["inactivity_timeout"]); ok && timeout > 0 {
			q.Set("inactivity_timeout", strconv.Itoa(timeout))
		}
	}
	if norm, ok := ttsReq.Extra["apply_text_normalization"].(string); ok && strings.TrimSpace(norm) != "" {
		q.Set("apply_text_normalization", strings.TrimSpace(norm))
	}
	u.RawQuery = q.Encode()

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), apiHeaders(apiKey))
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}

	var bos map[string]any
	if useDialogue {
		bos = map[string]any{
			"voices": []string{voiceID},
		}
		if vs := resolveDialogueVoiceSettings(ttsReq, modelID); len(vs) > 0 {
			bos["voice_settings"] = vs
		}
	} else {
		bos = map[string]any{
			"text": " ",
		}
		if vs := resolveVoiceSettings(ttsReq); len(vs) > 0 {
			bos["voice_settings"] = vs
		}
		if genCfg, ok := ttsReq.Extra["generation_config"].(map[string]any); ok && len(genCfg) > 0 {
			bos["generation_config"] = genCfg
		}
	}
	bosBytes, err := json.Marshal(bos)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	if err := sock.Write(initCtx, websocket.MessageText, bosBytes); err != nil {
		_ = sock.CloseNow()
		return nil, driver.MapUpstreamErr(err)
	}

	return &ttsWSStream{
		socket:   sock,
		dialogue: useDialogue,
		voiceID:  voiceID,
		newTurn:  true,
	}, nil
}

func (s *ttsWSStream) writeJSON(ctx context.Context, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, b)
}

func (s *ttsWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	if s.dialogue {
		switch in.Type {
		case "text":
			if in.Text == "" {
				return nil
			}
			item := map[string]any{
				"text":     in.Text,
				"voice_id": s.voiceID,
			}
			if s.newTurn {
				item["new_turn"] = true
				s.newTurn = false
			}
			return s.writeJSON(ctx, map[string]any{
				"inputs": []map[string]any{item},
			})
		case "flush":
			s.newTurn = true
			return s.writeJSON(ctx, map[string]any{
				"flush": true,
			})
		case "finish":
			s.eosSent.Store(true)
			return s.writeJSON(ctx, map[string]any{
				"close_socket": true,
			})
		case "cancel":
			return s.Close()
		default:
			return driver.ErrUnsupported
		}
	}

	switch in.Type {
	case "text":
		if in.Text == "" {
			return nil
		}
		return s.writeJSON(ctx, map[string]any{
			"text":                   in.Text,
			"try_trigger_generation": true,
		})
	case "flush":
		return s.writeJSON(ctx, map[string]any{
			"text":  " ",
			"flush": true,
		})
	case "finish":
		s.eosSent.Store(true)
		return s.writeJSON(ctx, map[string]any{
			"text": "",
		})
	case "cancel":
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func (s *ttsWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		mt, raw, err := s.socket.Read(ctx)
		if err != nil {
			if s.eosSent.Load() && isNormalWSClose(err) {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			return driver.StreamEvent{}, err
		}
		if mt != websocket.MessageText {
			continue
		}
		var frame ttsWSFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode ElevenLabs TTS WS frame: %w", err)
		}
		if frame.Error != "" {
			status := http.StatusBadGateway
			if frame.Code >= 400 && frame.Code < 600 {
				status = frame.Code
			}
			msg := frame.Message
			if msg == "" {
				msg = frame.Error
			}
			return driver.StreamEvent{}, &driver.UpstreamError{
				Status:  status,
				Code:    "ELEVENLABS_TTS_WS_ERROR",
				Message: msg,
			}
		}

		if frame.IsFinal || frame.IsFinalSnake {
			s.finished = true
		}

		align := frame.NormalizedAlignment
		if align == nil {
			align = frame.NormalizedAlignSnk
		}
		if align == nil {
			align = frame.Alignment
		}
		if align != nil && len(align.Chars) > 0 {
			text := strings.Join(align.Chars, "")
			starts := align.startTimes()
			durs := align.durations()
			var startMS, endMS int64
			if len(starts) > 0 {
				startMS = starts[0]
				lastIdx := len(starts) - 1
				endMS = starts[lastIdx]
				if lastIdx < len(durs) {
					endMS += durs[lastIdx]
				}
			}
			if text != "" {
				s.pending = append(s.pending, driver.StreamEvent{
					Type:    "alignment",
					Text:    text,
					StartMS: startMS,
					EndMS:   endMS,
				})
			}
		}

		if frame.Audio != "" {
			audioBytes, err := base64.StdEncoding.DecodeString(frame.Audio)
			if err != nil {
				return driver.StreamEvent{}, fmt.Errorf("decode ElevenLabs WS audio base64: %w", err)
			}
			if len(audioBytes) > 0 {
				return driver.StreamEvent{Type: "audio", Audio: audioBytes}, nil
			}
		}

		if len(s.pending) > 0 {
			ev := s.pending[0]
			s.pending = s.pending[1:]
			return ev, nil
		}
		if s.finished {
			return driver.StreamEvent{Type: "done"}, nil
		}
	}
}

func (s *ttsWSStream) Close() error { return s.socket.CloseNow() }

func isNormalWSClose(err error) bool {
	if errors.Is(err, io.EOF) {
		return true
	}
	var ce websocket.CloseError
	if errors.As(err, &ce) && (ce.Code == websocket.StatusNormalClosure || ce.Code == websocket.StatusGoingAway) {
		return true
	}
	return false
}
