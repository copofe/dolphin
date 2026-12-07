package volcengine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

func TestVolcengineAuthModesAndResourceMapping(t *testing.T) {
	tr, err := upstream.NewTransport("development", "production", "")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	drv := Driver{Transport: tr, Catalog: cat}

	var gotHeaders http.Header
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		chunk := base64.StdEncoding.EncodeToString([]byte("mock-mp3-audio"))
		_, _ = w.Write([]byte(`{"code":0,"data":"` + chunk + `"}` + "\n" + `{"code":20000000,"message":"ok"}` + "\n"))
	}))
	defer srv.Close()

	// 1) Auto mode with App ID + Access Token -> X-Api-App-Id + X-Api-Access-Key (NO X-Api-Key!)
	rc, _, err := drv.Synthesize(context.Background(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"app_id": "1234567890", "api_key": "tok-access-secret"},
	}, driver.TTSRequest{
		Model: "seed-tts-2.0",
		Voice: "zh_female_vv_uranus_bigtts",
		Input: "hello",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("access_token mode failed: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "mock-mp3-audio" {
		t.Fatalf("unexpected audio bytes: %q", string(data))
	}
	if gotHeaders.Get("X-Api-App-Id") != "1234567890" || gotHeaders.Get("X-Api-Access-Key") != "tok-access-secret" {
		t.Fatalf("expected X-Api-App-Id + X-Api-Access-Key, got %+v", gotHeaders)
	}
	if gotHeaders.Get("X-Api-Key") != "" {
		t.Fatalf("X-Api-Key MUST NOT be set in access_token mode, got %q", gotHeaders.Get("X-Api-Key"))
	}
	if gotHeaders.Get("X-Api-Resource-Id") != "seed-tts-2.0" {
		t.Fatalf("expected X-Api-Resource-Id seed-tts-2.0, got %q", gotHeaders.Get("X-Api-Resource-Id"))
	}

	// 2) Auto mode with standalone API Key only (no App ID) + seed-tts-1.1 -> X-Api-Key + X-Api-Resource-Id: seed-tts-1.0
	rc, _, err = drv.Synthesize(context.Background(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "standalone-api-key"},
	}, driver.TTSRequest{
		Model: "seed-tts-1.1",
		Voice: "zh_female_cancan_mars_bigtts",
		Input: "hello 1.1",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("api_key mode failed: %v", err)
	}
	_, _ = io.ReadAll(rc)
	_ = rc.Close()
	if gotHeaders.Get("X-Api-Key") != "standalone-api-key" {
		t.Fatalf("expected X-Api-Key, got %+v", gotHeaders)
	}
	if gotHeaders.Get("X-Api-App-Id") != "" || gotHeaders.Get("X-Api-Access-Key") != "" {
		t.Fatalf("App-Id/Access-Key MUST NOT be set in api_key mode: %+v", gotHeaders)
	}
	if gotHeaders.Get("X-Api-Resource-Id") != "seed-tts-1.0" {
		t.Fatalf("expected seed-tts-1.0 resource id for seed-tts-1.1, got %q", gotHeaders.Get("X-Api-Resource-Id"))
	}
	reqParams := gotBody["req_params"].(map[string]any)
	if reqParams["model"] != "seed-tts-1.1" {
		t.Fatalf("expected req_params.model=seed-tts-1.1, got %v", reqParams["model"])
	}

	// 3) Verify Seed-TTS 2.0 parameter routing: instructions -> additions.context_texts (JSON string!),
	//    pitch -> additions.post_process.pitch, audio_params vs additions vs req_params, and custom future params!
	rc, _, err = drv.Synthesize(context.Background(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"app_id": "1234567890", "api_key": "tok-access-secret"},
	}, driver.TTSRequest{
		Model:        "seed-tts-2.0",
		Voice:        "zh_female_vv_uranus_bigtts",
		Input:        "今天天气真好",
		Instructions: "你可以用特别欢快的语气说",
		Audio:        media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{
			"loudness_rate":           30,
			"enable_timestamp":        true,
			"pitch":                   4,
			"disable_markdown_filter": true,
			"silence_duration":        500,
			"custom_vendor_flag":      "hello-custom",
			"additions":               map[string]any{"section_id": "sec-1"},
			"mix_speaker":             map[string]any{"speakers": []any{}},
		},
	})
	if err != nil {
		t.Fatalf("seed-tts-2.0 extra routing failed: %v", err)
	}
	_, _ = io.ReadAll(rc)
	_ = rc.Close()

	rp2 := gotBody["req_params"].(map[string]any)
	ap2 := rp2["audio_params"].(map[string]any)
	if ap2["loudness_rate"] != float64(30) || ap2["enable_timestamp"] != true {
		t.Fatalf("audio_params missing loudness_rate/enable_timestamp: %+v", ap2)
	}
	if _, leaked := ap2["disable_markdown_filter"]; leaked {
		t.Fatalf("additions key leaked into audio_params: %+v", ap2)
	}
	if _, hasMix := rp2["mix_speaker"]; !hasMix {
		t.Fatalf("expected mix_speaker at req_params top-level: %+v", rp2)
	}
	addStr, ok := rp2["additions"].(string)
	if !ok || addStr == "" {
		t.Fatalf("expected req_params.additions to be a JSON string, got %T %v", rp2["additions"], rp2["additions"])
	}
	var addObj map[string]any
	if err := json.Unmarshal([]byte(addStr), &addObj); err != nil {
		t.Fatalf("additions is not valid JSON string: %q (%v)", addStr, err)
	}
	ctxTexts, _ := addObj["context_texts"].([]any)
	if len(ctxTexts) != 1 || ctxTexts[0] != "你可以用特别欢快的语气说" {
		t.Fatalf("expected context_texts from instructions, got %+v", addObj)
	}
	pp, _ := addObj["post_process"].(map[string]any)
	if pp["pitch"] != float64(4) {
		t.Fatalf("expected post_process.pitch=4, got %+v", addObj)
	}
	if addObj["disable_markdown_filter"] != true || addObj["silence_duration"] != float64(500) ||
		addObj["section_id"] != "sec-1" || addObj["custom_vendor_flag"] != "hello-custom" {
		t.Fatalf("unexpected additions content: %+v", addObj)
	}

	// 4) Verify explicit_dialect works in all 3 input styles (flat, nested additions map, JSON string)
	//    AND that gateway Language is not injected when explicit_dialect is present!
	for _, ex := range []map[string]any{
		{"explicit_dialect": "dongbei"},
		{"additions": map[string]any{"explicit_dialect": "dongbei"}},
		{"additions": `{"explicit_dialect":"dongbei"}`},
	} {
		p, err := buildVolcPayload("1234567890", "seed-tts-2.0", "", driver.TTSRequest{
			Model:    "seed-tts-2.0",
			Voice:    "zh_female_vv_uranus_bigtts",
			Input:    "老铁你嘎哈呢",
			Language: "zh",
			Audio:    media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
			Extra:    ex,
		})
		if err != nil {
			t.Fatalf("buildVolcPayload err: %v", err)
		}
		rp := p["req_params"].(map[string]any)
		if rp["additions"] != `{"explicit_dialect":"dongbei"}` {
			t.Fatalf("for extra=%+v got req_params.additions=%#v", ex, rp["additions"])
		}
	}

	// 5) Verify invalid auth_mode & invalid JSON additions string are rejected cleanly
	if _, _, _, err := resolveAuthMode(driver.ResolvedConfig{Values: map[string]any{"auth_mode": "bogus", "api_key": "k"}}); err == nil {
		t.Fatalf("expected error for bogus auth_mode")
	}
	if _, err := buildVolcPayload("1", "seed-tts-2.0", "", driver.TTSRequest{
		Model: "seed-tts-2.0", Voice: "v", Input: "hi",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{"additions": "{not-json"},
	}); err == nil {
		t.Fatalf("expected error for invalid JSON string additions")
	}
}
