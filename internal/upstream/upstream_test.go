package upstream

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTokenSingleflight(t *testing.T) {
	m := NewTokenManager()
	var calls atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 60; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			v, err := m.Get(context.Background(), "cred:v1", func(context.Context) (Token, error) {
				calls.Add(1)
				time.Sleep(10 * time.Millisecond)
				return Token{"ok", time.Now().Add(time.Hour)}, nil
			})
			if err != nil || v != "ok" {
				t.Error(v, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestBreakerHalfOpen(t *testing.T) {
	b := NewBreakers()
	now := time.Now()
	b.now = func() time.Time { return now }
	for i := 0; i < 12; i++ {
		f, ok := b.Begin("d")
		if !ok {
			t.Fatal("client error opened circuit")
		}
		f(Ignore)
	}
	for i := 0; i < 5; i++ {
		f, ok := b.Begin("d")
		if !ok {
			t.Fatal(i)
		}
		f(ServerFailure)
		f(ServerFailure) // idempotent once
	}
	if _, ok := b.Begin("d"); ok {
		t.Fatal("breaker remained closed")
	}
	now = now.Add(b.Cooldown)
	f, ok := b.Begin("d")
	if !ok {
		t.Fatal("no half-open probe")
	}
	if _, ok = b.Begin("d"); ok {
		t.Fatal("two probes")
	}
	f(Success)
	if _, ok = b.Begin("d"); !ok {
		t.Fatal("probe did not restore service")
	}
}

func TestBreakerFailedProbeStartsNewCooldown(t *testing.T) {
	b := NewBreakers()
	now := time.Now()
	b.now = func() time.Time { return now }
	for range b.Minimum {
		done, ok := b.Begin("d")
		if !ok {
			t.Fatal("opened before minimum failures")
		}
		done(ConnectFailure)
	}
	now = now.Add(b.Cooldown - time.Nanosecond)
	if _, ok := b.Begin("d"); ok {
		t.Fatal("admitted call before cooldown ended")
	}
	now = now.Add(time.Nanosecond)
	done, ok := b.Begin("d")
	if !ok {
		t.Fatal("missing exclusive half-open probe")
	}
	done(ServerFailure)
	if _, ok := b.Begin("d"); ok {
		t.Fatal("failed probe did not restart cooldown")
	}
	now = now.Add(b.Cooldown)
	done, ok = b.Begin("d")
	if !ok {
		t.Fatal("missing recovery probe")
	}
	done(Success)
	if _, ok := b.Begin("d"); !ok {
		t.Fatal("successful probe did not close breaker")
	}
}

func TestTransportDoAndRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/limit" {
			w.Header().Set("Retry-After", "7")
			w.Header().Set("X-Custom", "val")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "slow down")
			return
		}
		_, _ = io.WriteString(w, "ok-payload")
	}))
	defer srv.Close()

	tr := NewTransport()
	defer tr.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/limit", nil)
	if err != nil {
		t.Fatal(err)
	}
	ex, err := tr.Do(req, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if ex.Status != 429 || ex.RetryAfter != 7*time.Second || ex.Header.Get("X-Custom") != "val" {
		t.Fatalf("unexpected exchange: %+v", ex)
	}

	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/ok", nil)
	if _, err := tr.Do(req2, 4); err == nil {
		t.Fatal("expected size limit error")
	}
}

func TestTokenRefreshUsesStillValidTokenAndPrunesExpired(t *testing.T) {
	m := NewTokenManager()
	start := time.Now()
	var seconds atomic.Int64
	m.now = func() time.Time { return start.Add(time.Duration(seconds.Load()) * time.Second) }
	started, finished := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	first := func(context.Context) (Token, error) { return Token{"old", start.Add(100 * time.Second)}, nil }
	if v, err := m.Get(t.Context(), "key", first); err != nil || v != "old" {
		t.Fatal(v, err)
	}
	if _, err := m.Get(t.Context(), "stale", func(context.Context) (Token, error) {
		return Token{"stale-tok", start.Add(50 * time.Second)}, nil
	}); err != nil {
		t.Fatal(err)
	}
	seconds.Store(91)
	refresh := func(ctx context.Context) (Token, error) {
		close(started)
		<-release
		defer close(finished)
		return Token{"new", start.Add(200 * time.Second)}, nil
	}
	if v, err := m.Get(t.Context(), "key", refresh); err != nil || v != "old" {
		t.Fatal(v, err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("refresh never started")
	}
	close(release)
	<-finished
	seconds.Store(100)
	if v, err := m.Get(t.Context(), "key", refresh); err != nil || v != "new" {
		t.Fatal(v, err)
	}
	m.mu.Lock()
	_, hasStale := m.tokens["stale"]
	m.mu.Unlock()
	if hasStale {
		t.Fatal("expired token was not pruned")
	}
}
