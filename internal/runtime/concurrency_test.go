package runtime

import (
	"sync"
	"sync/atomic"
	"testing"
	"dolphin/internal/httpx"
)

func TestConcurrentRequestLimit(t *testing.T) {
	s := NewScheduler(nil)
	k := &AuthKey{ID: "client", MaxConcurrent: 3, RPMLimit: 4}
	var wg sync.WaitGroup
	var admitted atomic.Int32
	for range 50 {
		wg.Go(func() {
			if err := s.ReserveQuota(k, "tts", 1, 0); err == nil {
				admitted.Add(1)
			} else if e, ok := err.(*httpx.Error); !ok || e.Status != 429 || e.Code != "CONCURRENCY_LIMITED" {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != 3 || s.Concurrency().Rejected != 47 {
		t.Fatal(s.Concurrency())
	}
	for range 3 {
		s.ReleaseRequest(k)
	}
	if err := s.ReserveQuota(k, "asr", 0, 0); err != nil {
		t.Fatal(err)
	}
	s.ReleaseRequest(k)
	if err := s.ReserveQuota(k, "tts", 1, 0); err == nil {
		t.Fatal("RPM exceeded")
	}
}

func TestSlotUtilization(t *testing.T) {
	s := NewScheduler(nil)
	s.active["a"] = 5
	s.active["b"] = 10
	slots := []AccountSlot{{ID: "a", MaxConcurrent: 10}, {ID: "b", MaxConcurrent: 50}, {ID: "c", Priority: 1}}
	if got := s.OrderAccountSlots(slots)[0].ID; got != "b" {
		t.Fatal(got)
	}
}
