package tencent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

type ttsWSStream struct {
	mu        sync.Mutex
	driver    Driver
	cfg       driver.ResolvedConfig
	req       driver.TTSRequest
	isDuplex  bool
	appID     string
	secretID  string
	secret    string
	session   string
	socket    upstream.Socket
	readyCh   chan struct{}
	readyOnce sync.Once
	closed    bool
	finished  bool
	pending   []driver.StreamEvent
}

func (s *ttsWSStream) signalReady() {
	s.readyOnce.Do(func() { close(s.readyCh) })
}

func (d Driver) openTTSStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "stream" && start.Mode != "duplex" {
		return nil, driver.ErrUnsupported
	}
	proto := d.modelProtocol(start.TTS.Model)
	switch proto {
	case "tts_ws":
		if start.Mode == "duplex" {
			return nil, driver.ErrUnsupported
		}
	case "tts_ws_v2":
	default:
		return nil, driver.ErrUnsupported
	}
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	if secretID == "" || secretKey == "" {
		return nil, fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	appID, err := requireAppID(cfg)
	if err != nil {
		return nil, err
	}
	isDuplex := proto == "tts_ws_v2"
	sess := &ttsWSStream{
		driver:   d,
		cfg:      cfg,
		req:      start.TTS,
		isDuplex: isDuplex,
		appID:    appID,
		secretID: secretID,
		secret:   secretKey,
		session:  driver.RandomHex(12),
		readyCh:  make(chan struct{}),
	}
	if isDuplex {
		if err := sess.dial(ctx, ""); err != nil {
			return nil, err
		}
		sess.signalReady()
	}
	return sess, nil
}

func (s *ttsWSStream) dial(ctx context.Context, singleText string) error {
	defaultPath := "/stream_ws"
	action := "TextToStreamAudioWS"
	defaultBase := "wss://tts.cloud.tencent.com/stream_ws"
	if s.isDuplex {
		defaultPath = "/stream_wsv2"
		action = "TextToStreamAudioWSv2"
		defaultBase = "wss://tts.cloud.tencent.com/stream_wsv2"
	}
	base := resolveTencentBase(s.cfg, defaultBase)
	ep, err := driver.Endpoint(base, defaultPath)
	if err != nil {
		return err
	}
	u, err := url.Parse(ep)
	if err != nil {
		return err
	}
	if err := driver.ToWSScheme(u); err != nil {
		return err
	}

	now := time.Now().UTC().Unix()
	params := map[string]string{
		"Action":     action,
		"AppId":      s.appID,
		"SecretId":   s.secretID,
		"Timestamp":  strconv.FormatInt(now, 10),
		"Expired":    strconv.FormatInt(now+3600, 10),
		"SessionId":  s.session,
		"Codec":      s.req.Audio.Format,
		"SampleRate": strconv.Itoa(s.req.Audio.SampleRate),
	}
	if token := strings.TrimSpace(s.cfg.String("token")); token != "" {
		params["Token"] = token
	}
	if s.req.Voice != "" {
		params["VoiceType"] = s.req.Voice
	}
	if s.req.Speed != nil {
		params["Speed"] = strconv.FormatFloat(mapSpeed(*s.req.Speed), 'f', -1, 64)
	}
	if !s.isDuplex {
		params["Text"] = singleText
	}
	for k, v := range s.req.Extra {
		if v == nil {
			continue
		}
		if mapped, ok := ttsExtraKeyMap[k]; ok {
			params[mapped] = formatQueryScalar(v)
			continue
		}
		switch strings.ToLower(k) {
		case "action", "appid", "secretid", "timestamp", "expired", "sessionid", "signature", "token", "text", "codec", "samplerate", "voicetype", "speed":
			continue
		}
		params[k] = formatQueryScalar(v)
	}
	rawQuery := buildSortedRawQuery(params)
	params["Signature"] = hmacSHA1Base64(s.secret, "GET"+u.Host+u.Path+"?"+rawQuery)
	u.RawQuery = buildEncodedQuery(params)

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := s.driver.Transport.Dial(initCtx, u.String(), nil)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	s.socket = sock

	if s.isDuplex {
		for {
			k, b, err := sock.Read(initCtx)
			if err != nil {
				_ = sock.CloseNow()
				s.socket = nil
				return err
			}
			if k != websocket.MessageText {
				continue
			}
			var msg struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Ready   int    `json:"ready"`
			}
			if json.Unmarshal(b, &msg) != nil {
				continue
			}
			if msg.Code != 0 {
				_ = sock.CloseNow()
				s.socket = nil
				return &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_TTS_WS_%d", msg.Code), Message: msg.Message}
			}
			if msg.Ready == 1 {
				break
			}
		}
	}
	return nil
}

func (s *ttsWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isDuplex {
		switch in.Type {
		case "text":
			if s.socket == nil {
				if err := s.dial(ctx, in.Text); err != nil {
					s.closed = true
					s.signalReady()
					return err
				}
				s.signalReady()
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
	if s.socket == nil {
		return errors.New("Tencent WS TTS session is not connected")
	}
	sendCmd := func(action, data string) error {
		b, err := json.Marshal(map[string]string{
			"session_id": s.session,
			"message_id": driver.RandomHex(8),
			"action":     action,
			"data":       data,
		})
		if err != nil {
			return err
		}
		return s.socket.Write(ctx, websocket.MessageText, b)
	}
	switch in.Type {
	case "text":
		return sendCmd("ACTION_SYNTHESIS", in.Text)
	case "flush":
		return nil
	case "finish":
		return sendCmd("ACTION_COMPLETE", "")
	case "cancel":
		return sendCmd("ACTION_RESET", "")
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
			Code      int    `json:"code"`
			Message   string `json:"message"`
			Final     int    `json:"final"`
			Heartbeat int    `json:"heartbeat"`
			Result    *struct {
				Subtitles []struct {
					Text      string `json:"Text"`
					BeginTime int64  `json:"BeginTime"`
					EndTime   int64  `json:"EndTime"`
				} `json:"subtitles"`
			} `json:"result"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Tencent TTS WS frame: %w", err)
		}
		if msg.Code != 0 {
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_TTS_WS_%d", msg.Code), Message: msg.Message}
		}
		if msg.Heartbeat == 1 {
			continue
		}
		if msg.Result != nil {
			for _, sub := range msg.Result.Subtitles {
				s.pending = append(s.pending, driver.StreamEvent{
					Type:    "alignment",
					Text:    sub.Text,
					StartMS: sub.BeginTime,
					EndMS:   sub.EndTime,
				})
			}
		}
		if msg.Final == 1 {
			s.finished = true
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

func (s *ttsWSStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.signalReady()
	if s.socket != nil {
		return s.socket.CloseNow()
	}
	return nil
}
