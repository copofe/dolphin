package upstream

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type testIdleSocket struct{ unread, closed int }

func (*testIdleSocket) Read(context.Context) (websocket.MessageType, []byte, error) {
	return websocket.MessageBinary, nil, nil
}
func (*testIdleSocket) Write(context.Context, websocket.MessageType, []byte) error { return nil }
func (s *testIdleSocket) CloseNow() error                                          { s.closed++; return nil }
func (s *testIdleSocket) UnreadBytes() (int, error)                                { return s.unread, nil }

func TestStreamPoolPoisonsUnsafeReuse(t *testing.T) {
	key := PoolKey{DeploymentID: "d", Endpoint: "wss://fixture", CredFingerprint: "cred", Op: "tts"}
	clean := ReleaseVerdict{Key: key, DeploymentAllowsReuse: true, DescriptorAllowsReuse: true, CleanFinished: true, CancelState: "na", MaxReuseTasks: 3}
	for name, poison := range map[string]func(*ReleaseVerdict, *testIdleSocket){
		"deployment": func(v *ReleaseVerdict, _ *testIdleSocket) { v.DeploymentAllowsReuse = false },
		"descriptor": func(v *ReleaseVerdict, _ *testIdleSocket) { v.DescriptorAllowsReuse = false },
		"finish":     func(v *ReleaseVerdict, _ *testIdleSocket) { v.CleanFinished = false },
		"cancel":     func(v *ReleaseVerdict, _ *testIdleSocket) { v.CancelState = "unknown" },
		"unread":     func(_ *ReleaseVerdict, s *testIdleSocket) { s.unread = 1 },
		"limit":      func(v *ReleaseVerdict, _ *testIdleSocket) { v.TasksUsed = v.MaxReuseTasks },
		"key":        func(v *ReleaseVerdict, _ *testIdleSocket) { v.Key.CredFingerprint = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			pool := NewStreamPool(nil)
			defer pool.Close()
			sock := &testIdleSocket{}
			task, err := pool.Acquire(t.Context(), key, func(context.Context) (Socket, error) { return sock, nil })
			if err != nil {
				t.Fatal(err)
			}
			v := clean
			poison(&v, sock)
			pool.Release(task, v)
			if sock.closed != 1 {
				t.Fatal("unsafe socket remained open")
			}
		})
	}
	pool := NewStreamPool(nil)
	defer pool.Close()
	sock := &testIdleSocket{}
	acquire := func() *PooledSocket {
		t.Helper()
		task, err := pool.Acquire(t.Context(), key, func(context.Context) (Socket, error) { return sock, nil })
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	first := acquire()
	pool.Release(first, clean)
	if err := first.Write(t.Context(), websocket.MessageBinary, []byte("stale task")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("previous task still owns socket: %v", err)
	}
	second := acquire()
	if !second.Reused() || sock.closed != 0 {
		t.Fatal("clean socket was not reused")
	}
	pool.Release(second, clean)
	sock.unread = 1
	other := &testIdleSocket{}
	task, err := pool.Acquire(t.Context(), key, func(context.Context) (Socket, error) { return other, nil })
	if err != nil || task.Reused() || sock.closed != 1 {
		t.Fatalf("late bytes crossed a task boundary: %v", err)
	}
	_ = task.CloseNow()
}

func TestStreamPoolUsesPreheatedConnection(t *testing.T) {
	for _, tls := range []bool{false, true} {
		peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err == nil {
				defer conn.CloseNow()
				_ = conn.Write(r.Context(), websocket.MessageText, []byte("ready"))
			}
		}))
		var connections atomic.Int32
		peer.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				connections.Add(1)
			}
		}
		if tls {
			peer.StartTLS()
		} else {
			peer.Start()
		}
		tr, err := NewTransport("test", "production", "")
		if err != nil {
			t.Fatal(err)
		}
		if tls {
			tr.Close()
			tr.enableStreamPool(peer.Client().Transport.(*http.Transport))
		}
		key := PoolKey{DeploymentID: "test", Endpoint: peer.URL, Op: "tts"}
		if err := tr.Warm(t.Context(), key, 1); err != nil {
			t.Fatal(err)
		}
		ctx, _ := StreamTask(t.Context(), ReleaseVerdict{Key: key})
		socket, err := tr.Dial(ctx, peer.URL, nil, "test", "", "")
		if err != nil {
			t.Fatal(err)
		}
		_, data, err := socket.Read(ctx)
		socket.CloseNow()
		tr.Close()
		peer.Close()
		if err != nil || string(data) != "ready" || connections.Load() != 1 {
			t.Fatalf("TLS %t: connection count=%d, message=%q, error=%v", tls, connections.Load(), data, err)
		}
	}
}

type testTaskSocket struct{ Socket }

func (testTaskSocket) UnreadBytes() (int, error) { return 0, nil }

func TestTransportReusesAttestedSocket(t *testing.T) {
	var upgrades atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		upgrades.Add(1)
		for {
			typ, message, err := socket.Read(r.Context())
			if err != nil || socket.Write(r.Context(), typ, message) != nil {
				return
			}
		}
	}))
	defer peer.Close()
	tr, err := NewTransport("test", "production", "")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	key := PoolKey{DeploymentID: "test", Endpoint: peer.URL, CredFingerprint: "auth", Op: "tts"}
	v := ReleaseVerdict{Key: key, DeploymentAllowsReuse: true, DescriptorAllowsReuse: true, MaxReuseTasks: 2}
	attest := func(s Socket) IdleSocket { return testTaskSocket{s} }
	for _, message := range []string{"first", "second"} {
		task, finish := StreamTask(ctx, v)
		s, err := tr.DialReusable(task, peer.URL, nil, "test", "", "", attest)
		if err != nil {
			t.Fatal(err)
		}
		defer s.CloseNow()
		if err := s.Write(ctx, websocket.MessageText, []byte(message)); err != nil {
			t.Fatal(err)
		}
		if _, b, err := s.Read(ctx); err != nil || string(b) != message {
			t.Fatalf("read %q, error %v", b, err)
		}
		if !finish(true, "na") {
			t.Fatal("task was not attached to the pool")
		}
	}
	if n := upgrades.Load(); n != 1 {
		t.Fatalf("%d upgrades for two clean matching tasks", n)
	}
}
