package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"dolphin/internal/config"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/server"
)

type fakeVoiceDriver struct {
	mu           sync.Mutex
	cloneStatus  string
	polledStatus string
	synthCalls   []struct{ AccountID, VoiceID string }
	deletedIDs   []string
	designSeq    int
}

func (f *fakeVoiceDriver) Manifest() driver.Manifest {
	presetTrue := true
	presetFalse := false
	return driver.Manifest{
		ID:       "fakevoice",
		Name:     "Fake Voice Vendor",
		Category: "builtin",
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Scope: "account", Label: "API Key", Type: "string", Secret: true, Required: true},
		},
		Capabilities: driver.Capabilities{
			VoiceClone:  true,
			VoiceDesign: true,
		},
		StaticModels: []driver.ModelSpec{
			{
				ID:          "tts-pro",
				DisplayName: "TTS Pro",
				Operation:   "tts",
				Modes:       []string{"sync"},
				Audio: driver.AudioSpec{
					Formats: []string{"mp3", "wav"},
					Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
				},
				VoiceCapabilities: &driver.VoiceCapabilities{
					Preset:        &presetTrue,
					Clone:         "asset",
					Design:        "asset",
					VoiceIDMode:   "optional",
					CloneFormats:  []string{"wav", "mp3"},
					MaxCloneBytes: 10 << 20,
				},
			},
			{
				ID:          "tts-inline-clone",
				DisplayName: "TTS Inline Clone",
				Operation:   "tts",
				Modes:       []string{"sync"},
				Audio: driver.AudioSpec{
					Formats: []string{"mp3", "wav"},
					Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
				},
				VoiceCapabilities: &driver.VoiceCapabilities{
					Preset: &presetFalse,
					Clone:  "inline",
				},
			},
			{
				ID:          "tts-inline-design",
				DisplayName: "TTS Inline Design",
				Operation:   "tts",
				Modes:       []string{"sync"},
				Audio: driver.AudioSpec{
					Formats: []string{"mp3", "wav"},
					Default: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
				},
				VoiceCapabilities: &driver.VoiceCapabilities{
					Preset: &presetFalse,
					Design: "inline",
				},
			},
		},
	}
}

func (f *fakeVoiceDriver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return f.Manifest().StaticModels, nil
}

func (f *fakeVoiceDriver) ListVoices(_ context.Context, _ driver.ResolvedConfig, _ string) ([]driver.VoiceSpec, error) {
	return []driver.VoiceSpec{{ID: "sys_default", Name: "系统默认", Category: "system"}}, nil
}

func (f *fakeVoiceDriver) Synthesize(_ context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	f.mu.Lock()
	f.synthCalls = append(f.synthCalls, struct{ AccountID, VoiceID string }{cfg.AccountID, req.Voice})
	f.mu.Unlock()
	rc, meta := driver.BytesReader([]byte("SYNTH:"+cfg.AccountID+":"+req.Voice), req.Audio)
	return rc, meta, nil
}

func (f *fakeVoiceDriver) Transcribe(_ context.Context, _ driver.ResolvedConfig, _ driver.ASRRequest) (driver.Transcript, error) {
	return driver.Transcript{}, driver.ErrUnsupported
}

func (f *fakeVoiceDriver) OpenStream(_ context.Context, _ driver.ResolvedConfig, _ driver.StreamStart) (driver.StreamSession, error) {
	return nil, driver.ErrUnsupported
}

func (f *fakeVoiceDriver) CloneVoice(_ context.Context, cfg driver.ResolvedConfig, req driver.VoiceCloneRequest) (driver.VoiceResult, error) {
	f.mu.Lock()
	st := f.cloneStatus
	f.mu.Unlock()
	if st == "" {
		st = "ready"
	}
	vid := req.VoiceID
	if vid == "" {
		vid = "cloned_" + cfg.AccountID
	}
	return driver.VoiceResult{
		VoiceID:       vid,
		Name:          req.Name,
		Source:        "clone",
		Status:        st,
		ModelScoped:   true,
		PreviewAudio:  []byte("CLONE_PREVIEW"),
		PreviewFormat: "mp3",
	}, nil
}

func (f *fakeVoiceDriver) DesignVoice(_ context.Context, _ driver.ResolvedConfig, req driver.VoiceDesignRequest) (driver.VoiceResult, error) {
	f.mu.Lock()
	f.designSeq++
	seq := f.designSeq
	f.mu.Unlock()
	vid := req.VoiceID
	if vid == "" {
		vid = "designed_auto_" + string(rune('0'+seq))
	}
	return driver.VoiceResult{
		VoiceID:       vid,
		Name:          req.Name,
		Source:        "design",
		Status:        "ready",
		ModelScoped:   false,
		PreviewAudio:  []byte("DESIGN_TRIAL_MP3"),
		PreviewFormat: "mp3",
	}, nil
}

func (f *fakeVoiceDriver) GetVoiceStatus(_ context.Context, _ driver.ResolvedConfig, _, voiceID string, _ map[string]any) (driver.VoiceResult, error) {
	f.mu.Lock()
	st := f.polledStatus
	f.mu.Unlock()
	if st == "" {
		st = "ready"
	}
	return driver.VoiceResult{VoiceID: voiceID, Status: st}, nil
}

func (f *fakeVoiceDriver) DeleteVoice(_ context.Context, _ driver.ResolvedConfig, _, voiceID, _ string, _ map[string]any) error {
	f.mu.Lock()
	f.deletedIDs = append(f.deletedIDs, voiceID)
	f.mu.Unlock()
	return nil
}

func doReq(t *testing.T, h http.Handler, method, path string, body any, cookies []*http.Cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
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

func TestVoiceCloneDesignAffinityAndPermissions(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.Env = "development"
	cfg.Server.AdminUI = false
	cfg.Storage.DSN = filepath.Join(dir, "gateway.db")
	cfg.Secret.KeyFile = filepath.Join(dir, "master.key")

	ctx := t.Context()
	app, err := server.Open(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	drv := &fakeVoiceDriver{cloneStatus: "training", polledStatus: "ready"}
	app.Registry.Register(drv)

	// Setup admin
	rec := doReq(t, app.Admin, "POST", "/admin/api/auth/setup", map[string]any{
		"username": "admin", "password": "voice-password-123",
	}, nil, "")
	if rec.Code != 201 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	// Create provider + 2 accounts (to verify Account Affinity) + enable model (voice_policy=selected)
	if rec := doReq(t, app.Admin, "PUT", "/admin/api/providers/fv", map[string]any{
		"driver_id": "fakevoice", "name": "FakeVoice", "enabled": true,
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("upsert provider: %d %s", rec.Code, rec.Body.String())
	}
	var acc1, acc2 struct {
		ID string `json:"id"`
	}
	r1 := doReq(t, app.Admin, "POST", "/admin/api/providers/fv/accounts", map[string]any{
		"name": "账号1", "priority": 1, "enabled": true, "config": map[string]any{"api_key": "k-1"},
	}, cookies, "")
	if r1.Code != 201 {
		t.Fatalf("add acc1: %d %s", r1.Code, r1.Body.String())
	}
	_ = json.Unmarshal(r1.Body.Bytes(), &acc1)

	r2 := doReq(t, app.Admin, "POST", "/admin/api/providers/fv/accounts", map[string]any{
		"name": "账号2", "priority": 1, "enabled": true, "config": map[string]any{"api_key": "k-2"},
	}, cookies, "")
	if r2.Code != 201 {
		t.Fatalf("add acc2: %d %s", r2.Code, r2.Body.String())
	}
	_ = json.Unmarshal(r2.Body.Bytes(), &acc2)

	if rec := doReq(t, app.Admin, "PUT", "/admin/api/providers/fv/models", map[string]any{
		"model_id": "tts-pro", "operation": "tts", "display_name": "TTS Pro", "enabled": true,
		"voice_policy": "selected", "default_voice": "sys_default", "enabled_voices": []string{"sys_default"},
	}, cookies, ""); rec.Code != 200 {
		t.Fatalf("upsert model: %d %s", rec.Code, rec.Body.String())
	}
	for _, mid := range []string{"tts-inline-clone", "tts-inline-design"} {
		if rec := doReq(t, app.Admin, "PUT", "/admin/api/providers/fv/models", map[string]any{
			"model_id": mid, "operation": "tts", "enabled": true, "voice_policy": "all",
		}, cookies, ""); rec.Code != 200 {
			t.Fatalf("upsert inline model %s: %d %s", mid, rec.Code, rec.Body.String())
		}
	}

	// Create 3 business API keys:
	// - Key A: full voice scopes + max_voices=1
	// - Key B: default scopes (tts + asr only — NO voice:clone / voice:design)
	// - Key C: ASR-only scope
	var keyA, keyB, keyC struct {
		APIKey string `json:"api_key"`
	}
	rkA := doReq(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name": "Key A", "scopes": []string{"tts", "asr", "voice:clone", "voice:design"},
		"allowed_models": []string{"*"}, "max_voices": 1,
	}, cookies, "")
	if rkA.Code != 201 {
		t.Fatalf("create keyA: %d %s", rkA.Code, rkA.Body.String())
	}
	_ = json.Unmarshal(rkA.Body.Bytes(), &keyA)
	rkB := doReq(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{"name": "Key B", "allowed_models": []string{"*"}}, cookies, "")
	if rkB.Code != 201 {
		t.Fatalf("create keyB: %d %s", rkB.Code, rkB.Body.String())
	}
	_ = json.Unmarshal(rkB.Body.Bytes(), &keyB)
	rkC := doReq(t, app.Admin, "POST", "/admin/api/api-keys", map[string]any{
		"name": "Key C", "scopes": []string{"asr"}, "allowed_models": []string{"*"},
	}, cookies, "")
	if rkC.Code != 201 {
		t.Fatalf("create keyC: %d %s", rkC.Code, rkC.Body.String())
	}
	_ = json.Unmarshal(rkC.Body.Bytes(), &keyC)

	// Verify scope isolation upfront:
	// - Default Key B (tts+asr) MUST be blocked from clone, design, and inline clone/design models!
	if r := doReq(t, app.Business, "POST", "/v1/audio/voices/design", map[string]any{
		"model": "fv/tts-pro", "prompt": "warm", "preview_text": "hi",
	}, nil, keyB.APIKey); r.Code != 403 {
		t.Fatalf("default Key B design expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, app.Business, "POST", "/v1/audio/voices/clone", map[string]any{
		"model": "fv/tts-pro", "audio_url": "https://example.com/a.wav",
	}, nil, keyB.APIKey); r.Code != 403 {
		t.Fatalf("default Key B clone expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "fv/tts-inline-clone", "input": "hi", "stream": false,
	}, nil, keyB.APIKey); r.Code != 403 {
		t.Fatalf("default Key B inline-clone expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "fv/tts-inline-design", "input": "hi", "stream": false,
	}, nil, keyB.APIKey); r.Code != 403 {
		t.Fatalf("default Key B inline-design expected 403, got %d %s", r.Code, r.Body.String())
	}
	// Key A (with voice:clone & voice:design) CAN invoke inline models!
	if r := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "fv/tts-inline-clone", "input": "hi", "stream": false,
	}, nil, keyA.APIKey); r.Code != 200 {
		t.Fatalf("Key A inline-clone expected 200, got %d %s", r.Code, r.Body.String())
	}
	// ASR-only Key C MUST be blocked from TTS speech and sees 0 TTS models in discovery
	if r := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "fv/tts-pro", "voice": "sys_default", "input": "hi", "stream": false,
	}, nil, keyC.APIKey); r.Code != 403 {
		t.Fatalf("ASR-only Key C speech expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, app.Business, "GET", "/v1/audio/models", nil, nil, keyC.APIKey); r.Code != 200 || strings.Contains(r.Body.String(), "fv/tts-pro") {
		t.Fatalf("ASR-only Key C should not discover TTS models: %d %s", r.Code, r.Body.String())
	}

	// 1. Admin clones a voice specifically pinned to acc2 (returns 202 training)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("model", "fv/tts-pro")
	_ = mw.WriteField("name", "客服小美")
	_ = mw.WriteField("account_id", acc2.ID)
	fw, _ := mw.CreateFormFile("file", "sample.wav")
	_, _ = fw.Write([]byte("RIFFFAKEWAV"))
	_ = mw.Close()

	cReq := httptest.NewRequest("POST", "/admin/api/playground/voices/clone", &mp)
	cReq.Header.Set("Content-Type", mw.FormDataContentType())
	for _, c := range cookies {
		cReq.AddCookie(c)
	}
	cRec := httptest.NewRecorder()
	app.Admin.ServeHTTP(cRec, cReq)
	if cRec.Code != 202 {
		t.Fatalf("clone expected 202 training, got %d %s", cRec.Code, cRec.Body.String())
	}
	var cloneOut struct {
		VoiceID      string `json:"voice_id"`
		Status       string `json:"status"`
		AccountID    string `json:"account_id"`
		PreviewAudio string `json:"preview_audio"`
	}
	_ = json.Unmarshal(cRec.Body.Bytes(), &cloneOut)
	if cloneOut.Status != "training" || cloneOut.AccountID != acc2.ID || cloneOut.VoiceID != "cloned_"+acc2.ID {
		t.Fatalf("unexpected cloneOut: %+v", cloneOut)
	}
	if decoded, _ := base64.StdEncoding.DecodeString(cloneOut.PreviewAudio); string(decoded) != "CLONE_PREVIEW" {
		t.Fatalf("unexpected preview_audio: %q", string(decoded))
	}

	// 2. Calling TTS while status == training returns 422 VOICE_TRAINING
	sRec := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "fv/tts-pro", "voice": cloneOut.VoiceID, "input": "hello", "stream": false,
	}, nil, keyA.APIKey)
	if sRec.Code != 422 || !strings.Contains(sRec.Body.String(), "VOICE_TRAINING") {
		t.Fatalf("expected 422 VOICE_TRAINING, got %d %s", sRec.Code, sRec.Body.String())
	}

	// 3. Polling GET /v1/audio/voices/{voice_id} transitions training -> ready
	stRec := doReq(t, app.Business, "GET", "/v1/audio/voices/"+cloneOut.VoiceID+"?model=fv/tts-pro", nil, nil, keyA.APIKey)
	if stRec.Code != 200 || !strings.Contains(stRec.Body.String(), `"status":"ready"`) {
		t.Fatalf("status poll failed: %d %s", stRec.Code, stRec.Body.String())
	}

	// 4. Multiple TTS calls with cloned voice MUST ALWAYS hit acc2 (Account Affinity), even with voice_policy=selected!
	for i := 0; i < 4; i++ {
		r := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
			"model": "fv/tts-pro", "voice": cloneOut.VoiceID, "input": "affinity test", "stream": false,
		}, nil, keyA.APIKey)
		if r.Code != 200 || r.Body.String() != "SYNTH:"+acc2.ID+":"+cloneOut.VoiceID {
			t.Fatalf("call %d expected acc2 affinity, got %d %q", i, r.Code, r.Body.String())
		}
	}

	// 5. Key A designs a new voice (auto ID) -> shared visibility for Key B, but Key B cannot delete it!
	dRec := doReq(t, app.Business, "POST", "/v1/audio/voices/design", map[string]any{
		"model":        "fv/tts-pro",
		"name":         "温暖旁白",
		"prompt":       "温暖克制的年轻女声",
		"preview_text": "你好，欢迎收听。",
	}, nil, keyA.APIKey)
	if dRec.Code != 200 {
		t.Fatalf("design expected 200, got %d %s", dRec.Code, dRec.Body.String())
	}
	var designOut struct {
		VoiceID      string `json:"voice_id"`
		PreviewAudio string `json:"preview_audio"`
		AccountID    string `json:"account_id"`
	}
	_ = json.Unmarshal(dRec.Body.Bytes(), &designOut)
	if designOut.VoiceID != "designed_auto_1" || designOut.AccountID != "" {
		t.Fatalf("unexpected designOut (business response must not leak account_id): %+v", designOut)
	}
	if decoded, _ := base64.StdEncoding.DecodeString(designOut.PreviewAudio); string(decoded) != "DESIGN_TRIAL_MP3" {
		t.Fatalf("unexpected design preview: %q", string(decoded))
	}

	// Key A has max_voices=1 -> creating a second voice MUST be rejected with 429 VOICE_LIMIT_EXCEEDED!
	dRec2 := doReq(t, app.Business, "POST", "/v1/audio/voices/design", map[string]any{
		"model":        "fv/tts-pro",
		"prompt":       "第二个音色",
		"preview_text": "应被限额拦截",
	}, nil, keyA.APIKey)
	if dRec2.Code != 429 || !strings.Contains(dRec2.Body.String(), "VOICE_LIMIT_EXCEEDED") {
		t.Fatalf("expected 429 VOICE_LIMIT_EXCEEDED on 2nd voice, got %d %s", dRec2.Code, dRec2.Body.String())
	}

	// Key B lists voices -> sees designed_auto_1 with created_by_me=false, and can synthesize with it
	lvRec := doReq(t, app.Business, "GET", "/v1/audio/voices?model=fv/tts-pro&source=designed", nil, nil, keyB.APIKey)
	if lvRec.Code != 200 || !strings.Contains(lvRec.Body.String(), `"id":"designed_auto_1"`) || !strings.Contains(lvRec.Body.String(), `"created_by_me":false`) {
		t.Fatalf("Key B list designed voices failed: %d %s", lvRec.Code, lvRec.Body.String())
	}
	synB := doReq(t, app.Business, "POST", "/v1/audio/speech", map[string]any{
		"model": "fv/tts-pro", "voice": designOut.VoiceID, "input": "Key B synthesis", "stream": false,
	}, nil, keyB.APIKey)
	if synB.Code != 200 {
		t.Fatalf("Key B synthesis with shared designed voice failed: %d %s", synB.Code, synB.Body.String())
	}

	// Key B tries to delete Key A's voice -> 403 FORBIDDEN
	delB := doReq(t, app.Business, "DELETE", "/v1/audio/voices/"+designOut.VoiceID+"?model=fv/tts-pro", nil, nil, keyB.APIKey)
	if delB.Code != 403 {
		t.Fatalf("Key B delete expected 403, got %d %s", delB.Code, delB.Body.String())
	}

	// Key A deletes its own voice -> 200 OK + upstream DeleteVoice called
	delA := doReq(t, app.Business, "DELETE", "/v1/audio/voices/"+designOut.VoiceID+"?model=fv/tts-pro", nil, nil, keyA.APIKey)
	if delA.Code != 200 {
		t.Fatalf("Key A delete expected 200, got %d %s", delA.Code, delA.Body.String())
	}
	// Admin deletes cloned voice -> 200 OK
	delAdmin := doReq(t, app.Admin, "DELETE", "/admin/api/playground/voices/"+cloneOut.VoiceID+"?model=fv/tts-pro", nil, cookies, "")
	if delAdmin.Code != 200 {
		t.Fatalf("Admin delete expected 200, got %d %s", delAdmin.Code, delAdmin.Body.String())
	}

	drv.mu.Lock()
	deletedCount := len(drv.deletedIDs)
	drv.mu.Unlock()
	if deletedCount != 2 {
		t.Fatalf("expected 2 upstream DeleteVoice calls, got %d", deletedCount)
	}
}
