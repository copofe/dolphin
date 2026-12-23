package runtime

import (
	"errors"
	"sort"
	"sync"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/upstream"
)

func (s *Scheduler) MarkKeyCooldown(id string, retryAfter time.Duration) {
	s.markCooldown(id, retryAfter)
}

// ObserveStreamError applies account cooldowns for mid-stream rate-limit or auth failures.
func (s *Scheduler) ObserveStreamError(accountID string, err error) {
	if accountID == "" || err == nil {
		return
	}
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) {
		return
	}
	switch ue.Status {
	case 429:
		s.markCooldown(accountID, ue.RetryAfter)
	case 401, 403:
		s.markCooldown(accountID, 60*time.Second)
	}
}

func (s *Scheduler) OrderAccountSlots(slots []AccountSlot) []*AccountSlot {
	return s.orderAccountSlots(slots)
}

func (s *Scheduler) markCooldown(id string, retryAfter time.Duration) {
	if retryAfter <= 0 {
		retryAfter = 15 * time.Second
	}
	s.mu.Lock()
	s.cooldown[id] = time.Now().Add(retryAfter)
	s.mu.Unlock()
}

func (s *Scheduler) isCooling(id string) bool {
	s.mu.Lock()
	until, ok := s.cooldown[id]
	s.mu.Unlock()
	return ok && time.Now().Before(until)
}

type AccountRuntimeStatus struct {
	Active              int     `json:"active"`
	Cooling             bool    `json:"cooling"`
	CooldownUntilMS     int64   `json:"cooldown_until_ms,omitempty"`
	CooldownRemainingMS int64   `json:"cooldown_remaining_ms,omitempty"`
	BreakerState        string  `json:"breaker_state"` // closed | open | half_open
	BreakerFailures     int     `json:"breaker_failures,omitempty"`
	EwmaTTFAMs          float64 `json:"ewma_ttfa_ms,omitempty"`
}

func (s *Scheduler) AccountStatus(id string) AccountRuntimeStatus {
	now := time.Now()
	s.mu.Lock()
	until, hasCooldown := s.cooldown[id]
	ewma := s.ewmaMS[id]
	s.mu.Unlock()

	s.limitMu.Lock()
	active := s.active[id]
	s.limitMu.Unlock()

	br := s.Breakers.Inspect(id)
	st := AccountRuntimeStatus{
		Active:          active,
		BreakerState:    br.State,
		BreakerFailures: br.Failures,
		EwmaTTFAMs:      ewma,
	}
	if hasCooldown && now.Before(until) {
		st.Cooling = true
		st.CooldownUntilMS = until.UnixMilli()
		st.CooldownRemainingMS = until.Sub(now).Milliseconds()
	} else if br.State == "open" && br.CooldownRemainingMS > 0 {
		st.Cooling = true
		st.CooldownUntilMS = now.Add(time.Duration(br.CooldownRemainingMS) * time.Millisecond).UnixMilli()
		st.CooldownRemainingMS = br.CooldownRemainingMS
	}
	return st
}

func (s *Scheduler) ClearAccountCooldown(id string) {
	s.mu.Lock()
	delete(s.cooldown, id)
	s.mu.Unlock()
	s.Breakers.Reset(id)
}

func (s *Scheduler) observeLatency(id string, ms float64) {
	if ms <= 0 {
		return
	}
	s.mu.Lock()
	prev, ok := s.ewmaMS[id]
	if !ok {
		s.ewmaMS[id] = ms
	} else {
		s.ewmaMS[id] = 0.7*prev + 0.3*ms
	}
	s.mu.Unlock()
}

func (s *Scheduler) latency(id string) float64 {
	s.mu.Lock()
	v, ok := s.ewmaMS[id]
	s.mu.Unlock()
	if !ok {
		return 250 // neutral initial estimate (ms)
	}
	return v
}

func filterSlotsForTarget(slots []AccountSlot, voiceSpec *driver.VoiceSpec, targetAccountID string) ([]AccountSlot, string) {
	required := ""
	if voiceSpec != nil && voiceSpec.AccountID != "" {
		required = voiceSpec.AccountID
	} else if targetAccountID != "" {
		required = targetAccountID
	}
	if required == "" {
		return slots, ""
	}
	filtered := make([]AccountSlot, 0, 1)
	for _, slot := range slots {
		if slot.ID == required {
			filtered = append(filtered, slot)
		}
	}
	return filtered, required
}

func (s *Scheduler) orderAccountSlots(slots []AccountSlot) []*AccountSlot {
	if len(slots) == 0 {
		return []*AccountSlot{nil}
	}
	cp := make([]*AccountSlot, 0, len(slots))
	offset := int((s.slotRR.Add(1) - 1) % uint64(len(slots)))
	for i := range slots {
		slot := slots[(i+offset)%len(slots)]
		if !s.isCooling(slot.ID) {
			cp = append(cp, &slot)
		}
	}
	if len(cp) < 2 {
		return cp
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	load := func(k *AccountSlot) float64 {
		if k.MaxConcurrent == 0 {
			return 0
		}
		return float64(s.active[k.ID]) / float64(k.MaxConcurrent)
	}
	sort.SliceStable(cp, func(i, j int) bool {
		if cp[i].Priority != cp[j].Priority {
			return cp[i].Priority < cp[j].Priority
		}
		if a, b := load(cp[i]), load(cp[j]); a != b {
			return a < b
		}
		return s.latency(cp[i].ID) < s.latency(cp[j].ID)
	})
	return cp
}

func (s *Scheduler) beginSlot(rm *ResolvedModel, slot *AccountSlot) (string, func(upstream.Outcome), error) {
	id, limit, rpm := rm.ProviderID, 0, 0
	if slot != nil {
		id, limit, rpm = slot.ID, slot.MaxConcurrent, slot.RPMLimit
	}
	finish, allowed := s.Breakers.Begin(id)
	if !allowed {
		return id, nil, nil
	}
	s.limitMu.Lock()
	err := s.acquireLocked(id, limit, rpm, time.Now(), true)
	s.limitMu.Unlock()
	if err != nil {
		finish(upstream.Ignore)
	}
	return id, finish, err
}

// handleSlotError classifies a driver invocation error for circuit breaking and key/candidate failover.
// Returns (directErr, retryNextKey): when directErr != nil, abort immediately; when retryNextKey is false, break key loop to next route target.
func (s *Scheduler) handleSlotError(err error, keyID string, isRoute bool, finish func(upstream.Outcome)) (error, bool) {
	var pe *driver.ParamError
	if errors.As(err, &pe) {
		finish(upstream.Ignore)
		if !isRoute {
			return httpx.Fail(422, "INVALID_PARAMETER", pe.Message), false
		}
		return nil, false
	}
	if errors.Is(err, driver.ErrBadConfig) {
		finish(upstream.Ignore)
		// Allow remaining slots in a mixed-auth key pool (e.g. token slot + api_key slot) to be tried.
		return nil, true
	}
	if errors.Is(err, driver.ErrUnsupported) {
		finish(upstream.Ignore)
		if !isRoute {
			return httpx.Fail(422, "UNSUPPORTED", err.Error()), false
		}
		return nil, false
	}
	var ue *driver.UpstreamError
	if errors.As(err, &ue) {
		if ue.Status == 429 {
			s.markCooldown(keyID, ue.RetryAfter)
			finish(upstream.Ignore)
			return nil, true
		}
		if ue.Status == 401 || ue.Status == 403 {
			// Revoked/invalid key in a multi-key pool: cool down and try next healthy key slot!
			s.markCooldown(keyID, 60*time.Second)
			finish(upstream.Ignore)
			return nil, true
		}
		if ue.IsRetryable() {
			finish(upstream.ServerFailure)
			return nil, true
		}
		finish(upstream.Ignore)
		if !isRoute {
			return httpx.Fail(httpStatusFromUpstream(ue.Status), ue.Code, ue.Message), false
		}
		return nil, false
	}
	finish(upstream.ConnectFailure)
	return nil, true
}

type slotCallOpts struct {
	isRoute             bool
	keepLease           bool // keep slot lease open on success; caller receives release func
	trackLatency        bool // record EWMA latency & RouteAttempt entries
	preserveUnsupported bool // return raw driver.ErrUnsupported on direct (!isRoute) failure
}

type slotOutcome[T any] struct {
	value     T
	keyID     string
	slot      *AccountSlot
	elapsedMS int
	release   func() // non-nil only when keepLease && succeeded
}

// runOnSlots executes fn across the ordered account slots for rm, handling circuit breaking,
// concurrency leasing, cooldowns, latency tracking, and attempt logging in one canonical loop.
func runOnSlots[T any](
	s *Scheduler,
	rm *ResolvedModel,
	slots []AccountSlot,
	opts slotCallOpts,
	attempts *[]RouteAttempt,
	fn func(slot *AccountSlot, cfg driver.ResolvedConfig) (T, error),
) (outcome slotOutcome[T], ok bool, directErr error, lastErr error) {
	tried := false
	for _, slot := range s.orderAccountSlots(slots) {
		keyID, finish, err := s.beginSlot(rm, slot)
		if err != nil {
			lastErr = err
			continue
		}
		if finish == nil {
			continue
		}
		tried = true

		start := time.Now()
		val, err := fn(slot, rm.ConfigForAccount(slot))
		elapsed := int(time.Since(start).Milliseconds())
		if err == nil {
			finish(upstream.Success)
			if opts.trackLatency {
				s.observeLatency(keyID, float64(max(1, elapsed)))
				s.observeLatency(rm.PublicID, float64(max(1, elapsed)))
			}
			var rel func()
			if opts.keepLease {
				rel = sync.OnceFunc(func() { s.release(keyID, true) })
			} else {
				s.release(keyID, true)
			}
			if attempts != nil {
				*attempts = append(*attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 200, TTFAMs: elapsed})
			}
			return slotOutcome[T]{
				value:     val,
				keyID:     keyID,
				slot:      slot,
				elapsedMS: elapsed,
				release:   rel,
			}, true, nil, nil
		}

		s.release(keyID, true)
		lastErr = err
		if attempts != nil {
			*attempts = append(*attempts, RouteAttempt{
				ProviderID: rm.ProviderID,
				Model:      rm.PublicID,
				Status:     attemptStatusFromErr(err),
				Error:      err.Error(),
				TTFAMs:     elapsed,
			})
		}
		if opts.preserveUnsupported && errors.Is(err, driver.ErrUnsupported) {
			finish(upstream.Ignore)
			if !opts.isRoute {
				return slotOutcome[T]{}, false, err, err
			}
			break
		}
		dErr, retryKey := s.handleSlotError(err, keyID, opts.isRoute, finish)
		if dErr != nil {
			return slotOutcome[T]{}, false, dErr, err
		}
		if !retryKey {
			break
		}
	}
	if !tried && lastErr != nil && attempts != nil {
		*attempts = append(*attempts, RouteAttempt{
			ProviderID: rm.ProviderID,
			Model:      rm.PublicID,
			Status:     attemptStatusFromErr(lastErr),
			Error:      lastErr.Error(),
		})
	}
	return slotOutcome[T]{}, false, nil, lastErr
}

func attemptStatusFromErr(err error) int {
	if err == nil {
		return 200
	}
	var he *httpx.Error
	if errors.As(err, &he) && he.Status > 0 {
		return he.Status
	}
	var ue *driver.UpstreamError
	if errors.As(err, &ue) && ue.Status > 0 {
		return ue.Status
	}
	var pe *driver.ParamError
	if errors.As(err, &pe) {
		return 422
	}
	if errors.Is(err, driver.ErrUnsupported) {
		return 422
	}
	return 502
}

func httpStatusFromUpstream(status int) int {
	switch status {
	case 400, 422:
		return 422
	case 401, 403:
		return 502
	case 429:
		return 429
	default:
		return 502
	}
}

func (s *Scheduler) wrapExecError(err error) error {
	if err == nil {
		return httpx.Fail(503, "NO_AVAILABLE_UPSTREAM", "没有可用的上游密钥或模型通道")
	}
	var he *httpx.Error
	if errors.As(err, &he) {
		if he.Code == "CONCURRENCY_LIMITED" {
			s.limitMu.Lock()
			s.rejected++
			s.limitMu.Unlock()
		}
		return he
	}
	var pe *driver.ParamError
	if errors.As(err, &pe) {
		return httpx.Fail(422, "INVALID_PARAMETER", pe.Message)
	}
	if errors.Is(err, driver.ErrBadConfig) {
		return httpx.Fail(503, "PROVIDER_MISCONFIGURED", err.Error())
	}
	if errors.Is(err, driver.ErrUnsupported) {
		return httpx.Fail(422, "UNSUPPORTED", "目标模型不支持当前操作或参数组合")
	}
	var ue *driver.UpstreamError
	if errors.As(err, &ue) {
		return httpx.Fail(httpStatusFromUpstream(ue.Status), ue.Code, ue.Message)
	}
	return httpx.Fail(502, "UPSTREAM_FAILED", driver.RedactURLError(err).Error())
}
