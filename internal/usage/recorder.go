package usage

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"dolphin/internal/store"
)

type Recorder struct {
	db      *store.Store
	ch      chan store.UsageEvent
	cancel  context.CancelFunc
	closed  atomic.Bool
	dropped atomic.Int64
	wg      sync.WaitGroup
}

func NewRecorder(db *store.Store) *Recorder {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Recorder{
		db:     db,
		ch:     make(chan store.UsageEvent, 4096),
		cancel: cancel,
	}
	r.wg.Add(1)
	go r.loop(ctx)
	return r
}

func (r *Recorder) Record(e store.UsageEvent) {
	if r == nil || r.closed.Load() {
		return
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	select {
	case r.ch <- e:
	default:
		if n := r.dropped.Add(1); n == 1 || n%100 == 0 {
			slog.Warn("usage recorder queue full, dropping event", "dropped_total", n)
		}
	}
}

func (r *Recorder) Close() {
	if r == nil || !r.closed.CompareAndSwap(false, true) {
		return
	}
	r.cancel()
	r.wg.Wait()
}

func (r *Recorder) loop(ctx context.Context) {
	defer r.wg.Done()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()

	buf := make([]store.UsageEvent, 0, 128)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.db.RecordUsageBatch(fctx, buf); err != nil {
			slog.Warn("usage flush failed", "count", len(buf), "error", err)
			buf = buf[:0]
			return
		}
		lastUsed := map[string]time.Time{}
		for _, e := range buf {
			if e.APIKeyID != "" {
				if prev, ok := lastUsed[e.APIKeyID]; !ok || e.CreatedAt.After(prev) {
					lastUsed[e.APIKeyID] = e.CreatedAt
				}
			}
		}
		if len(lastUsed) > 0 {
			if err := r.db.TouchAPIKeys(fctx, lastUsed); err != nil {
				slog.Warn("usage api key touch failed", "count", len(lastUsed), "error", err)
			}
		}
		buf = buf[:0]
	}

	for {
		select {
		case e := <-r.ch:
			buf = append(buf, e)
			if len(buf) >= 128 {
				flush()
			}
		case <-tick.C:
			flush()
		case <-ctx.Done():
			for {
				select {
				case e := <-r.ch:
					buf = append(buf, e)
				default:
					flush()
					return
				}
			}
		}
	}
}
