package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdurl "net/url"

	"net/http"
	"strings"
	"sync"
	"voice-gateway/internal/telemetry"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

type Socket interface {
	Write(context.Context, websocket.MessageType, []byte) error
	Read(context.Context) (websocket.MessageType, []byte, error)
	CloseNow() error
}

type tapeFrame struct {
	Direction string                `json:"direction"`
	Type      websocket.MessageType `json:"type"`
	Hash      string                `json:"hash,omitempty"`
	Event     string                `json:"event,omitempty"`
	Payload   []byte                `json:"payload,omitempty"`
}

// A complete WS session is one JSONL exchange. Its task ID is normalized
// before comparison so replay can use fresh per-request UUIDs.
type tapeSocket struct {
	net                   Socket
	transport             *Transport
	operation, hash, task string
	mu                    sync.Mutex
	frames                []tapeFrame
	pos, size             int
	wake                  chan struct{}
	closed                bool
	invalid               bool
}

func (t *Transport) Dial(ctx context.Context, url string, headers http.Header, operation, identity, task string) (Socket, error) {
	return t.dial(ctx, url, headers, operation, identity, task, nil)
}

// DialReusable lets an adapter provide its protocol-specific idle proof. The
// wrapped socket must account for buffered frames even while no task owns it.
func (t *Transport) DialReusable(ctx context.Context, url string, headers http.Header, operation, identity, task string, attest func(Socket) IdleSocket) (Socket, error) {
	return t.dial(ctx, url, headers, operation, identity, task, attest)
}

func (t *Transport) dial(ctx context.Context, url string, headers http.Header, operation, identity, task string, attest func(Socket) IdleSocket) (Socket, error) {
	if t.mode == "production" {
		state, _ := ctx.Value(streamDialKey{}).(*streamTask)
		if state != nil && attest != nil && state.verdict.DeploymentAllowsReuse && state.verdict.DescriptorAllowsReuse && state.verdict.MaxReuseTasks > 1 {
			if state.socket != nil {
				return nil, errors.New("stream task already owns an upstream socket")
			}
			// The stateless connection can serve any path on the same host.
			// An upgraded application session belongs to its exact URL.
			state.verdict.Key.Endpoint = url
			sock, err := t.streamPool.Acquire(ctx, state.verdict.Key, func(ctx context.Context) (Socket, error) {
				fresh, err := t.dialProduction(ctx, url, headers)
				if err != nil {
					return nil, err
				}
				return attest(fresh), nil
			})
			if err != nil {
				return nil, err
			}
			state.pool, state.socket = t.streamPool, sock
			return sock, nil
		}
		return t.dialProduction(ctx, url, headers)
	}
	sum := sha256.Sum256([]byte(operation + "\x00" + identity))
	hash := hex.EncodeToString(sum[:])
	s := &tapeSocket{transport: t, operation: operation, hash: hash, task: task, wake: make(chan struct{})}
	if t.mode == "replay" {
		t.mu.Lock()
		defer t.mu.Unlock()
		pos := t.offset[hash]
		if pos >= len(t.tapes[hash]) {
			return nil, errors.New("no matching WebSocket cassette")
		}
		err := json.Unmarshal(t.tapes[hash][pos].Body, &s.frames)
		if err != nil {
			return nil, err
		}
		t.offset[hash]++
		return s, nil
	}
	c, err := dialSocket(ctx, t.client, url, headers)
	if err != nil {
		return nil, err
	}
	s.net = c
	return s, nil
}

func dialSocket(ctx context.Context, client *http.Client, url string, headers http.Header) (Socket, error) {
	headers = headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	if endpoint, err := stdurl.Parse(url); err == nil {
		telemetry.InjectUpstream(ctx, endpoint, headers)
	}
	c, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: headers, HTTPClient: client})
	if err != nil {
		if resp != nil {
			return nil, &HTTPError{Status: resp.StatusCode, After: retryAfter(resp.Header)}
		}
		return nil, err
	}
	c.SetReadLimit(2 << 20)
	return c, nil
}

func (s *tapeSocket) normalized(typ websocket.MessageType, data []byte, incoming bool) []byte {
	if typ != websocket.MessageText {
		return data
	}
	var object any
	if json.Unmarshal(data, &object) != nil {
		return nil
	}
	var clean func(any) any
	clean = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				switch strings.ToLower(k) {
				case "token", "api_key", "access_token", "authorization", "secret", "appkey", "error_message":
					delete(x, k)
				case "text", "transcript":
					if incoming {
						sum := sha256.Sum256([]byte(fmt.Sprint(val)))
						x[k] = "redacted-" + hex.EncodeToString(sum[:4])
					} else {
						x[k] = clean(val)
					}
				default:
					x[k] = clean(val)
				}
			}
		case []any:
			for i := range x {
				x[i] = clean(x[i])
			}
		case string:
			if s.task != "" && x == s.task {
				return "<task-id>"
			}
		}
		return v
	}
	b, _ := json.Marshal(clean(object))
	return b
}
func (s *tapeSocket) record(f tapeFrame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("cassette closed")
	}
	s.size += len(f.Payload) + len(f.Hash) + 80
	if s.size > 32<<20 {
		s.invalid = true
		return errors.New("WS cassette exceeds 32 MiB")
	}
	s.frames = append(s.frames, f)
	return nil
}
func (s *tapeSocket) next(ctx context.Context, direction string) (tapeFrame, error) {
	for {
		s.mu.Lock()
		if s.closed || s.pos >= len(s.frames) {
			s.mu.Unlock()
			return tapeFrame{}, errors.New("WebSocket cassette exhausted")
		}
		f := s.frames[s.pos]
		if f.Direction == direction {
			s.pos++
			close(s.wake)
			s.wake = make(chan struct{})
			s.mu.Unlock()
			return f, nil
		}
		wait := s.wake
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return tapeFrame{}, ctx.Err()
		case <-wait:
		}
	}
}
func tapeEvent(typ websocket.MessageType, data []byte) string {
	if typ != websocket.MessageText {
		return ""
	}
	var v struct {
		Type, Event, Action string
		Header              struct{ Action, Event string }
	}
	if json.Unmarshal(data, &v) != nil {
		return ""
	}
	for _, value := range []string{v.Type, v.Event, v.Action, v.Header.Action, v.Header.Event} {
		if value != "" && len(value) <= 64 && !strings.ContainsAny(value, " /\t\r\n") &&
			!strings.HasPrefix(value, "vg_") && !strings.HasPrefix(value, "vgs_") {
			return value
		}
	}
	return ""
}

func (s *tapeSocket) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	sum := sha256.Sum256(s.normalized(typ, data, false))
	hash := hex.EncodeToString(sum[:])
	if s.net != nil {
		// Log intent before the send, so an immediate concurrent response cannot
		// precede the request in the recorded exchange.
		if err := s.record(tapeFrame{Direction: "send", Type: typ, Hash: hash, Event: tapeEvent(typ, data)}); err != nil {
			return err
		}
		return s.net.Write(ctx, typ, data)
	}
	f, err := s.next(ctx, "send")
	if err != nil {
		return err
	}
	if f.Type != typ || f.Hash != hash {
		return errors.New("WebSocket cassette request mismatch")
	}
	return nil
}
func (s *tapeSocket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	if s.net != nil {
		typ, b, err := s.net.Read(ctx)
		if err != nil {
			return typ, nil, err
		}
		normalized := s.normalized(typ, b, true)
		if err = s.record(tapeFrame{Direction: "recv", Type: typ, Payload: normalized}); err != nil {
			return typ, nil, err
		}
		return typ, b, nil
	}
	f, err := s.next(ctx, "recv")
	if err != nil {
		return 0, nil, err
	}
	data := f.Payload
	if f.Type == websocket.MessageText {
		data = []byte(strings.ReplaceAll(string(data), `\u003ctask-id\u003e`, s.task))
	}
	return f.Type, data, nil
}
func (s *tapeSocket) CloseNow() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.wake)
	frames := s.frames
	valid := !s.invalid
	s.mu.Unlock()
	if s.net == nil {
		return nil
	}
	err := s.net.CloseNow()
	if !valid {
		return err
	}
	payload, e := json.Marshal(frames)
	if e != nil {
		return e
	}
	return errors.Join(err, s.transport.append(Exchange{Operation: s.operation, RequestHash: s.hash, Status: 101,
		ContentType: "application/vnd.voice-gateway.ws+json", Body: payload}))
}
func TaskID() string { return uuid.NewString() }
