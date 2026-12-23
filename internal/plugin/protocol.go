package plugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

// Client speaks Voice Plugin Protocol v1 over either a Unix Domain Socket or a remote HTTP(S) base URL.
type Client struct {
	baseURL      string // e.g., "http://plugin" (for UDS) or "http://127.0.0.1:9001"
	wsURL        string
	token        string
	transport    *http.Transport
	httpCli      *http.Client // no fixed timeout; RPC calls derive per-request timeout atomically
	timeoutNanos atomic.Int64

	manifestMu sync.RWMutex
	manifest   driver.Manifest
	options    map[string]any
}

func newClient(baseURL, wsURL, token string, tr *http.Transport, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	c := &Client{
		baseURL:   baseURL,
		wsURL:     wsURL,
		token:     token,
		transport: tr,
		httpCli:   &http.Client{Transport: tr},
	}
	c.timeoutNanos.Store(int64(timeout))
	return c
}

func newUnixClient(socketPath, token string, timeout time.Duration) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	}
	return newClient("http://plugin", "ws://plugin", token, tr, timeout)
}

func newRemoteClient(rawURL, token string, timeout time.Duration) *Client {
	base := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	ws := base
	switch {
	case strings.HasPrefix(ws, "https://"):
		ws = "wss://" + strings.TrimPrefix(ws, "https://")
	case strings.HasPrefix(ws, "http://"):
		ws = "ws://" + strings.TrimPrefix(ws, "http://")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = 32
	tr.MaxIdleConnsPerHost = 16
	return newClient(base, ws, token, tr, timeout)
}

func (c *Client) CloseIdleConnections() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

func (c *Client) withRPCTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	d := time.Duration(c.timeoutNanos.Load())
	if d <= 0 {
		d = 30 * time.Second
	}
	return context.WithTimeout(ctx, d)
}

func (c *Client) applyAuth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

func isUnsupportedStatus(status int) bool {
	return status == 404 || status == 405 || status == 501
}

// postJSON sends a JSON POST RPC with the client's configured timeout, returning (body, supported, err).
// supported=false means the plugin returned 404/405/501.
func (c *Client) postJSON(ctx context.Context, path string, payload any, limit int64) ([]byte, bool, error) {
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, true, err
	}
	rctx, cancel := c.withRPCTimeout(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, c.baseURL+path, bytes.NewReader(rawReq))
	if err != nil {
		return nil, true, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	if isUnsupportedStatus(resp.StatusCode) {
		return nil, false, nil
	}
	readLimit := limit
	if resp.StatusCode >= 300 {
		readLimit = min(readLimit, 4096)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, readLimit))
	if err != nil {
		return nil, true, err
	}
	if resp.StatusCode >= 300 {
		return nil, true, parsePluginError(resp.StatusCode, raw, resp.Header)
	}
	return raw, true, nil
}

// ProbeManifest fetches and normalizes /manifest without mutating the client's published manifest.
func (c *Client) ProbeManifest(ctx context.Context, fallbackID, fallbackName string) (driver.Manifest, error) {
	rctx, cancel := c.withRPCTimeout(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, c.baseURL+"/manifest", nil)
	if err != nil {
		return driver.Manifest{}, err
	}
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return driver.Manifest{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return driver.Manifest{}, fmt.Errorf("plugin /manifest returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var m driver.Manifest
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return driver.Manifest{}, fmt.Errorf("decode plugin manifest: %w", err)
	}
	if m.ID == "" {
		m.ID = fallbackID
	}
	if m.ID == "" {
		return driver.Manifest{}, errors.New("plugin manifest missing id")
	}
	if m.Name == "" {
		m.Name = fallbackName
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	m.Category = "plugin"
	if m.ProtocolVersion == "" {
		m.ProtocolVersion = "1"
	}
	if len(m.Roles) == 0 {
		m.Roles = []string{"driver"}
	}
	if m.EndpointMode == "" {
		m.EndpointMode = driver.EndpointOptional
	}
	normalizePluginModels(m.StaticModels)
	return m, nil
}

func (c *Client) SetManifest(m driver.Manifest) {
	c.manifestMu.Lock()
	c.manifest = m
	c.manifestMu.Unlock()
}

func (c *Client) SetOptions(opts map[string]any) {
	c.manifestMu.Lock()
	if len(opts) == 0 {
		c.options = nil
	} else {
		c.options = cloneOptions(opts)
	}
	c.manifestMu.Unlock()
}

func (c *Client) SetTimeout(d time.Duration) {
	if d > 0 {
		c.timeoutNanos.Store(int64(d))
	}
}

func (c *Client) FetchManifest(ctx context.Context, fallbackID, fallbackName string) (driver.Manifest, error) {
	m, err := c.ProbeManifest(ctx, fallbackID, fallbackName)
	if err != nil {
		return driver.Manifest{}, err
	}
	c.SetManifest(m)
	return m, nil
}

func normalizePluginModels(models []driver.ModelSpec) {
	for i := range models {
		if models[i].DisplayName == "" {
			models[i].DisplayName = models[i].ID
		}
		if len(models[i].Modes) == 0 {
			if models[i].Operation == "asr" {
				models[i].Modes = []string{"file"}
			} else {
				models[i].Modes = []string{"sync"}
			}
		}
	}
}

func (c *Client) Manifest() driver.Manifest {
	c.manifestMu.RLock()
	defer c.manifestMu.RUnlock()
	return c.manifest
}

func (c *Client) configPayload(cfg driver.ResolvedConfig) map[string]any {
	out := map[string]any{}
	for k, v := range cfg.Values {
		out[k] = v
	}
	if cfg.Region != "" {
		if _, exists := out["region"]; !exists {
			out["region"] = cfg.Region
		}
	}
	resolvedBase := driver.ResolveRegionEndpoint(c.Manifest(), cfg.Region, cfg.BaseURL, "")
	if resolvedBase != "" {
		if _, exists := out["base_url"]; !exists {
			out["base_url"] = resolvedBase
		}
	}
	meta := map[string]any{
		"provider_id":     cfg.ProviderID,
		"account_id":      cfg.AccountID,
		"fingerprint":     cfg.Fingerprint,
		"region":          cfg.Region,
		"base_url":        resolvedBase,
		"custom_base_url": strings.TrimSpace(cfg.BaseURL),
	}
	if opts := c.optionsSnapshot(); len(opts) > 0 {
		meta["plugin_options"] = opts
	}
	out["_meta"] = meta
	return out
}

func (c *Client) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	_, supported, err := c.postJSON(ctx, "/health", map[string]any{"config": c.configPayload(cfg)}, 4096)
	if err != nil {
		return err
	}
	if !supported {
		// Plugin didn't implement credential /health probe: verify process liveness via read-only /manifest,
		// then return ErrUnsupported so Admin API reports probed=false rather than fake-green auth.
		cur := c.Manifest()
		if _, merr := c.ProbeManifest(ctx, cur.ID, cur.Name); merr != nil {
			return merr
		}
		return driver.ErrUnsupported
	}
	return nil
}

func (c *Client) ListModels(ctx context.Context, cfg driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	raw, supported, err := c.postJSON(ctx, "/models", map[string]any{"config": c.configPayload(cfg)}, 8<<20)
	if err != nil {
		return nil, err
	}
	if !supported {
		return c.Manifest().StaticModels, nil
	}
	var out struct {
		Models []driver.ModelSpec `json:"models"`
		Data   []driver.ModelSpec `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Models) > 0 {
		normalizePluginModels(out.Models)
		return out.Models, nil
	}
	if len(out.Data) > 0 {
		normalizePluginModels(out.Data)
		return out.Data, nil
	}
	return c.Manifest().StaticModels, nil
}

func (c *Client) ListVoices(ctx context.Context, cfg driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	raw, supported, err := c.postJSON(ctx, "/voices", map[string]any{
		"config":   c.configPayload(cfg),
		"model_id": modelID,
	}, 8<<20)
	if err != nil {
		return nil, err
	}
	if !supported {
		return nil, driver.ErrUnsupported
	}
	var out struct {
		Voices []driver.VoiceSpec `json:"voices"`
		Data   []driver.VoiceSpec `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Voices) > 0 {
		return out.Voices, nil
	}
	return out.Data, nil
}

func (c *Client) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	payload := map[string]any{
		"config":       c.configPayload(cfg),
		"model":        req.Model,
		"voice":        req.Voice,
		"input":        req.Input,
		"input_format": req.InputFormat,
		"mode":         req.Mode,
		"audio":        req.Audio,
		"language":     req.Language,
		"instructions": req.Instructions,
		"extra":        req.Extra,
	}
	if req.Speed != nil {
		payload["speed"] = *req.Speed
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/tts", bytes.NewReader(raw))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.applyAuth(httpReq)
	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if isUnsupportedStatus(resp.StatusCode) {
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, driver.ErrUnsupported
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, driver.AudioMeta{}, parsePluginError(resp.StatusCode, b, resp.Header)
	}

	af := req.Audio
	if v := strings.TrimSpace(resp.Header.Get("X-Audio-Format")); v != "" {
		af.Format = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-Audio-Sample-Rate"))); err == nil && v > 0 {
		af.SampleRate = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-Audio-Channels"))); err == nil && v > 0 {
		af.Channels = v
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = driver.ContentTypeForFormat(af.Format)
	}
	return resp.Body, driver.AudioMeta{Format: af, ContentType: ct}, nil
}

func (c *Client) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	meta := map[string]any{
		"config":     c.configPayload(cfg),
		"model":      req.Model,
		"language":   req.Language,
		"prompt":     req.Prompt,
		"timestamps": req.Timestamps,
		"diarize":    req.Diarize,
		"audio_info": map[string]any{
			"format":      req.AudioInfo.Format.Format,
			"sample_rate": req.AudioInfo.Format.SampleRate,
			"channels":    req.AudioInfo.Format.Channels,
			"codec":       req.AudioInfo.Codec,
			"duration_ms": req.AudioInfo.Duration.Milliseconds(),
		},
		"extra": req.Extra,
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.WriteField("payload", string(metaJSON)); err != nil {
		return driver.Transcript{}, err
	}
	filename := req.Filename
	if filename == "" {
		filename = "audio.wav"
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return driver.Transcript{}, err
	}
	if _, err := io.Copy(fw, req.Reader); err != nil {
		return driver.Transcript{}, err
	}
	if err := mw.Close(); err != nil {
		return driver.Transcript{}, err
	}

	rctx, cancel := c.withRPCTimeout(ctx)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(rctx, http.MethodPost, c.baseURL+"/asr", &body)
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	c.applyAuth(httpReq)
	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return driver.Transcript{}, err
	}
	defer resp.Body.Close()
	if isUnsupportedStatus(resp.StatusCode) {
		return driver.Transcript{}, driver.ErrUnsupported
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return driver.Transcript{}, parsePluginError(resp.StatusCode, b, resp.Header)
	}
	var tr driver.Transcript
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode plugin transcript: %w", err)
	}
	return tr, nil
}

func (c *Client) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	hdr := http.Header{}
	if c.token != "" {
		hdr.Set("Authorization", "Bearer "+c.token)
	}
	conn, resp, err := websocket.Dial(ctx, c.wsURL+"/stream", &websocket.DialOptions{
		HTTPClient: c.httpCli,
		HTTPHeader: hdr,
	})
	if err != nil {
		if resp != nil {
			defer func() {
				if resp.Body != nil {
					_ = resp.Body.Close()
				}
			}()
			if isUnsupportedStatus(resp.StatusCode) {
				return nil, driver.ErrUnsupported
			}
			if resp.StatusCode >= 300 {
				var body []byte
				if resp.Body != nil {
					body, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
				}
				return nil, parsePluginError(resp.StatusCode, body, resp.Header)
			}
		}
		return nil, err
	}
	conn.SetReadLimit(4 << 20)

	initFrame := map[string]any{
		"type":      "start",
		"config":    c.configPayload(cfg),
		"operation": start.Operation,
		"mode":      start.Mode,
		"model":     start.Model,
		"audio":     start.Audio,
		"language":  start.Language,
		"extra":     start.Extra,
	}
	if start.Operation == "tts" {
		ttsMap := map[string]any{
			"model":        start.TTS.Model,
			"voice":        start.TTS.Voice,
			"input":        start.TTS.Input,
			"input_format": start.TTS.InputFormat,
			"mode":         start.TTS.Mode,
			"audio":        start.TTS.Audio,
			"language":     start.TTS.Language,
			"instructions": start.TTS.Instructions,
			"extra":        start.TTS.Extra,
		}
		if start.TTS.Speed != nil {
			ttsMap["speed"] = *start.TTS.Speed
		}
		initFrame["tts"] = ttsMap
	}
	b, _ := json.Marshal(initFrame)
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		_ = conn.CloseNow()
		return nil, err
	}
	return &wsPluginSession{conn: conn}, nil
}

type wsPluginSession struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *wsPluginSession) Send(ctx context.Context, in driver.StreamInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Type == "audio" {
		return s.conn.Write(ctx, websocket.MessageBinary, in.Audio)
	}
	b, _ := json.Marshal(map[string]any{
		"type": in.Type,
		"text": in.Text,
	})
	return s.conn.Write(ctx, websocket.MessageText, b)
}

func (s *wsPluginSession) Recv(ctx context.Context) (driver.StreamEvent, error) {
	mt, raw, err := s.conn.Read(ctx)
	if err != nil {
		if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
			return driver.StreamEvent{Type: "done"}, nil
		}
		return driver.StreamEvent{}, err
	}
	if mt == websocket.MessageBinary {
		return driver.StreamEvent{Type: "audio", Audio: raw}, nil
	}
	var ev struct {
		Type       string         `json:"type"`
		SegmentID  string         `json:"segment_id"`
		Text       string         `json:"text"`
		Speaker    string         `json:"speaker"`
		StartMS    int64          `json:"start_ms"`
		EndMS      int64          `json:"end_ms"`
		Message    string         `json:"message"`
		Code       string         `json:"code"`
		Status     int            `json:"status"`
		RetryAfter int            `json:"retry_after"`
		Extra      map[string]any `json:"extra"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return driver.StreamEvent{}, err
	}
	if ev.Type == "error" {
		code := ev.Code
		if code == "" {
			code = "PLUGIN_STREAM_ERROR"
		}
		status := ev.Status
		if status < 400 || status > 599 {
			status = 502
		}
		var retryAfter time.Duration
		if ev.RetryAfter > 0 {
			retryAfter = time.Duration(ev.RetryAfter) * time.Second
		}
		return driver.StreamEvent{}, &driver.UpstreamError{
			Status:     status,
			Code:       code,
			Message:    ev.Message,
			RetryAfter: retryAfter,
		}
	}
	return driver.StreamEvent{
		Type:      ev.Type,
		SegmentID: ev.SegmentID,
		Text:      ev.Text,
		Speaker:   ev.Speaker,
		StartMS:   ev.StartMS,
		EndMS:     ev.EndMS,
		Extra:     ev.Extra,
	}, nil
}

func (s *wsPluginSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.Close(websocket.StatusNormalClosure, "bye")
}

func parsePluginError(status int, body []byte, hdr http.Header) error {
	code := "PLUGIN_ERROR"
	msg := strings.TrimSpace(string(body))
	var parsed struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error != nil {
			if parsed.Error.Code != "" {
				code = parsed.Error.Code
			}
			if parsed.Error.Message != "" {
				msg = parsed.Error.Message
			}
		} else {
			if parsed.Code != "" {
				code = parsed.Code
			}
			if parsed.Message != "" {
				msg = parsed.Message
			}
		}
	}
	if msg == "" {
		msg = fmt.Sprintf("plugin HTTP %d", status)
	}
	return &driver.UpstreamError{
		Status:     status,
		Code:       code,
		Message:    msg,
		RetryAfter: upstream.ParseRetryAfter(hdr),
	}
}

type pluginVoiceResponse struct {
	VoiceID            string         `json:"voice_id"`
	Name               string         `json:"name"`
	Source             string         `json:"source"`
	Status             string         `json:"status"`
	StatusMessage      string         `json:"status_message"`
	ModelScoped        bool           `json:"model_scoped"`
	PreviewAudioBase64 string         `json:"preview_audio_base64"`
	PreviewAudio       string         `json:"preview_audio"` // alias accepted from plugins
	PreviewFormat      string         `json:"preview_format"`
	PreviewURL         string         `json:"preview_url"`
	Languages          []string       `json:"languages"`
	Metadata           map[string]any `json:"metadata"`
}

func (r pluginVoiceResponse) toDriverResult(defaultSource string) driver.VoiceResult {
	src := strings.TrimSpace(r.Source)
	if src == "" {
		src = defaultSource
	}
	st := strings.TrimSpace(r.Status)
	if st == "" {
		st = "ready"
	}
	var preview []byte
	rawB64 := strings.TrimSpace(r.PreviewAudioBase64)
	if rawB64 == "" {
		rawB64 = strings.TrimSpace(r.PreviewAudio)
	}
	if rawB64 != "" {
		if idx := strings.Index(rawB64, ","); idx > 0 && strings.HasPrefix(strings.ToLower(rawB64), "data:") {
			rawB64 = rawB64[idx+1:]
		}
		if b, err := base64.StdEncoding.DecodeString(rawB64); err == nil {
			preview = b
		}
	}
	return driver.VoiceResult{
		VoiceID:       strings.TrimSpace(r.VoiceID),
		Name:          strings.TrimSpace(r.Name),
		Source:        src,
		Status:        st,
		StatusMessage: strings.TrimSpace(r.StatusMessage),
		ModelScoped:   r.ModelScoped,
		PreviewAudio:  preview,
		PreviewFormat: strings.TrimSpace(r.PreviewFormat),
		PreviewURL:    strings.TrimSpace(r.PreviewURL),
		Languages:     r.Languages,
		Metadata:      r.Metadata,
	}
}

func decodePluginVoiceResult(raw []byte, path, defaultSource string, requireID bool) (driver.VoiceResult, error) {
	var out pluginVoiceResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return driver.VoiceResult{}, fmt.Errorf("decode plugin %s: %w", path, err)
	}
	res := out.toDriverResult(defaultSource)
	if requireID && res.VoiceID == "" {
		return driver.VoiceResult{}, &driver.UpstreamError{Status: 502, Code: "PLUGIN_ERROR", Message: "插件 " + path + " 未返回 voice_id"}
	}
	return res, nil
}

func (c *Client) CloneVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceCloneRequest) (driver.VoiceResult, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	payloadBytes, err := json.Marshal(map[string]any{
		"config":       c.configPayload(cfg),
		"model":        req.Model,
		"voice_id":     req.VoiceID,
		"name":         req.Name,
		"audio_url":    req.AudioURL,
		"audio_format": req.AudioFormat,
		"prompt_text":  req.PromptText,
		"preview_text": req.PreviewText,
		"language":     req.Language,
		"extra":        req.Extra,
	})
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if err := mw.WriteField("payload", string(payloadBytes)); err != nil {
		return driver.VoiceResult{}, err
	}
	if len(req.Audio) > 0 {
		fn := req.Filename
		if fn == "" {
			ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.AudioFormat)), ".")
			if ext == "" {
				ext = "wav"
			}
			fn = "sample." + ext
		}
		fw, err := mw.CreateFormFile("file", fn)
		if err != nil {
			return driver.VoiceResult{}, err
		}
		if _, err := fw.Write(req.Audio); err != nil {
			return driver.VoiceResult{}, err
		}
	}
	if err := mw.Close(); err != nil {
		return driver.VoiceResult{}, err
	}

	rctx, cancel := c.withRPCTimeout(ctx)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(rctx, http.MethodPost, c.baseURL+"/voices/clone", &body)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	c.applyAuth(httpReq)
	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	defer resp.Body.Close()
	if isUnsupportedStatus(resp.StatusCode) {
		return driver.VoiceResult{}, driver.ErrUnsupported
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 48<<20))
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if resp.StatusCode >= 300 {
		return driver.VoiceResult{}, parsePluginError(resp.StatusCode, raw, resp.Header)
	}
	return decodePluginVoiceResult(raw, "/voices/clone", "clone", true)
}

func (c *Client) DesignVoice(ctx context.Context, cfg driver.ResolvedConfig, req driver.VoiceDesignRequest) (driver.VoiceResult, error) {
	raw, supported, err := c.postJSON(ctx, "/voices/design", map[string]any{
		"config":       c.configPayload(cfg),
		"model":        req.Model,
		"voice_id":     req.VoiceID,
		"name":         req.Name,
		"prompt":       req.Prompt,
		"preview_text": req.PreviewText,
		"language":     req.Language,
		"extra":        req.Extra,
	}, 48<<20)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if !supported {
		return driver.VoiceResult{}, driver.ErrUnsupported
	}
	return decodePluginVoiceResult(raw, "/voices/design", "design", true)
}

func (c *Client) GetVoiceStatus(ctx context.Context, cfg driver.ResolvedConfig, modelID, voiceID string, meta map[string]any) (driver.VoiceResult, error) {
	raw, supported, err := c.postJSON(ctx, "/voices/status", map[string]any{
		"config":   c.configPayload(cfg),
		"model":    modelID,
		"voice_id": voiceID,
		"metadata": meta,
	}, 4<<20)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if !supported {
		return driver.VoiceResult{}, driver.ErrUnsupported
	}
	res, err := decodePluginVoiceResult(raw, "/voices/status", "", false)
	if err != nil {
		return driver.VoiceResult{}, err
	}
	if res.VoiceID == "" {
		res.VoiceID = voiceID
	}
	return res, nil
}

func (c *Client) DeleteVoice(ctx context.Context, cfg driver.ResolvedConfig, modelID, voiceID, source string, meta map[string]any) error {
	_, supported, err := c.postJSON(ctx, "/voices/delete", map[string]any{
		"config":   c.configPayload(cfg),
		"model":    modelID,
		"voice_id": voiceID,
		"source":   source,
		"metadata": meta,
	}, 4096)
	if err != nil {
		return err
	}
	if !supported {
		return driver.ErrUnsupported
	}
	return nil
}

// Verify interface compliance at compile time.
var (
	_ driver.Driver        = (*Client)(nil)
	_ driver.HealthChecker = (*Client)(nil)
	_ driver.VoiceCloner   = (*Client)(nil)
	_ driver.VoiceDesigner = (*Client)(nil)
	_ driver.VoiceManager  = (*Client)(nil)
)
