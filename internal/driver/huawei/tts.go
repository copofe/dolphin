package huawei

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func mapSpeedToSIS(speed float64) (int, error) {
	if math.IsNaN(speed) || math.IsInf(speed, 0) || speed <= 0 {
		return 0, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "Huawei TTS speed must be a finite positive number"}
	}
	val := int(math.Round(500 * math.Log2(speed)))
	if val < -500 {
		val = -500
	}
	if val > 500 {
		val = 500
	}
	return val, nil
}

func mapTTSFormat(format string, isWS bool) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if !isWS {
		switch f {
		case "wav", "mp3", "pcm":
			return f, nil
		default:
			return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei HTTP TTS only supports wav/mp3/pcm, got %q", format)}
		}
	}
	switch f {
	case "pcm", "alaw", "mp3":
		return f, nil
	case "mulaw", "ulaw":
		return "ulaw", nil
	default:
		return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei RTTS WS only supports pcm/alaw/mulaw/mp3, got %q", format)}
	}
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	if req.Mode == "stream" {
		sess, err := d.openRTTS(ctx, cfg, driver.StreamStart{
			Operation: "tts",
			Mode:      "stream",
			Model:     req.Model,
			TTS:       req,
			Audio:     req.Audio,
			Extra:     req.Extra,
		})
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		return driver.StreamFromSession(ctx, sess, req.Input, req.Audio)
	}
	wireFmt, err := mapTTSFormat(req.Audio.Format, false)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	c := driver.ApplyExtraBase(req.Extra, "audio_format", "sample_rate", "property", "speed", "subtitle")
	c["audio_format"] = wireFmt
	c["sample_rate"] = strconv.Itoa(req.Audio.SampleRate)
	if strings.TrimSpace(req.Voice) != "" {
		c["property"] = req.Voice
	}
	if req.Speed != nil {
		sisSpeed, err := mapSpeedToSIS(*req.Speed)
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		c["speed"] = sisSpeed
	}
	var out struct {
		TraceID string `json:"trace_id"`
		Result  struct {
			Data []byte `json:"data"`
		} `json:"result"`
	}
	if err := d.call(ctx, cfg, "tts", map[string]any{"text": req.Input, "config": c}, &out); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if len(out.Result.Data) == 0 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "HUAWEI_EMPTY_AUDIO", Message: "Huawei SIS returned no audio"}
	}
	rc, meta := driver.BytesReader(out.Result.Data, req.Audio)
	return rc, meta, nil
}

type rttsStream struct {
	mu        sync.Mutex
	driver    Driver
	cfg       driver.ResolvedConfig
	req       driver.TTSRequest
	socket    upstream.Socket
	readyOnce sync.Once
	readyCh   chan struct{}
	closed    bool
	finished  bool
	pending   []driver.StreamEvent
}

func (s *rttsStream) signalReady() {
	s.readyOnce.Do(func() { close(s.readyCh) })
}

func (d Driver) openRTTS(_ context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	ttsReq := start.TTS
	if ttsReq.Audio.Format == "" {
		ttsReq.Audio = start.Audio
	}
	if _, err := mapTTSFormat(ttsReq.Audio.Format, true); err != nil {
		return nil, err
	}
	return &rttsStream{
		driver:  d,
		cfg:     cfg,
		req:     ttsReq,
		readyCh: make(chan struct{}),
	}, nil
}

func (s *rttsStream) startSession(ctx context.Context, text string) error {
	u, err := s.driver.resolveSISURL(s.cfg, "rtts", true)
	if err != nil {
		return err
	}
	h, err := s.driver.authHeaders(ctx, s.cfg)
	if err != nil {
		return err
	}
	wireFmt, err := mapTTSFormat(s.req.Audio.Format, true)
	if err != nil {
		return err
	}
	c := driver.ApplyExtraBase(s.req.Extra, "audio_format", "sample_rate", "property", "speed")
	c["audio_format"] = wireFmt
	c["sample_rate"] = strconv.Itoa(s.req.Audio.SampleRate)
	if strings.TrimSpace(s.req.Voice) != "" {
		c["property"] = s.req.Voice
	}
	if s.req.Speed != nil {
		sisSpeed, err := mapSpeedToSIS(*s.req.Speed)
		if err != nil {
			return err
		}
		c["speed"] = sisSpeed
	}
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := s.driver.Transport.Dial(initCtx, u, h)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{
		"command": "START",
		"text":    text,
		"config":  c,
	})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return err
	}
	s.socket = sock
	s.signalReady()
	return nil
}

func (s *rttsStream) Send(ctx context.Context, in driver.StreamInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch in.Type {
	case "text":
		if s.socket == nil {
			if err := s.startSession(ctx, in.Text); err != nil {
				s.closed = true
				s.signalReady()
				return err
			}
			return nil
		}
		return nil
	case "flush":
		return nil
	case "finish":
		if s.socket == nil {
			s.closed = true
			s.signalReady()
		}
		return nil
	case "cancel":
		s.closed = true
		s.signalReady()
		if s.socket != nil {
			return s.socket.CloseNow()
		}
		return nil
	default:
		return driver.ErrUnsupported
	}
}

func (s *rttsStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	select {
	case <-s.readyCh:
	case <-ctx.Done():
		return driver.StreamEvent{}, ctx.Err()
	}
	s.mu.Lock()
	sock := s.socket
	closed := s.closed
	s.mu.Unlock()
	if sock == nil || closed {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		k, b, err := sock.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		if k == websocket.MessageBinary {
			return driver.StreamEvent{Type: "audio", Audio: b}, nil
		}
		var msg struct {
			RespType  string `json:"resp_type"`
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
			Result    []struct {
				Text      string `json:"text"`
				Word      string `json:"word"`
				WordIndex *int   `json:"word_index"`
				StartTime int64  `json:"start_time"`
				EndTime   int64  `json:"end_time"`
				Phonemes  []any  `json:"phonemes"`
			} `json:"result"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Huawei RTTS frame: %w", err)
		}
		switch msg.RespType {
		case "START", "EVENT":
			continue
		case "RESULT":
			for _, item := range msg.Result {
				txt := item.Text
				if txt == "" {
					txt = item.Word
				}
				ev := driver.StreamEvent{
					Type:    "alignment",
					Text:    txt,
					StartMS: item.StartTime,
					EndMS:   item.EndTime,
				}
				if item.WordIndex != nil || len(item.Phonemes) > 0 {
					extra := map[string]any{}
					if item.WordIndex != nil {
						extra["word_index"] = *item.WordIndex
					}
					if len(item.Phonemes) > 0 {
						extra["phonemes"] = item.Phonemes
					}
					ev.Extra = extra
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

func (s *rttsStream) Close() error {
	s.mu.Lock()
	s.closed = true
	sock := s.socket
	s.mu.Unlock()
	s.signalReady()
	if sock != nil {
		return sock.CloseNow()
	}
	return nil
}
