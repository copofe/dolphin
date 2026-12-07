package upstream

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type PoolKey struct {
	DeploymentID, Endpoint, CredFingerprint, Op string
}

type ReleaseVerdict struct {
	Key                      PoolKey
	DeploymentAllowsReuse    bool
	DescriptorAllowsReuse    bool
	CleanFinished            bool
	CancelState              string
	TasksUsed, MaxReuseTasks int
}

// IdleSocket can attest to buffered transport bytes after the task reader
// stops. A socket without this check is never reused.
type IdleSocket interface {
	Socket
	UnreadBytes() (int, error)
}

type PooledSocket struct {
	socket    Socket
	key       PoolKey
	pool      *StreamPool
	tasksUsed int
	taskLimit int
	mu        sync.Mutex
	active    int
	released  bool
}

func (s *PooledSocket) Reused() bool { return s.tasksUsed > 1 }

func (s *PooledSocket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	if !s.begin() {
		return 0, nil, net.ErrClosed
	}
	defer s.end()
	return s.socket.Read(ctx)
}

func (s *PooledSocket) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	if !s.begin() {
		return net.ErrClosed
	}
	defer s.end()
	return s.socket.Write(ctx, typ, data)
}

func (s *PooledSocket) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return false
	}
	s.active++
	return true
}

func (s *PooledSocket) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active--
}

func (s *PooledSocket) detach() (owned bool, idle bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return false, false
	}
	s.released = true
	return true, s.active == 0
}

func (s *PooledSocket) CloseNow() error {
	if owned, _ := s.detach(); owned {
		return s.socket.CloseNow()
	}
	return nil
}

type idleStream struct {
	socket Socket
	tasks  int
	limit  int
	until  time.Time
}

type idleConn struct {
	conn  net.Conn
	until time.Time
}

const (
	streamIdleTTL = 10 * time.Second
	maxStreamIdle = 64
)

// StreamPool bounds detached TCP/TLS connections and application sessions
// independently. Closing the pool never interrupts a checked-out connection.
type StreamPool struct {
	mu      sync.Mutex
	raw     map[PoolKey][]idleConn
	streams map[PoolKey][]idleStream
	warming map[PoolKey]bool
	dialRaw func(context.Context, PoolKey) (net.Conn, error)
	closed  bool
}

func NewStreamPool(dial func(context.Context, PoolKey) (net.Conn, error)) *StreamPool {
	return &StreamPool{raw: make(map[PoolKey][]idleConn), streams: make(map[PoolKey][]idleStream),
		warming: make(map[PoolKey]bool), dialRaw: dial}
}

func (p *StreamPool) Acquire(ctx context.Context, key PoolKey, dial func(context.Context) (Socket, error)) (*PooledSocket, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, net.ErrClosed
		}
		entries := p.streams[key]
		if len(entries) == 0 {
			p.mu.Unlock()
			sock, err := dial(ctx)
			if err != nil {
				return nil, err
			}
			return &PooledSocket{socket: sock, key: key, pool: p, tasksUsed: 1}, nil
		}
		entry := entries[len(entries)-1]
		entries = entries[:len(entries)-1]
		if len(entries) == 0 {
			delete(p.streams, key)
		} else {
			p.streams[key] = entries
		}
		p.mu.Unlock()
		if time.Now().Before(entry.until) && cleanSocket(entry.socket) {
			return &PooledSocket{socket: entry.socket, key: key, pool: p, tasksUsed: entry.tasks + 1, taskLimit: entry.limit}, nil
		}
		_ = entry.socket.CloseNow()
	}
}

func cleanSocket(s Socket) bool {
	if idle, ok := s.(IdleSocket); ok {
		bytes, err := idle.UnreadBytes()
		return err == nil && bytes == 0
	}
	return false
}

func (p *StreamPool) Release(s *PooledSocket, v ReleaseVerdict) {
	if s == nil {
		return
	}
	owned, idle := s.detach()
	if !owned {
		return
	}
	tasks := max(s.tasksUsed, v.TasksUsed)
	limit := v.MaxReuseTasks
	if s.taskLimit != 0 {
		limit = min(limit, s.taskLimit)
	}
	if idle && s.pool == p && s.key == v.Key && v.DeploymentAllowsReuse && v.DescriptorAllowsReuse && v.CleanFinished &&
		(v.CancelState == "na" || v.CancelState == "confirmed") && tasks < limit && cleanSocket(s.socket) {
		p.mu.Lock()
		p.prune(time.Now())
		total := 0
		for _, idle := range p.streams {
			total += len(idle)
		}
		if !p.closed && total < maxStreamIdle {
			p.streams[s.key] = append(p.streams[s.key], idleStream{s.socket, tasks, limit, time.Now().Add(streamIdleTTL)})
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
	}
	_ = s.socket.CloseNow()
}

func (p *StreamPool) Warm(ctx context.Context, key PoolKey, targetIdle int) error {
	if p.dialRaw == nil || targetIdle < 1 {
		return nil
	}
	targetIdle = min(targetIdle, maxStreamIdle)
	p.mu.Lock()
	p.prune(time.Now())
	if p.closed {
		p.mu.Unlock()
		return net.ErrClosed
	}
	if p.warming[key] {
		p.mu.Unlock()
		return nil
	}
	p.warming[key] = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.warming, key)
		p.mu.Unlock()
	}()
	for ctx.Err() == nil {
		p.mu.Lock()
		total := 0
		for _, idle := range p.raw {
			total += len(idle)
		}
		enough := p.closed || len(p.raw[key]) >= targetIdle || total+len(p.warming) > maxStreamIdle
		p.mu.Unlock()
		if enough {
			return nil
		}
		conn, err := p.dialRaw(ctx, key)
		if err != nil {
			return err
		}
		p.mu.Lock()
		if p.closed || ctx.Err() != nil {
			p.mu.Unlock()
			_ = conn.Close()
			return errors.Join(ctx.Err(), net.ErrClosed)
		}
		p.raw[key] = append(p.raw[key], idleConn{conn, time.Now().Add(streamIdleTTL)})
		p.mu.Unlock()
	}
	return ctx.Err()
}

func (p *StreamPool) takeRaw(key PoolKey) net.Conn {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(time.Now())
	idle := p.raw[key]
	if len(idle) == 0 {
		return nil
	}
	conn := idle[len(idle)-1].conn
	if len(idle) == 1 {
		delete(p.raw, key)
	} else {
		p.raw[key] = idle[:len(idle)-1]
	}
	return conn
}

func (p *StreamPool) prune(now time.Time) {
	for key, idle := range p.raw {
		keep := idle[:0]
		for _, entry := range idle {
			if !now.Before(entry.until) {
				_ = entry.conn.Close()
			} else {
				keep = append(keep, entry)
			}
		}
		if len(keep) == 0 {
			delete(p.raw, key)
		} else {
			p.raw[key] = keep
		}
	}
	for key, idle := range p.streams {
		keep := idle[:0]
		for _, entry := range idle {
			if !now.Before(entry.until) {
				_ = entry.socket.CloseNow()
			} else {
				keep = append(keep, entry)
			}
		}
		if len(keep) == 0 {
			delete(p.streams, key)
		} else {
			p.streams[key] = keep
		}
	}
}

func (p *StreamPool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.prune(time.Now().Add(streamIdleTTL))
}
