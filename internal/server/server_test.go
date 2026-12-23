package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/config"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/store"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "gateway.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")
	app, err := Open(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(app.Close)
	return app
}

func makeTestWAV(sampleRate, numSamples int) []byte {
	dataBytes := numSamples * 2
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataBytes))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataBytes))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataBytes))
	pcm := make([]byte, dataBytes)
	for i := 0; i < numSamples; i++ {
		v := int16((i % 64) * 200)
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
	}
	buf.Write(pcm)
	return buf.Bytes()
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any, cookies []*http.Cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func setupAdmin(t *testing.T, app *App) []*http.Cookie {
	t.Helper()
	rec := doJSON(t, app.Admin, "POST", "/admin/api/auth/setup", map[string]any{
		"username": "admin",
		"password": "super-secret-password-123",
	}, nil, "")
	if rec.Code != 200 && rec.Code != 201 {
		t.Fatalf("admin setup failed: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Result().Cookies()
}

func createAPIKey(t *testing.T, app *App, cookies []*http.Cookie, name string) string {
	t.Helper()
	rec := doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name": name,
	}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("create api key failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.APIKey
}

func TestOpenAICompatAccountProbeAndFailover(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	var seenSpeechBody map[string]any
	var speechMu sync.Mutex
	var key1Hits atomic.Int32
	var key2Hits atomic.Int32

	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "Bearer key-rate-limited" {
			key1Hits.Add(1)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limit"}}`))
			return
		}
		if auth == "Bearer key-healthy" {
			key2Hits.Add(1)
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"kokoro"},{"id":"whisper-1"}]}`))
		case "/v1/audio/speech":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			speechMu.Lock()
			seenSpeechBody = body
			speechMu.Unlock()
			w.Header().Set("Content-Type", "audio/mpeg")
			w.WriteHeader(200)
			_, _ = w.Write([]byte("ID3\x03\x00\x00\x00\x00\x00\x00mock-mp3-stream-bytes"))
		case "/v1/audio/transcriptions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"hello v3 gateway","language":"en","duration":1.5,"segments":[{"start":0.0,"end":1.5,"text":"hello v3 gateway"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockUpstream.Close()

	// Step 1: Configure an OpenAI-compatible instance
	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat", map[string]any{
		"driver_id": "openai_compat",
		"name":      "Local Mock TTS/ASR",
		"base_url":  mockUpstream.URL + "/v1",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert provider failed: %d %s", rec.Code, rec.Body.String())
	}

	addAccount(t, app, cookies, "openai_compat", "A", map[string]any{"api_key": "key-rate-limited"}, 1)
	b := addAccount(t, app, cookies, "openai_compat", "B", map[string]any{"api_key": "key-healthy"}, 20)
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/openai_compat/accounts/"+b.ID+"/test", nil, cookies, "")
	if rec.Code != 200 || key1Hits.Load() != 0 || key2Hits.Load() != 1 {
		t.Fatalf("probe must use selected account B: %d, A=%d B=%d", rec.Code, key1Hits.Load(), key2Hits.Load())
	}
	key2Hits.Store(0)

	// Step 2: Enable TTS model (kokoro) and ASR model (whisper-1)
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":       "kokoro",
		"operation":      "tts",
		"display_name":   "Kokoro TTS",
		"enabled":        true,
		"voice_policy":   "selected",
		"default_voice":  "af_heart",
		"enabled_voices": []string{"af_heart"},
		"custom_voices":  []map[string]any{{"id": "af_heart", "name": "Heart"}},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("enable tts model failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":     "whisper-1",
		"operation":    "asr",
		"display_name": "Whisper Mock",
		"enabled":      true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("enable asr model failed: %d %s", rec.Code, rec.Body.String())
	}

	// Voice preview endpoint must not exist (no billable real-time synthesis from voice audition).
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/openai_compat/voices/preview", map[string]any{
		"model_id": "kokoro",
		"voice_id": "af_heart",
		"text":     "Audition test",
	}, cookies, "")
	if rec.Code != 404 {
		t.Fatalf("expected /voices/preview to be removed (404), got %d %s", rec.Code, rec.Body.String())
	}

	// Zero-prerequisite Admin Playground synthesis (no external API key created yet!) + 429 key failover.
	rec = doJSON(t, app.Admin, "POST", "/admin/api/playground/speech", map[string]any{
		"model": "openai_compat/kokoro",
		"voice": "af_heart",
		"input": "Playground failover test",
	}, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "mock-mp3-stream-bytes") {
		t.Fatalf("playground speech failed: %d %s", rec.Code, rec.Body.String())
	}
	if key1Hits.Load() != 1 || key2Hits.Load() != 1 {
		t.Fatalf("expected 429 failover from key1 to key2, got key1=%d key2=%d", key1Hits.Load(), key2Hits.Load())
	}

	rec = doJSON(t, app.Admin, "GET", "/admin/api/playground/models", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "openai_compat/kokoro") {
		t.Fatalf("playground models failed: %d %s", rec.Code, rec.Body.String())
	}

	// Step 3: Create external API key and call business OpenAI-compatible surface
	apiKey := createAPIKey(t, app, cookies, "test-client")

	// GET /v1/models & /v1/audio/models & /v1/audio/voices
	rec = doJSON(t, app.Business, "GET", "/v1/models", nil, nil, apiKey)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "openai_compat/kokoro") {
		t.Fatalf("GET /v1/models failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Business, "GET", "/v1/audio/voices?model=openai_compat/kokoro", nil, nil, apiKey)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "af_heart") {
		t.Fatalf("GET /v1/audio/voices failed: %d %s", rec.Code, rec.Body.String())
	}
	var voicesResp struct {
		Model             string         `json:"model"`
		DefaultVoice      string         `json:"default_voice"`
		Audio             map[string]any `json:"audio"`
		Params            map[string]any `json:"params"`
		ExtraParams       map[string]any `json:"extra_params"`
		AllowUnknownExtra bool           `json:"allow_unknown_extra"`
		Data              []any          `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &voicesResp); err != nil {
		t.Fatalf("decode /v1/audio/voices response: %v", err)
	}
	if voicesResp.Audio == nil || voicesResp.Params["speed"] == nil || !voicesResp.AllowUnknownExtra {
		t.Fatalf("expected top-level model param guidance in /v1/audio/voices, got: %s", rec.Body.String())
	}

	// Streaming POST /v1/audio/speech (Style A) with future unknown extra + reserved-key attempt
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":  "openai_compat/kokoro",
		"input":  "Hello world",
		"voice":  "af_heart",
		"stream": true,
		"audio":  map[string]any{"format": "mp3"},
		"extra": map[string]any{
			"future_vendor_knob": 42,
			"model":              "hacked-model-should-be-overwritten",
		},
	}, nil, apiKey)
	if rec.Code != 200 {
		t.Fatalf("POST /v1/audio/speech failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Voice-Mode") != "stream" {
		t.Fatalf("expected X-Voice-Mode=stream, got %q", rec.Header().Get("X-Voice-Mode"))
	}
	if !strings.Contains(rec.Body.String(), "mock-mp3-stream-bytes") {
		t.Fatalf("unexpected audio stream body: %q", rec.Body.String())
	}
	// Verify key1 remained in cooldown and wasn't hit again!
	if key1Hits.Load() != 1 {
		t.Fatalf("expected key1 to stay in cooldown, got %d hits", key1Hits.Load())
	}
	// Verify unknown extra passthrough + reserved-key protection
	speechMu.Lock()
	if seenSpeechBody["model"] != "kokoro" {
		t.Fatalf("reserved field model was overwritten: %v", seenSpeechBody["model"])
	}
	if seenSpeechBody["future_vendor_knob"] != float64(42) {
		t.Fatalf("unknown extra param not passed through: %v", seenSpeechBody)
	}
	speechMu.Unlock()

	// Sync binary mode returns Content-Length and X-Voice-Mode=sync.
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":    "openai_compat/kokoro",
		"input":    "Hello sync",
		"stream":   false,
		"encoding": "binary",
	}, nil, apiKey)
	if rec.Code != 200 || rec.Header().Get("X-Voice-Mode") != "sync" || rec.Header().Get("Content-Length") == "" {
		t.Fatalf("sync binary speech failed: %d mode=%q cl=%q %s", rec.Code, rec.Header().Get("X-Voice-Mode"), rec.Header().Get("Content-Length"), rec.Body.String())
	}

	// stream:true + encoding:json must be rejected with 422.
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":    "openai_compat/kokoro",
		"input":    "Hello invalid combo",
		"stream":   true,
		"encoding": "json",
	}, nil, apiKey)
	if rec.Code != 422 {
		t.Fatalf("expected 422 for stream=true+encoding=json, got %d %s", rec.Code, rec.Body.String())
	}

	// Invalid known param (speed out of range) -> actionable 422
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "openai_compat/kokoro",
		"input": "Hello",
		"speed": 99.0,
	}, nil, apiKey)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "INVALID_PARAMETER") {
		t.Fatalf("expected 422 INVALID_PARAMETER for bad speed, got %d %s", rec.Code, rec.Body.String())
	}

	// JSON Base64 response mode (Style A encoding="json")
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":    "openai_compat/kokoro",
		"input":    "Hello json",
		"encoding": "json",
	}, nil, apiKey)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"audio":`) {
		t.Fatalf("json encoding failed: %d %s", rec.Code, rec.Body.String())
	}

	// ASR multipart upload returns Style A pure native JSON + X-Voice-TTFA-MS
	wav := makeTestWAV(16000, 16000)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", "openai_compat/whisper-1")
	fw, _ := mw.CreateFormFile("file", "sample.wav")
	_, _ = fw.Write(wav)
	_ = mw.Close()

	req := httptest.NewRequest("POST", "/v1/audio/transcriptions", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+apiKey)
	w := httptest.NewRecorder()
	app.Business.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "hello v3 gateway") || w.Header().Get("X-Voice-TTFA-MS") == "" {
		t.Fatalf("ASR failed: %d ttfa=%q %s", w.Code, w.Header().Get("X-Voice-TTFA-MS"), w.Body.String())
	}

	// Zero-DB hot path resilience: close SQLite completely, /v1/audio/speech MUST still return 200!
	if err := app.Store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "openai_compat/kokoro",
		"input": "Still alive without DB!",
	}, nil, apiKey)
	if rec.Code != 200 {
		t.Fatalf("hot path failed after DB closed: %d %s", rec.Code, rec.Body.String())
	}
}

type mockStreamDriver struct {
	id       string
	failASR  bool
	lastEx   map[string]any
	audioOut []byte
}

func (m *mockStreamDriver) Manifest() driver.Manifest {
	minSpeed, maxSpeed := 0.5, 2.0
	return driver.Manifest{
		ID:           m.id,
		Name:         "Mock " + m.id,
		Category:     "plugin",
		OptionalAuth: true,
		Capabilities: driver.Capabilities{StreamingTTS: true, DuplexTTS: true, RealtimeASR: true},
		StaticModels: []driver.ModelSpec{
			{
				ID: "tts-mock", DisplayName: "Mock TTS", Operation: "tts",
				Modes: []string{"sync", "stream", "duplex"},
				Audio: driver.AudioSpec{
					Formats: []string{"pcm", "wav"}, SampleRates: []int{16000}, Channels: []int{1},
					Default: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
				},
				Params: map[string]driver.ParamSpec{
					"speed": {Type: "number", Min: &minSpeed, Max: &maxSpeed},
				},
				AllowUnknownExtra: true,
			},
			// Mock ASR supports wav & pcm for file/realtime tests.
			{
				ID: "asr-mock", DisplayName: "Mock ASR", Operation: "asr",
				Modes: []string{"file", "realtime"},
				Audio: driver.AudioSpec{
					Formats: []string{"wav", "pcm"}, SampleRates: []int{16000}, Channels: []int{1},
					Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1},
				},
				InputFormats:      []string{"wav", "pcm"},
				AllowUnknownExtra: true,
			},
		},
	}
}

func (m *mockStreamDriver) ListModels(context.Context, driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return m.Manifest().StaticModels, nil
}
func (m *mockStreamDriver) ListVoices(context.Context, driver.ResolvedConfig, string) ([]driver.VoiceSpec, error) {
	return []driver.VoiceSpec{{ID: "v1", Name: "Voice 1"}}, nil
}
func (m *mockStreamDriver) Synthesize(_ context.Context, _ driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	m.lastEx = req.Extra
	out := m.audioOut
	if len(out) == 0 {
		out = make([]byte, 320)
	}
	rc, meta := driver.BytesReader(out, req.Audio)
	return rc, meta, nil
}
func (m *mockStreamDriver) Transcribe(_ context.Context, _ driver.ResolvedConfig, _ driver.ASRRequest) (driver.Transcript, error) {
	if m.failASR {
		return driver.Transcript{}, &driver.UpstreamError{Status: 503, Code: "OVERLOADED", Message: "primary overloaded"}
	}
	return driver.Transcript{Text: "from-" + m.id, Language: "zh"}, nil
}
func (m *mockStreamDriver) OpenStream(_ context.Context, _ driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	return &mockSession{op: start.Operation, events: make(chan driver.StreamEvent, 8)}, nil
}

type mockSession struct {
	op     string
	events chan driver.StreamEvent
	once   sync.Once
}

func (s *mockSession) Send(_ context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		s.events <- driver.StreamEvent{Type: "audio", Audio: []byte("PCM:" + in.Text)}
	case "audio":
		if len(in.Audio) > 0 {
			s.events <- driver.StreamEvent{Type: "partial", Text: "partial"}
		}
	case "finish":
		if s.op == "asr" {
			s.events <- driver.StreamEvent{Type: "final", Text: "final-ws-asr"}
		}
		s.events <- driver.StreamEvent{Type: "done"}
	}
	return nil
}

func (s *mockSession) Recv(ctx context.Context) (driver.StreamEvent, error) {
	select {
	case ev, ok := <-s.events:
		if !ok {
			return driver.StreamEvent{}, io.EOF
		}
		return ev, nil
	case <-ctx.Done():
		return driver.StreamEvent{}, ctx.Err()
	}
}

func (s *mockSession) Close() error {
	s.once.Do(func() { close(s.events) })
	return nil
}

func TestModelRouteAndPureBinaryWSv2(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	primary := &mockStreamDriver{id: "mock_primary", failASR: true}
	backup := &mockStreamDriver{id: "mock_backup", failASR: false}
	app.Registry.Register(primary)
	app.Registry.Register(backup)

	for _, id := range []string{"mock_primary", "mock_backup"} {
		rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+id, map[string]any{
			"driver_id": id, "name": id, "enabled": true,
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("upsert %s: %d %s", id, rec.Code, rec.Body.String())
		}
		rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+id+"/models", map[string]any{
			"model_id": "tts-mock", "operation": "tts", "enabled": true, "voice_policy": "all", "default_voice": "v1",
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("enable tts %s: %d %s", id, rec.Code, rec.Body.String())
		}
		rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+id+"/models", map[string]any{
			"model_id": "asr-mock", "operation": "asr", "enabled": true,
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("enable asr %s: %d %s", id, rec.Code, rec.Body.String())
		}
	}

	// Create ASR failover route (primary -> backup)
	rec := doJSON(t, app.Admin, "PUT", "/admin/api/routes", map[string]any{
		"id":       "asr/prod",
		"type":     "asr",
		"strategy": "failover",
		"targets": []map[string]any{
			{"provider_id": "mock_primary", "model_id": "asr-mock"},
			{"provider_id": "mock_backup", "model_id": "asr-mock"},
		},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert route: %d %s", rec.Code, rec.Body.String())
	}

	apiKey := createAPIKey(t, app, cookies, "ws-and-route-client")

	// Test ASR route failover: mock_primary returns 503 -> transparently falls over to mock_backup!
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", "asr/prod")
	fw, _ := mw.CreateFormFile("file", "a.wav")
	_, _ = fw.Write(makeTestWAV(16000, 8000))
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/v1/audio/transcriptions", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+apiKey)
	w := httptest.NewRecorder()
	app.Business.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "from-mock_backup") {
		t.Fatalf("ASR route failover failed: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Voice-Route") != "asr/prod" || w.Header().Get("X-Voice-Route-Attempts") != "2" {
		t.Fatalf("expected route observability headers, got route=%q attempts=%q",
			w.Header().Get("X-Voice-Route"), w.Header().Get("X-Voice-Route-Attempts"))
	}

	// Test PATCH /admin/api/routes/pin locks route to failing primary (no failover) and unpin restores failover!
	rec = doJSON(t, app.Admin, "PATCH", "/admin/api/routes/pin", map[string]any{
		"id":            "asr/prod",
		"pinned_target": "mock_primary/asr-mock",
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("pin route failed: %d %s", rec.Code, rec.Body.String())
	}
	var bodyPinned bytes.Buffer
	mw2 := multipart.NewWriter(&bodyPinned)
	_ = mw2.WriteField("model", "asr/prod")
	fw2, _ := mw2.CreateFormFile("file", "a.wav")
	_, _ = fw2.Write(makeTestWAV(16000, 8000))
	_ = mw2.Close()
	req2 := httptest.NewRequest("POST", "/v1/audio/transcriptions", &bodyPinned)
	req2.Header.Set("Content-Type", mw2.FormDataContentType())
	req2.Header.Set("Authorization", "Bearer "+apiKey)
	w2 := httptest.NewRecorder()
	app.Business.ServeHTTP(w2, req2)
	if w2.Code != 502 || !strings.Contains(w2.Body.String(), "OVERLOADED") {
		t.Fatalf("expected 502 OVERLOADED when route pinned to failing primary (no failover), got %d %s", w2.Code, w2.Body.String())
	}
	// Simulate route while pinned -> shows manual_pin & 1 candidate
	rec = doJSON(t, app.Admin, "POST", "/admin/api/routes/simulate", map[string]any{
		"route_id": "asr/prod", "mode": "file",
	}, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"manual_pin"`) {
		t.Fatalf("simulate pinned route failed: %d %s", rec.Code, rec.Body.String())
	}
	// Unpin restores failover
	rec = doJSON(t, app.Admin, "PATCH", "/admin/api/routes/pin", map[string]any{
		"id":            "asr/prod",
		"pinned_target": "",
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("unpin route failed: %d %s", rec.Code, rec.Body.String())
	}

	// Test TTS inline transcoding (pcm -> mulaw via pure-Go Transcoder)
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":             "mock_primary/tts-mock",
		"input":             "hello mulaw",
		"audio":             map[string]any{"format": "mulaw", "sample_rate": 8000, "channels": 1},
		"allow_transcoding": true,
	}, nil, apiKey)
	if rec.Code != 200 || rec.Body.Len() == 0 {
		t.Fatalf("inline transcode pcm->mulaw failed: %d %s", rec.Code, rec.Body.String())
	}

	// Test Pure-Binary WS v2 TTS (duplex) + ASR (realtime) over real httptest server
	srv := httptest.NewServer(app.Business)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1) Duplex TTS WebSocket (Style A)
	ttsConn, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/speech/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + apiKey}},
	})
	if err != nil {
		t.Fatalf("dial tts ws: %v", err)
	}
	defer ttsConn.CloseNow()

	_ = ttsConn.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"mock_primary/tts-mock","voice":"v1","mode":"duplex","audio":{"format":"pcm","sample_rate":16000}}`))
	mt, msg, err := ttsConn.Read(ctx)
	if err != nil || mt != websocket.MessageText || !strings.Contains(string(msg), `"type":"ready"`) {
		t.Fatalf("expected ready frame, got mt=%v msg=%q err=%v", mt, string(msg), err)
	}
	_ = ttsConn.Write(ctx, websocket.MessageText, []byte(`{"type":"text","text":"chunk1"}`))
	_ = ttsConn.Write(ctx, websocket.MessageText, []byte(`{"type":"finish"}`))

	mt, bin, err := ttsConn.Read(ctx)
	if err != nil || mt != websocket.MessageBinary || string(bin) != "PCM:chunk1" {
		t.Fatalf("expected pure binary audio frame 'PCM:chunk1', got mt=%v data=%q err=%v", mt, string(bin), err)
	}
	mt, doneMsg, err := ttsConn.Read(ctx)
	if err != nil || mt != websocket.MessageText || !strings.Contains(string(doneMsg), `"type":"done"`) {
		t.Fatalf("expected done frame, got mt=%v msg=%q err=%v", mt, string(doneMsg), err)
	}

	// 2) Realtime ASR WebSocket (pure binary audio upload, Style A)
	asrConn, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/transcriptions/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + apiKey}},
	})
	if err != nil {
		t.Fatalf("dial asr ws: %v", err)
	}
	defer asrConn.CloseNow()

	_ = asrConn.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"mock_backup/asr-mock","audio":{"format":"pcm","sample_rate":16000,"channels":1}}`))
	mt, msg, err = asrConn.Read(ctx)
	if err != nil || mt != websocket.MessageText || !strings.Contains(string(msg), `"type":"ready"`) {
		t.Fatalf("expected asr ready frame, got %q %v", string(msg), err)
	}
	_ = asrConn.Write(ctx, websocket.MessageBinary, make([]byte, 640))
	_ = asrConn.Write(ctx, websocket.MessageText, []byte(`{"type":"finish"}`))

	var gotFinal bool
	for range 4 {
		mt, msg, err = asrConn.Read(ctx)
		if err != nil {
			t.Fatalf("read asr ws: %v", err)
		}
		if strings.Contains(string(msg), "final-ws-asr") {
			gotFinal = true
		}
		if strings.Contains(string(msg), `"type":"done"`) {
			break
		}
	}
	if !gotFinal {
		t.Fatalf("never received final-ws-asr transcript")
	}
}

func BenchmarkHotPathTTS(b *testing.B) {
	dir := b.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "bench.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")
	app, err := Open(context.Background(), cfg, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer app.Close()

	app.Registry.Register(&mockStreamDriver{id: "bench_drv", audioOut: make([]byte, 1024)})
	_ = app.Store.UpsertProvider(context.Background(), storeProviderBench("bench_drv"))
	_ = app.Store.UpsertModelConfig(context.Background(), storeModelBench("bench_drv", "tts-mock"))
	rawKey, err := createBenchAPIKey(app)
	if err != nil {
		b.Fatal(err)
	}
	if err := app.Runtime.Rebuild(context.Background()); err != nil {
		b.Fatal(err)
	}
	payload := []byte(`{"model":"bench_drv/tts-mock","voice":"v1","input":"benchmark audio synthesis"}`)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest("POST", "/v1/audio/speech", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+rawKey)
		rec := httptest.NewRecorder()
		app.Business.ServeHTTP(rec, req)
		if rec.Code != 200 {
			b.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
		}
	}
}

func storeProviderBench(id string) store.Provider {
	return store.Provider{ID: id, DriverID: id, Name: id, Enabled: true}
}

func storeModelBench(pid, mid string) store.ModelConfig {
	return store.ModelConfig{
		ProviderID:   pid,
		ModelID:      mid,
		PublicID:     pid + "/" + mid,
		Operation:    "tts",
		DisplayName:  mid,
		Enabled:      true,
		VoicePolicy:  "all",
		DefaultVoice: "v1",
	}
}

func createBenchAPIKey(app *App) (string, error) {
	raw := "sk-dolphin-bench_key_0123456789abcdef"
	err := app.Store.CreateAPIKey(context.Background(), store.APIKey{
		ID:        "key_bench",
		Name:      "bench",
		KeyPrefix: raw[:12],
		KeyHash:   app.Keys.Hash(raw),
		Status:    "active",
	})
	return raw, err
}

func TestCatalogRemovedModelDetectionAndCleanup(t *testing.T) {
	app := newTestApp(t)
	ctx := context.Background()

	// Setup admin session
	rec := doJSON(t, app.Admin, "POST", "/admin/api/auth/setup", map[string]string{
		"username": "admin",
		"password": "lifecycle-test-password-123",
	}, nil, "")
	if rec.Code != 201 {
		t.Fatalf("admin setup failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	// Configure MiMo provider with a key
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/mimo", map[string]any{
		"driver_id": "mimo",
		"name":      "小米 MiMo",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert mimo failed: %d %s", rec.Code, rec.Body.String())
	}

	addAccount(t, app, cookies, "mimo", "MiMo", map[string]any{"api_key": "mimo-test-key"}, 1)
	// Simulate legacy DB row for a model removed from catalog/mimo.yaml (is_custom = false).
	if err := app.Store.UpsertModelConfig(ctx, store.ModelConfig{
		ProviderID:  "mimo",
		ModelID:     "mimo-v2-tts",
		IsCustom:    false,
		Operation:   "tts",
		DisplayName: "MiMo V2 TTS",
		PublicID:    "mimo/mimo-v2-tts",
		Enabled:     true,
		VoicePolicy: "all",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.Runtime.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}

	// 1) Provider summary reports warning_models = 1.
	rec = doJSON(t, app.Admin, "GET", "/admin/api/providers", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("list providers failed: %d", rec.Code)
	}
	var listResp struct {
		Data []struct {
			Provider      store.Provider `json:"provider"`
			WarningModels int            `json:"warning_models"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	foundWarning := false
	for _, p := range listResp.Data {
		if p.Provider.ID == "mimo" && p.WarningModels == 1 {
			foundWarning = true
		}
	}
	if !foundWarning {
		t.Fatalf("expected warning_models=1 for mimo, got %s", rec.Body.String())
	}

	// 2) Provider detail marks mimo-v2-tts with catalog_missing=true & status=retired.
	rec = doJSON(t, app.Admin, "GET", "/admin/api/providers/mimo", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("get mimo failed: %d", rec.Code)
	}
	var detailResp struct {
		Models []struct {
			ModelID        string `json:"model_id"`
			Status         string `json:"status"`
			CatalogMissing bool   `json:"catalog_missing"`
		} `json:"models"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detailResp)
	foundRetired := false
	for _, m := range detailResp.Models {
		if m.ModelID == "mimo-v2-tts" {
			if !m.CatalogMissing || m.Status != "retired" {
				t.Fatalf("expected catalog_missing=true status=retired, got %+v", m)
			}
			foundRetired = true
		}
	}
	if !foundRetired {
		t.Fatalf("retired mimo-v2-tts not found in provider detail")
	}

	// 3) Stale catalog-removed model can be cleanly deleted via DELETE /providers/mimo/models.
	rec = doJSON(t, app.Admin, "DELETE", "/admin/api/providers/mimo/models?model_id=mimo-v2-tts", nil, cookies, "")
	if rec.Code != 204 {
		t.Fatalf("delete retired model failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := app.Runtime.Current().Models["mimo/mimo-v2-tts"]; ok {
		t.Fatalf("expected deleted model removed from snapshot")
	}

	// 4) OpenAI catalog exposes read-only YAML deprecation metadata.
	rec = doJSON(t, app.Admin, "GET", "/admin/api/providers/openai", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("get openai failed: %d", rec.Code)
	}
	var openaiResp struct {
		Models []struct {
			ModelID    string `json:"model_id"`
			Status     string `json:"status"`
			SunsetAt   string `json:"sunset_at"`
			ReplacedBy string `json:"replaced_by"`
		} `json:"models"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &openaiResp)
	foundWhisper := false
	for _, m := range openaiResp.Models {
		if m.ModelID == "whisper-1" {
			foundWhisper = true
			if m.Status != "deprecated" || m.SunsetAt != "2027-02-26" || m.ReplacedBy != "gpt-transcribe" {
				t.Fatalf("unexpected whisper-1 lifecycle metadata: %+v", m)
			}
		}
	}
	if !foundWhisper {
		t.Fatalf("whisper-1 not found in openai provider detail")
	}
}

func TestProviderSplitSecretsAndModelAuthModes(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	rec := doJSON(t, app.Admin, "GET", "/admin/api/providers/volcengine", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("get volcengine failed: %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Configured bool `json:"configured"`
		Accounts   []accountView
		Models     []struct {
			ModelID     string   `json:"model_id"`
			AuthModes   []string `json:"auth_modes"`
			AuthReady   bool     `json:"auth_ready"`
			AuthMessage string   `json:"auth_message"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Configured || len(detail.Accounts) != 0 {
		t.Fatalf("expected unconfigured empty secret keys, got configured=%v keys=%v", detail.Configured, detail.Accounts)
	}
	authByModel := map[string][]string{}
	for _, m := range detail.Models {
		authByModel[m.ModelID] = m.AuthModes
	}
	if strings.Join(authByModel["doubao-seed-tts-3.0"], ",") != "api_key" {
		t.Fatalf("3.0 auth_modes = %v, want [api_key]", authByModel["doubao-seed-tts-3.0"])
	}
	if strings.Join(authByModel["seed-tts-2.0"], ",") != "api_key,access_token" {
		t.Fatalf("2.0 auth_modes = %v, want [api_key access_token]", authByModel["seed-tts-2.0"])
	}

	path := "/admin/api/providers/volcengine"
	rec = doJSON(t, app.Admin, "PUT", path, map[string]any{"driver_id": "volcengine"}, cookies, "")
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	acct := addAccount(t, app, cookies, "volcengine", "应用", map[string]any{"app_id": "12345", "access_token": "tok-old"}, 1)
	read := func() {
		rec = doJSON(t, app.Admin, "GET", path, nil, cookies, "")
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || strings.Contains(rec.Body.String(), "tok-old") {
			t.Fatal("account response", err)
		}
	}
	read()
	if !detail.Configured || len(detail.Accounts) != 1 || detail.Accounts[0].Config["app_id"] != "12345" || strings.Join(detail.Accounts[0].ConfiguredSecrets, ",") != "access_token" {
		t.Fatal(detail.Accounts)
	}
	// Verify per-model auth_ready: seed-tts-2.0 is ready with access_token, doubao-seed-tts-3.0 is NOT.
	readyByModel := map[string]bool{}
	for _, m := range detail.Models {
		readyByModel[m.ModelID] = m.AuthReady
	}
	if !readyByModel["seed-tts-2.0"] || readyByModel["doubao-seed-tts-3.0"] {
		t.Fatalf("unexpected auth_ready with access_token only: %+v", readyByModel)
	}

	url := path + "/accounts/" + acct.ID
	patch := func(change map[string]any, want string) {
		rec = doJSON(t, app.Admin, "PATCH", url, map[string]any{"config": change}, cookies, "")
		if rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		read()
		if got := strings.Join(detail.Accounts[0].ConfiguredSecrets, ","); got != want {
			t.Fatal(got)
		}
	}
	patch(map[string]any{"api_key": "key-v3"}, "api_key,access_token")
	patch(map[string]any{"access_token": nil}, "api_key")
	tokenOnly := addAccount(t, app, cookies, "volcengine", "Token", map[string]any{"app_id": "200", "access_token": "token-only"}, 0)
	rec = doJSON(t, app.Admin, "PUT", path+"/models", map[string]any{"model_id": "doubao-seed-tts-3.0", "operation": "tts", "enabled": true, "voice_policy": "all"}, cookies, "")
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	model := app.Runtime.Current().Models["volcengine/doubao-seed-tts-3.0"]
	if model == nil || len(model.Accounts) != 1 || model.Accounts[0].ID != acct.ID {
		t.Fatal("API-key-only model must skip higher-priority token-only account")
	}
	rec = doJSON(t, app.Admin, "DELETE", path+"/accounts/"+tokenOnly.ID, nil, cookies, "")
	if rec.Code != 204 {
		t.Fatal(rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "DELETE", url, nil, cookies, "")
	if rec.Code != 204 {
		t.Fatal(rec.Body.String())
	}
	read()
	if detail.Configured || len(detail.Accounts) > 0 {
		t.Fatal(detail.Accounts)
	}
}

func addAccount(t *testing.T, app *App, cookies []*http.Cookie, id, name string, config map[string]any, priority int) accountView {
	t.Helper()
	rec := doJSON(t, app.Admin, "POST", "/admin/api/providers/"+id+"/accounts", map[string]any{"name": name, "config": config, "priority": priority}, cookies, "")
	var acct accountView
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &acct) != nil || acct.ID == "" {
		t.Fatal(rec.Code, rec.Body.String())
	}
	return acct
}

type strictContractDriver struct {
	id string
}

func (d *strictContractDriver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:           d.id,
		Name:         "Strict Contract Mock",
		Category:     "plugin",
		OptionalAuth: true,
		Capabilities: driver.Capabilities{StreamingTTS: false, DuplexTTS: false, RealtimeASR: true},
		StaticModels: []driver.ModelSpec{
			{
				ID: "sync-only-tts", DisplayName: "Sync Only TTS", Operation: "tts",
				Modes:        []string{"sync"},
				InputFormats: []string{"text"},
				Audio: driver.AudioSpec{
					Formats: []string{"wav"}, SampleRates: []int{16000}, Channels: []int{1},
					Default: media.Format{Format: "wav", SampleRate: 16000, Channels: 1},
				},
			},
			{
				ID: "rt-8k-asr", DisplayName: "Realtime 8k ASR", Operation: "asr",
				Modes:        []string{"realtime"},
				InputFormats: []string{"pcm"},
				Audio: driver.AudioSpec{
					Formats: []string{"pcm"}, SampleRates: []int{8000}, Channels: []int{1},
					Default: media.Format{Format: "pcm", SampleRate: 8000, Channels: 1},
				},
			},
		},
	}
}
func (d *strictContractDriver) ListModels(context.Context, driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return append(d.Manifest().StaticModels, driver.ModelSpec{
		ID: "discovered-tts", DisplayName: "Discovered TTS", Operation: "tts",
		Modes: []string{"sync"},
		Audio: driver.AudioSpec{
			Formats: []string{"mp3"}, SampleRates: []int{24000}, Channels: []int{1},
			Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		},
	}), nil
}
func (d *strictContractDriver) ListVoices(context.Context, driver.ResolvedConfig, string) ([]driver.VoiceSpec, error) {
	return []driver.VoiceSpec{{ID: "v1", Name: "V1"}}, nil
}
func (d *strictContractDriver) Synthesize(_ context.Context, _ driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	rc, meta := driver.BytesReader(makeTestWAV(16000, 160), req.Audio)
	return rc, meta, nil
}
func (d *strictContractDriver) Transcribe(_ context.Context, _ driver.ResolvedConfig, _ driver.ASRRequest) (driver.Transcript, error) {
	return driver.Transcript{}, driver.ErrUnsupported
}
func (d *strictContractDriver) OpenStream(_ context.Context, _ driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Operation == "asr" && start.Model == "rt-8k-asr" {
		if start.Audio.SampleRate != 8000 {
			return nil, &driver.ParamError{Field: "audio.sample_rate", Message: "must be 8000"}
		}
		return &mockSession{op: "asr", events: make(chan driver.StreamEvent, 8)}, nil
	}
	return nil, driver.ErrUnsupported
}

func TestStrictModesQuotaSyncModelsAndWS8kASR(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)
	app.Registry.Register(&strictContractDriver{id: "strict_mock"})

	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/strict_mock", map[string]any{
		"driver_id": "strict_mock", "name": "Strict Mock", "enabled": true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert strict_mock: %d %s", rec.Code, rec.Body.String())
	}
	for _, m := range []map[string]any{
		{"model_id": "sync-only-tts", "operation": "tts", "enabled": true, "voice_policy": "all", "default_voice": "v1"},
		{"model_id": "rt-8k-asr", "operation": "asr", "enabled": true},
	} {
		rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/strict_mock/models", m, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("enable model: %d %s", rec.Code, rec.Body.String())
		}
	}

	// 1) syncModels caches discovered models and exposes them in GET /admin/api/providers/strict_mock.
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/strict_mock/models/sync", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"discovered":3`) {
		t.Fatalf("sync models failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "GET", "/admin/api/providers/strict_mock", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"discovered-tts"`) {
		t.Fatalf("cached dynamic model missing from provider detail: %d %s", rec.Code, rec.Body.String())
	}

	// 2) Route validation rejects colliding with public_id.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/routes", map[string]any{
		"id":      "strict_mock/sync-only-tts",
		"type":    "tts",
		"targets": []map[string]any{{"provider_id": "strict_mock", "model_id": "sync-only-tts"}},
	}, cookies, "")
	if rec.Code != 409 {
		t.Fatalf("expected 409 on route/public_id collision, got %d %s", rec.Code, rec.Body.String())
	}

	// Create API key with tiny daily_audio_ms_limit (1ms) and generous daily_char_limit to test operation-scoped quota.
	rec = doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name":                 "quota-scoped-key",
		"daily_char_limit":     1000,
		"daily_audio_ms_limit": 100,
	}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("create quota key: %d %s", rec.Code, rec.Body.String())
	}
	var keyOut struct {
		APIKey string `json:"api_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &keyOut)

	// 3) Strict mode enforcement: stream:true rejected on sync-only model (no fake streaming!).
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":  "strict_mock/sync-only-tts",
		"input":  "hello",
		"stream": true,
	}, nil, keyOut.APIKey)
	if rec.Code != 422 {
		t.Fatalf("expected 422 for stream=true on sync-only model, got %d %s", rec.Code, rec.Body.String())
	}

	// 4) Strict param enforcement: unsupported speed rejected 422 (no silent ignore on direct model).
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "strict_mock/sync-only-tts",
		"input": "hello",
		"speed": 1.2,
	}, nil, keyOut.APIKey)
	if rec.Code != 422 {
		t.Fatalf("expected 422 for unsupported speed, got %d %s", rec.Code, rec.Body.String())
	}

	// 5) Strict input_format enforcement: ssml rejected on ["text"] model.
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":        "strict_mock/sync-only-tts",
		"input":        "<speak>hi</speak>",
		"input_format": "ssml",
	}, nil, keyOut.APIKey)
	if rec.Code != 422 {
		t.Fatalf("expected 422 for ssml on text-only model, got %d %s", rec.Code, rec.Body.String())
	}

	// 6) WS ASR 8kHz-only model resolves default 8000 Hz when sample_rate is omitted (P0-3 regression)!
	srv := httptest.NewServer(app.Business)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	asrConn, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/transcriptions/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + keyOut.APIKey}},
	})
	if err != nil {
		t.Fatalf("dial 8k asr ws: %v", err)
	}
	defer asrConn.CloseNow()
	_ = asrConn.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"strict_mock/rt-8k-asr"}`))
	_, readyMsg, err := asrConn.Read(ctx)
	if err != nil || !strings.Contains(string(readyMsg), `"sample_rate":8000`) {
		t.Fatalf("expected ready with sample_rate 8000, got %q err=%v", string(readyMsg), err)
	}
	// Send 3200 bytes (200ms at 8kHz 16-bit PCM -> exceeds 100ms daily_audio_ms_limit and must return QUOTA_EXCEEDED without charging the rejected frame).
	_ = asrConn.Write(ctx, websocket.MessageBinary, make([]byte, 3200))
	var sawQuotaErr bool
	for range 4 {
		_, m, rerr := asrConn.Read(ctx)
		if rerr != nil {
			break
		}
		if strings.Contains(string(m), `"QUOTA_EXCEEDED"`) {
			sawQuotaErr = true
			break
		}
	}
	if !sawQuotaErr {
		t.Fatalf("expected QUOTA_EXCEEDED WS error frame for 200ms audio exceeding 100ms daily limit")
	}

	// Verify the rejected 200ms frame was NOT billed: a 50ms (800-byte) session must still succeed!
	asrConn2, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/transcriptions/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + keyOut.APIKey}},
	})
	if err != nil {
		t.Fatalf("dial second 8k asr ws: %v", err)
	}
	defer asrConn2.CloseNow()
	_ = asrConn2.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"strict_mock/rt-8k-asr"}`))
	if _, _, err := asrConn2.Read(ctx); err != nil {
		t.Fatalf("expected ready on second asr ws: %v", err)
	}
	_ = asrConn2.Write(ctx, websocket.MessageBinary, make([]byte, 800))
	_ = asrConn2.Write(ctx, websocket.MessageText, []byte(`{"type":"finish"}`))
	var sawDone bool
	for range 4 {
		_, m, rerr := asrConn2.Read(ctx)
		if rerr != nil {
			break
		}
		if strings.Contains(string(m), `"type":"done"`) {
			sawDone = true
			break
		}
	}
	if !sawDone {
		t.Fatalf("expected 50ms WS ASR session to succeed because rejected 200ms frame was not charged")
	}

	// 7) Verify TTS still succeeds even though ASR audio quota was used (operation-scoped quota!).
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "strict_mock/sync-only-tts",
		"input": "TTS unaffected by ASR quota",
	}, nil, keyOut.APIKey)
	if rec.Code != 200 {
		t.Fatalf("TTS should succeed when only ASR audio quota is used, got %d %s", rec.Code, rec.Body.String())
	}

	// 8) Verify legacy top-level response_format is strictly rejected on HTTP TTS.
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":           "strict_mock/sync-only-tts",
		"input":           "legacy",
		"response_format": "mp3",
	}, nil, keyOut.APIKey)
	if rec.Code != 400 {
		t.Fatalf("expected 400 for legacy response_format, got %d %s", rec.Code, rec.Body.String())
	}

	// 9) Verify WS TTS rejects legacy unknown start field AND sync-only model cleanly.
	ttsConn, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/speech/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + keyOut.APIKey}},
	})
	if err != nil {
		t.Fatalf("dial tts ws: %v", err)
	}
	defer ttsConn.CloseNow()
	_ = ttsConn.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"strict_mock/sync-only-tts","format":"mp3","input":"legacy"}`))
	_, errMsg, err := ttsConn.Read(ctx)
	if err != nil || !strings.Contains(string(errMsg), `"type":"error"`) {
		t.Fatalf("expected WS error for legacy unknown field, got %q err=%v", string(errMsg), err)
	}

	ttsConn2, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/speech/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + keyOut.APIKey}},
	})
	if err != nil {
		t.Fatalf("dial tts ws 2: %v", err)
	}
	defer ttsConn2.CloseNow()
	_ = ttsConn2.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"strict_mock/sync-only-tts","mode":"stream","input":"nope"}`))
	_, errMsg2, err := ttsConn2.Read(ctx)
	if err != nil || !strings.Contains(string(errMsg2), `"type":"error"`) {
		t.Fatalf("expected WS error for sync-only model, got %q err=%v", string(errMsg2), err)
	}
}

type failingFirstReadReader struct{}

func (failingFirstReadReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (failingFirstReadReader) Close() error             { return nil }

type failingMidStreamReader struct {
	sentFirst bool
}

func (r *failingMidStreamReader) Read(p []byte) (int, error) {
	if !r.sentFirst {
		r.sentFirst = true
		n := copy(p, []byte("chunk"))
		return n, nil
	}
	return 0, io.ErrUnexpectedEOF
}
func (r *failingMidStreamReader) Close() error { return nil }

type emptyStreamReader struct{}

func (emptyStreamReader) Read([]byte) (int, error) { return 0, io.EOF }
func (emptyStreamReader) Close() error             { return nil }

type rrStreamDriver struct {
	id          string
	category    string
	failFirstRd bool
	failMidRd   bool
	emptyRd     bool
}

func (d rrStreamDriver) Manifest() driver.Manifest {
	cat := d.category
	if cat == "" {
		cat = "builtin"
	}
	return driver.Manifest{
		ID:           d.id,
		Name:         d.id,
		Category:     cat,
		OptionalAuth: true,
		Capabilities: driver.Capabilities{StreamingTTS: true},
		StaticModels: []driver.ModelSpec{{
			ID: "tts-m", Operation: "tts", Modes: []string{"sync", "stream"},
			Audio: driver.AudioSpec{Formats: []string{"mp3"}, SampleRates: []int{24000}, Channels: []int{1}, Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}},
		}},
	}
}
func (d rrStreamDriver) ListModels(context.Context, driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Manifest().StaticModels, nil
}
func (d rrStreamDriver) ListVoices(context.Context, driver.ResolvedConfig, string) ([]driver.VoiceSpec, error) {
	return nil, nil
}
func (d rrStreamDriver) Synthesize(_ context.Context, _ driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	if d.failFirstRd {
		return failingFirstReadReader{}, driver.AudioMeta{Format: req.Audio, ContentType: "audio/mpeg"}, nil
	}
	if d.failMidRd {
		return &failingMidStreamReader{}, driver.AudioMeta{Format: req.Audio, ContentType: "audio/mpeg"}, nil
	}
	if d.emptyRd {
		return emptyStreamReader{}, driver.AudioMeta{Format: req.Audio, ContentType: "audio/mpeg"}, nil
	}
	rc, meta := driver.BytesReader([]byte("audio-"+d.id), req.Audio)
	return rc, meta, nil
}
func (d rrStreamDriver) Transcribe(context.Context, driver.ResolvedConfig, driver.ASRRequest) (driver.Transcript, error) {
	return driver.Transcript{}, driver.ErrUnsupported
}
func (d rrStreamDriver) OpenStream(context.Context, driver.ResolvedConfig, driver.StreamStart) (driver.StreamSession, error) {
	return nil, driver.ErrUnsupported
}

func TestReviewRegressionFixes(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	// 1) Registry.RegisterPlugin refuses to overwrite built-in driver ID & UnregisterIf protects built-in.
	builtinDrv := rrStreamDriver{id: "rr_a", category: "builtin"}
	pluginClash := rrStreamDriver{id: "rr_a", category: "plugin"}
	app.Registry.Register(builtinDrv)
	if err := app.Registry.RegisterPlugin(pluginClash); err == nil {
		t.Fatalf("expected RegisterPlugin to reject collision with built-in driver")
	}
	app.Registry.UnregisterIf("rr_a", pluginClash)
	if got, ok := app.Registry.Get("rr_a"); !ok || got.Manifest().Category != "builtin" {
		t.Fatalf("UnregisterIf must not remove built-in driver when target differs")
	}

	// 2) Two independent 2-target round_robin aliases called in alternating sequence must NOT interfere with each other.
	app.Registry.Register(rrStreamDriver{id: "rr_b", category: "builtin"})
	app.Registry.Register(rrStreamDriver{id: "rr_fail", category: "builtin", failFirstRd: true})
	app.Registry.Register(rrStreamDriver{id: "rr_midfail", category: "builtin", failMidRd: true})
	app.Registry.Register(rrStreamDriver{id: "rr_empty", category: "builtin", emptyRd: true})
	for _, pid := range []string{"rr_a", "rr_b", "rr_fail", "rr_midfail", "rr_empty"} {
		rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+pid, map[string]any{
			"driver_id": pid, "name": pid, "enabled": true,
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("upsert %s: %d %s", pid, rec.Code, rec.Body.String())
		}
		rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+pid+"/models", map[string]any{
			"model_id": "tts-m", "operation": "tts", "enabled": true, "voice_policy": "all",
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("enable model %s: %d %s", pid, rec.Code, rec.Body.String())
		}
	}
	for _, routeID := range []string{"tts-rr-1", "tts-rr-2"} {
		rec := doJSON(t, app.Admin, "PUT", "/admin/api/routes", map[string]any{
			"id":       routeID,
			"type":     "tts",
			"strategy": "weight",
			"targets": []map[string]any{
				{"provider_id": "rr_a", "model_id": "tts-m", "weight": 1},
				{"provider_id": "rr_b", "model_id": "tts-m", "weight": 1},
			},
			"rules": []map[string]any{
				{
					"name":   "long-b-only",
					"match":  map[string]any{"min_chars": 20},
					"action": "only",
					"target": map[string]any{"provider_id": "rr_b", "model_id": "tts-m"},
				},
			},
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("create route %s: %d %s", routeID, rec.Code, rec.Body.String())
		}
	}
	rec := doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name":             "rr-key",
		"daily_char_limit": 100,
	}, cookies, "")
	var keyOut struct {
		APIKey string `json:"api_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &keyOut)

	var seen1, seen2 []string
	for range 2 {
		r1 := doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": "tts-rr-1", "input": "a", "stream": false,
		}, nil, keyOut.APIKey)
		r2 := doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": "tts-rr-2", "input": "b", "stream": false,
		}, nil, keyOut.APIKey)
		if r1.Code != 200 || r2.Code != 200 {
			t.Fatalf("rr speech failed: %d / %d", r1.Code, r2.Code)
		}
		if r1.Header().Get("X-Voice-Route") != "tts-rr-1" {
			t.Fatalf("expected X-Voice-Route=tts-rr-1, got %q", r1.Header().Get("X-Voice-Route"))
		}
		seen1 = append(seen1, r1.Header().Get("X-Voice-Provider"))
		seen2 = append(seen2, r2.Header().Get("X-Voice-Provider"))
	}
	if seen1[0] == seen1[1] || seen2[0] == seen2[1] {
		t.Fatalf("expected independent per-route weight cursors, got route1=%v route2=%v", seen1, seen2)
	}
	// Verify min_chars rule matches and emits X-Voice-Route-Rule header
	rLong := doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "tts-rr-1", "input": "0123456789012345678901234", "stream": false,
	}, nil, keyOut.APIKey)
	if rLong.Code != 200 || rLong.Header().Get("X-Voice-Provider") != "rr_b" || rLong.Header().Get("X-Voice-Route-Rule") != "long-b-only" {
		t.Fatalf("expected long-b-only rule hit on rr_b, got code=%d provider=%q rule=%q",
			rLong.Code, rLong.Header().Get("X-Voice-Provider"), rLong.Header().Get("X-Voice-Route-Rule"))
	}

	// 3) Trailing JSON rejected cleanly.
	trailReq := httptest.NewRequest("POST", "/v1/audio/speech", strings.NewReader(`{"model":"rr_a/tts-m","input":"hi"}{"extra":1}`))
	trailReq.Header.Set("Content-Type", "application/json")
	trailReq.Header.Set("Authorization", "Bearer "+keyOut.APIKey)
	trailRec := httptest.NewRecorder()
	app.Business.ServeHTTP(trailRec, trailReq)
	if trailRec.Code != 400 {
		t.Fatalf("expected 400 on trailing JSON, got %d %s", trailRec.Code, trailRec.Body.String())
	}

	// 4) HTTP streaming pre-first-byte failure AND zero-byte EOF both return 502 JSON (not 200 empty body).
	for _, m := range []string{"rr_fail/tts-m", "rr_empty/tts-m"} {
		rFail := doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": m, "input": "fail early", "stream": true,
		}, nil, keyOut.APIKey)
		if rFail.Code != 502 {
			t.Fatalf("expected 502 for %s, got %d %s", m, rFail.Code, rFail.Body.String())
		}
	}

	// 5) HTTP streaming mid-stream truncation after first chunk aborts HTTP connection so real HTTP client gets read error!
	bizSrv := httptest.NewServer(app.Business)
	defer bizSrv.Close()
	midReq, _ := http.NewRequest("POST", bizSrv.URL+"/v1/audio/speech", strings.NewReader(`{"model":"rr_midfail/tts-m","input":"mid","stream":true}`))
	midReq.Header.Set("Content-Type", "application/json")
	midReq.Header.Set("Authorization", "Bearer "+keyOut.APIKey)
	midResp, err := http.DefaultClient.Do(midReq)
	if err != nil {
		t.Fatalf("do mid-stream request: %v", err)
	}
	_, readErr := io.ReadAll(midResp.Body)
	_ = midResp.Body.Close()
	if readErr == nil {
		t.Fatalf("expected HTTP client to receive read error on mid-stream truncation, got nil")
	}

	// 6) Sync TTS empty reader returns 502 (not 200 empty body), and WS HTTP bridge propagates same-Read error instead of done.
	rEmptySync := doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "rr_empty/tts-m", "input": "empty sync", "stream": false,
	}, nil, keyOut.APIKey)
	if rEmptySync.Code != 502 {
		t.Fatalf("expected 502 for empty sync TTS, got %d %s", rEmptySync.Code, rEmptySync.Body.String())
	}

	wsURL := "ws" + strings.TrimPrefix(bizSrv.URL, "http")
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wsCancel()
	wsConn, _, err := websocket.Dial(wsCtx, wsURL+"/v1/audio/speech/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + keyOut.APIKey}},
	})
	if err != nil {
		t.Fatalf("dial ws bridge truncation test: %v", err)
	}
	defer wsConn.CloseNow()
	_ = wsConn.Write(wsCtx, websocket.MessageText, []byte(`{"type":"start","model":"rr_midfail/tts-m","mode":"stream","input":"hi"}`))
	var sawWSErr, sawWSDone bool
	for range 6 {
		mt, m, rerr := wsConn.Read(wsCtx)
		if rerr != nil {
			break
		}
		if mt == websocket.MessageText {
			if strings.Contains(string(m), `"type":"error"`) {
				sawWSErr = true
				break
			}
			if strings.Contains(string(m), `"type":"done"`) {
				sawWSDone = true
				break
			}
		}
	}
	if !sawWSErr || sawWSDone {
		t.Fatalf("expected WS HTTP bridge truncation to emit error (not done), sawErr=%v sawDone=%v", sawWSErr, sawWSDone)
	}

}

func TestAccountIsolation(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)
	path := "/admin/api/providers/tencent-east"
	for _, id := range []string{"tencent-east", "tencent-west"} {
		rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+id, map[string]any{"driver_id": "tencent"}, cookies, "")
		if rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
	}
	for i, body := range []map[string]any{{"driver_id": "tencent", "settings": map[string]string{"app_id": "wrong"}}, {"driver_id": "tencent", "secrets": map[string]string{"secret_key": "wrong"}}} {
		if rec := doJSON(t, app.Admin, "PUT", path, body, cookies, ""); rec.Code != []int{422, 400}[i] {
			t.Fatal(rec.Code)
		}
	}
	for i, id := range []string{"111", "222"} {
		addAccount(t, app, cookies, "tencent-east", id, map[string]any{"secret_id": "id" + id, "secret_key": "secret" + id, "app_id": id}, i+1)
	}
	accounts, err := app.Store.ListAccounts(t.Context(), "tencent-east")
	if err != nil || len(accounts) != 2 {
		t.Fatal(err)
	}
	slots, err := app.Runtime.ResolveAccounts(accounts)
	if err != nil || len(slots) != 2 {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.Values["secret_key"] != "secret"+slot.Values["app_id"].(string) {
			t.Fatal("mixed credentials")
		}
	}
	rec := doJSON(t, app.Admin, "PATCH", "/admin/api/providers/tencent-west/accounts/"+accounts[0].ID, map[string]any{"enabled": false}, cookies, "")
	if rec.Code != 404 {
		t.Fatal(rec.Code)
	}
	for _, status := range []int{204, 404} {
		rec = doJSON(t, app.Admin, "DELETE", path+"/accounts/"+accounts[0].ID, nil, cookies, "")
		if rec.Code != status {
			t.Fatal(rec.Code)
		}
	}
	remaining, _ := app.Store.ListAccounts(t.Context(), "tencent-east")
	if len(remaining) != 1 || remaining[0].ID != accounts[1].ID {
		t.Fatal("wrong account removed")
	}
}

func TestCustomVoicePreviewURLValidationAndExposure(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	// Unconfigured aliyun provider still exposes official static preview_url for free audition.
	rec := doJSON(t, app.Admin, "GET", "/admin/api/providers/aliyun", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "https://help-static-aliyun-doc.aliyuncs.com/") {
		t.Fatalf("expected unconfigured aliyun provider detail to expose static preview_url, got %d", rec.Code)
	}

	// Configure openai_compat provider to test custom_voices.preview_url validation & round-trip.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat", map[string]any{
		"driver_id": "openai_compat",
		"name":      "Mock Compat",
		"base_url":  "http://127.0.0.1:9/v1",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert provider failed: %d %s", rec.Code, rec.Body.String())
	}

	// Non-http(s) preview_url must be rejected.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":       "kokoro",
		"operation":      "tts",
		"enabled":        true,
		"voice_policy":   "selected",
		"enabled_voices": []string{"cloned_1"},
		"custom_voices": []map[string]any{
			{"id": "cloned_1", "name": "Bad Preview", "preview_url": "javascript:alert(1)"},
		},
	}, cookies, "")
	if rec.Code != 422 {
		t.Fatalf("expected 422 for non-http(s) custom preview_url, got %d %s", rec.Code, rec.Body.String())
	}

	// Invalid custom voice category must be rejected.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":       "kokoro",
		"operation":      "tts",
		"enabled":        true,
		"voice_policy":   "selected",
		"enabled_voices": []string{"cloned_1"},
		"custom_voices": []map[string]any{
			{"id": "cloned_1", "name": "Bad Cat", "category": "external"},
		},
	}, cookies, "")
	if rec.Code != 422 {
		t.Fatalf("expected 422 for invalid custom voice category, got %d %s", rec.Code, rec.Body.String())
	}

	// Valid https preview_url and cloned/designed categories are trimmed, persisted, and exposed on both admin and business APIs.
	const wantURL = "https://cdn.example.com/voices/cloned_1.mp3"
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":       "kokoro",
		"operation":      "tts",
		"enabled":        true,
		"voice_policy":   "selected",
		"enabled_voices": []string{"cloned_1", "designed_1"},
		"custom_voices": []map[string]any{
			{"id": "cloned_1", "name": "Brand Voice", "category": "cloned", "preview_url": "  " + wantURL + "  "},
			{"id": "designed_1", "name": "Narrator", "category": "designed"},
		},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("save custom voice with preview_url failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, app.Admin, "GET", "/admin/api/providers/openai_compat", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), wantURL) {
		t.Fatalf("expected admin provider detail to include custom preview_url %q, got %d %s", wantURL, rec.Code, rec.Body.String())
	}

	apiKey := createAPIKey(t, app, cookies, "preview-test")
	rec = doJSON(t, app.Business, "GET", "/v1/audio/voices?model=openai_compat/kokoro", nil, nil, apiKey)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), wantURL) || !strings.Contains(rec.Body.String(), `"category":"cloned"`) || !strings.Contains(rec.Body.String(), `"category":"designed"`) {
		t.Fatalf("expected /v1/audio/voices to include preview_url and cloned/designed categories, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestProviderEndpointModeValidation(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	// EndpointFixed (baidu) rejects custom base_url.
	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/baidu", map[string]any{
		"driver_id": "baidu",
		"name":      "Baidu",
		"base_url":  "https://proxy.example.com",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 422 {
		t.Fatalf("expected 422 when setting base_url on EndpointFixed provider, got %d %s", rec.Code, rec.Body.String())
	}

	// EndpointRequired (openai_compat) rejects empty base_url.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/kokoro-local", map[string]any{
		"driver_id": "openai_compat",
		"name":      "Kokoro Local",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 422 {
		t.Fatalf("expected 422 when omitting base_url on EndpointRequired provider, got %d %s", rec.Code, rec.Body.String())
	}

	// EndpointOptional (aliyun) accepts both empty and custom base_url.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun", map[string]any{
		"driver_id": "aliyun",
		"name":      "Aliyun",
		"region":    "cn-beijing",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("expected 200 for EndpointOptional without base_url, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun", map[string]any{
		"driver_id": "aliyun",
		"name":      "Aliyun Proxy",
		"region":    "cn-beijing",
		"base_url":  "wss://proxy.example.com/ws",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("expected 200 for EndpointOptional with custom base_url, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegionModelFilteringAndValidation(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun-sg", map[string]any{
		"driver_id": "aliyun",
		"name":      "Aliyun Singapore",
		"region":    "ap-southeast-1",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("create aliyun-sg failed: %d %s", rec.Code, rec.Body.String())
	}
	addAccount(t, app, cookies, "aliyun-sg", "SG Key", map[string]any{"api_key": "sk-sg"}, 1)

	rec = doJSON(t, app.Admin, "GET", "/admin/api/providers/aliyun-sg", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("get aliyun-sg failed: %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Models []struct {
			ModelID         string   `json:"model_id"`
			Regions         []string `json:"regions"`
			RegionSupported bool     `json:"region_supported"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	foundUnsupported := false
	foundSupported := false
	for _, m := range detail.Models {
		if m.ModelID == "cosyvoice-v3.5-flash" {
			foundUnsupported = true
			if m.RegionSupported {
				t.Fatalf("expected cosyvoice-v3.5-flash to have region_supported=false for ap-southeast-1")
			}
		}
		if m.ModelID == "cosyvoice-v3-flash" {
			foundSupported = true
			if !m.RegionSupported {
				t.Fatalf("expected cosyvoice-v3-flash to have region_supported=true for ap-southeast-1")
			}
		}
	}
	if !foundUnsupported || !foundSupported {
		t.Fatalf("missing expected aliyun models in detail: unsupported=%v supported=%v", foundUnsupported, foundSupported)
	}

	// Enabling a Beijing-only model on Singapore provider must be rejected.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun-sg/models", map[string]any{
		"model_id":  "cosyvoice-v3.5-flash",
		"operation": "tts",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 422 {
		t.Fatalf("expected 422 enabling Beijing-only model on ap-southeast-1, got %d %s", rec.Code, rec.Body.String())
	}

	// Switch provider to cn-beijing, enable cosyvoice-v3.5-flash, then switch back to ap-southeast-1 -> snapshot must omit it.
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun-sg", map[string]any{
		"driver_id": "aliyun",
		"name":      "Aliyun Temp BJ",
		"region":    "cn-beijing",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun-sg/models", map[string]any{
		"model_id":       "cosyvoice-v3.5-flash",
		"operation":      "tts",
		"enabled":        true,
		"voice_policy":   "all",
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("expected enabling cosyvoice-v3.5-flash in cn-beijing to succeed: %d %s", rec.Code, rec.Body.String())
	}
	if app.Runtime.Current().Models["aliyun-sg/cosyvoice-v3.5-flash"] == nil {
		t.Fatal("expected cosyvoice-v3.5-flash in snapshot when region is cn-beijing")
	}

	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun-sg", map[string]any{
		"driver_id": "aliyun",
		"name":      "Aliyun Singapore",
		"region":    "ap-southeast-1",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if app.Runtime.Current().Models["aliyun-sg/cosyvoice-v3.5-flash"] != nil {
		t.Fatal("expected snapshot to exclude Beijing-only model after switching to ap-southeast-1")
	}
}

func TestCustomVoiceAccountAffinity(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	var mu sync.Mutex
	var authSeen []string
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/audio/speech" {
			mu.Lock()
			authSeen = append(authSeen, r.Header.Get("Authorization"))
			mu.Unlock()
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(makeTestWAV(16000, 160))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockUpstream.Close()

	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat", map[string]any{
		"driver_id": "openai_compat",
		"name":      "Mock Compat",
		"base_url":  mockUpstream.URL + "/v1",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	acctA := addAccount(t, app, cookies, "openai_compat", "Account A", map[string]any{"api_key": "key-A"}, 1)
	acctB := addAccount(t, app, cookies, "openai_compat", "Account B", map[string]any{"api_key": "key-B"}, 2)

	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":       "kokoro",
		"operation":      "tts",
		"enabled":        true,
		"voice_policy":   "selected",
		"default_voice":  "shared_v",
		"enabled_voices": []string{"shared_v", "cloned_b"},
		"custom_voices": []map[string]any{
			{"id": "shared_v", "name": "Shared Voice"},
			{"id": "cloned_b", "name": "Cloned B", "account_id": acctB.ID},
		},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert model failed: %d %s", rec.Code, rec.Body.String())
	}

	apiKey := createAPIKey(t, app, cookies, "voice-affinity")

	// Requests using cloned_b must route ONLY to Account B despite Account A having higher priority (1 < 2).
	for i := 0; i < 4; i++ {
		rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": "openai_compat/kokoro",
			"input": "hello",
			"voice": "cloned_b",
			"audio": map[string]any{"format": "wav"},
		}, nil, apiKey)
		if rec.Code != 200 {
			t.Fatalf("TTS with cloned_b failed: %d %s", rec.Code, rec.Body.String())
		}
	}
	mu.Lock()
	if len(authSeen) != 4 {
		mu.Unlock()
		t.Fatalf("expected 4 hits, got %d", len(authSeen))
	}
	for _, a := range authSeen {
		if a != "Bearer key-B" {
			mu.Unlock()
			t.Fatalf("cloned_b must route only to Bearer key-B, got %q", a)
		}
	}
	authSeen = nil
	mu.Unlock()

	// Disable Account B -> cloned_b must return 503 ACCOUNT_UNAVAILABLE, while shared_v still works via Account A.
	rec = doJSON(t, app.Admin, "PATCH", "/admin/api/providers/openai_compat/accounts/"+acctB.ID, map[string]any{"enabled": false}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("disable account B failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "openai_compat/kokoro",
		"input": "hello",
		"voice": "cloned_b",
		"audio": map[string]any{"format": "wav"},
	}, nil, apiKey)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "ACCOUNT_UNAVAILABLE") {
		t.Fatalf("expected 503 ACCOUNT_UNAVAILABLE for disabled bound account, got %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "openai_compat/kokoro",
		"input": "hello",
		"voice": "shared_v",
		"audio": map[string]any{"format": "wav"},
	}, nil, apiKey)
	if rec.Code != 200 {
		t.Fatalf("expected shared_v to still succeed via Account A (%s), got %d %s", acctA.ID, rec.Code, rec.Body.String())
	}
}

func TestAPIKeyAllowedModelsWildcardAndValidation(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/audio/speech" {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(makeTestWAV(16000, 160))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockUpstream.Close()

	for _, p := range []struct {
		id     string
		models []string
	}{
		{id: "vendor-a", models: []string{"tts-1", "tts-2"}},
		{id: "vendor-a-sg", models: []string{"tts-1"}},
		{id: "vendor-b", models: []string{"tts-x", "tts-y"}},
	} {
		rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+p.id, map[string]any{
			"driver_id": "openai_compat",
			"name":      p.id,
			"base_url":  mockUpstream.URL + "/v1",
			"enabled":   true,
		}, cookies, "")
		if rec.Code != 200 {
			t.Fatalf("upsert provider %s failed: %d %s", p.id, rec.Code, rec.Body.String())
		}
		addAccount(t, app, cookies, p.id, "default", map[string]any{"api_key": "sk-" + p.id}, 1)
		for _, mid := range p.models {
			rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/"+p.id+"/models", map[string]any{
				"model_id":       mid,
				"operation":      "tts",
				"enabled":        true,
				"voice_policy":   "selected",
				"default_voice":  "alloy",
				"enabled_voices": []string{"alloy"},
				"custom_voices":  []map[string]any{{"id": "alloy", "name": "Alloy"}},
			}, cookies, "")
			if rec.Code != 200 {
				t.Fatalf("upsert model %s/%s failed: %d %s", p.id, mid, rec.Code, rec.Body.String())
			}
		}
	}

	// Reject invalid wildcard syntax on create.
	for _, bad := range [][]string{{"vendor-a*"}, {"vendor-a/*/tts"}, {"bad model"}} {
		rec := doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
			"name":           "bad-key",
			"allowed_models": bad,
		}, cookies, "")
		if rec.Code != 422 {
			t.Fatalf("expected 422 for invalid allowed_models %v, got %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	// Create a multi-selected key: vendor-a/* + vendor-b/tts-x
	rec := doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name":           "scoped-key",
		"allowed_models": []string{" vendor-a/* ", "vendor-b/tts-x", "vendor-a/*"},
	}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("create scoped key failed: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		APIKey string `json:"api_key"`
		Key    struct {
			ID            string   `json:"id"`
			AllowedModels []string `json:"allowed_models"`
		} `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Key.AllowedModels) != 2 || created.Key.AllowedModels[0] != "vendor-a/*" || created.Key.AllowedModels[1] != "vendor-b/tts-x" {
		t.Fatalf("unexpected normalized allowed_models: %#v", created.Key.AllowedModels)
	}

	// Check /v1/models only exposes vendor-a/tts-1, vendor-a/tts-2, vendor-b/tts-x.
	rec = doJSON(t, app.Business, "GET", "/v1/models", nil, nil, created.APIKey)
	if rec.Code != 200 {
		t.Fatalf("/v1/models failed: %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]string, 0, len(listed.Data))
	for _, m := range listed.Data {
		gotIDs = append(gotIDs, m.ID)
	}
	wantIDs := []string{"vendor-a/tts-1", "vendor-a/tts-2", "vendor-b/tts-x"}
	if len(gotIDs) != len(wantIDs) {
		t.Fatalf("expected models %v, got %v", wantIDs, gotIDs)
	}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("expected models %v, got %v", wantIDs, gotIDs)
		}
	}

	// Allowed speech calls succeed; disallowed (vendor-a-sg/tts-1, vendor-b/tts-y) return 403.
	for _, model := range []string{"vendor-a/tts-1", "vendor-a/tts-2", "vendor-b/tts-x"} {
		rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": model,
			"input": "hello",
			"audio": map[string]any{"format": "wav"},
		}, nil, created.APIKey)
		if rec.Code != 200 {
			t.Fatalf("expected 200 for allowed model %s, got %d %s", model, rec.Code, rec.Body.String())
		}
	}
	for _, model := range []string{"vendor-a-sg/tts-1", "vendor-b/tts-y"} {
		rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": model,
			"input": "hello",
			"audio": map[string]any{"format": "wav"},
		}, nil, created.APIKey)
		if rec.Code != 403 {
			t.Fatalf("expected 403 for disallowed model %s, got %d %s", model, rec.Code, rec.Body.String())
		}
	}

	// Update key to "*" (with extra items -> collapses to ["*"]) -> all models now allowed.
	rec = doJSON(t, app.Admin, "PATCH", "/admin/api/api-keys/"+created.Key.ID, map[string]any{
		"allowed_models": []string{"vendor-a/*", "*"},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("update key to * failed: %d %s", rec.Code, rec.Body.String())
	}
	var updated struct {
		AllowedModels []string `json:"allowed_models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if len(updated.AllowedModels) != 1 || updated.AllowedModels[0] != "*" {
		t.Fatalf("expected collapsed [*], got %#v", updated.AllowedModels)
	}
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "vendor-b/tts-y",
		"input": "hello",
		"audio": map[string]any{"format": "wav"},
	}, nil, created.APIKey)
	if rec.Code != 200 {
		t.Fatalf("expected 200 after updating to *, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestCompatModelProbeSpecOverrideAndVoicePolicy(t *testing.T) {
	var lastPayload map[string]any
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"my-local-tts"},{"id":"SenseVoiceSmall"},{"id":"mystery-model"}]}`))
		case "/v1/audio/speech":
			_ = json.NewDecoder(r.Body).Decode(&lastPayload)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("compat-audio"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstreamSrv.Close()

	app := newTestApp(t)
	cookies := setupAdmin(t, app)
	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/local-tts", map[string]any{
		"driver_id": "openai_compat",
		"name":      "Local OpenAI Compat",
		"base_url":  upstreamSrv.URL + "/v1",
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("create compat provider: %d %s", rec.Code, rec.Body.String())
	}

	// Probe upstream models (works with optional_auth & 0 accounts!)
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/local-tts/models/probe", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("probe models: %d %s", rec.Code, rec.Body.String())
	}
	var probeResp struct {
		Supported bool `json:"supported"`
		Models    []struct {
			ID                 string `json:"id"`
			SuggestedOperation string `json:"suggested_operation"`
			AlreadyAdded       bool   `json:"already_added"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeResp); err != nil {
		t.Fatal(err)
	}
	if !probeResp.Supported || len(probeResp.Models) != 3 || probeResp.Models[2].SuggestedOperation != "" {
		t.Fatalf("unexpected probe response: %+v", probeResp)
	}

	// Save custom model with explicit spec: instructions enabled, custom extra_params enum, unrestricted formats, voice_policy defaults to "all".
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/local-tts/models", map[string]any{
		"model_id":     "mystery-model",
		"operation":    "tts",
		"display_name": "Mystery Local TTS",
		"enabled":      true,
		"spec": map[string]any{
			"modes": []string{"sync", "stream"},
			"audio": map[string]any{
				"formats":      []string{},
				"sample_rates": []int{},
				"default":      map[string]any{"format": "mp3", "sample_rate": 24000, "channels": 1},
			},
			"params": map[string]any{
				"speed":        map[string]any{"type": "number", "label": "语速", "min": 0.5, "max": 2.0, "default": 1.0},
				"instructions": map[string]any{"type": "string", "label": "风格指令"},
			},
			"extra_params": map[string]any{
				"tone": map[string]any{"type": "string", "label": "语气", "enum": []string{"warm", "news"}},
			},
			"allow_unknown_extra": true,
		},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert compat model with spec: %d %s", rec.Code, rec.Body.String())
	}

	// Voices sync returns supported=false gracefully on 404 (not 502).
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/local-tts/voices/sync", map[string]any{"model_id": "mystery-model"}, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"supported":false`) {
		t.Fatalf("expected graceful unsupported voice sync, got %d %s", rec.Code, rec.Body.String())
	}

	// Playground voices endpoint exposes voice_policy="all" and declared extra_params.
	rec = doJSON(t, app.Admin, "GET", "/admin/api/playground/voices?model=local-tts/mystery-model", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"voice_policy":"all"`) || !strings.Contains(rec.Body.String(), `"tone"`) {
		t.Fatalf("unexpected playground voices: %d %s", rec.Code, rec.Body.String())
	}

	// Invalid extra_params enum is rejected (422).
	rec = doJSON(t, app.Admin, "POST", "/admin/api/playground/speech", map[string]any{
		"model":        "local-tts/mystery-model",
		"voice":        "any-arbitrary-voice",
		"input":        "hello",
		"instructions": "speak softly",
		"extra":        map[string]any{"tone": "invalid-tone"},
	}, cookies, "")
	if rec.Code != 422 {
		t.Fatalf("expected 422 for invalid declared extra_param enum, got %d %s", rec.Code, rec.Body.String())
	}

	// Valid instructions + arbitrary voice + valid extra_param + arbitrary unknown extra all pass through!
	rec = doJSON(t, app.Admin, "POST", "/admin/api/playground/speech", map[string]any{
		"model":        "local-tts/mystery-model",
		"voice":        "any-arbitrary-voice",
		"input":        "hello",
		"instructions": "speak softly",
		"extra":        map[string]any{"tone": "warm", "custom_flag": 42},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("expected 200 for valid compat spec call, got %d %s", rec.Code, rec.Body.String())
	}
	if lastPayload["voice"] != "any-arbitrary-voice" || lastPayload["instructions"] != "speak softly" || lastPayload["tone"] != "warm" {
		t.Fatalf("unexpected upstream payload: %#v", lastPayload)
	}
}

func TestAPIKeyRevealSecret(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	// Newly created key stores encrypted secret and can be revealed later.
	rec := doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name": "revealable-key",
	}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("create api key failed: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		APIKey string `json:"api_key"`
		Key    struct {
			ID        string `json:"id"`
			HasSecret bool   `json:"has_secret"`
		} `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.Key.HasSecret || !strings.HasPrefix(created.APIKey, "sk-dolphin-") {
		t.Fatalf("unexpected created key response: %+v", created)
	}

	// List endpoint does not leak plaintext secret, only has_secret=true.
	rec = doJSON(t, app.Admin, "GET", "/admin/api/api-keys", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("list api keys failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), created.APIKey) {
		t.Fatalf("list api keys must not include raw secret")
	}
	if !strings.Contains(rec.Body.String(), `"has_secret":true`) {
		t.Fatalf("expected has_secret=true in list response: %s", rec.Body.String())
	}

	// Reveal endpoint returns the exact original key.
	rec = doJSON(t, app.Admin, "GET", "/admin/api/api-keys/"+created.Key.ID+"/secret", nil, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("reveal api key failed: %d %s", rec.Code, rec.Body.String())
	}
	var revealed struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &revealed); err != nil {
		t.Fatal(err)
	}
	if revealed.APIKey != created.APIKey {
		t.Fatalf("revealed api key mismatch: got %q want %q", revealed.APIKey, created.APIKey)
	}

	// Legacy key without ciphertext reports has_secret=false and 404 SECRET_UNAVAILABLE.
	legacyID := "key_legacy_no_cipher"
	if err := app.Store.CreateAPIKey(context.Background(), store.APIKey{
		ID:        legacyID,
		Name:      "legacy",
		KeyHash:   app.Keys.Hash("sk-dolphin-legacy_secret"),
		KeyPrefix: "sk-dolphin-legacy...",
		Status:    "active",
	}); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, app.Admin, "GET", "/admin/api/api-keys/"+legacyID+"/secret", nil, cookies, "")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "SECRET_UNAVAILABLE") {
		t.Fatalf("expected 404 SECRET_UNAVAILABLE for legacy key, got %d %s", rec.Code, rec.Body.String())
	}
}
