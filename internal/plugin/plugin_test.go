package plugin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"voice-gateway/internal/config"
	"voice-gateway/internal/media"
	"voice-gateway/internal/plugin"
	"voice-gateway/internal/server"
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
		"secrets":   map[string]any{"api_key": "demo-plugin-secret"},
	}, cookies, "")
	if rec.Code != 200 {
		t.Fatalf("upsert plugin provider: %d %s", rec.Code, rec.Body.String())
	}

	// Test live /health probe on the Python subprocess
	rec = doJSON(t, app.Admin, "POST", "/admin/api/providers/echo-python/test", nil, cookies, "")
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
		"model":           "echo-python/echo-tts-v1",
		"voice":           "warm",
		"input":           "Hello from Python plugin",
		"response_format": "wav",
		"extra":           map[string]any{"tone_hz": 520},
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

	_ = conn.Write(wctx, websocket.MessageText, []byte(`{"type":"start","model":"remote-voice/rem-tts","voice":"default","format":"pcm","sample_rate":16000}`))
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
}
