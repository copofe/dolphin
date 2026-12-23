// Package upstream provides tuned outbound HTTP/WebSocket transport, token caching, and circuit breakers.
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dolphin/internal/telemetry"
)

type Exchange struct {
	Status      int
	ContentType string
	Header      http.Header
	Body        []byte
	RetryAfter  time.Duration
}

type Transport struct {
	pool         *http.Transport
	client       *http.Client
	streamClient *http.Client
}

func NewTransport() *Transport {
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
			if tcp, ok := conn.(*net.TCPConn); ok {
				if addr, ok := tcp.RemoteAddr().(*net.TCPAddr); ok && addr.IP.IsLoopback() {
					// Reduce Darwin loopback receive buffering to avoid ENOBUFS during concurrent audio transfers.
					if err := tcp.SetReadBuffer(128 << 10); err != nil {
						_ = tcp.Close()
						return nil, err
					}
				}
			}
			return conn, nil
		}
	}
	noRedirect := func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return &Transport{
		pool: pool,
		client: &http.Client{
			Transport:     pool,
			Timeout:       90 * time.Second,
			CheckRedirect: noRedirect,
		},
		streamClient: &http.Client{
			Transport:     pool,
			CheckRedirect: noRedirect,
		},
	}
}

func (t *Transport) Close() {
	if t != nil && t.pool != nil {
		t.pool.CloseIdleConnections()
	}
}

// Do executes req and reads up to limit bytes into memory.
func (t *Transport) Do(req *http.Request, limit int64) (Exchange, error) {
	telemetry.InjectUpstream(req.Context(), req.URL, req.Header)
	resp, err := t.client.Do(req)
	if err != nil {
		return Exchange{}, err
	}
	defer resp.Body.Close()

	readLimit := limit
	if resp.StatusCode/100 != 2 {
		readLimit = min(readLimit, 64<<10)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, readLimit+1))
	if err != nil {
		return Exchange{}, err
	}
	if int64(len(body)) > readLimit {
		if resp.StatusCode/100 != 2 {
			body = body[:readLimit]
		} else {
			return Exchange{}, errors.New("upstream response too large")
		}
	}
	return Exchange{
		Status:      resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Header:      resp.Header.Clone(),
		Body:        body,
		RetryAfter:  ParseRetryAfter(resp.Header),
	}, nil
}

// DoStream executes req without a fixed client total timeout and returns the live *http.Response.
// The caller controls lifetime via req.Context() and owns resp.Body.Close().
func (t *Transport) DoStream(req *http.Request) (*http.Response, error) {
	telemetry.InjectUpstream(req.Context(), req.URL, req.Header)
	return t.streamClient.Do(req)
}

type HTTPError struct {
	Status int
	After  time.Duration
}

func (e *HTTPError) Error() string { return fmt.Sprintf("provider returned HTTP %d", e.Status) }

// ParseRetryAfter parses an HTTP Retry-After header in delta-seconds or HTTP-date format.
func ParseRetryAfter(h http.Header) time.Duration {
	if h == nil {
		return 0
	}
	value := strings.TrimSpace(h.Get("Retry-After"))
	if value == "" {
		return 0
	}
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
