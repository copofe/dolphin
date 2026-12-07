// Package upstream isolates vendor protocols and enforces record/replay policy.
package upstream

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"golang.org/x/sync/semaphore"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"voice-gateway/internal/httpx"
	"voice-gateway/internal/telemetry"
)

type Exchange struct {
	Operation   string        `json:"operation"`
	RequestHash string        `json:"request_sha256"`
	Status      int           `json:"status"`
	ContentType string        `json:"content_type"`
	Body        []byte        `json:"body"`
	RetryAfter  time.Duration `json:"retry_after,omitempty"`
}
type Transport struct {
	mode, path string
	client     *http.Client
	wsClient   *http.Client
	streamPool *StreamPool
	mu         sync.Mutex
	tapes      map[string][]Exchange
	offset     map[string]int
}

func NewTransport(env, mode, path string) (*Transport, error) {
	pool := http.DefaultTransport.(*http.Transport).Clone()
	pool.MaxIdleConns = 128
	pool.MaxIdleConnsPerHost = 32
	if runtime.GOOS == "darwin" && pool.DialContext != nil {
		dial := pool.DialContext
		pool.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dial(ctx, network, address)
			if err != nil {
				return nil, err
			}
			if tcp, ok := conn.(*net.TCPConn); ok && tcp.RemoteAddr().(*net.TCPAddr).IP.IsLoopback() {
				// Reduce Darwin loopback receive buffering to avoid ENOBUFS during concurrent audio transfers.
				if err := tcp.SetReadBuffer(128 << 10); err != nil {
					tcp.Close()
					return nil, err
				}
			}
			return conn, nil
		}
	}
	t := &Transport{mode: mode, path: path, client: &http.Client{Transport: pool, Timeout: 90 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, tapes: map[string][]Exchange{}, offset: map[string]int{}}
	switch mode {
	case "production":
		t.enableStreamPool(pool)
		return t, nil
	case "record", "replay":
		if env == "production" || path == "" {
			return nil, errors.New("cassette is unavailable in production and requires a path")
		}
	default:
		return nil, errors.New("unknown transport mode")
	}
	if mode == "replay" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64<<10), 80<<20)
		for scanner.Scan() {
			var e Exchange
			if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
				return nil, err
			}
			t.tapes[e.RequestHash] = append(t.tapes[e.RequestHash], e)
		}
		if err = scanner.Err(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// Do never records request bodies, headers, URLs or credentials. The calling
// adapter supplies the logical operation and a stable identity for matching.
// Secret issuance, clone submission and real user transcripts must use DoPrivate.
func (t *Transport) Do(req *http.Request, operation, identity string, limit int64) (Exchange, error) {
	return t.do(req, operation, identity, limit, false, nil)
}
func (t *Transport) DoPrivate(req *http.Request, operation string, limit int64) (Exchange, error) {
	return t.do(req, operation, "", limit, true, nil)
}
func (t *Transport) DoPrivateWithHeader(req *http.Request, operation string, limit int64, key string) (Exchange, string, error) {
	var value string
	result, err := t.do(req, operation, "", limit, true, func(h http.Header) { value = h.Get(key) })
	return result, value, err
}

// DoStream executes req and returns the live *http.Response without buffering the body.
// The caller owns resp.Body.Close().
func (t *Transport) DoStream(req *http.Request) (*http.Response, error) {
	telemetry.InjectUpstream(req.Context(), req.URL, req.Header)
	return t.client.Do(req)
}

func (t *Transport) do(req *http.Request, operation, identity string, limit int64, private bool, header func(http.Header)) (Exchange, error) {
	sum := sha256.Sum256([]byte(operation + "\x00" + identity))
	hash := hex.EncodeToString(sum[:])
	if t.mode == "replay" {
		if private {
			return Exchange{}, errors.New("private operation unavailable in offline replay")
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		pos := t.offset[hash]
		list := t.tapes[hash]
		if pos >= len(list) {
			return Exchange{}, fmt.Errorf("cassette exhausted for %s", operation)
		}
		if int64(len(list[pos].Body)) > limit {
			return Exchange{}, errors.New("cassette response exceeds limit")
		}
		t.offset[hash]++
		return list[pos], nil
	}
	telemetry.InjectUpstream(req.Context(), req.URL, req.Header)
	resp, err := t.client.Do(req)
	if err != nil {
		return Exchange{}, err
	}
	defer resp.Body.Close()
	if header != nil {
		header(resp.Header)
	}
	var body []byte
	contentType := resp.Header.Get("Content-Type")
	if budget, ok := req.Context().Value(responseBudgetKey{}).(*responseBudget); !private && ok && resp.StatusCode/100 == 2 {
		binary := strings.HasPrefix(contentType, "audio/") || strings.HasPrefix(contentType, "application/octet-stream")
		if binary {
			limit = min(limit, budget.output)
		}
		body, err = budget.read(resp.Body, resp.ContentLength, limit)
		if err == nil && !binary {
			// Reserve a decoder buffer or string copy, plus the decoded audio.
			encoded := int64(len(body))
			err = budget.reserve(encoded + min(encoded*3/4, budget.output+4096))
		}
	} else {
		if resp.StatusCode/100 != 2 {
			limit = min(limit, 64<<10)
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if resp.StatusCode/100 != 2 && int64(len(body)) > limit {
			body = nil
		}
	}
	if err != nil {
		return Exchange{}, err
	}
	if int64(len(body)) > limit {
		return Exchange{}, errors.New("upstream response too large")
	}
	e := Exchange{Operation: operation, RequestHash: hash, Status: resp.StatusCode, ContentType: contentType, Body: body,
		RetryAfter: retryAfter(resp.Header)}
	if t.mode == "record" && !private {
		recorded := e
		if resp.StatusCode/100 != 2 {
			recorded.Body = nil
		} // vendor error messages can echo credentials.
		if err := t.append(recorded); err != nil {
			return Exchange{}, err
		}
	}
	return e, nil
}

type responseBudgetKey struct{}

type responseBudget struct {
	memory   *semaphore.Weighted
	output   int64
	mu       sync.Mutex
	held     int64
	released bool
}

// BoundResponse accounts for transport storage and native decoder allocations
// until the client has finished consuming the synthesized audio.
func BoundResponse(ctx context.Context, memory *semaphore.Weighted, output int64) (context.Context, func()) {
	b := &responseBudget{memory: memory, output: output}
	return context.WithValue(ctx, responseBudgetKey{}, b), b.release
}

func (b *responseBudget) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.released {
		b.released = true
		b.memory.Release(b.held)
		b.held = 0
	}
}

func (b *responseBudget) acquire(size int64) error {
	if b.released || !b.memory.TryAcquire(size) {
		return httpx.Fail(429, "MEDIA_BUSY", "node media memory occupied")
	}
	b.held += size
	return nil
}

func (b *responseBudget) reserve(size int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.acquire(size)
}

func (b *responseBudget) grow(old []byte, capacity int64) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.acquire(capacity); err != nil {
		return nil, err
	}
	next := make([]byte, len(old), capacity)
	copy(next, old)
	b.memory.Release(int64(cap(old)))
	b.held -= int64(cap(old))
	return next, nil
}

// AppendAudio bounds adapters that collect a binary stream for an HTTP caller.
func AppendAudio(ctx context.Context, body, chunk []byte, limit int64) ([]byte, error) {
	b, _ := ctx.Value(responseBudgetKey{}).(*responseBudget)
	if b != nil {
		limit = min(limit, b.output)
	}
	need := int64(len(body) + len(chunk))
	if need > limit {
		return nil, httpx.Fail(502, "INVALID_UPSTREAM_AUDIO", "upstream audio exceeds limit")
	}
	if b != nil && need > int64(cap(body)) {
		var err error
		body, err = b.grow(body, min(limit, max(need, 2*int64(cap(body)))))
		if err != nil {
			return nil, err
		}
	}
	return append(body, chunk...), nil
}

// AudioBuffer reserves the backing storage before native conversion writes to
// it. A caller can reuse the same allocation on the next streaming frame.
func AudioBuffer(ctx context.Context, old []byte, capacity, limit int64) ([]byte, error) {
	b, _ := ctx.Value(responseBudgetKey{}).(*responseBudget)
	if b != nil {
		limit = min(limit, b.output)
	}
	if capacity > limit {
		return nil, httpx.Fail(502, "INVALID_UPSTREAM_AUDIO", "converted audio exceeds limit")
	}
	if int64(cap(old)) >= capacity {
		return old[:0], nil
	}
	if b != nil {
		return b.grow(old[:0], capacity)
	}
	return make([]byte, 0, capacity), nil
}

func AccountResponse(ctx context.Context, body []byte) error {
	b, _ := ctx.Value(responseBudgetKey{}).(*responseBudget)
	if b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if extra := int64(cap(body)) - b.held; extra > 0 {
			return b.acquire(extra)
		}
	}
	return nil
}

func (b *responseBudget) read(reader io.Reader, size, limit int64) ([]byte, error) {
	// JSON vendor envelopes may be hex or base64 plus decoder copies.
	limit = min(limit, 2*b.output+4096)
	tooLarge := httpx.Fail(502, "INVALID_UPSTREAM_AUDIO", "upstream audio exceeds limit")
	if size > limit {
		return nil, tooLarge
	}
	buf, err := b.grow(nil, min(limit, max(1, size)))
	if err != nil {
		return nil, err
	}
	var extra [1]byte
	for {
		free := buf[len(buf):cap(buf)]
		if len(free) == 0 {
			n, err := io.ReadFull(reader, extra[:])
			if err == io.EOF {
				return buf, nil
			}
			if err != nil {
				return nil, err
			}
			if int64(len(buf)) == limit {
				return nil, tooLarge
			}
			buf, err = b.grow(buf, min(limit, max(4096, 2*int64(cap(buf)))))
			if err != nil {
				return nil, err
			}
			buf = append(buf, extra[:n]...)
			continue
		}
		// Keep each transport read bounded even when the caller reserves a large response.
		n, err := reader.Read(free[:min(len(free), 64<<10)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (t *Transport) append(e Exchange) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := os.OpenFile(t.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(e)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

type HTTPError struct {
	Status int
	After  time.Duration
}

func (e *HTTPError) Error() string             { return fmt.Sprintf("provider returned HTTP %d", e.Status) }
func (e *HTTPError) HTTPStatus() int           { return e.Status }
func (e *HTTPError) RetryDelay() time.Duration { return e.After }

func (e Exchange) HTTPError() *HTTPError { return &HTTPError{Status: e.Status, After: e.RetryAfter} }

func retryAfter(h http.Header) time.Duration {
	value := strings.TrimSpace(h.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(at))
	}
	return 0
}
func JSONRequest(ctx context.Context, endpoint, token string, payload any) (*http.Request, []byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	return req, data, nil
}
