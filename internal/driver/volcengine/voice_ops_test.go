package volcengine

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func TestVolcengineVoiceCloneAndStatus(t *testing.T) {
	tr := upstream.NewTransport()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	d := Driver{Transport: tr, Catalog: cat}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/mega_tts/audio/upload":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["speaker_id"] != "S_test_slot_01" {
				t.Errorf("unexpected speaker_id: %#v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"BaseResp":   map[string]any{"StatusCode": 0, "StatusMessage": "success"},
				"speaker_id": "S_test_slot_01",
			})
		case "/api/v1/mega_tts/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"BaseResp":   map[string]any{"StatusCode": 0, "StatusMessage": "success"},
				"speaker_id": "S_test_slot_01",
				"status":     2,
				"demo_audio": "https://example.com/demo.mp3",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		ProviderID: "volcengine",
		AccountID:  "v1",
		BaseURL:    srv.URL,
		Values:     map[string]any{"api_key": "volc-key"},
	}

	// Missing speaker_id must fail cleanly with ParamError
	if _, err := d.CloneVoice(t.Context(), cfg, driver.VoiceCloneRequest{
		Model: "seed-icl-2.0",
		Audio: []byte("WAV"),
	}); err == nil {
		t.Fatal("expected error when speaker_id missing")
	}

	cloned, err := d.CloneVoice(t.Context(), cfg, driver.VoiceCloneRequest{
		Model:       "seed-icl-2.0",
		VoiceID:     "S_test_slot_01",
		Name:        "测试槽位",
		Audio:       []byte("WAV"),
		AudioFormat: "wav",
	})
	if err != nil {
		t.Fatalf("CloneVoice: %v", err)
	}
	if cloned.VoiceID != "S_test_slot_01" || cloned.Status != "training" || !cloned.ModelScoped {
		t.Fatalf("unexpected clone result: %+v", cloned)
	}

	st, err := d.GetVoiceStatus(t.Context(), cfg, "seed-icl-2.0", "S_test_slot_01", cloned.Metadata)
	if err != nil || st.Status != "ready" || st.PreviewURL != "https://example.com/demo.mp3" {
		t.Fatalf("GetVoiceStatus = %+v, err=%v", st, err)
	}

	if err := d.DeleteVoice(t.Context(), cfg, "seed-icl-2.0", "S_test_slot_01", "clone", nil); !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported on DeleteVoice, got %v", err)
	}
}
