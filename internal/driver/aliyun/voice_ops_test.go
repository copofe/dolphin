package aliyun

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func TestAliyunVoiceCloneDesignStatusDelete(t *testing.T) {
	tr := upstream.NewTransport()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	d := Driver{Transport: tr, Catalog: cat}

	var lastAction string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/services/audio/tts/customization" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Model string         `json:"model"`
			Input map[string]any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		action, _ := req.Input["action"].(string)
		lastAction = action
		switch action {
		case "create_voice":
			if _, isDesign := req.Input["voice_prompt"]; isDesign {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"output": map[string]any{
						"voice_id": "cosyvoice-v3-flash-vd-announcer-001",
						"status":   "OK",
						"preview_audio": map[string]any{
							"data":   base64.StdEncoding.EncodeToString([]byte("WAVDATA")),
							"format": "wav",
						},
					},
				})
				return
			}
			if _, hasAudio := req.Input["audio"]; !hasAudio && req.Input["url"] == nil {
				t.Errorf("expected audio or url in clone request: %#v", req.Input)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output": map[string]any{
					"voice_id": "cosyvoice-v3-flash-vgdemo-001",
					"status":   "DEPLOYING",
				},
			})
		case "query_voice":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output": map[string]any{
					"voice_id": req.Input["voice_id"],
					"status":   "OK",
				},
			})
		case "delete_voice":
			_ = json.NewEncoder(w).Encode(map[string]any{"output": map[string]any{}})
		default:
			http.Error(w, "bad action", 400)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		ProviderID: "aliyun",
		AccountID:  "a1",
		BaseURL:    strings.Replace(srv.URL, "http://", "ws://", 1) + "/api-ws/v1/inference",
		Values:     map[string]any{"api_key": "sk-test", "workspace_id": "ws-1"},
	}

	cloned, err := d.CloneVoice(t.Context(), cfg, driver.VoiceCloneRequest{
		Model:       "cosyvoice-v3-flash",
		Name:        "demo",
		Audio:       []byte("RAW_WAV"),
		AudioFormat: "wav",
		Language:    "zh",
	})
	if err != nil {
		t.Fatalf("CloneVoice: %v", err)
	}
	if cloned.VoiceID != "cosyvoice-v3-flash-vgdemo-001" || cloned.Status != "training" || !cloned.ModelScoped {
		t.Fatalf("unexpected clone result: %+v", cloned)
	}

	st, err := d.GetVoiceStatus(t.Context(), cfg, "cosyvoice-v3-flash", cloned.VoiceID, cloned.Metadata)
	if err != nil || st.Status != "ready" {
		t.Fatalf("GetVoiceStatus = %+v, err=%v", st, err)
	}

	designed, err := d.DesignVoice(t.Context(), cfg, driver.VoiceDesignRequest{
		Model:       "cosyvoice-v3-flash",
		Name:        "announcer",
		Prompt:      "沉稳播音男声",
		PreviewText: "晚上好",
	})
	if err != nil {
		t.Fatalf("DesignVoice: %v", err)
	}
	if designed.VoiceID != "cosyvoice-v3-flash-vd-announcer-001" || string(designed.PreviewAudio) != "WAVDATA" || designed.Status != "ready" {
		t.Fatalf("unexpected design result: %+v", designed)
	}

	if err := d.DeleteVoice(t.Context(), cfg, "cosyvoice-v3-flash", designed.VoiceID, "design", designed.Metadata); err != nil {
		t.Fatalf("DeleteVoice: %v", err)
	}
	if lastAction != "delete_voice" {
		t.Fatalf("expected delete_voice, got %q", lastAction)
	}
}
