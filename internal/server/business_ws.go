package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/media"
	"dolphin/internal/plugin"
	"dolphin/internal/runtime"
)

func (a *App) acceptWS(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	opts := &websocket.AcceptOptions{
		InsecureSkipVerify: a.Config.Server.Env != "production",
		OriginPatterns:     a.Config.BrowserOrigins(),
	}
	for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		p = strings.TrimSpace(p)
		if p == "dolphin.v2" || strings.HasPrefix(p, "bearer.") {
			opts.Subprotocols = append(opts.Subprotocols, p)
		}
	}
	conn, err := websocket.Accept(w, r, opts)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(2 << 20)
	return conn, nil
}

type wsBridge struct {
	app             *App
	conn            *websocket.Conn
	ctx             context.Context
	mu              sync.Mutex
	activeAccountID string
}

func (b *wsBridge) writeJSON(payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(b.ctx, time.Duration(b.app.Config.Limits.WSWriteTimeoutMS)*time.Millisecond)
	defer cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conn.Write(tctx, websocket.MessageText, raw)
}

func (b *wsBridge) writeBinary(data []byte) error {
	tctx, cancel := context.WithTimeout(b.ctx, time.Duration(b.app.Config.Limits.WSWriteTimeoutMS)*time.Millisecond)
	defer cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conn.Write(tctx, websocket.MessageBinary, data)
}

func (b *wsBridge) sendErr(err error) int {
	b.app.Scheduler.ObserveStreamError(b.activeAccountID, err)
	status, code, msg, retryAfter := wsErrorCodeAndMessage(err)
	payload := map[string]any{"type": "error", "code": code, "message": msg}
	if retryAfter > 0 {
		payload["retry_after"] = retryAfter
	}
	_ = b.writeJSON(payload)
	return status
}

func (b *wsBridge) sendReady(mode string, meta runtime.ExecutionMeta, audio media.Format, includeVoice bool) {
	msg := map[string]any{
		"type":     "ready",
		"mode":     mode,
		"model":    meta.ModelPublicID,
		"provider": meta.ProviderID,
		"audio":    audio,
	}
	if includeVoice {
		msg["voice"] = meta.VoiceID
	}
	if meta.RouteID != "" {
		msg["route"] = meta.RouteID
	}
	if meta.MatchedRule != "" {
		msg["route_rule"] = meta.MatchedRule
	}
	if len(meta.IgnoredParams) > 0 {
		msg["ignored_params"] = meta.IgnoredParams
	}
	_ = b.writeJSON(msg)
}

func (b *wsBridge) readStart(dst any) bool {
	initCtx, initCancel := context.WithTimeout(b.ctx, 15*time.Second)
	typ, raw, err := b.conn.Read(initCtx)
	initCancel()
	if err != nil || typ != websocket.MessageText {
		b.sendErr(httpx.Invalid("首帧必须为 JSON 格式的 start 消息"))
		return false
	}
	if err := decodeWSJSON(raw, dst); err != nil {
		b.sendErr(httpx.Invalid("start 帧参数非法：" + err.Error()))
		return false
	}
	return true
}

func decodeWSJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}

func wsErrorCodeAndMessage(err error) (int, string, string, int) {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he.Status, he.Code, he.Message, 0
	}
	var pe *driver.ParamError
	if errors.As(err, &pe) {
		return 422, "INVALID_PARAMETER", pe.Message, 0
	}
	var ue *driver.UpstreamError
	if errors.As(err, &ue) {
		code := ue.Code
		if code == "" {
			code = "UPSTREAM_FAILED"
		}
		status := 502
		switch ue.Status {
		case 400, 422:
			status = 422
		case 429:
			status = 429
		}
		return status, code, ue.Message, int(ue.RetryAfter.Seconds())
	}
	if errors.Is(err, driver.ErrUnsupported) {
		msg := strings.TrimPrefix(err.Error(), driver.ErrUnsupported.Error()+": ")
		if msg == driver.ErrUnsupported.Error() || msg == "" {
			msg = "目标模型不支持当前流式模式"
		}
		return 422, "UNSUPPORTED", msg, 0
	}
	if errors.Is(err, driver.ErrBadConfig) {
		return 503, "PROVIDER_MISCONFIGURED", err.Error(), 0
	}
	return 502, "STREAM_ERROR", err.Error(), 0
}

// handleSpeechStream implements the pure native WS v2 TTS contract:
//  1. Client sends 1 JSON start frame:
//     {"type":"start","model":"...","voice":"...","mode":"stream|duplex","input":"required for stream","audio":{"format":"pcm","sample_rate":24000,"channels":1},...}
//  2. Server replies {"type":"ready","mode":"...","model":"...","provider":"...","voice":"...","audio":{...}}
//  3. In mode="duplex", client sends {"type":"text","text":"..."} / {"type":"flush"} / {"type":"finish"} / {"type":"cancel"}
//  4. Server streams pure Binary audio frames + optional alignment events, ending with {"type":"done","ttfa_ms":...}
func (a *App) handleSpeechStream(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	conn, err := a.acceptWS(w, r)
	if err != nil {
		return nil
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ws := &wsBridge{app: a, conn: conn, ctx: ctx}

	var start struct {
		Type         string         `json:"type"`
		Model        string         `json:"model"`
		Voice        string         `json:"voice"`
		Input        string         `json:"input"`
		InputFormat  string         `json:"input_format"`
		Mode         string         `json:"mode"` // stream | duplex (optional)
		Audio        *media.Format  `json:"audio"`
		Speed        *float64       `json:"speed"`
		Language     string         `json:"language"`
		Instructions string         `json:"instructions"`
		Extra        map[string]any `json:"extra"`
	}
	if !ws.readStart(&start) {
		return nil
	}
	if start.Type != "start" || strings.TrimSpace(start.Model) == "" {
		ws.sendErr(httpx.Invalid("首帧需要 {\"type\":\"start\",\"model\":\"...\"}"))
		return nil
	}
	start.Model = strings.TrimSpace(start.Model)

	mode := strings.ToLower(strings.TrimSpace(start.Mode))
	switch mode {
	case "":
		if start.Input != "" {
			mode = "stream"
		} else {
			mode = "duplex"
		}
	case "stream", "duplex":
	default:
		ws.sendErr(httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("WebSocket 合成不支持 mode=%q，可选：stream, duplex", mode)))
		return nil
	}

	keyID := ""
	if key != nil {
		keyID = key.ID
	}
	mwOut, err := a.runBeforeRoute(ctx, plugin.BeforeRouteInput{
		RequestID:    requestID(r.Context()),
		APIKeyID:     keyID,
		Operation:    "tts",
		Mode:         mode,
		Model:        start.Model,
		Voice:        start.Voice,
		Input:        start.Input,
		InputFormat:  strings.TrimSpace(start.InputFormat),
		Speed:        start.Speed,
		Language:     strings.TrimSpace(start.Language),
		Instructions: start.Instructions,
		Extra:        start.Extra,
	})
	if err != nil {
		ws.sendErr(err)
		return nil
	}
	start.Model = mwOut.Model
	start.Voice = mwOut.Voice
	start.Input = mwOut.Input
	start.InputFormat = mwOut.InputFormat
	start.Speed = mwOut.Speed
	start.Language = mwOut.Language
	start.Instructions = mwOut.Instructions
	start.Extra = mwOut.Extra

	if key != nil {
		snap := a.Runtime.Current()
		if !key.AllowsTarget(snap, start.Model) {
			ws.sendErr(httpx.Forbidden())
			return nil
		}
		if !key.AllowsSpeechTarget(snap, start.Model) {
			ws.sendErr(httpx.Fail(403, "FORBIDDEN", "当前 API Key 未授权该语音合成能力（请检查 scopes 权限）"))
			return nil
		}
	}
	if mode == "stream" && start.Input == "" {
		ws.sendErr(httpx.Fail(422, "INVALID_PARAMETER", "mode=stream 需要在 start 帧提供 input；分段输入请使用 mode=duplex"))
		return nil
	}
	initialChars := utf8.RuneCountInString(start.Input)
	if err := a.Scheduler.ReserveQuota(key, "tts", initialChars, 0); err != nil {
		ws.sendErr(err)
		return nil
	}
	defer a.Scheduler.ReleaseRequest(key)

	started := time.Now()
	var audioReq media.Format
	if start.Audio != nil {
		audioReq = *start.Audio
	}
	ttsReq := driver.TTSRequest{
		Model:        start.Model,
		Voice:        start.Voice,
		Input:        start.Input,
		InputFormat:  strings.TrimSpace(start.InputFormat),
		Mode:         mode,
		Audio:        audioReq,
		Speed:        start.Speed,
		Language:     strings.TrimSpace(start.Language),
		Instructions: start.Instructions,
		Extra:        start.Extra,
	}

	recordFinal := func(meta runtime.ExecutionMeta, status, ttfa int, chars int64) {
		a.recordUsage(r, key, meta, "tts", mode, status, ttfa, int(time.Since(started).Milliseconds()), int(chars), 0)
	}

	// OpenStream handles both native WS sessions and per-candidate HTTP streaming bridge for mode="stream".
	// mode="duplex" NEVER degrades to HTTP ExecuteTTS.
	streamCtx := ctx
	if key != nil {
		streamCtx = runtime.WithRouteContext(streamCtx, runtime.RouteContext{
			APIKeyID: key.ID,
		})
	}
	sess, negotiated, meta, err := a.Scheduler.OpenStream(streamCtx, start.Model, driver.StreamStart{
		Operation: "tts",
		Mode:      mode,
		Model:     start.Model,
		TTS:       ttsReq,
		Audio:     audioReq,
		Language:  ttsReq.Language,
		Extra:     start.Extra,
	})
	if err != nil {
		a.Scheduler.ReleaseDailyQuota(keyID, initialChars, 0)
		status := ws.sendErr(err)
		recordFinal(meta, status, 0, 0)
		return nil
	}
	defer sess.Close()
	ws.activeAccountID = meta.AccountID

	ws.sendReady(mode, meta, negotiated, true)

	var totalChars atomic.Int64
	var ttfa atomic.Int64
	var firstChunk atomic.Bool
	firstChunk.Store(true)

	recvDone := make(chan error, 1)
	go func() {
		for {
			ev, rerr := sess.Recv(ctx)
			if rerr != nil {
				recvDone <- rerr
				return
			}
			switch ev.Type {
			case "audio":
				if len(ev.Audio) > 0 {
					if firstChunk.CompareAndSwap(true, false) {
						ttfa.Store(time.Since(started).Milliseconds())
					}
					if werr := ws.writeBinary(ev.Audio); werr != nil {
						recvDone <- werr
						return
					}
				}
			case "alignment":
				msg := map[string]any{
					"type":     "alignment",
					"text":     ev.Text,
					"start_ms": ev.StartMS,
					"end_ms":   ev.EndMS,
				}
				if len(ev.Extra) > 0 {
					msg["extra"] = ev.Extra
				}
				if werr := ws.writeJSON(msg); werr != nil {
					recvDone <- werr
					return
				}
			case "done":
				recvDone <- nil
				return
			}
		}
	}()

	finishOK := func() {
		t := int(ttfa.Load())
		recordFinal(meta, 200, t, totalChars.Load())
		_ = ws.writeJSON(map[string]any{"type": "done", "ttfa_ms": t})
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}

	if mode == "stream" {
		if err := sess.Send(ctx, driver.StreamInput{Type: "text", Text: start.Input}); err != nil {
			a.Scheduler.ReleaseDailyQuota(keyID, initialChars, 0)
			status := ws.sendErr(err)
			recordFinal(meta, status, int(ttfa.Load()), totalChars.Load())
			return nil
		}
		totalChars.Add(int64(initialChars))
		if err := sess.Send(ctx, driver.StreamInput{Type: "finish"}); err != nil {
			if firstChunk.Load() {
				a.Scheduler.ReleaseDailyQuota(keyID, initialChars, 0)
				totalChars.Add(-int64(initialChars))
			}
			status := ws.sendErr(err)
			recordFinal(meta, status, int(ttfa.Load()), totalChars.Load())
			return nil
		}
	} else {
		if start.Input != "" {
			if err := sess.Send(ctx, driver.StreamInput{Type: "text", Text: start.Input}); err != nil {
				a.Scheduler.ReleaseDailyQuota(keyID, initialChars, 0)
				status := ws.sendErr(err)
				recordFinal(meta, status, int(ttfa.Load()), totalChars.Load())
				return nil
			}
			totalChars.Add(int64(initialChars))
		}
		sendErrCh := make(chan error, 1)
		var cancelled atomic.Bool
		go func() {
			for {
				mt, msg, rerr := conn.Read(ctx)
				if rerr != nil {
					sendErrCh <- rerr
					return
				}
				if mt != websocket.MessageText {
					sendErrCh <- httpx.Invalid("TTS 双向流控制帧必须为 JSON 文本消息")
					return
				}
				var cmd struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				if err := decodeWSJSON(msg, &cmd); err != nil {
					sendErrCh <- httpx.Invalid("TTS 控制帧参数非法：" + err.Error())
					return
				}
				switch cmd.Type {
				case "text":
					if cmd.Text == "" {
						sendErrCh <- httpx.Invalid("text 控制帧必须包含非空 text")
						return
					}
					n := int64(utf8.RuneCountInString(cmd.Text))
					if qerr := a.Scheduler.ReserveDailyQuota(key, "tts", int(n), 0); qerr != nil {
						sendErrCh <- qerr
						return
					}
					if serr := sess.Send(ctx, driver.StreamInput{Type: "text", Text: cmd.Text}); serr != nil {
						a.Scheduler.ReleaseDailyQuota(keyID, int(n), 0)
						sendErrCh <- serr
						return
					}
					totalChars.Add(n)
				case "flush":
					if cmd.Text != "" {
						sendErrCh <- httpx.Invalid("flush 控制帧不支持携带 text 字段")
						return
					}
					if serr := sess.Send(ctx, driver.StreamInput{Type: "flush"}); serr != nil {
						sendErrCh <- serr
						return
					}
				case "finish":
					if cmd.Text != "" {
						sendErrCh <- httpx.Invalid("finish 控制帧不支持携带 text 字段")
						return
					}
					sendErrCh <- sess.Send(ctx, driver.StreamInput{Type: "finish"})
					return
				case "cancel":
					if cmd.Text != "" {
						sendErrCh <- httpx.Invalid("cancel 控制帧不支持携带 text 字段")
						return
					}
					cancelled.Store(true)
					_ = sess.Send(ctx, driver.StreamInput{Type: "cancel"})
					cancel()
					sendErrCh <- nil
					return
				default:
					sendErrCh <- httpx.Invalid(fmt.Sprintf("不支持的 TTS 控制帧 type=%q", cmd.Type))
					return
				}
			}
		}()

		select {
		case serr := <-sendErrCh:
			if cancelled.Load() {
				recordFinal(meta, 499, int(ttfa.Load()), totalChars.Load())
				return nil
			}
			if serr != nil {
				status := ws.sendErr(serr)
				cancel()
				recordFinal(meta, status, int(ttfa.Load()), totalChars.Load())
				return nil
			}
		case rerr := <-recvDone:
			if cancelled.Load() {
				recordFinal(meta, 499, int(ttfa.Load()), totalChars.Load())
				return nil
			}
			if rerr != nil {
				status := ws.sendErr(rerr)
				recordFinal(meta, status, int(ttfa.Load()), totalChars.Load())
				return nil
			}
			finishOK()
			return nil
		}
	}

	if rerr := <-recvDone; rerr != nil {
		status := 499
		if ctx.Err() == nil {
			status = ws.sendErr(rerr)
		}
		recordFinal(meta, status, int(ttfa.Load()), totalChars.Load())
		return nil
	}
	finishOK()
	return nil
}

// handleASRStream implements the pure native WS v2 realtime ASR contract:
//  1. Client sends 1 JSON start frame:
//     {"type":"start","model":"aliyun/fun-asr-realtime","audio":{"format":"pcm","sample_rate":16000,"channels":1},"language":"zh"}
//  2. Server replies {"type":"ready","mode":"realtime","model":"...","provider":"...","audio":{...}}
//  3. Client streams raw Binary audio frames directly and sends {"type":"commit"} / {"type":"finish"} / {"type":"cancel"}
//  4. Server pushes vad_start / vad_end / partial / final / done JSON events
func (a *App) handleASRStream(w http.ResponseWriter, r *http.Request) error {
	key := businessKey(r.Context())
	conn, err := a.acceptWS(w, r)
	if err != nil {
		return nil
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ws := &wsBridge{app: a, conn: conn, ctx: ctx}

	var start struct {
		Type     string         `json:"type"`
		Model    string         `json:"model"`
		Mode     string         `json:"mode"`
		Audio    *media.Format  `json:"audio"`
		Language string         `json:"language"`
		Extra    map[string]any `json:"extra"`
	}
	if !ws.readStart(&start) {
		return nil
	}
	if start.Type != "start" || strings.TrimSpace(start.Model) == "" {
		ws.sendErr(httpx.Invalid("首帧需要 {\"type\":\"start\",\"model\":\"...\"}"))
		return nil
	}
	if m := strings.ToLower(strings.TrimSpace(start.Mode)); m != "" && m != "realtime" {
		ws.sendErr(httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("WebSocket 识别不支持 mode=%q，可选：realtime", m)))
		return nil
	}
	start.Model = strings.TrimSpace(start.Model)
	keyID := ""
	if key != nil {
		keyID = key.ID
	}
	mwOut, err := a.runBeforeRoute(ctx, plugin.BeforeRouteInput{
		RequestID: requestID(r.Context()),
		APIKeyID:  keyID,
		Operation: "asr",
		Mode:      "realtime",
		Model:     start.Model,
		Language:  strings.TrimSpace(start.Language),
		Extra:     start.Extra,
	})
	if err != nil {
		ws.sendErr(err)
		return nil
	}
	start.Model = mwOut.Model
	start.Language = mwOut.Language
	start.Extra = mwOut.Extra
	if key != nil {
		if !key.HasScope(runtime.ScopeASR) {
			ws.sendErr(httpx.Fail(403, "FORBIDDEN", "当前 API Key 未授权语音识别能力 (asr)"))
			return nil
		}
		if !key.AllowsTarget(a.Runtime.Current(), start.Model) {
			ws.sendErr(httpx.Forbidden())
			return nil
		}
	}
	if err := a.Scheduler.ReserveQuota(key, "asr", 0, 0); err != nil {
		ws.sendErr(err)
		return nil
	}
	defer a.Scheduler.ReleaseRequest(key)

	// Do NOT hardcode sample_rate=16000 before OpenStream; let ResolveAudioFormatForMode select the model's real default (e.g. 8000 Hz for 8k models).
	var audioReq media.Format
	if start.Audio != nil {
		audioReq = *start.Audio
	}

	started := time.Now()
	streamCtx := ctx
	if key != nil {
		streamCtx = runtime.WithRouteContext(streamCtx, runtime.RouteContext{
			APIKeyID: key.ID,
		})
	}
	sess, negotiated, meta, err := a.Scheduler.OpenStream(streamCtx, start.Model, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     start.Model,
		Audio:     audioReq,
		Language:  strings.TrimSpace(start.Language),
		Extra:     start.Extra,
	})
	if err != nil {
		status := ws.sendErr(err)
		a.recordUsage(r, key, meta, "asr", "realtime", status, 0, int(time.Since(started).Milliseconds()), 0, 0)
		return nil
	}
	defer sess.Close()
	ws.activeAccountID = meta.AccountID

	ws.sendReady("realtime", meta, negotiated, false)

	var totalBytes atomic.Int64
	var billedAudioMS atomic.Int64
	recordFinal := func(status int) int {
		dur := int(time.Since(started).Milliseconds())
		audioMS := int(billedAudioMS.Load())
		a.recordUsage(r, key, meta, "asr", "realtime", status, meta.TTFAMs, dur, 0, audioMS)
		return dur
	}

	recvDone := make(chan error, 1)
	go func() {
		for {
			ev, rerr := sess.Recv(ctx)
			if rerr != nil {
				recvDone <- rerr
				return
			}
			switch ev.Type {
			case "vad_start", "vad_end", "partial", "final":
				msg := map[string]any{"type": ev.Type}
				if ev.SegmentID != "" {
					msg["segment_id"] = ev.SegmentID
				}
				if ev.Text != "" {
					msg["text"] = ev.Text
				}
				if ev.Speaker != "" {
					msg["speaker"] = ev.Speaker
				}
				if ev.StartMS > 0 || ev.EndMS > 0 {
					msg["start_ms"] = ev.StartMS
					msg["end_ms"] = ev.EndMS
				}
				if len(ev.Extra) > 0 {
					msg["extra"] = ev.Extra
				}
				if werr := ws.writeJSON(msg); werr != nil {
					recvDone <- werr
					return
				}
			case "done":
				recvDone <- nil
				return
			}
		}
	}()

	sendDone := make(chan error, 1)
	var cancelled atomic.Bool
	go func() {
		for {
			mt, data, rerr := conn.Read(ctx)
			if rerr != nil {
				sendDone <- rerr
				return
			}
			if mt == websocket.MessageBinary {
				if len(data) == 0 {
					continue
				}
				candTotal := totalBytes.Load() + int64(len(data))
				estMS := estimateStreamAudioMS(negotiated, candTotal, int(time.Since(started).Milliseconds()))
				if meta.MaxAudioMS > 0 && estMS > meta.MaxAudioMS {
					sendDone <- httpx.Fail(422, "INVALID_PARAMETER", fmt.Sprintf("实时音频时长超过 %s 上限 (%d ms)", meta.ModelPublicID, meta.MaxAudioMS))
					return
				}
				deltaMS := estMS - int(billedAudioMS.Load())
				if deltaMS < 0 {
					deltaMS = 0
				}
				if deltaMS > 0 {
					if qerr := a.Scheduler.ReserveDailyQuota(key, "asr", 0, deltaMS); qerr != nil {
						sendDone <- qerr
						return
					}
				}
				if serr := sess.Send(ctx, driver.StreamInput{Type: "audio", Audio: data}); serr != nil {
					if deltaMS > 0 {
						a.Scheduler.ReleaseDailyQuota(keyID, 0, deltaMS)
					}
					sendDone <- serr
					return
				}
				totalBytes.Store(candTotal)
				if deltaMS > 0 {
					billedAudioMS.Add(int64(deltaMS))
				}
				continue
			}
			var cmd struct {
				Type string `json:"type"`
			}
			if err := decodeWSJSON(data, &cmd); err != nil {
				sendDone <- httpx.Invalid("ASR 控制帧参数非法：" + err.Error())
				return
			}
			switch cmd.Type {
			case "commit":
				if serr := sess.Send(ctx, driver.StreamInput{Type: "commit"}); serr != nil {
					sendDone <- serr
					return
				}
			case "finish":
				sendDone <- sess.Send(ctx, driver.StreamInput{Type: "finish"})
				return
			case "cancel":
				cancelled.Store(true)
				_ = sess.Send(ctx, driver.StreamInput{Type: "cancel"})
				cancel()
				sendDone <- nil
				return
			default:
				sendDone <- httpx.Invalid(fmt.Sprintf("不支持的 ASR 控制帧 type=%q", cmd.Type))
				return
			}
		}
	}()

	finishOK := func() {
		dur := recordFinal(200)
		_ = ws.writeJSON(map[string]any{"type": "done", "duration_ms": dur})
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}

	select {
	case serr := <-sendDone:
		if cancelled.Load() {
			recordFinal(499)
			return nil
		}
		if serr != nil {
			status := ws.sendErr(serr)
			cancel()
			recordFinal(status)
			return nil
		}
	case rerr := <-recvDone:
		if cancelled.Load() {
			recordFinal(499)
			return nil
		}
		if rerr != nil && ctx.Err() == nil {
			status := ws.sendErr(rerr)
			recordFinal(status)
			return nil
		}
		finishOK()
		return nil
	}

	if rerr := <-recvDone; rerr != nil {
		status := 499
		if ctx.Err() == nil {
			status = ws.sendErr(rerr)
		}
		recordFinal(status)
		return nil
	}
	finishOK()
	return nil
}

func estimateStreamAudioMS(f media.Format, byteCount int64, wallMS int) int {
	if byteCount <= 0 {
		return 0
	}
	switch strings.ToLower(f.Format) {
	case "pcm", "wav", "":
		if f.SampleRate > 0 && f.Channels > 0 {
			bps := int64(f.SampleRate * f.Channels * 2)
			return int((byteCount * 1000) / bps)
		}
	case "alaw", "mulaw":
		if f.SampleRate > 0 && f.Channels > 0 {
			bps := int64(f.SampleRate * f.Channels)
			return int((byteCount * 1000) / bps)
		}
	}
	// For compressed streaming formats (opus/mp3/aac/amr/speex), wall-clock streaming duration is far more accurate than 16-bit PCM byte math.
	if wallMS > 0 {
		return wallMS
	}
	return 0
}
