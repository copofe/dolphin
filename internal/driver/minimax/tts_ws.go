package minimax

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

type wsStream struct {
	socket   upstream.Socket
	isBidi   bool
	finished bool
	pending  []driver.StreamEvent
}

type wsSubtitle struct {
	Text      string  `json:"text"`
	TimeBegin float64 `json:"time_begin"`
	TimeEnd   float64 `json:"time_end"`
}

type wsFrame struct {
	Event   string  `json:"event"`
	TraceID string  `json:"trace_id"`
	Base    *status `json:"base_resp"`
	IsFinal bool    `json:"is_final"`
	Data    *struct {
		Audio    string      `json:"audio"`
		Subtitle *wsSubtitle `json:"subtitle"`
	} `json:"data"`
}

func (s *wsStream) read(ctx context.Context) (wsFrame, error) {
	k, b, err := s.socket.Read(ctx)
	var r wsFrame
	if err != nil {
		return r, err
	}
	if k != websocket.MessageText {
		return r, errors.New("MiniMax stream returned non-text frame")
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("decode MiniMax WS frame: %w", err)
	}
	if r.Event == "task_failed" || (r.Base != nil && r.Base.Code != 0) {
		return r, checkStatus(r.Base, r.TraceID)
	}
	return r, nil
}

func (s *wsStream) write(ctx context.Context, p any) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, b)
}

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Operation != "tts" {
		return nil, driver.ErrUnsupported
	}
	if start.Mode != "" && start.Mode != "stream" && start.Mode != "duplex" {
		return nil, driver.ErrUnsupported
	}
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, fmt.Errorf("%w: missing minimax api_key", driver.ErrBadConfig)
	}
	base := d.resolveTTSEndpoint(cfg)
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	if err := driver.ToWSScheme(u); err != nil {
		return nil, err
	}
	isBidi := start.Mode == "duplex"
	suffix := "/ws/v1/t2a_v2"
	if isBidi {
		suffix = "/ws/v1/t2a_v2_bidi"
	}
	basePath := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(basePath, suffix) {
		u.Path = basePath + suffix
	}
	u.RawQuery = ""

	ttsReq := start.TTS
	if ttsReq.Model == "" {
		ttsReq.Model = start.Model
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
	p, err := buildPayload(ttsReq, true, isBidi, d.isGlobal(cfg))
	if err != nil {
		return nil, err
	}
	p["event"] = "task_start"

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), driver.Bearer(apiKey))
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	live := &wsStream{socket: sock, isBidi: isBidi}
	ok := false
	defer func() {
		if !ok {
			_ = live.Close()
		}
	}()
	f, err := live.read(initCtx)
	if err != nil || f.Event != "connected_success" {
		if err == nil {
			err = fmt.Errorf("MiniMax connection was not acknowledged (event=%q)", f.Event)
		}
		return nil, err
	}
	if err := live.write(initCtx, p); err != nil {
		return nil, err
	}
	f, err = live.read(initCtx)
	if err != nil || f.Event != "task_started" {
		if err == nil {
			err = fmt.Errorf("MiniMax task was not acknowledged (event=%q)", f.Event)
		}
		return nil, err
	}
	ok = true
	return live, nil
}

func (s *wsStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		return s.write(ctx, map[string]string{"event": "task_continue", "text": in.Text})
	case "flush":
		if s.isBidi {
			return s.write(ctx, map[string]string{"event": "task_flush"})
		}
		return nil
	case "finish":
		return s.write(ctx, map[string]string{"event": "task_finish"})
	case "cancel":
		if s.isBidi {
			return s.write(ctx, map[string]string{"event": "task_cancel"})
		}
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func (s *wsStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		r, err := s.read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		switch r.Event {
		case "task_finished":
			s.finished = true
		case "task_continued":
		case "":
			// Official MiniMax ReceiveTaskContinued frames may omit "event" while carrying data.audio/subtitle/is_final.
			if r.Data == nil && !r.IsFinal {
				return driver.StreamEvent{}, fmt.Errorf("unexpected MiniMax stream event %q", r.Event)
			}
		case "sentence_start", "sentence_end", "task_flushed", "task_canceled":
			// Control/lifecycle events on bidi WS: continue reading until audio/alignment/task_finished.
			continue
		default:
			return driver.StreamEvent{}, fmt.Errorf("unexpected MiniMax stream event %q", r.Event)
		}

		if r.Data != nil {
			if r.Data.Subtitle != nil && r.Data.Subtitle.Text != "" {
				s.pending = append(s.pending, driver.StreamEvent{
					Type:    "alignment",
					Text:    r.Data.Subtitle.Text,
					StartMS: int64(math.Round(r.Data.Subtitle.TimeBegin)),
					EndMS:   int64(math.Round(r.Data.Subtitle.TimeEnd)),
				})
			}
			if r.Data.Audio != "" {
				b, err := hex.DecodeString(r.Data.Audio)
				if err != nil {
					return driver.StreamEvent{}, err
				}
				return driver.StreamEvent{Type: "audio", Audio: b}, nil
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

func (s *wsStream) Close() error { return s.socket.CloseNow() }
