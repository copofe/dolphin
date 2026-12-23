package huawei

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

type rasrStream struct {
	socket   upstream.Socket
	finished bool
	pending  []driver.StreamEvent
}

func (d Driver) openRASR(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	sr := start.Audio.SampleRate
	if sr == 0 {
		sr = 16000
	}
	if strings.Contains(start.Model, "_16k_") && sr != 16000 {
		return nil, &driver.ParamError{Field: "audio.sample_rate", Message: fmt.Sprintf("Huawei realtime ASR %s 仅支持 16000 Hz，收到 %d Hz", start.Model, sr)}
	}
	wireFmt, err := mapASRFormat(start.Audio.Format, sr, true)
	if err != nil {
		return nil, err
	}
	wsPath := "rasr/continue-stream"
	if mode, ok := start.Extra["stream_mode"].(string); ok {
		switch mode {
		case "short":
			wsPath = "rasr/short-stream"
		case "sentence":
			wsPath = "rasr/sentence-stream"
		}
	}
	u, err := d.resolveSISURL(cfg, wsPath, true)
	if err != nil {
		return nil, err
	}
	h, err := d.authHeaders(ctx, cfg)
	if err != nil {
		return nil, err
	}
	c := driver.ApplyExtraBase(start.Extra, "audio_format", "property", "auto_language_detect", "stream_mode")
	c["audio_format"] = wireFmt
	c["property"] = start.Model
	if _, ok := c["interim_results"]; !ok {
		c["interim_results"] = "yes"
	}

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u, h)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{
		"command": "START",
		"config":  c,
	})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	_, b, err := sock.Read(initCtx)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	var ack struct {
		RespType  string `json:"resp_type"`
		ErrorCode string `json:"error_code"`
		ErrorMsg  string `json:"error_msg"`
	}
	if err := json.Unmarshal(b, &ack); err != nil || ack.RespType != "START" {
		_ = sock.CloseNow()
		if ack.ErrorCode != "" {
			return nil, &driver.UpstreamError{Status: 502, Code: ack.ErrorCode, Message: ack.ErrorMsg}
		}
		return nil, fmt.Errorf("Huawei RASR START not acknowledged (resp_type=%q)", ack.RespType)
	}
	return &rasrStream{socket: sock}, nil
}

func (s *rasrStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		return s.socket.Write(ctx, websocket.MessageBinary, in.Audio)
	case "commit":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"command":"END","cancel":false}`))
	case "cancel":
		_ = s.socket.Write(ctx, websocket.MessageText, []byte(`{"command":"END","cancel":true}`))
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *rasrStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		_, b, err := s.socket.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		var msg struct {
			RespType  string `json:"resp_type"`
			Event     string `json:"event"`
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
			Segments  []struct {
				Index     int   `json:"index"`
				StartTime int64 `json:"start_time"`
				EndTime   int64 `json:"end_time"`
				IsFinal   bool  `json:"is_final"`
				Result    struct {
					Text     string `json:"text"`
					WordInfo []any  `json:"word_info"`
				} `json:"result"`
			} `json:"segments"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Huawei RASR frame: %w", err)
		}
		switch msg.RespType {
		case "START":
			continue
		case "EVENT":
			switch msg.Event {
			case "VOICE_START":
				return driver.StreamEvent{Type: "vad_start"}, nil
			case "VOICE_END":
				return driver.StreamEvent{Type: "vad_end"}, nil
			}
			continue
		case "RESULT":
			for _, seg := range msg.Segments {
				if seg.Result.Text == "" {
					continue
				}
				evType := "partial"
				if seg.IsFinal {
					evType = "final"
				}
				ev := driver.StreamEvent{
					Type:      evType,
					SegmentID: strconv.Itoa(seg.Index),
					Text:      seg.Result.Text,
					StartMS:   seg.StartTime,
					EndMS:     seg.EndTime,
				}
				if len(seg.Result.WordInfo) > 0 {
					ev.Extra = map[string]any{"word_info": seg.Result.WordInfo}
				}
				s.pending = append(s.pending, ev)
			}
			if len(s.pending) > 0 {
				ev := s.pending[0]
				s.pending = s.pending[1:]
				return ev, nil
			}
		case "END":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		case "ERROR", "FATAL_ERROR":
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: msg.ErrorCode, Message: msg.ErrorMsg}
		}
	}
}

func (s *rasrStream) Close() error { return s.socket.CloseNow() }
