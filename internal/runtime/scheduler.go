package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/httpx"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

type ExecutionMeta struct {
	ProviderID    string
	ModelPublicID string
	DriverID      string
	KeyID         string
	VoiceID       string
	TTFAMs        int
	IgnoredParams []string
}

type Scheduler struct {
	Manager    *Manager
	Breakers   *upstream.Breakers
	Transcoder *media.Transcoder

	mu       sync.Mutex
	cooldown map[string]time.Time // keyID -> cooldown until (429 backoff)
	ewmaMS   map[string]float64   // targetID -> EWMA TTFA ms
	rr       atomic.Uint64

	// Lightweight in-memory key rate limiter + daily quota tracker
	limitMu   sync.Mutex
	rpmWindow map[string][]time.Time
	dailyDay  string
	dailyChar map[string]int
	dailyMS   map[string]int
}

func NewScheduler(mgr *Manager) *Scheduler {
	return &Scheduler{
		Manager:   mgr,
		Breakers:  upstream.NewBreakers(),
		cooldown:  map[string]time.Time{},
		ewmaMS:    map[string]float64{},
		rpmWindow: map[string][]time.Time{},
		dailyDay:  time.Now().UTC().Format("2006-01-02"),
		dailyChar: map[string]int{},
		dailyMS:   map[string]int{},
	}
}

func (s *Scheduler) CheckQuota(k *AuthKey, chars int) error {
	if k == nil {
		return nil
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	if day != s.dailyDay {
		s.dailyDay = day
		s.dailyChar = map[string]int{}
		s.dailyMS = map[string]int{}
	}
	if k.RPMLimit > 0 {
		cutoff := now.Add(-time.Minute)
		times := s.rpmWindow[k.ID]
		i := 0
		for i < len(times) && times[i].Before(cutoff) {
			i++
		}
		times = times[i:]
		if len(times) >= k.RPMLimit {
			s.rpmWindow[k.ID] = times
			return httpx.Fail(429, "RATE_LIMITED", "API Key RPM 配额已达上限")
		}
		s.rpmWindow[k.ID] = append(times, now)
	}
	if k.DailyCharLimit > 0 && s.dailyChar[k.ID]+chars > k.DailyCharLimit {
		return httpx.Fail(429, "QUOTA_EXCEEDED", "API Key 今日 TTS 字符配额已耗尽")
	}
	if k.DailyAudioMSLimit > 0 && s.dailyMS[k.ID] >= k.DailyAudioMSLimit {
		return httpx.Fail(429, "QUOTA_EXCEEDED", "API Key 今日 ASR 时长配额已耗尽")
	}
	return nil
}

func (s *Scheduler) AddUsageQuota(keyID string, chars, audioMS int) {
	if keyID == "" || (chars == 0 && audioMS == 0) {
		return
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	day := time.Now().UTC().Format("2006-01-02")
	if day != s.dailyDay {
		s.dailyDay = day
		s.dailyChar = map[string]int{}
		s.dailyMS = map[string]int{}
	}
	s.dailyChar[keyID] += chars
	s.dailyMS[keyID] += audioMS
}

func (s *Scheduler) MarkKeyCooldown(id string, retryAfter time.Duration) {
	s.markCooldown(id, retryAfter)
}

func (s *Scheduler) OrderKeySlots(slots []KeySlot) []*KeySlot {
	return s.orderKeySlots(slots)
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

type ttsCandidate struct {
	model   *ResolvedModel
	voiceID string
	alias   bool
	ignore  bool
}

func (s *Scheduler) resolveTTSCandidates(snap *Snapshot, modelID, voiceID string) ([]ttsCandidate, error) {
	if rm, ok := snap.Models[modelID]; ok {
		if rm.Operation != "tts" {
			return nil, httpx.Invalid("模型 " + modelID + " 不是 TTS 语音合成模型")
		}
		return []ttsCandidate{{model: rm, voiceID: voiceID}}, nil
	}
	if alias, ok := snap.Aliases[modelID]; ok {
		if alias.Type != "tts" {
			return nil, httpx.Invalid("别名 " + modelID + " 不是 TTS 语音合成别名")
		}
		cands := make([]ttsCandidate, 0, len(alias.Targets))
		for _, t := range alias.Targets {
			v := t.VoiceID
			if v == "" {
				v = voiceID
			}
			cands = append(cands, ttsCandidate{
				model:   t.Model,
				voiceID: v,
				alias:   true,
				ignore:  alias.OnUnsupportedParam != "error",
			})
		}
		s.orderCandidates(cands, alias.Strategy)
		return cands, nil
	}
	return nil, httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelID)
}

func (s *Scheduler) resolveASRCandidates(snap *Snapshot, modelID string) ([]ttsCandidate, error) {
	if rm, ok := snap.Models[modelID]; ok {
		if rm.Operation != "asr" {
			return nil, httpx.Invalid("模型 " + modelID + " 不是 ASR 语音识别模型")
		}
		return []ttsCandidate{{model: rm}}, nil
	}
	if alias, ok := snap.Aliases[modelID]; ok {
		if alias.Type != "asr" {
			return nil, httpx.Invalid("别名 " + modelID + " 不是 ASR 语音识别别名")
		}
		cands := make([]ttsCandidate, 0, len(alias.Targets))
		for _, t := range alias.Targets {
			cands = append(cands, ttsCandidate{
				model:  t.Model,
				alias:  true,
				ignore: alias.OnUnsupportedParam != "error",
			})
		}
		s.orderCandidates(cands, alias.Strategy)
		return cands, nil
	}
	return nil, httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelID)
}

func (s *Scheduler) orderCandidates(cands []ttsCandidate, strategy string) {
	if len(cands) <= 1 {
		return
	}
	switch strategy {
	case "round_robin":
		shift := int(s.rr.Add(1) % uint64(len(cands)))
		if shift > 0 {
			rotated := append(append([]ttsCandidate{}, cands[shift:]...), cands[:shift]...)
			copy(cands, rotated)
		}
	case "lowest_ttfa":
		sort.SliceStable(cands, func(i, j int) bool {
			return s.latency(cands[i].model.PublicID) < s.latency(cands[j].model.PublicID)
		})
	}
}

func (s *Scheduler) orderKeySlots(slots []KeySlot) []*KeySlot {
	if len(slots) == 0 {
		return []*KeySlot{nil}
	}
	cp := make([]*KeySlot, len(slots))
	for i := range slots {
		slot := slots[i]
		cp[i] = &slot
	}
	offset := s.rr.Add(1)
	sort.SliceStable(cp, func(i, j int) bool {
		ci, cj := s.isCooling(cp[i].ID), s.isCooling(cp[j].ID)
		if ci != cj {
			return !ci
		}
		if cp[i].Priority != cp[j].Priority {
			return cp[i].Priority < cp[j].Priority
		}
		// Prefer lower EWMA latency, tie-broken with lightweight round-robin rotation.
		li, lj := s.latency(cp[i].ID), s.latency(cp[j].ID)
		if li != lj {
			return li < lj
		}
		return (uint64(i)+offset)%uint64(len(cp)) < (uint64(j)+offset)%uint64(len(cp))
	})
	return cp
}

// ExecuteTTS resolves model/alias + voice + params + multi-key failover and returns a live streaming audio reader.
func (s *Scheduler) ExecuteTTS(ctx context.Context, modelID string, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, ExecutionMeta, error) {
	snap := s.Manager.Current()
	cands, err := s.resolveTTSCandidates(snap, modelID, req.Voice)
	if err != nil {
		return nil, driver.AudioMeta{}, ExecutionMeta{}, err
	}

	var lastErr error
	for _, cand := range cands {
		rm := cand.model
		voiceID := cand.voiceID
		if voiceID == "" {
			voiceID = rm.DefaultVoice
		}
		var voiceSpec *driver.VoiceSpec
		if voiceID != "" {
			if rv, ok := rm.VoiceByID[voiceID]; ok {
				vs := rv.VoiceSpec
				voiceSpec = &vs
			} else if rm.VoicePolicy != "all" {
				if !cand.alias {
					return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("模型 %s 未启用音色 %q", rm.PublicID, voiceID))
				}
				continue
			}
		} else if len(rm.Voices) > 0 && rm.VoicePolicy != "all" {
			return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("模型 %s 尚未配置可用音色", rm.PublicID))
		}

		var conv *media.Conversion
		audioFmt, ok := driver.ResolveAudioFormat(rm.Spec, req.Audio)
		if !ok {
			if req.AllowTranscode && s.Transcoder != nil {
				native := nativeAudioFormats(rm.Spec.Audio)
				plan, perr := s.Transcoder.Plan(req.Audio, native, true)
				if perr == nil && plan != nil {
					conv = plan
					audioFmt = plan.Native
					ok = true
				}
			}
		}
		if !ok {
			if !cand.alias {
				return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("模型 %s 不支持请求的音频格式 %s，可选：%v", rm.PublicID, req.Audio.Format, rm.Spec.Audio.Formats))
			}
			continue
		}

		extra := driver.MergeExtra(rm.DefaultExtra, req.Extra, rm.DriverID, snap.KnownDrivers, cand.alias)
		speed := req.Speed
		instructions := req.Instructions
		var ignored []string
		if cand.alias && cand.ignore {
			if speed != nil {
				if _, ok := rm.Spec.Params["speed"]; !ok {
					speed = nil
					ignored = append(ignored, "speed")
				}
			}
			if instructions != "" {
				if _, ok := rm.Spec.Params["instructions"]; !ok {
					instructions = ""
					ignored = append(ignored, "instructions")
				}
			}
		}

		if err := driver.ValidateTTSParams(rm.PublicID, rm.Spec, voiceSpec, speed, instructions, extra); err != nil {
			var pe *driver.ParamError
			if errors.As(err, &pe) {
				return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Fail(422, "INVALID_PARAMETER", pe.Message)
			}
			return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Invalid(err.Error())
		}

		callReq := req
		callReq.Model = rm.ModelID
		callReq.Voice = voiceID
		callReq.Audio = audioFmt
		callReq.Speed = speed
		callReq.Instructions = instructions
		callReq.Extra = extra

		for _, slot := range s.orderKeySlots(rm.Keys) {
			keyID := rm.ProviderID
			if slot != nil {
				keyID = slot.ID
			}
			finish, allowed := s.Breakers.Begin(keyID)
			if !allowed && len(rm.Keys) > 1 {
				continue
			}
			if finish == nil {
				finish = func(upstream.Outcome) {}
			}

			start := time.Now()
			rc, meta, err := rm.Driver.Synthesize(ctx, rm.ConfigForKey(slot), callReq)
			elapsed := int(time.Since(start).Milliseconds())
			if err == nil {
				finish(upstream.Success)
				s.observeLatency(keyID, float64(max(1, elapsed)))
				s.observeLatency(rm.PublicID, float64(max(1, elapsed)))
				if conv != nil {
					trc, terr := wrapTranscodeReader(ctx, s.Transcoder, conv, rc)
					if terr != nil {
						_ = rc.Close()
						return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Fail(502, "TRANSCODE_FAILED", terr.Error())
					}
					rc = trc
					meta = driver.AudioMeta{Format: conv.Output, ContentType: driver.ContentTypeForFormat(conv.Output.Format)}
				}
				return rc, meta, ExecutionMeta{
					ProviderID:    rm.ProviderID,
					ModelPublicID: rm.PublicID,
					DriverID:      rm.DriverID,
					KeyID:         keyID,
					VoiceID:       voiceID,
					TTFAMs:        elapsed,
					IgnoredParams: ignored,
				}, nil
			}
			lastErr = err
			var ue *driver.UpstreamError
			if errors.As(err, &ue) {
				if ue.Status == 429 {
					s.markCooldown(keyID, ue.RetryAfter)
					finish(upstream.Ignore)
					continue
				}
				if ue.IsRetryable() {
					finish(upstream.ServerFailure)
					continue
				}
				finish(upstream.Ignore)
				if !cand.alias {
					return nil, driver.AudioMeta{}, ExecutionMeta{}, httpx.Fail(httpStatusFromUpstream(ue.Status), ue.Code, ue.Message)
				}
				break
			}
			finish(upstream.ConnectFailure)
		}
	}
	return nil, driver.AudioMeta{}, ExecutionMeta{}, wrapExecError(lastErr)
}

func (s *Scheduler) ExecuteASR(ctx context.Context, modelID string, req driver.ASRRequest, rawAudio []byte) (driver.Transcript, ExecutionMeta, error) {
	snap := s.Manager.Current()
	cands, err := s.resolveASRCandidates(snap, modelID)
	if err != nil {
		return driver.Transcript{}, ExecutionMeta{}, err
	}

	var lastErr error
	for _, cand := range cands {
		rm := cand.model
		if len(rm.Spec.Modes) > 0 && !slices.Contains(rm.Spec.Modes, "file") {
			if !cand.alias {
				return driver.Transcript{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("模型 %s 仅支持实时流式识别 (%v)，请使用 WebSocket /v1/audio/transcriptions/stream", rm.PublicID, rm.Spec.Modes))
			}
			continue
		}
		if rm.Spec.MaxAudioMS > 0 && req.AudioInfo.Duration.Milliseconds() > int64(rm.Spec.MaxAudioMS) {
			if !cand.alias {
				return driver.Transcript{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("音频时长超过 %s 上限 (%d ms)", rm.PublicID, rm.Spec.MaxAudioMS))
			}
			continue
		}
		extra := driver.MergeExtra(rm.DefaultExtra, req.Extra, rm.DriverID, snap.KnownDrivers, cand.alias)
		if err := driver.ValidateASRParams(rm.PublicID, rm.Spec, extra); err != nil {
			var pe *driver.ParamError
			if errors.As(err, &pe) {
				return driver.Transcript{}, ExecutionMeta{}, httpx.Fail(422, "INVALID_PARAMETER", pe.Message)
			}
			return driver.Transcript{}, ExecutionMeta{}, httpx.Invalid(err.Error())
		}

		for _, slot := range s.orderKeySlots(rm.Keys) {
			keyID := rm.ProviderID
			if slot != nil {
				keyID = slot.ID
			}
			finish, allowed := s.Breakers.Begin(keyID)
			if !allowed && len(rm.Keys) > 1 {
				continue
			}
			if finish == nil {
				finish = func(upstream.Outcome) {}
			}

			callReq := req
			callReq.Model = rm.ModelID
			callReq.Extra = extra
			callReq.Reader = newBytesReader(rawAudio)

			start := time.Now()
			tr, err := rm.Driver.Transcribe(ctx, rm.ConfigForKey(slot), callReq)
			elapsed := int(time.Since(start).Milliseconds())
			if err == nil {
				finish(upstream.Success)
				s.observeLatency(keyID, float64(max(1, elapsed)))
				s.observeLatency(rm.PublicID, float64(max(1, elapsed)))
				return tr, ExecutionMeta{
					ProviderID:    rm.ProviderID,
					ModelPublicID: rm.PublicID,
					DriverID:      rm.DriverID,
					KeyID:         keyID,
					TTFAMs:        elapsed,
				}, nil
			}
			lastErr = err
			var ue *driver.UpstreamError
			if errors.As(err, &ue) {
				if ue.Status == 429 {
					s.markCooldown(keyID, ue.RetryAfter)
					finish(upstream.Ignore)
					continue
				}
				if ue.IsRetryable() {
					finish(upstream.ServerFailure)
					continue
				}
				finish(upstream.Ignore)
				if !cand.alias {
					return driver.Transcript{}, ExecutionMeta{}, httpx.Fail(httpStatusFromUpstream(ue.Status), ue.Code, ue.Message)
				}
				break
			}
			finish(upstream.ConnectFailure)
		}
	}
	return driver.Transcript{}, ExecutionMeta{}, wrapExecError(lastErr)
}

func (s *Scheduler) OpenStream(ctx context.Context, modelID string, start driver.StreamStart) (driver.StreamSession, media.Format, ExecutionMeta, error) {
	snap := s.Manager.Current()
	var cands []ttsCandidate
	var err error
	if start.Operation == "tts" {
		cands, err = s.resolveTTSCandidates(snap, modelID, start.TTS.Voice)
	} else {
		cands, err = s.resolveASRCandidates(snap, modelID)
	}
	if err != nil {
		return nil, media.Format{}, ExecutionMeta{}, err
	}

	var lastErr error
	for _, cand := range cands {
		rm := cand.model
		if start.Mode != "" && len(rm.Spec.Modes) > 0 && !slices.Contains(rm.Spec.Modes, start.Mode) {
			if !cand.alias {
				return nil, media.Format{}, ExecutionMeta{}, fmt.Errorf("%w: 模型 %s 不支持流式模式 %s，可选：%v", driver.ErrUnsupported, rm.PublicID, start.Mode, rm.Spec.Modes)
			}
			continue
		}
		audioFmt, ok := driver.ResolveAudioFormat(rm.Spec, start.Audio)
		if !ok {
			if !cand.alias {
				return nil, media.Format{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("模型 %s 不支持音频格式 %s", rm.PublicID, start.Audio.Format))
			}
			continue
		}

		callStart := start
		callStart.Model = rm.ModelID
		callStart.Audio = audioFmt
		callStart.Extra = driver.MergeExtra(rm.DefaultExtra, start.Extra, rm.DriverID, snap.KnownDrivers, cand.alias)

		if start.Operation == "tts" {
			voiceID := cand.voiceID
			if voiceID == "" {
				voiceID = rm.DefaultVoice
			}
			var voiceSpec *driver.VoiceSpec
			if rv, ok := rm.VoiceByID[voiceID]; ok {
				vs := rv.VoiceSpec
				voiceSpec = &vs
			} else if rm.VoicePolicy != "all" {
				if !cand.alias {
					return nil, media.Format{}, ExecutionMeta{}, httpx.Invalid(fmt.Sprintf("模型 %s 未启用音色 %q", rm.PublicID, voiceID))
				}
				continue
			}
			extra := driver.MergeExtra(rm.DefaultExtra, start.TTS.Extra, rm.DriverID, snap.KnownDrivers, cand.alias)
			if err := driver.ValidateTTSParams(rm.PublicID, rm.Spec, voiceSpec, start.TTS.Speed, start.TTS.Instructions, extra); err != nil {
				return nil, media.Format{}, ExecutionMeta{}, httpx.Fail(422, "INVALID_PARAMETER", err.Error())
			}
			callStart.TTS.Model = rm.ModelID
			callStart.TTS.Voice = voiceID
			callStart.TTS.Audio = audioFmt
			callStart.TTS.Extra = extra
			callStart.Extra = extra
		} else {
			if err := driver.ValidateASRParams(rm.PublicID, rm.Spec, callStart.Extra); err != nil {
				return nil, media.Format{}, ExecutionMeta{}, httpx.Fail(422, "INVALID_PARAMETER", err.Error())
			}
		}

		for _, slot := range s.orderKeySlots(rm.Keys) {
			keyID := rm.ProviderID
			if slot != nil {
				keyID = slot.ID
			}
			sess, err := rm.Driver.OpenStream(ctx, rm.ConfigForKey(slot), callStart)
			if err == nil {
				return sess, audioFmt, ExecutionMeta{
					ProviderID:    rm.ProviderID,
					ModelPublicID: rm.PublicID,
					DriverID:      rm.DriverID,
					KeyID:         keyID,
					VoiceID:       callStart.TTS.Voice,
				}, nil
			}
			lastErr = err
			var ue *driver.UpstreamError
			if errors.As(err, &ue) && ue.Status == 429 {
				s.markCooldown(keyID, ue.RetryAfter)
			}
		}
	}
	if errors.Is(lastErr, driver.ErrUnsupported) {
		return nil, media.Format{}, ExecutionMeta{}, lastErr
	}
	return nil, media.Format{}, ExecutionMeta{}, wrapExecError(lastErr)
}

func nativeAudioFormats(spec driver.AudioSpec) []media.Format {
	fmts := spec.Formats
	if len(fmts) == 0 && spec.Default.Format != "" {
		fmts = []string{spec.Default.Format}
	}
	rates := spec.SampleRates
	if len(rates) == 0 {
		if spec.Default.SampleRate > 0 {
			rates = []int{spec.Default.SampleRate}
		} else {
			rates = []int{24000}
		}
	}
	chans := spec.Channels
	if len(chans) == 0 {
		if spec.Default.Channels > 0 {
			chans = []int{spec.Default.Channels}
		} else {
			chans = []int{1}
		}
	}
	out := make([]media.Format, 0, len(fmts)*len(rates)*len(chans))
	for _, f := range fmts {
		for _, r := range rates {
			for _, c := range chans {
				out = append(out, media.Format{Format: f, SampleRate: r, Channels: c})
			}
		}
	}
	return out
}

func wrapTranscodeReader(ctx context.Context, tr *media.Transcoder, conv *media.Conversion, src io.ReadCloser) (io.ReadCloser, error) {
	pipe, err := tr.OpenPipe(ctx, conv)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		defer src.Close()
		defer pipe.Close()
		buf := make([]byte, 16<<10)
		for {
			n, rerr := src.Read(buf)
			if n > 0 {
				out, werr := pipe.Write(buf[:n])
				if werr != nil {
					_ = pw.CloseWithError(werr)
					return
				}
				if len(out) > 0 {
					if _, perr := pw.Write(out); perr != nil {
						return
					}
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					tail, ferr := pipe.Finish()
					if ferr != nil {
						_ = pw.CloseWithError(ferr)
						return
					}
					if len(tail) > 0 {
						_, _ = pw.Write(tail)
					}
					_ = pw.Close()
					return
				}
				_ = pw.CloseWithError(rerr)
				return
			}
		}
	}()
	return pr, nil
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

func wrapExecError(err error) error {
	if err == nil {
		return httpx.Fail(503, "NO_AVAILABLE_UPSTREAM", "没有可用的上游密钥或模型通道")
	}
	var he *httpx.Error
	if errors.As(err, &he) {
		return he
	}
	if errors.Is(err, driver.ErrUnsupported) {
		return httpx.Fail(422, "UNSUPPORTED", "目标模型不支持当前操作或参数组合")
	}
	var ue *driver.UpstreamError
	if errors.As(err, &ue) {
		return httpx.Fail(httpStatusFromUpstream(ue.Status), ue.Code, ue.Message)
	}
	return httpx.Fail(502, "UPSTREAM_FAILED", err.Error())
}

type bytesSliceReader struct {
	data []byte
	pos  int
}

func newBytesReader(b []byte) io.Reader { return &bytesSliceReader{data: b} }

func (r *bytesSliceReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}
