package plugin

import (
	"bytes"
	"context"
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
	"time"

	"github.com/coder/websocket"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
)

// Client speaks Voice Plugin Protocol v1 over either a Unix Domain Socket or a remote HTTP(S) base URL.
type Client struct {
	baseURL  string // e.g., "http://plugin" (for UDS) or "http://127.0.0.1:9001"
	token    string
	httpCli  *http.Client
	streamCl *http.Client
	wsURL    string
	manifest driver.Manifest
}

func newUnixClient(socketPath, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socketPath)
	}
	tr := &http.Transport{
		DialContext:         dial,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{
		baseURL:  "http://plugin",
		wsURL:    "ws://plugin",
		token:    token,
		httpCli:  &http.Client{Transport: tr, Timeout: timeout},
		streamCl: &http.Client{Transport: tr}, // no total body timeout for streaming TTS / WS
	}
}

func newRemoteClient(rawURL, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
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
	return &Client{
		baseURL:  base,
		wsURL:    ws,
		token:    token,
		httpCli:  &http.Client{Transport: tr, Timeout: timeout},
		streamCl: &http.Client{Transport: tr},
	}
}

func (c *Client) applyAuth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

func (c *Client) FetchManifest(ctx context.Context, fallbackID, fallbackName string) (driver.Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/manifest", nil)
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
	for i := range m.StaticModels {
		if m.StaticModels[i].DisplayName == "" {
			m.StaticModels[i].DisplayName = m.StaticModels[i].ID
		}
		if len(m.StaticModels[i].Modes) == 0 {
			if m.StaticModels[i].Operation == "asr" {
				m.StaticModels[i].Modes = []string{"file"}
			} else {
				m.StaticModels[i].Modes = []string{"sync", "stream"}
			}
		}
	}
	c.manifest = m
	return m, nil
}

func (c *Client) Manifest() driver.Manifest {
	return c.manifest
}

func configPayload(cfg driver.ResolvedConfig) map[string]any {
	out := map[string]any{}
	for k, v := range cfg.Values {
		out[k] = v
	}
	if cfg.Region != "" {
		out["region"] = cfg.Region
	}
	if cfg.BaseURL != "" {
		out["base_url"] = cfg.BaseURL
	}
	return out
}

func (c *Client) HealthCheck(ctx context.Context, cfg driver.ResolvedConfig) error {
	body, _ := json.Marshal(map[string]any{"config": configPayload(cfg)})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/health", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 405 {
		// Plugin didn't implement custom /health; fall back to /manifest liveness.
		_, merr := c.FetchManifest(ctx, c.manifest.ID, c.manifest.Name)
		return merr
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return parsePluginError(resp.StatusCode, b, resp.Header)
	}
	return nil
}

func (c *Client) ListModels(ctx context.Context, cfg driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	body, _ := json.Marshal(map[string]any{"config": configPayload(cfg)})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/models", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 405 || resp.StatusCode == 501 {
		return c.manifest.StaticModels, nil
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, parsePluginError(resp.StatusCode, b, resp.Header)
	}
	var out struct {
		Models []driver.ModelSpec `json:"models"`
		Data   []driver.ModelSpec `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Models) > 0 {
		return out.Models, nil
	}
	if len(out.Data) > 0 {
		return out.Data, nil
	}
	return c.manifest.StaticModels, nil
}

func (c *Client) ListVoices(ctx context.Context, cfg driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	body, _ := json.Marshal(map[string]any{
		"config":   configPayload(cfg),
		"model_id": modelID,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/voices", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 405 || resp.StatusCode == 501 {
		return nil, nil
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, parsePluginError(resp.StatusCode, b, resp.Header)
	}
	var out struct {
		Voices []driver.VoiceSpec `json:"voices"`
		Data   []driver.VoiceSpec `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Voices) > 0 {
		return out.Voices, nil
	}
	return out.Data, nil
}

func (c *Client) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	payload := map[string]any{
		"config":       configPayload(cfg),
		"model":        req.Model,
		"voice":        req.Voice,
		"input":        req.Input,
		"input_format": req.InputFormat,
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
	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/tts", bytes.NewReader(raw))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.applyAuth(httpReq)
	resp, err := c.streamCl.Do(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if resp.StatusCode == 501 {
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
		"config":     configPayload(cfg),
		"model":      req.Model,
		"language":   req.Language,
		"prompt":     req.Prompt,
		"timestamps": req.Timestamps,
		"diarize":    req.Diarize,
		"audio_info": map[string]any{
			"format":      req.AudioInfo.Format.Format,
			"sample_rate": req.AudioInfo.Format.SampleRate,
			"channels":    req.AudioInfo.Format.Channels,
			"duration_ms": req.AudioInfo.Duration.Milliseconds(),
		},
		"extra": req.Extra,
	}
	metaJSON, _ := json.Marshal(meta)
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

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/asr", &body)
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
	if resp.StatusCode == 404 || resp.StatusCode == 501 {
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
		HTTPClient: c.streamCl,
		HTTPHeader: hdr,
	})
	if err != nil {
		if resp != nil && (resp.StatusCode == 404 || resp.StatusCode == 501) {
			return nil, driver.ErrUnsupported
		}
		return nil, err
	}
	conn.SetReadLimit(4 << 20)

	initFrame := map[string]any{
		"type":      "start",
		"config":    configPayload(cfg),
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
		Type      string         `json:"type"`
		SegmentID string         `json:"segment_id"`
		Text      string         `json:"text"`
		Speaker   string         `json:"speaker"`
		StartMS   int64          `json:"start_ms"`
		EndMS     int64          `json:"end_ms"`
		Message   string         `json:"message"`
		Code      string         `json:"code"`
		Extra     map[string]any `json:"extra"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return driver.StreamEvent{}, err
	}
	if ev.Type == "error" {
		code := ev.Code
		if code == "" {
			code = "PLUGIN_STREAM_ERROR"
		}
		return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: code, Message: ev.Message}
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
	var retryAfter time.Duration
	if ra := hdr.Get("Retry-After"); ra != "" {
		if sec, err := strconv.Atoi(strings.TrimSpace(ra)); err == nil && sec > 0 {
			retryAfter = time.Duration(sec) * time.Second
		}
	}
	return &driver.UpstreamError{
		Status:     status,
		Code:       code,
		Message:    msg,
		RetryAfter: retryAfter,
	}
}

// Verify interface compliance at compile time.
var (
	_ driver.Driver        = (*Client)(nil)
	_ driver.HealthChecker = (*Client)(nil)
	_ media.Format         = media.Format{}
)
