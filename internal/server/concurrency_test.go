package server

import (
	"testing"
	"dolphin/internal/driver"
)

func TestAccountConcurrency(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)
	app.Registry.Register(&mockStreamDriver{id: "pool"})
	configure := func(method, path string, body map[string]any) {
		t.Helper()
		rec := doJSON(t, app.Admin, method, "/admin/api/providers/pool"+path, body, cookies, "")
		if rec.Code >= 300 {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	configure("PUT", "", map[string]any{"driver_id": "pool"})
	configure("POST", "/accounts", map[string]any{"name": "A", "max_concurrent": 2})
	accounts, _ := app.Store.ListAccounts(t.Context(), "pool")
	configure("PATCH", "/accounts/"+accounts[0].ID, map[string]any{"max_concurrent": 1})
	configure("POST", "/accounts", map[string]any{"name": "B", "priority": 2, "max_concurrent": 1})
	configure("PUT", "/models", map[string]any{"model_id": "tts-mock", "operation": "tts", "enabled": true, "voice_policy": "all", "default_voice": "v1"})
	configure("PUT", "/models", map[string]any{"model_id": "asr-mock", "operation": "asr", "enabled": true})
	ctx := t.Context()
	s := app.Scheduler
	req := driver.TTSRequest{Input: "test", Mode: "stream"}
	rc, _, first, err := s.ExecuteTTS(ctx, "pool/tts-mock", req)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if err := app.Runtime.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	stream, _, second, err := s.OpenStream(ctx, "pool/asr-mock", driver.StreamStart{Operation: "asr", Mode: "realtime"})
	if err != nil {
		t.Fatal(err)
	}
	if first.AccountID == second.AccountID || s.Concurrency().Current != 2 {
		t.Fatal(first, second, s.Concurrency())
	}
	token := createAPIKey(t, app, cookies, "client")
	rec := doJSON(t, app.Business, "POST", "/v1/audio/speech", map[string]any{"model": "pool/tts-mock", "input": "hello"}, nil, token)
	if rec.Code != 429 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	stream.Close()
	_, third, err := s.ExecuteASR(ctx, "pool/asr-mock", driver.ASRRequest{}, nil)
	if err != nil || third.AccountID != second.AccountID {
		t.Fatal(third, err)
	}
	rc.Close()
	if stats := s.Concurrency(); stats.Current != 0 || len(stats.Active) != 0 || stats.Peak != 2 || stats.Rejected != 1 {
		t.Fatal(stats)
	}
	configure("PATCH", "/accounts/"+first.AccountID, map[string]any{"rpm_limit": 1})
	for _, want := range []string{first.AccountID, second.AccountID} {
		_, meta, err := s.ExecuteASR(ctx, "pool/asr-mock", driver.ASRRequest{}, nil)
		if err != nil || meta.AccountID != want {
			t.Fatal(meta, err)
		}
	}
}
