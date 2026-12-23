package minimax

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dolphin/internal/driver"
)

func TestMiniMaxVoiceCloneDesignListDelete(t *testing.T) {
	d := newTestDriver(t)
	var deletedType, deletedID string
	var gotVoiceType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/files/upload":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			}
			if r.FormValue("purpose") != "voice_clone" {
				t.Errorf("unexpected purpose: %q", r.FormValue("purpose"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"file":      map[string]any{"file_id": 987654},
				"base_resp": map[string]any{"status_code": 0, "status_msg": "success"},
			})
		case "/v1/voice_clone":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["file_id"].(float64) != 987654 {
				t.Errorf("unexpected file_id: %#v", body)
			}
			if !strings.HasPrefix(body["voice_id"].(string), "dolphin_clone_") {
				t.Errorf("expected generated voice_id, got %#v", body["voice_id"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"demo_audio": hex.EncodeToString([]byte("MP3PREVIEW")),
				"base_resp":  map[string]any{"status_code": 0, "status_msg": "success"},
			})
		case "/v1/voice_design":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			vid := "mm_gen_001"
			if custom, ok := body["voice_id"].(string); ok && custom != "" {
				vid = custom
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"voice_id":    vid,
				"trial_audio": hex.EncodeToString([]byte("TRIALMP3")),
				"base_resp":   map[string]any{"status_code": 0, "status_msg": "success"},
			})
		case "/v1/get_voice":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotVoiceType = body["voice_type"]
			_ = json.NewEncoder(w).Encode(map[string]any{
				"system_voice":     []map[string]any{{"voice_id": "Chinese (Mandarin)_News_Anchor", "voice_name": "新闻女声"}},
				"voice_cloning":    []map[string]any{{"voice_id": "mm_clone_1", "voice_name": "客服克隆"}},
				"voice_generation": []map[string]any{{"voice_id": "mm_gen_001", "voice_name": "温柔旁白", "description": []string{"温柔女声"}}},
				"base_resp":        map[string]any{"status_code": 0, "status_msg": "success"},
			})
		case "/v1/delete_voice":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			deletedType = body["voice_type"]
			deletedID = body["voice_id"]
			_ = json.NewEncoder(w).Encode(map[string]any{
				"base_resp": map[string]any{"status_code": 0, "status_msg": "success"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		ProviderID: "minimax",
		AccountID:  "acc1",
		BaseURL:    srv.URL,
		Values:     map[string]any{"api_key": "test-key"},
	}

	// 1. CloneVoice
	cloned, err := d.CloneVoice(t.Context(), cfg, driver.VoiceCloneRequest{
		Model:       "speech-2.8-hd",
		Name:        "品牌女声",
		Audio:       []byte("RIFFWAVE"),
		Filename:    "ref.wav",
		AudioFormat: "wav",
		PreviewText: "你好世界",
	})
	if err != nil {
		t.Fatalf("CloneVoice: %v", err)
	}
	if !strings.HasPrefix(cloned.VoiceID, "dolphin_clone_") || cloned.Status != "ready" || string(cloned.PreviewAudio) != "MP3PREVIEW" || cloned.ModelScoped {
		t.Fatalf("unexpected clone result: %+v", cloned)
	}

	// 2. DesignVoice (auto ID & custom ID)
	designed, err := d.DesignVoice(t.Context(), cfg, driver.VoiceDesignRequest{
		Model:       "speech-2.8-hd",
		Prompt:      "温柔年轻女声",
		PreviewText: "欢迎光临",
	})
	if err != nil {
		t.Fatalf("DesignVoice: %v", err)
	}
	if designed.VoiceID != "mm_gen_001" || string(designed.PreviewAudio) != "TRIALMP3" || designed.PreviewFormat != "mp3" {
		t.Fatalf("unexpected design result: %+v", designed)
	}
	designedCustom, err := d.DesignVoice(t.Context(), cfg, driver.VoiceDesignRequest{
		Model:       "speech-2.8-hd",
		VoiceID:     "my_custom_design_01",
		Prompt:      "沉稳男声",
		PreviewText: "新闻播报",
	})
	if err != nil || designedCustom.VoiceID != "my_custom_design_01" {
		t.Fatalf("DesignVoice custom: %+v, err=%v", designedCustom, err)
	}

	// 3. ListVoices includes system + cloned + designed with account affinity
	voices, err := d.ListVoices(t.Context(), cfg, "speech-2.8-hd")
	if err != nil {
		t.Fatalf("ListVoices: %v", err)
	}
	if gotVoiceType != "all" || len(voices) != 3 {
		t.Fatalf("voice_type=%q voices=%+v", gotVoiceType, voices)
	}
	if voices[1].Category != "cloned" || voices[1].AccountID != "acc1" || voices[2].Category != "designed" || voices[2].AccountID != "acc1" {
		t.Fatalf("unexpected voice categories/accounts: %+v", voices)
	}

	// 4. DeleteVoice
	if err := d.DeleteVoice(t.Context(), cfg, "speech-2.8-hd", "mm_gen_001", "design", designed.Metadata); err != nil {
		t.Fatalf("DeleteVoice: %v", err)
	}
	if deletedType != "voice_generation" || deletedID != "mm_gen_001" {
		t.Fatalf("unexpected delete payload: type=%q id=%q", deletedType, deletedID)
	}
}
