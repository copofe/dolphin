package upstream

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

type streamDialKey struct{}
type warmAttemptKey struct{}

type streamTask struct {
	verdict ReleaseVerdict
	warmKey PoolKey
	pool    *StreamPool
	socket  *PooledSocket
}

// StreamTask carries the engine's deployment and credential identity to the
// dialer. The completion function runs after the session reader has stopped.
func StreamTask(ctx context.Context, verdict ReleaseVerdict) (context.Context, func(cleanFinished bool, cancelState string) bool) {
	task := &streamTask{verdict: verdict, warmKey: verdict.Key}
	return context.WithValue(ctx, streamDialKey{}, task), func(cleanFinished bool, cancelState string) bool {
		if task.socket == nil {
			return false
		}
		task.verdict.CleanFinished, task.verdict.CancelState = cleanFinished, cancelState
		task.pool.Release(task.socket, task.verdict)
		return true
	}
}

func dialTarget(endpoint string) (*url.URL, string, bool, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return nil, "", false, errors.New("invalid upstream stream endpoint")
	}
	secure := u.Scheme == "https" || u.Scheme == "wss"
	if !secure && u.Scheme != "http" && u.Scheme != "ws" {
		return nil, "", false, errors.New("unsupported upstream stream scheme")
	}
	if secure {
		u.Scheme = "https"
	} else {
		u.Scheme = "http"
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if secure {
			port = "443"
		}
	}
	return u, net.JoinHostPort(u.Hostname(), port), secure, nil
}

func (t *Transport) enableStreamPool(base *http.Transport) {
	ws := base.Clone()
	ws.ForceAttemptHTTP2 = false
	ws.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	if base.TLSClientConfig != nil {
		tlsConfig = base.TLSClientConfig.Clone()
		tlsConfig.NextProtos = []string{"http/1.1"}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsConfig}
	dial := func(ctx context.Context, network, address string, secure bool) (net.Conn, error) {
		if secure {
			return tlsDialer.DialContext(ctx, network, address)
		}
		return dialer.DialContext(ctx, network, address)
	}
	t.streamPool = NewStreamPool(func(ctx context.Context, key PoolKey) (net.Conn, error) {
		u, addr, secure, err := dialTarget(key.Endpoint)
		if err != nil {
			return nil, err
		}
		if ws.Proxy != nil {
			proxy, err := ws.Proxy(&http.Request{URL: u})
			if err != nil || proxy != nil {
				return nil, errProxyPrewarm
			}
		}
		return dial(ctx, "tcp", addr, secure)
	})
	fromPool := func(ctx context.Context, network, address string, secure bool) (net.Conn, error) {
		attempt, _ := ctx.Value(warmAttemptKey{}).(*atomic.Bool)
		if task, ok := ctx.Value(streamDialKey{}).(*streamTask); ok && attempt != nil {
			_, expected, expectedTLS, err := dialTarget(task.warmKey.Endpoint)
			if err == nil && expectedTLS == secure && strings.EqualFold(expected, address) {
				if conn := t.streamPool.takeRaw(task.warmKey); conn != nil {
					attempt.Store(true)
					return conn, nil
				}
			}
		}
		return dial(ctx, network, address, secure)
	}
	ws.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return fromPool(ctx, network, address, false)
	}
	ws.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return fromPool(ctx, network, address, true)
	}
	client := *t.client
	client.Transport = ws
	t.wsClient = &client
}

var errProxyPrewarm = errors.New("proxied upstream stream")

func (t *Transport) dialProduction(ctx context.Context, endpoint string, headers http.Header) (Socket, error) {
	if ctx.Value(streamDialKey{}) == nil {
		return dialSocket(ctx, t.wsClient, endpoint, headers)
	}
	var warmed atomic.Bool
	conn, err := dialSocket(context.WithValue(ctx, warmAttemptKey{}, &warmed), t.wsClient, endpoint, headers)
	if err != nil && warmed.Load() && ctx.Err() == nil {
		var network net.Error
		var status *HTTPError
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &network) ||
			errors.As(err, &status) && status.Status == http.StatusRequestTimeout {
			// Only an upgrade has been attempted. The adapter has sent no
			// application task yet, so a stale preheated socket is retryable.
			return dialSocket(ctx, t.wsClient, endpoint, headers)
		}
	}
	return conn, err
}

func (t *Transport) Warm(ctx context.Context, key PoolKey, target int) error {
	if t.streamPool == nil {
		return nil
	}
	err := t.streamPool.Warm(ctx, key, target)
	if errors.Is(err, errProxyPrewarm) {
		return nil
	}
	return err
}

func (t *Transport) Close() {
	if t.streamPool != nil {
		t.streamPool.Close()
		t.wsClient.CloseIdleConnections()
	}
	t.client.CloseIdleConnections()
}
