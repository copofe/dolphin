package volcengine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func parseInt64Value(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if math.Trunc(x) == x {
			return int64(x), true
		}
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, true
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func buildSeedTTS3Payload(req driver.TTSRequest) (map[string]any, error) {
	payload := map[string]any{"model_id": req.Model}
	switch req.InputFormat {
	case "", "text":
		payload["text"] = req.Input
	case "ssml":
		payload["ssml"] = req.Input
	default:
		return nil, &driver.ParamError{Field: "input_format", Message: "豆包语音合成 3.0 支持 text 或 ssml"}
	}

	containers := map[string]map[string]any{}
	for _, key := range []string{"output_format", "voice_settings", "pronunciation_dictionary", "watermark"} {
		value := req.Extra[key]
		fields, ok := value.(map[string]any)
		if value != nil && !ok {
			return nil, &driver.ParamError{Field: "extra." + key, Message: "豆包语音合成 3.0 的 extra." + key + " 必须为对象"}
		}
		containers[key] = map[string]any{}
		maps.Copy(containers[key], fields)
	}
	for key, value := range req.Extra {
		switch key {
		case "model_id", "model", "resource_id", "text", "ssml", "voice", "voice_id", "speaker", "format", "sample_rate",
			"output_format", "voice_settings", "pronunciation_dictionary", "watermark":
			continue
		case "speed", "volume", "pitch", "instructions", "similarity_boost", "fidelity_boost", "dialect_boost":
			containers["voice_settings"][key] = value
		case "bit_rate":
			containers["output_format"][key] = value
		case "tone":
			containers["pronunciation_dictionary"][key] = value
		case "aigc_watermark", "aigc_metadata":
			containers["watermark"][key] = value
		default:
			payload[key] = value
		}
	}
	if language := strings.TrimSpace(req.Language); language != "" {
		payload["language_code"] = language
	}
	settings := containers["voice_settings"]
	if req.Speed != nil {
		settings["speed"] = *req.Speed
	}
	if instructions := strings.TrimSpace(req.Instructions); instructions != "" {
		settings["instructions"] = []string{instructions}
	}

	output := containers["output_format"]
	format := req.Audio.Format
	if format == "opus" {
		format = "ogg_opus"
	}
	output["format"] = format
	output["sample_rate"] = req.Audio.SampleRate
	if format == "pcm" {
		if output["bit_rate"] != nil {
			return nil, &driver.ParamError{Field: "extra.bit_rate", Message: "豆包语音合成 3.0 的 PCM 不支持设置码率"}
		}
		delete(output, "bit_rate")
	} else if format == "mp3" && req.Audio.SampleRate == 8000 && output["bit_rate"] != nil {
		br, ok := parseInt64Value(output["bit_rate"])
		if !ok || br != 64000 {
			return nil, &driver.ParamError{Field: "extra.bit_rate", Message: "豆包语音合成 3.0 的 MP3 8000 Hz 仅支持 64000 bps"}
		}
	}
	for key, fields := range containers {
		if len(fields) > 0 {
			payload[key] = fields
		}
	}
	return payload, nil
}

func normalizeSeedTTS3AudioAndVoice(req *driver.TTSRequest) error {
	if req.Audio.Channels > 1 {
		return driver.ErrUnsupported
	}
	if req.Audio.Channels == 0 {
		req.Audio.Channels = 1
	}
	if req.Audio.Format == "" {
		req.Audio.Format = "mp3"
	}
	if req.Audio.SampleRate == 0 {
		if req.Audio.Format == "opus" {
			req.Audio.SampleRate = 48000
		} else {
			req.Audio.SampleRate = 24000
		}
	}
	if req.Audio.Format == "opus" && req.Audio.SampleRate != 48000 {
		return &driver.ParamError{Field: "audio.sample_rate", Message: "豆包语音合成 3.0 的 Ogg Opus 固定使用 48000 Hz"}
	}
	if strings.TrimSpace(req.Voice) == "" {
		return &driver.ParamError{Field: "voice", Message: "豆包语音合成 3.0 需要音色 ID"}
	}
	return nil
}

func (d Driver) synthesizeSeedTTS3(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	mode, _, key, err := d.resolveModelAuth(req.Model, cfg)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if mode != "api_key" {
		return nil, driver.AudioMeta{}, fmt.Errorf("%w: 模型 %s 仅支持独立 API Key (api_key) 鉴权", driver.ErrBadConfig, req.Model)
	}
	if err := normalizeSeedTTS3AudioAndVoice(&req); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	endpoint, err := buildSeedTTS3URL(seedTTS3BaseFor(cfg), req.Voice, "/streaming", false)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	payload, err := buildSeedTTS3Payload(req)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Api-Key", key)
	httpReq.Header.Set("X-Request-Id", uuid.NewString())
	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		cancel()
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode != http.StatusOK {
		defer cancel()
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var frame seedTTS3Frame
		if json.Unmarshal(raw, &frame) == nil && frame.Event == "error" && frame.Error != nil && frame.Error.Code != "" {
			uerr := frame.upstreamError(resp.StatusCode)
			if ue, ok := uerr.(*driver.UpstreamError); ok {
				ue.RetryAfter = upstream.ParseRetryAfter(resp.Header)
			}
			return nil, driver.AudioMeta{}, uerr
		}
		return nil, driver.AudioMeta{}, parseVolcError(resp.StatusCode, raw, resp.Header)
	}

	stream := seedTTS3Stream{lines: bufio.NewScanner(resp.Body)}
	stream.lines.Buffer(nil, media.MaxFile*2)
	audioFmt := req.Audio
	return driver.StreamChunks(
		&audioFmt,
		errors.New("豆包语音合成 3.0 在返回音频前结束"),
		func() {
			cancel()
			_ = resp.Body.Close()
		},
		func() ([]byte, bool, error) {
			chunk, err := stream.nextAudio()
			if err != nil {
				return nil, false, err
			}
			if len(chunk) == 0 {
				return nil, true, nil
			}
			return chunk, false, nil
		},
	)
}

func seedTTS3BaseFor(cfg driver.ResolvedConfig) string {
	if s := strings.TrimSpace(cfg.BaseURL); s != "" {
		return s
	}
	return seedTTS3Base
}

func buildSeedTTS3URL(base, voice, suffix string, isWS bool) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		base = seedTTS3Base
	}
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Host == "" {
		return "", fmt.Errorf("%w: invalid volcengine endpoint", driver.ErrBadConfig)
	}
	if isWS {
		if err := driver.ToWSScheme(endpoint); err != nil {
			return "", err
		}
	} else if endpoint.Scheme != "https" && endpoint.Scheme != "http" {
		return "", fmt.Errorf("%w: invalid volcengine endpoint", driver.ErrBadConfig)
	}
	escapedVoice := url.PathEscape(voice)
	if escapedVoice == "." || escapedVoice == ".." {
		escapedVoice = strings.ReplaceAll(escapedVoice, ".", "%2E")
	}
	basePath := strings.TrimRight(endpoint.EscapedPath(), "/")
	wantSuffix := "/api/v3/text-to-speech/" + escapedVoice + suffix
	if !strings.HasSuffix(basePath, wantSuffix) {
		endpoint.RawPath = basePath + wantSuffix
	} else {
		endpoint.RawPath = basePath
	}
	endpoint.Path, _ = url.PathUnescape(endpoint.RawPath)
	return endpoint.String(), nil
}

type seedTTS3AlignmentWord struct {
	Word      string  `json:"word"`
	StartTime float64 `json:"startTime"`
	EndTime   float64 `json:"endTime"`
	Phonemes  []any   `json:"phonemes,omitempty"`
}

type seedTTS3Frame struct {
	Event     string                  `json:"event"`
	SessionID string                  `json:"session_id"`
	Audio     string                  `json:"audio"`
	Text      string                  `json:"text"`
	Words     []seedTTS3AlignmentWord `json:"words"`
	IsFinal   bool                    `json:"is_final"`
	Reason    string                  `json:"reason"`
	Error     *struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (f seedTTS3Frame) upstreamError(status int) error {
	if status == http.StatusOK {
		switch f.Error.Type {
		case "validation_error", "invalid_request":
			status = http.StatusBadRequest
		case "authentication_error":
			status = http.StatusUnauthorized
		case "payment_required":
			status = http.StatusPaymentRequired
		case "authorization_error":
			status = http.StatusForbidden
		case "not_found":
			status = http.StatusNotFound
		case "rate_limit_error":
			status = http.StatusTooManyRequests
		case "internal_error":
			status = http.StatusInternalServerError
		default:
			status = http.StatusBadGateway
		}
	}
	return &driver.UpstreamError{Status: status, Code: f.Error.Code, Message: f.Error.Message}
}

type seedTTS3Stream struct {
	lines *bufio.Scanner
	ready bool
}

// nextAudio returns a nil chunk only after the successful terminal event.
func (s *seedTTS3Stream) nextAudio() ([]byte, error) {
	for s.lines.Scan() {
		line := bytes.TrimSpace(s.lines.Bytes())
		if len(line) == 0 {
			continue
		}
		var frame seedTTS3Frame
		if err := json.Unmarshal(line, &frame); err != nil {
			return nil, fmt.Errorf("malformed Doubao TTS 3.0 JSONL: %w", err)
		}
		switch frame.Event {
		case "ready":
			if !s.ready && frame.SessionID != "" {
				s.ready = true
				continue
			}
		case "audio":
			if s.ready {
				if frame.Audio == "" {
					continue
				}
				chunk, err := base64.StdEncoding.DecodeString(frame.Audio)
				if err != nil {
					return nil, fmt.Errorf("invalid Doubao TTS 3.0 audio: %w", err)
				}
				if len(chunk) > 0 {
					return chunk, nil
				}
				continue
			}
		case "alignment":
			if s.ready {
				continue
			}
		case "final":
			if s.ready && frame.IsFinal && frame.Reason == "TTS_STREAM_FINAL_REASON_CLOSED" {
				return nil, nil
			}
		case "error":
			if frame.Error != nil && frame.Error.Code != "" {
				return nil, frame.upstreamError(http.StatusOK)
			}
		}
		return nil, fmt.Errorf("invalid Doubao TTS 3.0 event %q", frame.Event)
	}
	if err := s.lines.Err(); err != nil {
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

func (d Driver) openSeedTTS3WS(ctx context.Context, cfg driver.ResolvedConfig, modelID string, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "duplex" && start.Mode != "stream" {
		return nil, driver.ErrUnsupported
	}
	mode, _, key, err := d.resolveModelAuth(modelID, cfg)
	if err != nil {
		return nil, err
	}
	if mode != "api_key" {
		return nil, fmt.Errorf("%w: 模型 %s 仅支持独立 API Key (api_key) 鉴权", driver.ErrBadConfig, modelID)
	}
	ttsReq := start.TTS
	if ttsReq.Model == "" {
		ttsReq.Model = modelID
	}
	if ttsReq.Audio.Format == "" {
		ttsReq.Audio = start.Audio
	}
	if ttsReq.Language == "" {
		ttsReq.Language = start.Language
	}
	if len(ttsReq.Extra) == 0 && len(start.Extra) > 0 {
		ttsReq.Extra = start.Extra
	}
	if err := normalizeSeedTTS3AudioAndVoice(&ttsReq); err != nil {
		return nil, err
	}
	if ttsReq.InputFormat == "ssml" || ttsReq.Extra["ssml"] != nil {
		if start.Mode == "stream" {
			// Single-shot WS mode="stream" falls back cleanly to HTTP streaming bridge which supports SSML.
			return nil, driver.ErrUnsupported
		}
		return nil, &driver.ParamError{Field: "input_format", Message: "豆包语音合成 3.0 双向流式模式不支持 SSML，请使用纯文本或单向流 (stream) / 同步 (sync) 模式"}
	}

	wsURL, err := buildSeedTTS3URL(seedTTS3BaseFor(cfg), ttsReq.Voice, "/streaming-input", true)
	if err != nil {
		return nil, err
	}
	initPayload, err := buildSeedTTS3Payload(ttsReq)
	if err != nil {
		return nil, err
	}
	hasHTTPOnly := initPayload["silence_duration"] != nil
	if vs, ok := initPayload["voice_settings"].(map[string]any); ok && vs["fidelity_boost"] != nil {
		hasHTTPOnly = true
	}
	if hasHTTPOnly {
		if start.Mode == "stream" {
			// Single-shot WS mode="stream" falls back cleanly to HTTP streaming bridge which supports silence_duration & fidelity_boost.
			return nil, driver.ErrUnsupported
		}
		return nil, &driver.ParamError{Field: "extra", Message: "豆包语音合成 3.0 双向流式模式不支持 silence_duration 或 fidelity_boost，请改用单向流 (stream) 或同步 (sync) 模式"}
	}
	delete(initPayload, "text")
	delete(initPayload, "ssml")
	initPayload["event"] = "init"

	h := http.Header{
		"X-Api-Key":    {key},
		"X-Request-Id": {uuid.NewString()},
	}
	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(handshake, wsURL, h)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	sess := &seedTTS3WSSession{socket: sock}
	if err := sess.writeJSON(handshake, initPayload); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	for {
		frame, rerr := sess.readFrame(handshake)
		if rerr != nil {
			_ = sock.CloseNow()
			return nil, rerr
		}
		switch frame.Event {
		case "ready":
			if frame.SessionID != "" {
				return sess, nil
			}
			_ = sock.CloseNow()
			return nil, errors.New("Doubao TTS 3.0 WS ready missing session_id")
		case "error":
			_ = sock.CloseNow()
			if frame.Error != nil && frame.Error.Code != "" {
				return nil, frame.upstreamError(http.StatusOK)
			}
			return nil, errors.New("Doubao TTS 3.0 WS init failed")
		default:
			_ = sock.CloseNow()
			return nil, fmt.Errorf("unexpected Doubao TTS 3.0 WS handshake event %q", frame.Event)
		}
	}
}

type seedTTS3WSSession struct {
	socket upstream.Socket
	closed atomic.Bool
}

func (s *seedTTS3WSSession) writeJSON(ctx context.Context, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, raw)
}

func (s *seedTTS3WSSession) readFrame(ctx context.Context) (seedTTS3Frame, error) {
	k, data, err := s.socket.Read(ctx)
	if err != nil {
		return seedTTS3Frame{}, err
	}
	if k != websocket.MessageText {
		return seedTTS3Frame{}, errors.New("Doubao TTS 3.0 WS returned non-text frame")
	}
	var frame seedTTS3Frame
	if err := json.Unmarshal(data, &frame); err != nil {
		return seedTTS3Frame{}, fmt.Errorf("malformed Doubao TTS 3.0 WS JSON: %w", err)
	}
	return frame, nil
}

func (s *seedTTS3WSSession) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		if in.Text == "" {
			return nil
		}
		return s.writeJSON(ctx, map[string]any{"event": "text", "content": in.Text})
	case "flush":
		return s.writeJSON(ctx, map[string]any{"event": "flush"})
	case "finish":
		return s.writeJSON(ctx, map[string]any{"event": "close"})
	case "cancel":
		_ = s.writeJSON(ctx, map[string]any{"event": "interrupt"})
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func (s *seedTTS3WSSession) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.closed.Load() {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		frame, err := s.readFrame(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		switch frame.Event {
		case "audio":
			if frame.Audio == "" {
				continue
			}
			chunk, err := base64.StdEncoding.DecodeString(frame.Audio)
			if err != nil {
				return driver.StreamEvent{}, fmt.Errorf("invalid Doubao TTS 3.0 WS audio: %w", err)
			}
			if len(chunk) > 0 {
				return driver.StreamEvent{Type: "audio", Audio: chunk}, nil
			}
		case "alignment":
			var startMS, endMS int64
			if len(frame.Words) > 0 {
				startMS = int64(math.Round(frame.Words[0].StartTime * 1000))
				endMS = int64(math.Round(frame.Words[len(frame.Words)-1].EndTime * 1000))
			}
			return driver.StreamEvent{
				Type:    "alignment",
				Text:    frame.Text,
				StartMS: startMS,
				EndMS:   endMS,
				Extra:   map[string]any{"words": frame.Words},
			}, nil
		case "final":
			if frame.Reason == "TTS_STREAM_FINAL_REASON_FLUSHED" {
				continue
			}
			if frame.IsFinal && frame.Reason == "TTS_STREAM_FINAL_REASON_CLOSED" {
				s.closed.Store(true)
				return driver.StreamEvent{Type: "done"}, nil
			}
			return driver.StreamEvent{}, fmt.Errorf("unexpected Doubao TTS 3.0 WS final reason %q", frame.Reason)
		case "error":
			if frame.Error != nil && frame.Error.Code != "" {
				return driver.StreamEvent{}, frame.upstreamError(http.StatusOK)
			}
			return driver.StreamEvent{}, errors.New("Doubao TTS 3.0 WS stream error")
		default:
			return driver.StreamEvent{}, fmt.Errorf("unexpected Doubao TTS 3.0 WS event %q", frame.Event)
		}
	}
}

func (s *seedTTS3WSSession) Close() error {
	s.closed.Store(true)
	return s.socket.CloseNow()
}
