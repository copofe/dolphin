package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/media"
	"dolphin/internal/store"
	"dolphin/internal/upstream"
)

type Scheduler struct {
	Manager    *Manager
	Breakers   *upstream.Breakers
	Transcoder *media.Transcoder

	mu        sync.Mutex
	cooldown  map[string]time.Time      // keyID -> cooldown until (429/auth backoff)
	ewmaMS    map[string]float64        // targetID -> EWMA TTFA ms
	routeSWRR map[string]map[string]int // routeID -> targetKey -> smooth weighted RR current weight
	slotRR    atomic.Uint64             // per-provider key slot round-robin cursor

	// Lightweight in-memory key rate limiter + daily quota tracker
	limitMu                 sync.Mutex
	active                  map[string]int
	current, peak, rejected int
	rpmWindow               map[string][]time.Time
	dailyDay                string
	dailyChar               map[string]int
	dailyMS                 map[string]int
}

func NewScheduler(mgr *Manager) *Scheduler {
	return &Scheduler{
		Manager:   mgr,
		Breakers:  upstream.NewBreakers(),
		cooldown:  map[string]time.Time{},
		ewmaMS:    map[string]float64{},
		routeSWRR: map[string]map[string]int{},
		active:    map[string]int{},
		rpmWindow: map[string][]time.Time{},
		dailyDay:  time.Now().UTC().Format("2006-01-02"),
		dailyChar: map[string]int{},
		dailyMS:   map[string]int{},
	}
}

func resolveTTSVoice(rm *ResolvedModel, requestedVoice string) (string, *driver.VoiceSpec, error) {
	voiceID := requestedVoice
	if voiceID == "" {
		voiceID = rm.DefaultVoice
	}
	if voiceID != "" {
		if rv, ok := rm.VoiceByID[voiceID]; ok {
			if rv.Status == "training" {
				return "", nil, httpx.Fail(422, "VOICE_TRAINING", fmt.Sprintf("音色 %q 正在训练中，请稍候刷新状态后再试", voiceID))
			}
			vs := rv.VoiceSpec
			return voiceID, &vs, nil
		}
		if rm.VoicePolicy != "all" {
			return "", nil, httpx.Invalid(fmt.Sprintf("模型 %s 未启用音色 %q", rm.PublicID, voiceID))
		}
		return voiceID, nil, nil
	}
	if len(rm.Voices) > 0 && rm.VoicePolicy != "all" {
		return "", nil, httpx.Invalid(fmt.Sprintf("模型 %s 尚未配置可用音色", rm.PublicID))
	}
	return "", nil, nil
}

func asParamHTTPXError(err error) error {
	var pe *driver.ParamError
	if errors.As(err, &pe) {
		return httpx.Fail(422, "INVALID_PARAMETER", pe.Message)
	}
	return httpx.Invalid(err.Error())
}

// ExecuteTTS resolves model/route + mode + voice + audio + params + multi-key failover and returns an audio reader.
func (s *Scheduler) ExecuteTTS(ctx context.Context, modelID string, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, ExecutionMeta, error) {
	snap := s.Manager.Current()
	mode := req.Mode
	if mode == "" {
		mode = "sync"
	}
	rctx := RouteContextFrom(ctx)
	rctx.Mode = mode
	if rctx.Language == "" {
		rctx.Language = strings.TrimSpace(req.Language)
	}
	if rctx.Chars == 0 {
		rctx.Chars = utf8.RuneCountInString(req.Input)
	}
	cands, err := s.resolveCandidates(snap, "tts", modelID, req.Voice, rctx)
	if err != nil {
		return nil, driver.AudioMeta{}, ExecutionMeta{}, err
	}

	var routeID, matchedRule string
	if len(cands) > 0 && cands[0].route {
		routeID = cands[0].routeID
		matchedRule = cands[0].matchedRule
	}
	attempts := make([]RouteAttempt, 0, len(cands))
	var lastErr error
	for _, cand := range cands {
		rm := cand.model
		if len(rm.Spec.Modes) > 0 && !slices.Contains(rm.Spec.Modes, mode) {
			err := httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 不支持合成模式 %q，可选：%v", rm.PublicID, mode, rm.Spec.Modes))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
			if !cand.route {
				return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		voiceID, voiceSpec, err := resolveTTSVoice(rm, cand.voiceID)
		if err != nil {
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: attemptStatusFromErr(err), Error: err.Error()})
			if !cand.route {
				return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		var conv *media.Conversion
		audioFmt, fmtErr := driver.ResolveAudioFormatForMode(rm.Spec, mode, req.Audio)
		if fmtErr != nil && req.AllowTranscode && s.Transcoder != nil {
			native := driver.NativeAudioFormats(rm.Spec.Audio, mode)
			if plan, perr := s.Transcoder.Plan(req.Audio, native, true); perr == nil && plan != nil {
				conv = plan
				audioFmt = plan.Native
				fmtErr = nil
			}
		}
		if fmtErr != nil {
			err := httpx.Fail(422, "INVALID_PARAMETER", fmtErr.Error())
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
			if !cand.route {
				return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		callReq := req
		callReq.Model = rm.ModelID
		callReq.Mode = mode
		callReq.Voice = voiceID
		callReq.Audio = audioFmt
		callReq.Extra = driver.ScopeExtra(req.Extra, rm.DriverID, snap.KnownDrivers, cand.route)

		var ignored []string
		if cand.route && cand.ignore {
			ignored = driver.StripUnsupportedTTSParams(rm.Spec, voiceSpec, &callReq)
		}
		if err := driver.ValidateTTSParams(rm.PublicID, rm.Spec, voiceSpec, callReq); err != nil {
			herr := asParamHTTPXError(err)
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: attemptStatusFromErr(herr), Error: herr.Error()})
			if !cand.route {
				return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, herr
			}
			lastErr = herr
			continue
		}

		slots, reqAcct := filterSlotsForTarget(rm.Accounts, voiceSpec, cand.accountID)
		if reqAcct != "" && len(slots) == 0 {
			err := httpx.Fail(503, "ACCOUNT_UNAVAILABLE", fmt.Sprintf("绑定的账号 %q 不可用或未启用", reqAcct))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 503, Error: err.Error()})
			if !cand.route {
				return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		type ttsResult struct {
			rc   io.ReadCloser
			meta driver.AudioMeta
		}
		outcome, ok, directErr, slotErr := runOnSlots(s, rm, slots, slotCallOpts{
			isRoute:      cand.route,
			keepLease:    true,
			trackLatency: true,
		}, &attempts, func(_ *AccountSlot, cfg driver.ResolvedConfig) (ttsResult, error) {
			rc, meta, err := rm.Driver.Synthesize(ctx, cfg, callReq)
			return ttsResult{rc: rc, meta: meta}, err
		})
		if ok {
			rc, meta := outcome.value.rc, outcome.value.meta
			if conv != nil && s.Transcoder != nil {
				trc, terr := wrapTranscodeReader(ctx, s.Transcoder, conv, rc)
				if terr != nil {
					_ = rc.Close()
					outcome.release()
					return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, httpx.Fail(500, "TRANSCODE_FAILED", terr.Error())
				}
				rc = trc
				meta = driver.AudioMeta{Format: conv.Output, ContentType: driver.ContentTypeForFormat(conv.Output.Format)}
			}
			return &limitedReader{rc, outcome.release}, meta, ExecutionMeta{
				ProviderID:    rm.ProviderID,
				ModelPublicID: rm.PublicID,
				DriverID:      rm.DriverID,
				AccountID:     outcome.keyID,
				VoiceID:       voiceID,
				RouteID:       routeID,
				MatchedRule:   matchedRule,
				Attempts:      attempts,
				TTFAMs:        outcome.elapsedMS,
				IgnoredParams: ignored,
			}, nil
		}
		if directErr != nil {
			return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, directErr
		}
		if slotErr != nil {
			lastErr = slotErr
		}
	}
	return nil, driver.AudioMeta{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, s.wrapExecError(lastErr)
}

func (s *Scheduler) ExecuteASR(ctx context.Context, modelID string, req driver.ASRRequest, rawAudio []byte) (driver.Transcript, ExecutionMeta, error) {
	snap := s.Manager.Current()
	rctx := RouteContextFrom(ctx)
	rctx.Mode = "file"
	if rctx.Language == "" {
		rctx.Language = strings.TrimSpace(req.Language)
	}
	rctx.Diarize = req.Diarize
	ts := strings.TrimSpace(req.Timestamps)
	rctx.Timestamps = ts != "" && !strings.EqualFold(ts, "none")
	cands, err := s.resolveCandidates(snap, "asr", modelID, "", rctx)
	if err != nil {
		return driver.Transcript{}, ExecutionMeta{}, err
	}

	var routeID, matchedRule string
	if len(cands) > 0 && cands[0].route {
		routeID = cands[0].routeID
		matchedRule = cands[0].matchedRule
	}
	attempts := make([]RouteAttempt, 0, len(cands))
	var lastErr error
	for _, cand := range cands {
		rm := cand.model
		if len(rm.Spec.Modes) > 0 && !slices.Contains(rm.Spec.Modes, "file") {
			err := httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 仅支持实时流式识别 (%v)，请使用 WebSocket /v1/audio/transcriptions/stream", rm.PublicID, rm.Spec.Modes))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
			if !cand.route {
				return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}
		if rm.Spec.MaxAudioMS > 0 && req.AudioInfo.Duration.Milliseconds() > int64(rm.Spec.MaxAudioMS) {
			err := httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("音频时长超过 %s 上限 (%d ms)", rm.PublicID, rm.Spec.MaxAudioMS))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
			if !cand.route {
				return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}
		if inFmt := strings.ToLower(strings.TrimSpace(req.AudioInfo.Format.Format)); inFmt != "" {
			allowedIn := rm.Spec.InputFormats
			if len(allowedIn) == 0 {
				allowedIn = rm.Spec.Audio.Formats
			}
			if len(allowedIn) > 0 && !asrFormatMatches(allowedIn, inFmt) {
				err := httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("模型 %s 不支持输入音频格式 %q，可选：%s", rm.PublicID, inFmt, strings.Join(allowedIn, ", ")))
				attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
				if !cand.route {
					return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
				}
				lastErr = err
				continue
			}
		}

		callReq := req
		callReq.Model = rm.ModelID
		callReq.Extra = driver.ScopeExtra(req.Extra, rm.DriverID, snap.KnownDrivers, cand.route)
		var ignored []string
		if cand.route && cand.ignore {
			ignored = driver.StripUnsupportedASRParams(rm.Spec, &callReq)
		}
		if err := driver.ValidateASRParams(rm.PublicID, rm.Spec, callReq); err != nil {
			herr := asParamHTTPXError(err)
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: attemptStatusFromErr(herr), Error: herr.Error()})
			if !cand.route {
				return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, herr
			}
			lastErr = herr
			continue
		}

		slots, reqAcct := filterSlotsForTarget(rm.Accounts, nil, cand.accountID)
		if reqAcct != "" && len(slots) == 0 {
			err := httpx.Fail(503, "ACCOUNT_UNAVAILABLE", fmt.Sprintf("绑定的账号 %q 不可用或未启用", reqAcct))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 503, Error: err.Error()})
			if !cand.route {
				return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		outcome, ok, directErr, slotErr := runOnSlots(s, rm, slots, slotCallOpts{
			isRoute:      cand.route,
			trackLatency: true,
		}, &attempts, func(_ *AccountSlot, cfg driver.ResolvedConfig) (driver.Transcript, error) {
			attemptReq := callReq
			attemptReq.Reader = bytes.NewReader(rawAudio)
			return rm.Driver.Transcribe(ctx, cfg, attemptReq)
		})
		if ok {
			return outcome.value, ExecutionMeta{
				ProviderID:    rm.ProviderID,
				ModelPublicID: rm.PublicID,
				DriverID:      rm.DriverID,
				AccountID:     outcome.keyID,
				RouteID:       routeID,
				MatchedRule:   matchedRule,
				Attempts:      attempts,
				TTFAMs:        outcome.elapsedMS,
				IgnoredParams: ignored,
			}, nil
		}
		if directErr != nil {
			return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, directErr
		}
		if slotErr != nil {
			lastErr = slotErr
		}
	}
	return driver.Transcript{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, s.wrapExecError(lastErr)
}

func (s *Scheduler) OpenStream(ctx context.Context, modelID string, start driver.StreamStart) (driver.StreamSession, media.Format, ExecutionMeta, error) {
	snap := s.Manager.Current()
	rctx := RouteContextFrom(ctx)
	rctx.Mode = start.Mode
	if rctx.Language == "" {
		rctx.Language = strings.TrimSpace(start.Language)
		if rctx.Language == "" && start.Operation == "tts" {
			rctx.Language = strings.TrimSpace(start.TTS.Language)
		}
	}
	if start.Operation == "tts" && rctx.Chars == 0 {
		rctx.Chars = utf8.RuneCountInString(start.TTS.Input)
	}
	reqVoice := ""
	if start.Operation == "tts" {
		reqVoice = start.TTS.Voice
	}
	cands, err := s.resolveCandidates(snap, start.Operation, modelID, reqVoice, rctx)
	if err != nil {
		return nil, media.Format{}, ExecutionMeta{}, err
	}

	var routeID, matchedRule string
	if len(cands) > 0 && cands[0].route {
		routeID = cands[0].routeID
		matchedRule = cands[0].matchedRule
	}
	attempts := make([]RouteAttempt, 0, len(cands))
	var lastErr error
	for _, cand := range cands {
		rm := cand.model
		if start.Mode != "" && len(rm.Spec.Modes) > 0 && !slices.Contains(rm.Spec.Modes, start.Mode) {
			err := httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 不支持流式模式 %q，可选：%v", rm.PublicID, start.Mode, rm.Spec.Modes))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
			if !cand.route {
				return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}
		audioFmt, fmtErr := driver.ResolveAudioFormatForMode(rm.Spec, start.Mode, start.Audio)
		if fmtErr != nil {
			err := httpx.Fail(422, "INVALID_PARAMETER", fmtErr.Error())
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: err.Error()})
			if !cand.route {
				return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		callStart := start
		callStart.Model = rm.ModelID
		callStart.Audio = audioFmt
		var ignored []string
		var voiceSpec *driver.VoiceSpec

		if start.Operation == "tts" {
			voiceID, vs, err := resolveTTSVoice(rm, cand.voiceID)
			if err != nil {
				attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: attemptStatusFromErr(err), Error: err.Error()})
				if !cand.route {
					return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
				}
				lastErr = err
				continue
			}
			voiceSpec = vs

			rawExtra := start.TTS.Extra
			if len(rawExtra) == 0 {
				rawExtra = start.Extra
			}
			scopedExtra := driver.ScopeExtra(rawExtra, rm.DriverID, snap.KnownDrivers, cand.route)
			ttsReq := start.TTS
			ttsReq.Model = rm.ModelID
			ttsReq.Mode = start.Mode
			ttsReq.Voice = voiceID
			ttsReq.Audio = audioFmt
			ttsReq.Extra = scopedExtra
			if cand.route && cand.ignore {
				ignored = driver.StripUnsupportedTTSParams(rm.Spec, voiceSpec, &ttsReq)
			}
			if err := driver.ValidateTTSParams(rm.PublicID, rm.Spec, voiceSpec, ttsReq); err != nil {
				herr := httpx.Fail(422, "INVALID_PARAMETER", err.Error())
				attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: herr.Error()})
				if !cand.route {
					return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, herr
				}
				lastErr = herr
				continue
			}
			callStart.TTS = ttsReq
			callStart.Language = ttsReq.Language
			callStart.Extra = scopedExtra
		} else {
			scopedExtra := driver.ScopeExtra(start.Extra, rm.DriverID, snap.KnownDrivers, cand.route)
			asrReq := driver.ASRRequest{
				Model:    rm.ModelID,
				Language: start.Language,
				Extra:    scopedExtra,
			}
			if cand.route && cand.ignore {
				ignored = driver.StripUnsupportedASRParams(rm.Spec, &asrReq)
			}
			if err := driver.ValidateASRParams(rm.PublicID, rm.Spec, asrReq); err != nil {
				herr := httpx.Fail(422, "INVALID_PARAMETER", err.Error())
				attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 422, Error: herr.Error()})
				if !cand.route {
					return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, herr
				}
				lastErr = herr
				continue
			}
			callStart.Language = asrReq.Language
			callStart.Extra = scopedExtra
		}

		slots, reqAcct := filterSlotsForTarget(rm.Accounts, voiceSpec, cand.accountID)
		if reqAcct != "" && len(slots) == 0 {
			err := httpx.Fail(503, "ACCOUNT_UNAVAILABLE", fmt.Sprintf("绑定的账号 %q 不可用或未启用", reqAcct))
			attempts = append(attempts, RouteAttempt{ProviderID: rm.ProviderID, Model: rm.PublicID, Status: 503, Error: err.Error()})
			if !cand.route {
				return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, err
			}
			lastErr = err
			continue
		}

		type streamResult struct {
			sess  driver.StreamSession
			audio media.Format
		}
		outcome, ok, directErr, slotErr := runOnSlots(s, rm, slots, slotCallOpts{
			isRoute:             cand.route,
			keepLease:           true,
			trackLatency:        true,
			preserveUnsupported: true,
		}, &attempts, func(_ *AccountSlot, cfg driver.ResolvedConfig) (streamResult, error) {
			sess, err := rm.Driver.OpenStream(ctx, cfg, callStart)
			resolvedAudio := audioFmt
			// If driver has no native WS for single-shot TTS "stream" (e.g. OpenAI/MiMo HTTP SSE)
			// and this model declares "stream", bridge via real HTTP streaming on THIS candidate before failing over!
			if err != nil && errors.Is(err, driver.ErrUnsupported) && start.Operation == "tts" && start.Mode == "stream" && callStart.TTS.Input != "" && (len(rm.Spec.Modes) == 0 || slices.Contains(rm.Spec.Modes, "stream")) {
				rc, am, synErr := rm.Driver.Synthesize(ctx, cfg, callStart.TTS)
				if synErr == nil {
					sess = &readCloserStream{rc: rc}
					resolvedAudio = am.Format
					err = nil
				} else {
					err = synErr
				}
			}
			return streamResult{sess: sess, audio: resolvedAudio}, err
		})
		if ok {
			maxRT := rm.Spec.MaxRealtimeAudioMS
			if maxRT == 0 && !slices.Contains(rm.Spec.Modes, "file") {
				maxRT = rm.Spec.MaxAudioMS
			}
			return &limitedStream{outcome.value.sess, outcome.release}, outcome.value.audio, ExecutionMeta{
				ProviderID:    rm.ProviderID,
				ModelPublicID: rm.PublicID,
				DriverID:      rm.DriverID,
				AccountID:     outcome.keyID,
				VoiceID:       callStart.TTS.Voice,
				RouteID:       routeID,
				MatchedRule:   matchedRule,
				Attempts:      attempts,
				TTFAMs:        outcome.elapsedMS,
				MaxAudioMS:    maxRT,
				IgnoredParams: ignored,
			}, nil
		}
		if directErr != nil {
			return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, directErr
		}
		if slotErr != nil {
			lastErr = slotErr
		}
	}
	if errors.Is(lastErr, driver.ErrUnsupported) {
		return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, lastErr
	}
	return nil, media.Format{}, ExecutionMeta{RouteID: routeID, MatchedRule: matchedRule, Attempts: attempts}, s.wrapExecError(lastErr)
}

func (s *Scheduler) resolveVoiceOpModel(modelID, accountID string) (*ResolvedModel, []AccountSlot, error) {
	snap := s.Manager.Current()
	rm, ok := snap.Models[modelID]
	if !ok {
		if _, isRoute := snap.Routes[modelID]; isRoute {
			return nil, nil, httpx.Fail(422, "INVALID_PARAMETER", "音色复刻与音色设计需要指定具体的模型 ID，不支持模型路由: "+modelID)
		}
		return nil, nil, httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelID)
	}
	if rm.Operation != "tts" {
		return nil, nil, httpx.Invalid("模型 " + modelID + " 不是 TTS 语音合成模型")
	}
	slots := rm.Accounts
	if accountID != "" {
		filtered := make([]AccountSlot, 0, 1)
		for _, sl := range slots {
			if sl.ID == accountID {
				filtered = append(filtered, sl)
			}
		}
		if len(filtered) == 0 {
			return nil, nil, httpx.Fail(404, "ACCOUNT_UNAVAILABLE", "指定的上游账号不存在或未启用: "+accountID)
		}
		slots = filtered
	}
	return rm, slots, nil
}

func (s *Scheduler) executeVoiceOp(rm *ResolvedModel, slots []AccountSlot, fn func(driver.ResolvedConfig) (driver.VoiceResult, error)) (driver.VoiceResult, ExecutionMeta, error) {
	outcome, ok, directErr, lastErr := runOnSlots(s, rm, slots, slotCallOpts{}, nil, func(_ *AccountSlot, cfg driver.ResolvedConfig) (driver.VoiceResult, error) {
		return fn(cfg)
	})
	if ok {
		acctID := ""
		if outcome.slot != nil {
			acctID = outcome.slot.ID
		}
		return outcome.value, ExecutionMeta{
			ProviderID:    rm.ProviderID,
			ModelPublicID: rm.PublicID,
			ModelID:       rm.ModelID,
			DriverID:      rm.DriverID,
			AccountID:     acctID,
			VoiceID:       outcome.value.VoiceID,
			TTFAMs:        outcome.elapsedMS,
		}, nil
	}
	if directErr != nil {
		return driver.VoiceResult{}, ExecutionMeta{}, directErr
	}
	return driver.VoiceResult{}, ExecutionMeta{}, s.wrapExecError(lastErr)
}

func (s *Scheduler) ExecuteVoiceClone(ctx context.Context, modelID, accountID string, req driver.VoiceCloneRequest) (driver.VoiceResult, ExecutionMeta, error) {
	rm, slots, err := s.resolveVoiceOpModel(modelID, accountID)
	if err != nil {
		return driver.VoiceResult{}, ExecutionMeta{}, err
	}
	cloner, ok := rm.Driver.(driver.VoiceCloner)
	if !ok {
		return driver.VoiceResult{}, ExecutionMeta{}, httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 所属供应商不支持持久音色复刻", rm.PublicID))
	}
	if rm.Spec.VoiceCapabilities != nil && rm.Spec.VoiceCapabilities.Clone != "" && rm.Spec.VoiceCapabilities.Clone != "asset" {
		return driver.VoiceResult{}, ExecutionMeta{}, httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 仅支持合成时临时传入参考音频，请直接调用 /v1/audio/speech", rm.PublicID))
	}
	callReq := req
	callReq.Model = rm.ModelID
	return s.executeVoiceOp(rm, slots, func(cfg driver.ResolvedConfig) (driver.VoiceResult, error) {
		return cloner.CloneVoice(ctx, cfg, callReq)
	})
}

func (s *Scheduler) ExecuteVoiceDesign(ctx context.Context, modelID, accountID string, req driver.VoiceDesignRequest) (driver.VoiceResult, ExecutionMeta, error) {
	rm, slots, err := s.resolveVoiceOpModel(modelID, accountID)
	if err != nil {
		return driver.VoiceResult{}, ExecutionMeta{}, err
	}
	designer, ok := rm.Driver.(driver.VoiceDesigner)
	if !ok {
		return driver.VoiceResult{}, ExecutionMeta{}, httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 所属供应商不支持持久音色设计", rm.PublicID))
	}
	if rm.Spec.VoiceCapabilities != nil && rm.Spec.VoiceCapabilities.Design != "" && rm.Spec.VoiceCapabilities.Design != "asset" {
		return driver.VoiceResult{}, ExecutionMeta{}, httpx.Fail(422, "UNSUPPORTED", fmt.Sprintf("模型 %s 仅支持合成时临时传入音色描述，请直接调用 /v1/audio/speech 传入 instructions", rm.PublicID))
	}
	callReq := req
	callReq.Model = rm.ModelID
	return s.executeVoiceOp(rm, slots, func(cfg driver.ResolvedConfig) (driver.VoiceResult, error) {
		return designer.DesignVoice(ctx, cfg, callReq)
	})
}

func (s *Scheduler) resolveVoiceRecordTarget(rec store.ManagedVoice, hintModelPublicID string) (*ResolvedModel, *AccountSlot, error) {
	snap := s.Manager.Current()
	var rm *ResolvedModel
	if hintModelPublicID != "" {
		if m, ok := snap.Models[hintModelPublicID]; ok && m.ProviderID == rec.ProviderID {
			rm = m
		}
	}
	if rm == nil {
		for _, m := range snap.ModelList {
			if m.ProviderID == rec.ProviderID && m.Operation == "tts" {
				if rec.ModelID == "" || m.ModelID == rec.ModelID {
					rm = m
					break
				}
			}
		}
	}
	if rm == nil {
		return nil, nil, httpx.Fail(404, "MODEL_NOT_FOUND", "音色所属供应商暂无可用 TTS 模型")
	}
	if rec.AccountID == "" {
		if len(rm.Accounts) > 0 {
			sl := rm.Accounts[0]
			return rm, &sl, nil
		}
		return rm, nil, nil
	}
	for i := range rm.Accounts {
		if rm.Accounts[i].ID == rec.AccountID {
			sl := rm.Accounts[i]
			return rm, &sl, nil
		}
	}
	return rm, nil, httpx.Fail(503, "ACCOUNT_UNAVAILABLE", "音色绑定的上游账号不可用或已禁用")
}

func (s *Scheduler) ExecuteVoiceStatus(ctx context.Context, rec store.ManagedVoice, hintModelPublicID string) (driver.VoiceResult, error) {
	rm, slot, err := s.resolveVoiceRecordTarget(rec, hintModelPublicID)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	mgr, ok := rm.Driver.(driver.VoiceManager)
	if !ok {
		return driver.VoiceResult{VoiceID: rec.VoiceID, Status: rec.Status, PreviewURL: rec.PreviewURL}, nil
	}
	modelID := rec.ModelID
	if modelID == "" {
		modelID = rm.ModelID
	}
	res, err := mgr.GetVoiceStatus(ctx, rm.ConfigForAccount(slot), modelID, rec.VoiceID, rec.Metadata)
	if err != nil {
		if errors.Is(err, driver.ErrUnsupported) {
			return driver.VoiceResult{VoiceID: rec.VoiceID, Status: rec.Status, PreviewURL: rec.PreviewURL}, nil
		}
		return driver.VoiceResult{}, s.wrapExecError(err)
	}
	return res, nil
}

func (s *Scheduler) ExecuteVoiceDelete(ctx context.Context, rec store.ManagedVoice, hintModelPublicID string) error {
	rm, slot, err := s.resolveVoiceRecordTarget(rec, hintModelPublicID)
	if err != nil {
		// Allow local cleanup if upstream model/account is already removed.
		return nil
	}
	mgr, ok := rm.Driver.(driver.VoiceManager)
	if !ok {
		return nil
	}
	modelID := rec.ModelID
	if modelID == "" {
		modelID = rm.ModelID
	}
	err = mgr.DeleteVoice(ctx, rm.ConfigForAccount(slot), modelID, rec.VoiceID, rec.Source, rec.Metadata)
	if err != nil {
		if errors.Is(err, driver.ErrUnsupported) {
			return nil
		}
		var ue *driver.UpstreamError
		if errors.As(err, &ue) && ue.Status == 404 {
			return nil
		}
		return s.wrapExecError(err)
	}
	return nil
}

func asrFormatMatches(allowed []string, format string) bool {
	for _, a := range allowed {
		la := strings.ToLower(strings.TrimSpace(a))
		if la == format {
			return true
		}
		// Treat opus / ogg / ogg-opus / ogg_opus as compatible container/codec aliases.
		if (format == "opus" || format == "ogg") && (la == "opus" || la == "ogg" || la == "ogg-opus" || la == "ogg_opus") {
			return true
		}
	}
	return false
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

// readCloserStream adapts a real HTTP streaming TTS io.ReadCloser into a StreamSession for WS mode="stream".
type readCloserStream struct {
	rc         io.ReadCloser
	done       bool
	sawAudio   bool
	pendingErr error
}

func (s *readCloserStream) Send(_ context.Context, in driver.StreamInput) error {
	if in.Type == "cancel" {
		return s.rc.Close()
	}
	return nil
}

func (s *readCloserStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.pendingErr != nil {
		err := s.pendingErr
		s.pendingErr = nil
		if errors.Is(err, io.EOF) {
			s.done = true
			if !s.sawAudio {
				return driver.StreamEvent{}, io.ErrUnexpectedEOF
			}
			return driver.StreamEvent{Type: "done"}, nil
		}
		return driver.StreamEvent{}, err
	}
	if s.done {
		return driver.StreamEvent{Type: "done"}, nil
	}
	if err := ctx.Err(); err != nil {
		return driver.StreamEvent{}, err
	}
	buf := make([]byte, 16<<10)
	for {
		n, err := s.rc.Read(buf)
		if n > 0 {
			s.sawAudio = true
			if err != nil {
				s.pendingErr = err
			}
			return driver.StreamEvent{Type: "audio", Audio: buf[:n]}, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				s.done = true
				if !s.sawAudio {
					return driver.StreamEvent{}, io.ErrUnexpectedEOF
				}
				return driver.StreamEvent{Type: "done"}, nil
			}
			return driver.StreamEvent{}, err
		}
	}
}

func (s *readCloserStream) Close() error { return s.rc.Close() }
