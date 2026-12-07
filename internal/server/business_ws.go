package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/httpx"
	"voice-gateway/internal/media"
	"voice-gateway/internal/runtime"
)

func (a *App) acceptWS(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	opts := &websocket.AcceptOptions{
		InsecureSkipVerify: a.Config.Server.Env != "production",
		OriginPatterns:     a.Config.BrowserOrigins(),
	}
	// Echo bearer.* subprotocol if client used it for browser auth
	for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		p = strings.TrimSpace(p)
		if p == "voice-gateway.v2" || strings.HasPrefix(p, "bearer.") {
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

func (a *App) writeWSJSON(ctx context.Context, mu *sync.Mutex, conn *websocket.Conn, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(ctx, time.Duration(a.Config.Limits.WSWriteTimeoutMS)*time.Millisecond)
	defer cancel()
	mu.Lock()
	defer mu.Unlock()
	return conn.Write(tctx, websocket.MessageText, b)
}

func (a *App) writeWSBinary(ctx context.Context, mu *sync.Mutex, conn *websocket.Conn, data []byte) error {
	tctx, cancel := context.WithTimeout(ctx, time.Duration(a.Config.Limits.WSWriteTimeoutMS)*time.Millisecond)
	defer cancel()
	mu.Lock()
	defer mu.Unlock()
	return conn.Write(tctx, websocket.MessageBinary, data)
}

func (a *App) handleSpeechStream(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	return a.serveSpeechStream(w, r, key)
}

// serveSpeechStream implements streamlined WS v2:
// 1) Client sends 1 JSON start frame: {"type":"start","model":"...","voice":"...","format":"pcm","sample_rate":22050,"input":"optional"}
// 2) Server replies {"type":"ready","format":"...","sample_rate":...,"channels":...}
// 3) Client sends {"type":"text","text":"..."} / {"type":"flush"} / {"type":"finish"} / {"type":"cancel"}
// 4) Server streams pure Binary audio frames directly, ending with {"type":"done","ttfa_ms":...}
func (a *App) serveSpeechStream(w http.ResponseWriter, r *http.Request, key *runtime.AuthKey) error {
	conn, err := a.acceptWS(w, r)
	if err != nil {
		return nil
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var writeMu sync.Mutex

	sendErr := func(err error) {
		code, msg := "STREAM_ERROR", err.Error()
		var he *httpx.Error
		if errors.As(err, &he) {
			code, msg = he.Code, he.Message
		} else if errors.Is(err, driver.ErrUnsupported) {
			code = "UNSUPPORTED"
		}
		_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "error", "code": code, "message": msg})
	}

	// Read start frame
	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	typ, raw, err := conn.Read(initCtx)
	initCancel()
	if err != nil || typ != websocket.MessageText {
		sendErr(httpx.Invalid("首帧必须为 JSON 格式的 start 消息"))
		return nil
	}

	var start struct {
		Type         string         `json:"type"`
		Model        string         `json:"model"`
		Voice        string         `json:"voice"`
		Input        string         `json:"input"`
		InputFormat  string         `json:"input_format"`
		Mode         string         `json:"mode"` // stream | duplex (optional)
		Format       string         `json:"format"`
		SampleRate   int            `json:"sample_rate"`
		Channels     int            `json:"channels"`
		Speed        *float64       `json:"speed"`
		Language     string         `json:"language"`
		Instructions string         `json:"instructions"`
		Extra        map[string]any `json:"extra"`
	}
	if err := json.Unmarshal(raw, &start); err != nil || start.Type != "start" || start.Model == "" {
		sendErr(httpx.Invalid("首帧需要 {\"type\":\"start\",\"model\":\"...\"}"))
		return nil
	}
	if key != nil && !key.Allows(start.Model) {
		sendErr(httpx.Forbidden())
		return nil
	}
	if err := a.Scheduler.CheckQuota(key, utf8.RuneCountInString(start.Input)); err != nil {
		sendErr(err)
		return nil
	}

	mode := start.Mode
	if mode == "" {
		if start.Input != "" {
			mode = "stream"
		} else {
			mode = "duplex"
		}
	}

	started := time.Now()
	audioReq := media.Format{Format: start.Format, SampleRate: start.SampleRate, Channels: start.Channels}
	ttsReq := driver.TTSRequest{
		Model:        start.Model,
		Voice:        start.Voice,
		Input:        start.Input,
		InputFormat:  start.InputFormat,
		Audio:        audioReq,
		Speed:        start.Speed,
		Language:     start.Language,
		Instructions: start.Instructions,
		Extra:        start.Extra,
	}

	// Try true bidirectional stream first; if single-shot input and driver only supports HTTP streaming (e.g., OpenAI/Volcengine), seamlessly bridge via ExecuteTTS!
	sess, negotiated, meta, err := a.Scheduler.OpenStream(ctx, start.Model, driver.StreamStart{
		Operation: "tts",
		Mode:      mode,
		Model:     start.Model,
		TTS:       ttsReq,
		Audio:     audioReq,
		Language:  start.Language,
		Extra:     start.Extra,
	})
	if err != nil && start.Input != "" && errors.Is(err, driver.ErrUnsupported) {
		rc, am, em, synErr := a.Scheduler.ExecuteTTS(ctx, start.Model, ttsReq)
		if synErr != nil {
			sendErr(synErr)
			return nil
		}
		defer rc.Close()
		_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{
			"type": "ready", "format": am.Format.Format, "sample_rate": am.Format.SampleRate, "channels": am.Format.Channels,
		})
		buf := make([]byte, 16<<10)
		ttfa := 0
		for {
			n, rerr := rc.Read(buf)
			if n > 0 {
				if ttfa == 0 {
					ttfa = int(time.Since(started).Milliseconds())
				}
				if werr := a.writeWSBinary(ctx, &writeMu, conn, buf[:n]); werr != nil {
					return nil
				}
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					sendErr(rerr)
					return nil
				}
				break
			}
		}
		chars := utf8.RuneCountInString(start.Input)
		a.recordUsage(r, key, em, "tts", "stream", 200, ttfa, int(time.Since(started).Milliseconds()), chars, 0)
		_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "done", "ttfa_ms": ttfa})
		_ = conn.Close(websocket.StatusNormalClosure, "done")
		return nil
	}
	if err != nil {
		sendErr(err)
		return nil
	}
	defer sess.Close()

	_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{
		"type":        "ready",
		"format":      negotiated.Format,
		"sample_rate": negotiated.SampleRate,
		"channels":    negotiated.Channels,
		"model":       meta.ModelPublicID,
		"voice":       meta.VoiceID,
	})

	totalChars := utf8.RuneCountInString(start.Input)
	var ttfa int

	// Pump upstream events -> pure Binary audio frames + JSON control events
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
					if ttfa == 0 {
						ttfa = int(time.Since(started).Milliseconds())
					}
					if werr := a.writeWSBinary(ctx, &writeMu, conn, ev.Audio); werr != nil {
						recvDone <- werr
						return
					}
				}
			case "alignment":
				_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{
					"type": "alignment", "text": ev.Text, "start_ms": ev.StartMS, "end_ms": ev.EndMS, "extra": ev.Extra,
				})
			case "done":
				recvDone <- nil
				return
			}
		}
	}()

	if start.Input != "" {
		if err := sess.Send(ctx, driver.StreamInput{Type: "text", Text: start.Input}); err != nil {
			sendErr(err)
			return nil
		}
		if err := sess.Send(ctx, driver.StreamInput{Type: "finish"}); err != nil {
			sendErr(err)
			return nil
		}
	} else {
		// Duplex loop: read client text/flush/finish/cancel commands
		sendErrCh := make(chan error, 1)
		go func() {
			for {
				mt, msg, rerr := conn.Read(ctx)
				if rerr != nil {
					sendErrCh <- rerr
					return
				}
				if mt != websocket.MessageText {
					continue
				}
				var cmd struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				if json.Unmarshal(msg, &cmd) != nil {
					continue
				}
				switch cmd.Type {
				case "text":
					if cmd.Text != "" {
						totalChars += utf8.RuneCountInString(cmd.Text)
						if serr := sess.Send(ctx, driver.StreamInput{Type: "text", Text: cmd.Text}); serr != nil {
							sendErrCh <- serr
							return
						}
					}
				case "flush":
					_ = sess.Send(ctx, driver.StreamInput{Type: "flush"})
				case "finish":
					sendErrCh <- sess.Send(ctx, driver.StreamInput{Type: "finish"})
					return
				case "cancel":
					_ = sess.Send(ctx, driver.StreamInput{Type: "cancel"})
					cancel()
					sendErrCh <- nil
					return
				}
			}
		}()
		select {
		case serr := <-sendErrCh:
			if serr != nil {
				cancel()
			}
		case rerr := <-recvDone:
			if rerr != nil {
				sendErr(rerr)
				return nil
			}
			a.recordUsage(r, key, meta, "tts", mode, 200, ttfa, int(time.Since(started).Milliseconds()), totalChars, 0)
			_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "done", "ttfa_ms": ttfa})
			_ = conn.Close(websocket.StatusNormalClosure, "done")
			return nil
		}
	}

	if rerr := <-recvDone; rerr != nil {
		if ctx.Err() == nil {
			sendErr(rerr)
		}
		return nil
	}
	if key != nil {
		a.Scheduler.AddUsageQuota(key.ID, totalChars, 0)
	}
	a.recordUsage(r, key, meta, "tts", mode, 200, ttfa, int(time.Since(started).Milliseconds()), totalChars, 0)
	_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "done", "ttfa_ms": ttfa})
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	return nil
}

func (a *App) handleASRStream(w http.ResponseWriter, r *http.Request) error {
	key, err := a.authenticateBusiness(r)
	if err != nil {
		return err
	}
	return a.serveASRStream(w, r, key)
}

// serveASRStream implements streamlined WS v2 for realtime ASR:
// 1) Client sends 1 JSON start frame: {"type":"start","model":"aliyun/fun-asr-realtime","format":"pcm","sample_rate":16000,"channels":1,"language":"zh"}
// 2) Server replies {"type":"ready"}
// 3) Client streams raw Binary audio frames directly (zero JSON wrapper per 20ms frame!) and sends {"type":"finish"} when done
// 4) Server pushes vad_start / vad_end / partial / final / done JSON events
func (a *App) serveASRStream(w http.ResponseWriter, r *http.Request, key *runtime.AuthKey) error {
	conn, err := a.acceptWS(w, r)
	if err != nil {
		return nil
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var writeMu sync.Mutex

	sendErr := func(err error) {
		code, msg := "STREAM_ERROR", err.Error()
		var he *httpx.Error
		if errors.As(err, &he) {
			code, msg = he.Code, he.Message
		} else if errors.Is(err, driver.ErrUnsupported) {
			code = "UNSUPPORTED"
		}
		_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "error", "code": code, "message": msg})
	}

	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	typ, raw, err := conn.Read(initCtx)
	initCancel()
	if err != nil || typ != websocket.MessageText {
		sendErr(httpx.Invalid("首帧必须为 JSON 格式的 start 消息"))
		return nil
	}

	var start struct {
		Type       string         `json:"type"`
		Model      string         `json:"model"`
		Format     string         `json:"format"`
		SampleRate int            `json:"sample_rate"`
		Channels   int            `json:"channels"`
		Language   string         `json:"language"`
		Extra      map[string]any `json:"extra"`
	}
	if err := json.Unmarshal(raw, &start); err != nil || start.Type != "start" || start.Model == "" {
		sendErr(httpx.Invalid("首帧需要 {\"type\":\"start\",\"model\":\"...\"}"))
		return nil
	}
	if key != nil && !key.Allows(start.Model) {
		sendErr(httpx.Forbidden())
		return nil
	}
	if err := a.Scheduler.CheckQuota(key, 0); err != nil {
		sendErr(err)
		return nil
	}
	if start.Format == "" {
		start.Format = "pcm"
	}
	if start.SampleRate == 0 {
		start.SampleRate = 16000
	}
	if start.Channels == 0 {
		start.Channels = 1
	}

	started := time.Now()
	sess, negotiated, meta, err := a.Scheduler.OpenStream(ctx, start.Model, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     start.Model,
		Audio:     media.Format{Format: start.Format, SampleRate: start.SampleRate, Channels: start.Channels},
		Language:  start.Language,
		Extra:     start.Extra,
	})
	if err != nil {
		sendErr(err)
		return nil
	}
	defer sess.Close()

	_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{
		"type":        "ready",
		"format":      negotiated.Format,
		"sample_rate": negotiated.SampleRate,
		"channels":    negotiated.Channels,
		"model":       meta.ModelPublicID,
	})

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
				if ev.StartMS > 0 {
					msg["start_ms"] = ev.StartMS
				}
				if ev.EndMS > 0 {
					msg["end_ms"] = ev.EndMS
				}
				if werr := a.writeWSJSON(ctx, &writeMu, conn, msg); werr != nil {
					recvDone <- werr
					return
				}
			case "done":
				recvDone <- nil
				return
			}
		}
	}()

	var totalBytes int64
	sendDone := make(chan error, 1)
	go func() {
		for {
			mt, data, rerr := conn.Read(ctx)
			if rerr != nil {
				sendDone <- rerr
				return
			}
			if mt == websocket.MessageBinary {
				totalBytes += int64(len(data))
				if serr := sess.Send(ctx, driver.StreamInput{Type: "audio", Audio: data}); serr != nil {
					sendDone <- serr
					return
				}
				continue
			}
			var cmd struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &cmd) != nil {
				continue
			}
			switch cmd.Type {
			case "commit":
				_ = sess.Send(ctx, driver.StreamInput{Type: "commit"})
			case "finish":
				sendDone <- sess.Send(ctx, driver.StreamInput{Type: "finish"})
				return
			case "cancel":
				_ = sess.Send(ctx, driver.StreamInput{Type: "cancel"})
				cancel()
				sendDone <- nil
				return
			}
		}
	}()

	select {
	case serr := <-sendDone:
		if serr != nil {
			cancel()
		}
	case rerr := <-recvDone:
		if rerr != nil && ctx.Err() == nil {
			sendErr(rerr)
			return nil
		}
		dur := int(time.Since(started).Milliseconds())
		a.recordUsage(r, key, meta, "asr", "realtime", 200, 0, dur, 0, estimatePCMDurationMS(negotiated, totalBytes))
		_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "done", "duration_ms": dur})
		_ = conn.Close(websocket.StatusNormalClosure, "done")
		return nil
	}

	if rerr := <-recvDone; rerr != nil {
		if ctx.Err() == nil {
			sendErr(rerr)
		}
		return nil
	}
	dur := int(time.Since(started).Milliseconds())
	audioMS := estimatePCMDurationMS(negotiated, totalBytes)
	if key != nil {
		a.Scheduler.AddUsageQuota(key.ID, 0, audioMS)
	}
	a.recordUsage(r, key, meta, "asr", "realtime", 200, 0, dur, 0, audioMS)
	_ = a.writeWSJSON(ctx, &writeMu, conn, map[string]any{"type": "done", "duration_ms": dur})
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	return nil
}

func estimatePCMDurationMS(f media.Format, bytes int64) int {
	if f.SampleRate <= 0 || f.Channels <= 0 || bytes <= 0 {
		return 0
	}
	bps := int64(f.SampleRate * f.Channels * 2)
	return int((bytes * 1000) / bps)
}
