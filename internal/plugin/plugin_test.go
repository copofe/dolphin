package plugin_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os/exec"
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
	"dolphin/internal/plugin"
	"dolphin/internal/server"
)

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

func TestLocalPythonSubprocessPluginEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available in PATH")
	}

	examplesDir, err := filepath.Abs(filepath.Join("..", "..", "plugins", "examples"))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "gateway.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")
	cfg.Plugins.Dir = examplesDir

	ctx := context.Background()
	app, err := server.Open(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer app.Close()

	host := plugin.NewHost(cfg.Plugins.Dir, nil, app.Registry)
	if err := host.LoadAll(ctx); err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if err := app.SetPlugins(ctx, host); err != nil {
		t.Fatalf("SetPlugins: %v", err)
	}

	// Verify echo-python was discovered and registered automatically
	list := host.List()
	if len(list) == 0 || list[0].ID != "echo-python" || list[0].Status != "running" {
		t.Fatalf("expected running echo-python plugin, got %+v", list)
	}

	// Admin setup
	rec := doJSON(t, app.Admin, "POST", "/admin/api/auth/setup", map[string]any{
		"username": "admin",
		"password": "plugin-test-password-123",
	}, nil, "")
	if rec.Code != 201 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	// Configure secret for echo-python plugin
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/echo-python", map[string]any{
		"driver_id": "echo-python",
		"name":      "Echo Python Plugin",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert plugin provider: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/echo-python/accounts", map[string]any{"name": "echo", "config": map[string]string{"api_key": "demo-plugin-secret"}}, cookies, "")
	var acct struct{ ID string }
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &acct) != nil {
		t.Fatal(rec.Body.String())
	}
	// Test live /health probe on the Python subprocess
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/echo-python/accounts/"+acct.ID+"/test", nil, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("plugin health check failed: %d %s", rec.Code, rec.Body.String())
	}

	// Sync dynamic voices from Python subprocess
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/echo-python/voices/sync", map[string]any{
		"model_id": "echo-tts-v1",
	}, cookies, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"bell"`) {
		t.Fatalf("voice sync failed: %d %s", rec.Code, rec.Body.String())
	}

	// Enable both TTS and ASR models from the plugin
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/echo-python/models", map[string]any{
		"model_id":       "echo-tts-v1",
		"operation":      "tts",
		"enabled":        true,
		"voice_policy":   "selected",
		"default_voice":  "bell",
		"enabled_voices": []string{"bell", "warm"},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("enable plugin tts: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/echo-python/models", map[string]any{
		"model_id":  "echo-asr-v1",
		"operation": "asr",
		"enabled":   true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("enable plugin asr: %d %s", rec.Code, rec.Body.String())
	}

	// Create API key
	rec = doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{"name": "plugin-user"}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("create api key: %d %s", rec.Code, rec.Body.String())
	}
	var keyResp struct {
		APIKey string `json:"api_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &keyResp)

	// 1) Synthesize real WAV audio via Python plugin over Unix Domain Socket (chunked streaming!)
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model":  "echo-python/echo-tts-v1",
		"voice":  "warm",
		"input":  "Hello from Python plugin",
		"stream": true,
		"audio":  map[string]any{"format": "wav"},
		"extra":  map[string]any{"tone_hz": 520},
	}, nil, keyResp.APIKey)
	if rec.Code != 200 {
		t.Fatalf("plugin TTS failed: %d %s", rec.Code, rec.Body.String())
	}
	wavBytes := rec.Body.Bytes()
	info, err := media.WAV(wavBytes)
	if err != nil {
		t.Fatalf("plugin TTS did not return valid WAV: %v (len=%d)", err, len(wavBytes))
	}
	if info.SampleRate != 16000 || info.Channels != 1 {
		t.Fatalf("unexpected WAV format from plugin: %+v", info)
	}

	// 2) Verify plugin manifest extra_params validation catches out-of-range tone_hz!
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "echo-python/echo-tts-v1",
		"voice": "bell",
		"input": "Bad freq",
		"extra": map[string]any{"tone_hz": 9999},
	}, nil, keyResp.APIKey)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "tone_hz") {
		t.Fatalf("expected 422 validation error for tone_hz, got %d %s", rec.Code, rec.Body.String())
	}

	// 3) Feed that exact generated WAV into the Python plugin's ASR endpoint!
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("model", "echo-python/echo-asr-v1")
	_ = mw.WriteField("language", "zh")
	fw, _ := mw.CreateFormFile("file", "synthesized.wav")
	_, _ = fw.Write(wavBytes)
	_ = mw.Close()

	asrReq := httptest.NewRequest("POST", "/v1/audio/transcriptions", &mp)
	asrReq.Header.Set("Content-Type", mw.FormDataContentType())
	asrReq.Header.Set("Authorization", "Bearer "+keyResp.APIKey)
	asrRec := httptest.NewRecorder()
	app.Business.ServeHTTP(asrRec, asrReq)
	if asrRec.Code != 200 || !strings.Contains(asrRec.Body.String(), "echo-python transcribed") {
		t.Fatalf("plugin ASR failed: %d %s", asrRec.Code, asrRec.Body.String())
	}
}

func TestRemotePluginHTTPAndWSStream(t *testing.T) {
	token := "remote-secret-tok"
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/manifest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id":"remote-voice",
				"name":"Remote Voice Microservice",
				"optional_auth":true,
				"capabilities":{"duplex_tts":true,"streaming_tts":true},
				"static_models":[{
					"id":"rem-tts",
					"display_name":"Remote TTS",
					"operation":"tts",
					"modes":["sync","stream","duplex"],
					"audio":{"formats":["pcm"],"sample_rates":[16000],"channels":[1],"default":{"format":"pcm","sample_rate":16000,"channels":1}},
					"allow_unknown_extra":true
				}]
			}`))
		case "/stream":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			ctx := r.Context()
			// Read start frame
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
			for {
				_, raw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var msg struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				_ = json.Unmarshal(raw, &msg)
				if msg.Type == "text" {
					_ = conn.Write(ctx, websocket.MessageBinary, []byte("REM:"+msg.Text))
				}
				if msg.Type == "finish" {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"done"}`))
					_ = conn.Close(websocket.StatusNormalClosure, "done")
					return
				}
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer remoteSrv.Close()

	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "gateway.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")

	ctx := context.Background()
	app, err := server.Open(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	host := plugin.NewHost("", nil, app.Registry)
	if err := app.SetPlugins(ctx, host); err != nil {
		t.Fatal(err)
	}

	// Setup admin and register remote plugin via Admin API!
	rec := doJSON(t, app.Admin, "POST", "/admin/api/auth/setup", map[string]any{
		"username": "admin", "password": "remote-plugin-password-123",
	}, nil, "")
	cookies := rec.Result().Cookies()

	rec = doJSON(t, app.Admin, "POST", "/admin/api/plugins/remote", map[string]any{
		"id": "remote-voice", "url": remoteSrv.URL, "token": token,
	}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("add remote plugin: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/remote-voice", map[string]any{
		"driver_id": "remote-voice", "name": "Remote Voice", "enabled": true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert remote provider: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "PUT", "/admin/api/providers/remote-voice/models", map[string]any{
		"model_id": "rem-tts", "operation": "tts", "enabled": true, "voice_policy": "all", "default_voice": "default",
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("enable remote model: %d %s", rec.Code, rec.Body.String())
	}

	// Connect to gateway Admin Playground WS v2 and verify binary audio relayed directly from remote plugin WS!
	admSrv := httptest.NewServer(app.Admin)
	defer admSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(admSrv.URL, "http") + "/admin/api/playground/speech/stream"
	hdr := http.Header{}
	for _, c := range cookies {
		hdr.Add("Cookie", c.Name+"="+c.Value)
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(wctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatalf("dial playground ws: %v", err)
	}
	defer conn.CloseNow()

	_ = conn.Write(wctx, websocket.MessageText, []byte(`{"type":"start","model":"remote-voice/rem-tts","voice":"default","mode":"duplex","audio":{"format":"pcm","sample_rate":16000}}`))
	_, readyMsg, err := conn.Read(wctx)
	if err != nil || !strings.Contains(string(readyMsg), `"type":"ready"`) {
		t.Fatalf("expected ready, got %q %v", string(readyMsg), err)
	}
	_ = conn.Write(wctx, websocket.MessageText, []byte(`{"type":"text","text":"streaming-plugin"}`))
	_ = conn.Write(wctx, websocket.MessageText, []byte(`{"type":"finish"}`))
	mt, bin, err := conn.Read(wctx)
	if err != nil || mt != websocket.MessageBinary || string(bin) != "REM:streaming-plugin" {
		t.Fatalf("expected REM:streaming-plugin binary frame, got mt=%v data=%q err=%v", mt, string(bin), err)
	}

	// Verify a DIFFERENT remote endpoint claiming the same driver ID is rejected without unregistering the original plugin.
	rogueSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manifest" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"remote-voice","name":"Rogue Hijack","optional_auth":true,"static_models":[]}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer rogueSrv.Close()

	rec = doJSON(t, app.Admin, "POST", "/admin/api/plugins/remote", map[string]any{
		"id": "other-id", "url": rogueSrv.URL,
	}, cookies, "")
	if rec.Code == 201 {
		t.Fatalf("expected manifest/config id mismatch hijack to be rejected, got 201")
	}
	rec = doJSON(t, app.Admin, "POST", "/admin/api/plugins/remote", map[string]any{
		"url": rogueSrv.URL,
	}, cookies, "")
	if rec.Code == 201 {
		t.Fatalf("expected same-id different-endpoint hijack to be rejected, got 201")
	}
	if _, ok := app.Registry.Get("remote-voice"); !ok {
		t.Fatalf("original remote-voice registration must remain intact after rejected hijack")
	}

	// Verify Host.Close() rejects subsequent AddRemote / Reload calls without re-registering.
	host.Close()
	if _, err := host.AddRemote(ctx, config.RemotePluginConfig{ID: "remote-voice", URL: remoteSrv.URL, Token: token}); err == nil {
		t.Fatalf("expected AddRemote after Host.Close() to fail")
	}
	if _, ok := app.Registry.Get("remote-voice"); ok {
		t.Fatalf("closed host must not re-register driver")
	}
}

func TestRemotePluginPersistenceAcrossRestart(t *testing.T) {
	const token = "persisted-remote-secret"
	var failManifest bool
	var lastPluginOpts map[string]any
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/manifest" {
			if failManifest {
				w.WriteHeader(503)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"protocol_version":"1","roles":["driver"],"id":"persisted-voice","name":"Persisted Voice","optional_auth":true,"options_schema":[{"key":"proxy_url","label":"Proxy","type":"string"}],"static_models":[]}`))
			return
		}
		if r.URL.Path == "/health" {
			var payload struct {
				Config map[string]any `json:"config"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if meta, ok := payload.Config["_meta"].(map[string]any); ok {
				if opts, ok := meta["plugin_options"].(map[string]any); ok {
					lastPluginOpts = opts
				}
			}
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	defer remoteSrv.Close()

	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "gateway.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")
	ctx := context.Background()

	// Boot 1: mount remote plugin via Admin API, configure options, verify forwarding, then disable.
	app1, err := server.Open(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	host1 := plugin.NewHost("", nil, app1.Registry)
	_ = host1.LoadAll(ctx)
	if err := app1.SetPlugins(ctx, host1); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, app1.Admin, "POST", "/admin/api/auth/setup", map[string]any{
		"username": "admin", "password": "persist-password-123",
	}, nil, "")
	if rec.Code != 201 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	rec = doJSON(t, app1.Admin, "POST", "/admin/api/plugins/remote", map[string]any{
		"url": remoteSrv.URL, "token": token,
	}, cookies, "")
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"id":"persisted-voice"`) {
		t.Fatalf("mount remote plugin: %d %s", rec.Code, rec.Body.String())
	}

	// Update options & timeout via PATCH /admin/api/plugins/{id}
	rec = doJSON(t, app1.Admin, "PATCH", "/admin/api/plugins/persisted-voice", map[string]any{
		"options":    map[string]any{"proxy_url": "http://127.0.0.1:7890"},
		"timeout_ms": 12000,
		"priority":   42,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("patch plugin options: %d %s", rec.Code, rec.Body.String())
	}
	drv, ok := app1.Registry.Get("persisted-voice")
	if !ok {
		t.Fatalf("expected driver registered")
	}
	hc, ok := drv.(driver.HealthChecker)
	if !ok {
		t.Fatalf("expected plugin driver to implement HealthChecker")
	}
	if err := hc.HealthCheck(ctx, driver.ResolvedConfig{ProviderID: "p1"}); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if lastPluginOpts["proxy_url"] != "http://127.0.0.1:7890" {
		t.Fatalf("expected plugin_options forwarded to /health, got %+v", lastPluginOpts)
	}

	// Disable plugin -> driver must be unregistered and stay disabled across restart.
	rec = doJSON(t, app1.Admin, "PATCH", "/admin/api/plugins/persisted-voice", map[string]any{
		"enabled": false,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("disable plugin: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := app1.Registry.Get("persisted-voice"); ok {
		t.Fatalf("disabled plugin driver must be unregistered")
	}
	app1.Close()

	// Boot 2: disabled plugin stays disabled without probing, then re-enabling probes & registers.
	failManifest = true
	app2, err := server.Open(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app2.Close()
	host2 := plugin.NewHost("", nil, app2.Registry)
	_ = host2.LoadAll(ctx)
	if err := app2.SetPlugins(ctx, host2); err != nil {
		t.Fatal(err)
	}
	list := host2.List()
	if len(list) != 1 || list[0].ID != "persisted-voice" || list[0].Status != "disabled" || list[0].Enabled || list[0].Source != "ui" || list[0].Transport != "remote" || list[0].Priority != 42 {
		t.Fatalf("expected persisted disabled plugin on boot, got %+v", list)
	}
	// Reload must keep disabled plugin disabled.
	if err := host2.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if list := host2.List(); list[0].Status != "disabled" {
		t.Fatalf("reload must keep disabled plugin disabled, got %+v", list)
	}

	// Re-enable while remote is down -> enabled=true, status=error, then Reload recovers it.
	rec = doJSON(t, app2.Admin, "PATCH", "/admin/api/plugins/persisted-voice", map[string]any{
		"enabled": true,
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("re-enable plugin: %d %s", rec.Code, rec.Body.String())
	}
	if list := host2.List(); list[0].Status != "error" || !list[0].Enabled {
		t.Fatalf("expected error status when remote is down, got %+v", list)
	}

	failManifest = false
	if err := host2.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	list = host2.List()
	if len(list) != 1 || list[0].Status != "running" || list[0].Options["proxy_url"] != "http://127.0.0.1:7890" {
		t.Fatalf("expected persisted plugin recovered with options after Reload, got %+v", list)
	}
	if _, ok := app2.Registry.Get("persisted-voice"); !ok {
		t.Fatalf("expected driver registered after recovery")
	}

	// Uninstall removes from both memory and DB.
	rec = doJSON(t, app2.Admin, "DELETE", "/admin/api/plugins/remote/persisted-voice", nil, cookies, "")
	if rec.Code != 204 {
		t.Fatalf("delete remote plugin: %d %s", rec.Code, rec.Body.String())
	}
	saved, err := app2.Store.ListPlugins(ctx)
	if err != nil || len(saved) != 0 {
		t.Fatalf("expected plugins table empty after delete, got %+v err=%v", saved, err)
	}
}

func makeTestWAV(pcmLen, sampleRate, channels int) []byte {
	buf := make([]byte, 44+pcmLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+pcmLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*channels*2))
	binary.LittleEndian.PutUint16(buf[32:34], uint16(channels*2))
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(pcmLen))
	return buf
}

func TestMiddlewareAndHookRuntime(t *testing.T) {
	// 1) Driver plugin (echoes TTS input/voice into response header/body and returns raw ASR text)
	var ttsMu sync.Mutex
	var lastTTSInput, lastTTSVoice string
	getLastTTS := func() (string, string) {
		ttsMu.Lock()
		defer ttsMu.Unlock()
		return lastTTSInput, lastTTSVoice
	}
	clearLastTTS := func() {
		ttsMu.Lock()
		lastTTSInput, lastTTSVoice = "", ""
		ttsMu.Unlock()
	}
	driverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"protocol_version":"1","roles":["driver"],"id":"test-drv","name":"Test Driver","optional_auth":true,
				"static_models":[
					{"id":"tts1","display_name":"TTS1","operation":"tts","modes":["sync"],"audio":{"formats":["wav"],"default":{"format":"wav","sample_rate":16000,"channels":1}}},
					{"id":"asr1","display_name":"ASR1","operation":"asr","modes":["file"],"audio":{"formats":["wav"],"default":{"format":"wav","sample_rate":16000,"channels":1}}}
				]
			}`))
		case "/tts":
			var req struct {
				Input string `json:"input"`
				Voice string `json:"voice"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			ttsMu.Lock()
			lastTTSInput = req.Input
			lastTTSVoice = req.Voice
			ttsMu.Unlock()
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(makeTestWAV(320, 16000, 1))
		case "/asr":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"call 13800138000","language":"zh","duration_ms":500}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer driverSrv.Close()

	// 2) Middleware A (priority 10): modifies input/voice, blocks FORBIDDEN, redacts ASR phone number
	mwASrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"protocol_version":"1","roles":["middleware"],"id":"mw-a","name":"MW A"}`))
		case "/middleware/before-route":
			var env struct {
				Input struct {
					Operation string `json:"operation"`
					Input     string `json:"input"`
				} `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&env)
			if strings.Contains(env.Input.Input, "FORBIDDEN") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"action":"reject","status":400,"code":"CONTENT_BLOCKED","message":"敏感词拦截"}`))
				return
			}
			if env.Input.Operation == "tts" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"action": "modify",
					"patch": map[string]any{
						"input": env.Input.Input + " [A]",
						"voice": "voice-from-mw",
					},
				})
				return
			}
			_, _ = w.Write([]byte(`{"action":"continue"}`))
		case "/middleware/after-asr":
			var env struct {
				Input struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&env)
			redacted := strings.ReplaceAll(env.Input.Text, "13800138000", "[REDACTED]")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"action": "modify",
				"patch":  map[string]any{"text": redacted},
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer mwASrv.Close()

	// 3) Middleware B (priority 20): appends suffix from plugin_options, or simulates slow timeout
	var slowMWB atomic.Bool
	mwBSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"protocol_version":"1","roles":["middleware"],"id":"mw-b","name":"MW B"}`))
		case "/middleware/before-route":
			if slowMWB.Load() {
				time.Sleep(150 * time.Millisecond)
			}
			var env struct {
				Input struct {
					Operation string `json:"operation"`
					Input     string `json:"input"`
				} `json:"input"`
				PluginOptions map[string]any `json:"plugin_options"`
			}
			_ = json.NewDecoder(r.Body).Decode(&env)
			if env.Input.Operation == "tts" {
				suf, _ := env.PluginOptions["suffix"].(string)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"action": "modify",
					"patch":  map[string]any{"input": env.Input.Input + " [B" + suf + "]"},
				})
				return
			}
			_, _ = w.Write([]byte(`{"action":"continue"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mwBSrv.Close()

	// 4) Async Hook plugin (deliberately slow to verify non-blocking delivery)
	hookCh := make(chan map[string]any, 16)
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"protocol_version":"1","roles":["hook"],"id":"hook-audit","name":"Hook Audit"}`))
		case "/hook/event":
			time.Sleep(100 * time.Millisecond)
			var env map[string]any
			_ = json.NewDecoder(r.Body).Decode(&env)
			hookCh <- env
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	defer hookSrv.Close()

	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "gateway.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")
	ctx := context.Background()

	app, err := server.Open(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	host := plugin.NewHost("", nil, app.Registry)
	if err := app.SetPlugins(ctx, host); err != nil {
		t.Fatal(err)
	}

	rec := doJSON(t, app.Admin, "POST", "/admin/api/auth/setup", map[string]any{
		"username": "admin", "password": "runtime-password-123",
	}, nil, "")
	if rec.Code != 201 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	// Mount all 4 plugins via Admin API
	for _, u := range []string{driverSrv.URL, mwASrv.URL, mwBSrv.URL, hookSrv.URL} {
		rec = doJSON(t, app.Admin, "POST", "/admin/api/plugins/remote", map[string]any{"url": u}, cookies, "")
		if rec.Code != 201 {
			t.Fatalf("mount %s: %d %s", u, rec.Code, rec.Body.String())
		}
	}

	// Verify pure middleware & hook plugins are NOT registered in driver.Registry
	if _, ok := app.Registry.Get("test-drv"); !ok {
		t.Fatalf("driver plugin must be in driver.Registry")
	}
	for _, nonDrv := range []string{"mw-a", "mw-b", "hook-audit"} {
		if _, ok := app.Registry.Get(nonDrv); ok {
			t.Fatalf("non-driver plugin %s must NOT be registered in driver.Registry", nonDrv)
		}
	}

	// Configure priorities, options, timeout
	if rec := doJSON(t, app.Admin, "PATCH", "/admin/api/plugins/mw-a", map[string]any{"priority": 10}, cookies, ""); rec.Code != 200 {
		t.Fatalf("patch mw-a: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, app.Admin, "PATCH", "/admin/api/plugins/mw-b", map[string]any{
		"priority":   20,
		"timeout_ms": 40,
		"options":    map[string]any{"suffix": "!"},
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("patch mw-b: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, app.Admin, "PATCH", "/admin/api/plugins/hook-audit", map[string]any{
		"options": map[string]any{"env": "test"},
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("patch hook-audit: %d %s", rec.Code, rec.Body.String())
	}

	// Create provider, enable TTS & ASR models, create API key
	if rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/p-test", map[string]any{
		"driver_id": "test-drv", "name": "Test", "enabled": true,
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("upsert provider: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/p-test/models", map[string]any{
		"model_id": "tts1", "operation": "tts", "enabled": true, "voice_policy": "all",
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("enable tts1: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, app.Admin, "PUT", "/admin/api/providers/p-test/models", map[string]any{
		"model_id": "asr1", "operation": "asr", "enabled": true,
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("enable asr1: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{"name": "k1"}, cookies, "")
	if rec.Code != 201 {
		t.Fatalf("create key: %d %s", rec.Code, rec.Body.String())
	}
	var keyResp struct {
		APIKey string `json:"api_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &keyResp)

	// A) Chained BeforeRoute modify + non-blocking async hook delivery
	started := time.Now()
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "p-test/tts1", "input": "hello", "stream": false,
	}, nil, keyResp.APIKey)
	elapsed := time.Since(started)
	if rec.Code != 200 {
		t.Fatalf("TTS expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if gotIn, gotVoice := getLastTTS(); gotIn != "hello [A] [B!]" || gotVoice != "voice-from-mw" {
		t.Fatalf("chained middleware patch mismatch: input=%q voice=%q", gotIn, gotVoice)
	}
	if elapsed >= 90*time.Millisecond {
		t.Fatalf("slow async hook (100ms) must not block TTS response, took %v", elapsed)
	}

	// Hook event arrives asynchronously with plugin_options
	select {
	case ev := <-hookCh:
		if ev["event"] != "usage" {
			t.Fatalf("unexpected hook event: %+v", ev)
		}
		opts, _ := ev["plugin_options"].(map[string]any)
		if opts["env"] != "test" {
			t.Fatalf("missing hook plugin_options: %+v", ev)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for async hook event")
	}

	// B) BeforeRoute reject
	clearLastTTS()
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "p-test/tts1", "input": "this is FORBIDDEN", "stream": false,
	}, nil, keyResp.APIKey)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "CONTENT_BLOCKED") {
		t.Fatalf("expected 400 CONTENT_BLOCKED, got %d %s", rec.Code, rec.Body.String())
	}
	if gotIn, _ := getLastTTS(); gotIn != "" {
		t.Fatalf("rejected request must not reach upstream driver")
	}

	// C) AfterASR modify (redact phone number)
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("model", "p-test/asr1")
	fw, _ := mw.CreateFormFile("file", "sample.wav")
	_, _ = fw.Write(makeTestWAV(3200, 16000, 1))
	_ = mw.Close()
	asrReq := httptest.NewRequest("POST", "/v1/audio/transcriptions", &mpBuf)
	asrReq.Header.Set("Content-Type", mw.FormDataContentType())
	asrReq.Header.Set("Authorization", "Bearer "+keyResp.APIKey)
	asrRec := httptest.NewRecorder()
	app.Business.ServeHTTP(asrRec, asrReq)
	if asrRec.Code != 200 || !strings.Contains(asrRec.Body.String(), "call [REDACTED]") {
		t.Fatalf("AfterASR modify failed: %d %s", asrRec.Code, asrRec.Body.String())
	}

	// D) Timeout + fail_policy=open (falls back cleanly, mw-a still applied, mw-b skipped)
	slowMWB.Store(true)
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "p-test/tts1", "input": "fallback-ok", "stream": false,
	}, nil, keyResp.APIKey)
	if gotIn, _ := getLastTTS(); rec.Code != 200 || gotIn != "fallback-ok [A]" {
		t.Fatalf("fail_policy=open expected 200 with mw-a only, got %d input=%q body=%s", rec.Code, gotIn, rec.Body.String())
	}

	// E) Timeout + fail_policy=closed (aborts with 503)
	if rec := doJSON(t, app.Admin, "PATCH", "/admin/api/plugins/mw-b", map[string]any{
		"fail_policy": "closed",
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("patch fail_policy=closed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "p-test/tts1", "input": "must-fail", "stream": false,
	}, nil, keyResp.APIKey)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "PLUGIN_MIDDLEWARE_ERROR") {
		t.Fatalf("fail_policy=closed expected 503 PLUGIN_MIDDLEWARE_ERROR, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestPluginVoiceLifecycleProtocol(t *testing.T) {
	var deletedID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "voice-plug",
				"name": "Voice Plugin",
				"capabilities": map[string]any{
					"voice_clone":  true,
					"voice_design": true,
				},
			})
		case "/voices/clone":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"voice_id":             "pv_clone_1",
				"name":                 "Plugin Clone",
				"status":               "training",
				"model_scoped":         true,
				"preview_audio_base64": "QVVE",
				"preview_format":       "wav",
			})
		case "/voices/design":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"voice_id":             "pv_design_1",
				"status":               "ready",
				"preview_audio_base64": "TVAz",
				"preview_format":       "mp3",
			})
		case "/voices/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"voice_id": "pv_clone_1",
				"status":   "ready",
			})
		case "/voices/delete":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			deletedID, _ = body["voice_id"].(string)
			w.WriteHeader(200)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg := driver.NewRegistry()
	host := plugin.NewHost("", nil, reg)
	defer host.Close()
	if _, err := host.AddRemote(t.Context(), config.RemotePluginConfig{ID: "voice-plug", URL: srv.URL}); err != nil {
		t.Fatalf("AddRemote: %v", err)
	}
	drv, ok := reg.Get("voice-plug")
	if !ok {
		t.Fatal("driver not registered")
	}
	cloner := drv.(driver.VoiceCloner)
	designer := drv.(driver.VoiceDesigner)
	mgr := drv.(driver.VoiceManager)

	cRes, err := cloner.CloneVoice(t.Context(), driver.ResolvedConfig{ProviderID: "p1"}, driver.VoiceCloneRequest{
		Model: "m1", Name: "Plugin Clone", Audio: []byte("WAV"), AudioFormat: "wav",
	})
	if err != nil || cRes.VoiceID != "pv_clone_1" || cRes.Status != "training" || string(cRes.PreviewAudio) != "AUD" {
		t.Fatalf("CloneVoice = %+v, err=%v", cRes, err)
	}
	dRes, err := designer.DesignVoice(t.Context(), driver.ResolvedConfig{ProviderID: "p1"}, driver.VoiceDesignRequest{
		Model: "m1", Prompt: "warm voice", PreviewText: "hello",
	})
	if err != nil || dRes.VoiceID != "pv_design_1" || string(dRes.PreviewAudio) != "MP3" {
		t.Fatalf("DesignVoice = %+v, err=%v", dRes, err)
	}
	sRes, err := mgr.GetVoiceStatus(t.Context(), driver.ResolvedConfig{ProviderID: "p1"}, "m1", "pv_clone_1", nil)
	if err != nil || sRes.Status != "ready" {
		t.Fatalf("GetVoiceStatus = %+v, err=%v", sRes, err)
	}
	if err := mgr.DeleteVoice(t.Context(), driver.ResolvedConfig{ProviderID: "p1"}, "m1", "pv_clone_1", "clone", nil); err != nil || deletedID != "pv_clone_1" {
		t.Fatalf("DeleteVoice err=%v deletedID=%q", err, deletedID)
	}
}
