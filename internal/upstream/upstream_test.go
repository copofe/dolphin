package upstream

import (
	"context"
	"errors"
	"golang.org/x/sync/semaphore"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"voice-gateway/internal/httpx"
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
		f(FirstAudioTimeout)
		f(ServerFailure)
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
	if !ok || b.States()["d"] != 2 {
		t.Fatal("missing exclusive half-open probe")
	}
	done(ServerFailure)
	if b.States()["d"] != 1 {
		t.Fatal("failed probe did not reopen")
	}
	if _, ok := b.Begin("d"); ok {
		t.Fatal("failed probe did not restart cooldown")
	}
	now = now.Add(b.Cooldown)
	done, ok = b.Begin("d")
	if !ok {
		t.Fatal("missing recovery probe")
	}
	done(Success)
	if b.States()["d"] != 0 {
		t.Fatal("successful probe did not close breaker")
	}
}
func TestTransportOffline(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private" {
			t.Fatal("missing vendor auth")
		}
		io.WriteString(w, "audio-fixture")
	}))
	defer s.Close()
	file := filepath.Join(t.TempDir(), "tts.cassette.jsonl")
	for _, mode := range []string{"record", "replay"} {
		if _, err := NewTransport("production", mode, file); err == nil {
			t.Fatal(mode)
		}
	}
	for _, mode := range []string{"record", "replay"} {
		tr, err := NewTransport("test", mode, file)
		if err != nil {
			t.Fatal(err)
		}
		req, _, _ := JSONRequest(context.Background(), s.URL+"?secret=private-url", "private", map[string]string{"input": "private-input"})
		out, err := tr.Do(req, "tts", "private-match", 100)
		if err != nil || string(out.Body) != "audio-fixture" {
			t.Fatal(mode, err)
		}
		s.Close()
	}
	raw, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatal("cassette leaked sensitive data", err)
	}
}

func TestEmptyTaskKeepsEmptyCassetteValues(t *testing.T) {
	socket := tapeSocket{}
	got := socket.normalized(1, []byte(`{"data":{"text":"","id":"","values":[""]},"event":"task_started"}`), false)
	if string(got) != `{"data":{"id":"","text":"","values":[""]},"event":"task_started"}` {
		t.Fatal(string(got))
	}
}

func TestResponseBudgetTracksActualBytes(t *testing.T) {
	memory := semaphore.NewWeighted(240)
	ctx := context.Background()
	var releases []func()
	for range 8 {
		run, release := BoundResponse(ctx, memory, 48)
		releases = append(releases, release)
		b := run.Value(responseBudgetKey{}).(*responseBudget)
		if _, err := b.read(strings.NewReader("1234567890"), 10, 48); err != nil {
			t.Fatal(err)
		}
	}
	for _, release := range releases {
		release()
	}
	if !memory.TryAcquire(240) {
		t.Fatal("leaked response memory")
	}
	run, release := BoundResponse(ctx, memory, 48)
	_, err := run.Value(responseBudgetKey{}).(*responseBudget).read(strings.NewReader("1"), 1, 48)
	var public *httpx.Error
	if !errors.As(err, &public) || public.Code != "MEDIA_BUSY" {
		t.Fatal(err)
	}
	release()
	memory.Release(240)
	run, release = BoundResponse(ctx, memory, 48)
	defer release()
	_, err = run.Value(responseBudgetKey{}).(*responseBudget).read(strings.NewReader(strings.Repeat("a", 49)), 49, 48)
	if !errors.As(err, &public) || public.Code != "INVALID_UPSTREAM_AUDIO" {
		t.Fatal(err)
	}
}

func TestTokenRefreshUsesStillValidToken(t *testing.T) {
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
}

func TestBackgroundTokenRefreshReleasesResponseBudget(t *testing.T) {
	t.Run("refresh after release", func(t *testing.T) { checkBackgroundTokenBudget(t, false) })
	t.Run("refresh overlaps release", func(t *testing.T) { checkBackgroundTokenBudget(t, true) })
}

func checkBackgroundTokenBudget(t *testing.T, overlap bool) {
	t.Helper()
	const capacity = 256 << 20
	const requests = 32
	memory := semaphore.NewWeighted(capacity)
	manager := NewTokenManager()
	base := time.Now()
	var seconds atomic.Int64
	manager.now = func() time.Time { return base.Add(time.Duration(seconds.Load()) * time.Second) }
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/speech" {
			w.Header().Set("Content-Type", "audio/pcm")
			w.Write(make([]byte, 320))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"access_token":"renewed"}`)
	}))
	defer peer.Close()
	transport, err := NewTransport("test", "production", "")
	if err != nil {
		t.Fatal(err)
	}
	defer transport.client.CloseIdleConnections()
	in := func(context.Context) (Token, error) { return Token{"original", base.Add(100 * time.Second)}, nil }
	for i := range requests {
		id := string(rune('a' + i))
		if _, err := manager.Get(t.Context(), id, in); err != nil {
			t.Fatal(err)
		}
	}
	seconds.Store(91)
	proceed := make(chan struct{})
	starts := make(chan struct{}, requests)
	results := make(chan error, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run, release := BoundResponse(t.Context(), memory, 48<<20)
			defer release()
			value, err := manager.Get(run, string(rune('a'+i)), func(ctx context.Context) (Token, error) {
				starts <- struct{}{}
				<-proceed
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, peer.URL, nil)
				if err == nil {
					var result Exchange
					result, err = transport.DoPrivate(req, "token", 4096)
					if err == nil && string(result.Body) != `{"access_token":"renewed"}` {
						err = errors.New("missing token response")
					}
				}
				results <- err
				return Token{"renewed", base.Add(200 * time.Second)}, err
			})
			if value != "original" || err != nil {
				t.Errorf("foreground token = %q, %v", value, err)
			}
			if overlap {
				<-proceed
				req, err := http.NewRequestWithContext(run, http.MethodGet, peer.URL+"/speech", nil)
				if err != nil {
					t.Error(err)
					return
				}
				audio, err := transport.DoPrivate(req, "speech", 48<<20)
				if err != nil || len(audio.Body) != 320 {
					t.Errorf("foreground speech returned %d bytes: %v", len(audio.Body), err)
				}
			}
		}()
	}
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	defer wg.Wait()
	gateOpen := false
	defer func() {
		if !gateOpen {
			close(proceed)
		}
	}()
	for range requests {
		select {
		case <-starts:
		case <-timeout.C:
			t.Fatal("background refreshes did not start")
		}
	}
	if !overlap {
		wg.Wait()
	}
	close(proceed)
	gateOpen = true
	for range requests {
		select {
		case err := <-results:
			if err != nil {
				t.Errorf("refresh: %v", err)
			}
		case <-timeout.C:
			t.Fatal("background refreshes did not complete")
		}
	}
	wg.Wait()
	if !memory.TryAcquire(capacity) {
		t.Fatal("background token refresh retained bytes after every foreground release")
	}
	memory.Release(capacity)
}
