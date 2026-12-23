package runtime

import (
	"io"
	"maps"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/httpx"
)

type Concurrency struct {
	Active   map[string]int `json:"active"`
	Current  int            `json:"current"`
	Peak     int            `json:"peak"`
	Rejected int            `json:"rejected"`
}

func (s *Scheduler) Concurrency() Concurrency {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	return Concurrency{maps.Clone(s.active), s.current, s.peak, s.rejected}
}

func (s *Scheduler) resetDailyLocked(now time.Time) {
	day := now.Format("2006-01-02")
	if day != s.dailyDay {
		s.dailyDay = day
		s.dailyChar = map[string]int{}
		s.dailyMS = map[string]int{}
	}
}

// ReserveQuota admits one request. After success, defer ReleaseRequest and keep daily usage unless rolled back.
// Call ReleaseDailyQuota if the request fails before actually sending/producing output.
func (s *Scheduler) ReserveQuota(k *AuthKey, op string, chars, audioMS int) error {
	if k == nil {
		return nil
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	now := time.Now().UTC()
	s.resetDailyLocked(now)

	if err := s.checkDailyLocked(k, op, chars, audioMS); err != nil {
		return err
	}
	if err := s.acquireLocked(k.ID, k.MaxConcurrent, k.RPMLimit, now, false); err != nil {
		return err
	}
	if chars > 0 {
		s.dailyChar[k.ID] += chars
	}
	if audioMS > 0 {
		s.dailyMS[k.ID] += audioMS
	}
	return nil
}

// ReserveDailyQuota atomically verifies and reserves operation-scoped daily quota without burning RPM (used for mid-stream frames).
func (s *Scheduler) ReserveDailyQuota(k *AuthKey, op string, chars, audioMS int) error {
	if k == nil {
		return nil
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	s.resetDailyLocked(time.Now().UTC())
	if err := s.checkDailyLocked(k, op, chars, audioMS); err != nil {
		return err
	}
	if chars > 0 {
		s.dailyChar[k.ID] += chars
	}
	if audioMS > 0 {
		s.dailyMS[k.ID] += audioMS
	}
	return nil
}

// ReleaseDailyQuota refunds previously reserved chars/audioMS when an upstream call or stream frame fails before delivery.
func (s *Scheduler) ReleaseDailyQuota(keyID string, chars, audioMS int) {
	if keyID == "" || (chars <= 0 && audioMS <= 0) {
		return
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	s.resetDailyLocked(time.Now().UTC())
	if chars > 0 {
		s.dailyChar[keyID] = max(0, s.dailyChar[keyID]-chars)
	}
	if audioMS > 0 {
		s.dailyMS[keyID] = max(0, s.dailyMS[keyID]-audioMS)
	}
}

// CheckDailyQuota verifies operation-scoped daily quotas without burning RPM.
func (s *Scheduler) CheckDailyQuota(k *AuthKey, op string, chars, audioMS int) error {
	if k == nil {
		return nil
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	s.resetDailyLocked(time.Now().UTC())
	return s.checkDailyLocked(k, op, chars, audioMS)
}

func (s *Scheduler) checkDailyLocked(k *AuthKey, op string, chars, audioMS int) error {
	if (op == "tts" || chars > 0) && k.DailyCharLimit > 0 {
		if (chars == 0 && s.dailyChar[k.ID] >= k.DailyCharLimit) || (chars > 0 && s.dailyChar[k.ID]+chars > k.DailyCharLimit) {
			return httpx.Fail(429, "QUOTA_EXCEEDED", "API Key 今日 TTS 字符配额已耗尽")
		}
	}
	if (op == "asr" || audioMS > 0) && k.DailyAudioMSLimit > 0 {
		if (audioMS == 0 && s.dailyMS[k.ID] >= k.DailyAudioMSLimit) || (audioMS > 0 && s.dailyMS[k.ID]+audioMS > k.DailyAudioMSLimit) {
			return httpx.Fail(429, "QUOTA_EXCEEDED", "API Key 今日 ASR 时长配额已耗尽")
		}
	}
	return nil
}

func (s *Scheduler) AddUsageQuota(keyID string, chars, audioMS int) {
	if keyID == "" || (chars == 0 && audioMS == 0) {
		return
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	s.resetDailyLocked(time.Now().UTC())
	s.dailyChar[keyID] += chars
	s.dailyMS[keyID] += audioMS
}

func (s *Scheduler) acquireLocked(id string, limit, rpm int, now time.Time, upstreamKey bool) error {
	if limit > 0 && s.active[id] >= limit {
		if !upstreamKey {
			s.rejected++
		}
		return httpx.Fail(429, "CONCURRENCY_LIMITED", "并发已达上限")
	}
	if rpm > 0 {
		cutoff := now.Add(-time.Minute)
		times := s.rpmWindow[id]
		i := 0
		for i < len(times) && times[i].Before(cutoff) {
			i++
		}
		times = times[i:]
		if len(times) >= rpm {
			s.rpmWindow[id] = times
			return httpx.Fail(429, "RATE_LIMITED", "每分钟请求数已达上限")
		}
		s.rpmWindow[id] = append(times, now)
	}
	s.active[id]++
	if upstreamKey {
		s.current++
		s.peak = max(s.peak, s.current)
	}
	return nil
}

func (s *Scheduler) ReleaseRequest(key *AuthKey) {
	if key != nil {
		s.release(key.ID, false)
	}
}

func (s *Scheduler) release(id string, upstreamKey bool) {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	s.active[id]--
	if s.active[id] == 0 {
		delete(s.active, id)
	}
	if upstreamKey {
		s.current--
	}
}

// Streaming drivers return before the request ends. The caller owns Close.
type limitedReader struct {
	io.ReadCloser
	release func()
}

func (r *limitedReader) Close() error { defer r.release(); return r.ReadCloser.Close() }

type limitedStream struct {
	driver.StreamSession
	release func()
}

func (r *limitedStream) Close() error { defer r.release(); return r.StreamSession.Close() }
