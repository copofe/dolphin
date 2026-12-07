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
	"voice-gateway/internal/config"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/store"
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

func TestZeroFrictionOpenAICompatAndMultiKeyFailover(t *testing.T) {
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

	// Step 1: Configure openai_compat provider in a single PUT (with first secret)
	rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat", map[string]any{
		"driver_id": "openai_compat",
		"name":      "Local Mock TTS/ASR",
		"base_url":  mockUpstream.URL + "/v1",
		"enabled":   true,
		"secrets":   map[string]any{"api_key": "key-rate-limited"},
		"key_label": "Primary Key",
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert provider failed: %d %s", rec.Code, rec.Body.String())
	}

	// Add second healthy key into the same vendor's multi-key pool
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/openai_compat/keys", map[string]any{
		"label":    "Backup Key",
		"priority": 20,
		"secrets":  map[string]any{"api_key": "key-healthy"},
	}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("add second key failed: %d %s", rec.Code, rec.Body.String())
	}

	// Step 2: Enable TTS model (kokoro) with default_extra and ASR model (whisper-1)
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/openai_compat/models", map[string]any{
		"model_id":       "kokoro",
		"operation":      "tts",
		"display_name":   "Kokoro TTS",
		"enabled":        true,
		"voice_policy":   "selected",
		"default_voice":  "af_heart",
		"default_extra":  map[string]any{"vendor_flag": "from-model-default"},
		"enabled_voices": []string{"af_heart"},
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

	// Zero-prerequisite Admin Playground + Voice Audition (no external API key created yet!)
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/openai_compat/voices/preview", map[string]any{
		"model_id": "kokoro",
		"voice_id": "af_heart",
		"text":     "Audition test",
	}, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "mock-mp3-stream-bytes") {
		t.Fatalf("voice preview failed: %d %s", rec.Code, rec.Body.String())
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

	// Streaming POST /v1/audio/speech with future unknown extra + reserved-key attempt
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":           "openai_compat/kokoro",
		"input":           "Hello world",
		"voice":           "af_heart",
		"response_format": "mp3",
		"extra": map[string]any{
			"future_vendor_knob": 42,
			"model":              "hacked-model-should-be-overwritten",
		},
	}, nil, apiKey)
	if rec.Code != 200 {
		t.Fatalf("POST /v1/audio/speech failed: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "mock-mp3-stream-bytes") {
		t.Fatalf("unexpected audio stream body: %q", rec.Body.String())
	}
	// Verify key1 remained in cooldown and wasn't hit again!
	if key1Hits.Load() != 1 {
		t.Fatalf("expected key1 to stay in cooldown, got %d hits", key1Hits.Load())
	}
	// Verify 3-level merge + unknown passthrough + reserved-key protection
	speechMu.Lock()
	if seenSpeechBody["model"] != "kokoro" {
		t.Fatalf("reserved field model was overwritten: %v", seenSpeechBody["model"])
	}
	if seenSpeechBody["vendor_flag"] != "from-model-default" {
		t.Fatalf("model default_extra not merged: %v", seenSpeechBody)
	}
	if seenSpeechBody["future_vendor_knob"] != float64(42) {
		t.Fatalf("unknown extra param not passed through: %v", seenSpeechBody)
	}
	speechMu.Unlock()

	// Invalid known param (speed out of range) -> actionable 422
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "openai_compat/kokoro",
		"input": "Hello",
		"speed": 99.0,
	}, nil, apiKey)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "INVALID_PARAMETER") {
		t.Fatalf("expected 422 INVALID_PARAMETER for bad speed, got %d %s", rec.Code, rec.Body.String())
	}

	// JSON Base64 response mode
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":         "openai_compat/kokoro",
		"input":         "Hello json",
		"response_mode": "json",
	}, nil, apiKey)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"audio":`) {
		t.Fatalf("json response_mode failed: %d %s", rec.Code, rec.Body.String())
	}

	// ASR multipart upload in json, verbose_json, srt, vtt, text
	wav := makeTestWAV(16000, 16000)
	for _, rf := range []string{"json", "verbose_json", "text", "srt", "vtt"} {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("model", "openai_compat/whisper-1")
		_ = mw.WriteField("response_format", rf)
		fw, _ := mw.CreateFormFile("file", "sample.wav")
		_, _ = fw.Write(wav)
		_ = mw.Close()

		req := httptest.NewRequest("POST", "/v1/audio/transcriptions", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+apiKey)
		w := httptest.NewRecorder()
		app.Business.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("ASR %s failed: %d %s", rf, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "hello v3 gateway") {
			t.Fatalf("ASR %s missing transcript text: %s", rf, w.Body.String())
		}
		if rf == "vtt" && !strings.HasPrefix(w.Body.String(), "WEBVTT") {
			t.Fatalf("expected WEBVTT header, got %q", w.Body.String())
		}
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
			{
				ID: "asr-mock", DisplayName: "Mock ASR", Operation: "asr",
				Modes: []string{"file", "realtime"},
				Audio: driver.AudioSpec{
					Formats: []string{"pcm"}, SampleRates: []int{16000}, Channels: []int{1},
					Default: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
				},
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

func TestFallbackAliasAndPureBinaryWSv2(t *testing.T) {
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

	// Create ASR failover alias (primary -> backup)
	rec := doJSON(t, app.Admin, "PUT", "/admin/api/aliases", map[string]any{
		"id":       "asr/prod",
		"type":     "asr",
		"strategy": "failover",
		"targets": []map[string]any{
			{"provider_id": "mock_primary", "model_id": "asr-mock"},
			{"provider_id": "mock_backup", "model_id": "asr-mock"},
		},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert alias: %d %s", rec.Code, rec.Body.String())
	}

	apiKey := createAPIKey(t, app, cookies, "ws-and-alias-client")

	// Test ASR alias failover: mock_primary returns 503 -> transparently falls over to mock_backup!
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
		t.Fatalf("ASR alias failover failed: %d %s", w.Code, w.Body.String())
	}

	// Test TTS inline transcoding (pcm -> mulaw via pure-Go Transcoder)
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":             "mock_primary/tts-mock",
		"input":             "hello mulaw",
		"response_format":   "mulaw",
		"sample_rate":       8000,
		"channels":          1,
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

	// 1) Duplex TTS WebSocket
	ttsConn, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/speech/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + apiKey}},
	})
	if err != nil {
		t.Fatalf("dial tts ws: %v", err)
	}
	defer ttsConn.CloseNow()

	_ = ttsConn.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"mock_primary/tts-mock","voice":"v1","format":"pcm","sample_rate":16000}`))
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

	// 2) Realtime ASR WebSocket (pure binary audio upload)
	asrConn, _, err := websocket.Dial(ctx, wsURL+"/v1/audio/transcriptions/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + apiKey}},
	})
	if err != nil {
		t.Fatalf("dial asr ws: %v", err)
	}
	defer asrConn.CloseNow()

	_ = asrConn.Write(ctx, websocket.MessageText, []byte(`{"type":"start","model":"mock_backup/asr-mock","format":"pcm","sample_rate":16000,"channels":1}`))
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
	raw := "vg_sk_bench_key_0123456789abcdef"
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
		"secrets":   map[string]any{"api_key": "mimo-test-key"},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert mimo failed: %d %s", rec.Code, rec.Body.String())
	}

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
