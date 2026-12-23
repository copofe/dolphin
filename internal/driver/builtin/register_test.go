package builtin_test

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"dolphin/catalog"
	"dolphin/internal/driver"
	"dolphin/internal/driver/builtin"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func newTestRegistry(t *testing.T, overrideDir string) (*driver.Registry, *driver.CatalogStore) {
	t.Helper()
	tr := upstream.NewTransport()
	cat, err := driver.NewCatalogStore(overrideDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := driver.NewRegistry()
	builtin.RegisterAll(reg, tr, upstream.NewTokenManager(), cat)
	return reg, cat
}

func TestCatalogLoadAndHotOverride(t *testing.T) {
	dir := t.TempDir()
	reg, cat := newTestRegistry(t, dir)
	if len(reg.List()) != 10 {
		t.Fatalf("expected 10 built-in drivers, got %d", len(reg.List()))
	}
	if len(cat.Models("aliyun")) < 5 || len(cat.Voices("aliyun", "cosyvoice-v2")) < 1 {
		t.Fatalf("missing embedded aliyun catalog data")
	}

	// Hot override via external YAML without recompiling Go code
	override := `driver: mimo
models:
  - id: mimo-v3-beta
    display_name: MiMo v3 Beta
    operation: tts
    modes: [sync]
    audio:
      formats: [wav]
      sample_rates: [24000]
      channels: [1]
      default: { format: wav, sample_rate: 24000, channels: 1 }
    allow_unknown_extra: true
voices:
  mimo-v3-beta:
    - { id: star, name: 星辰, languages: [zh], gender: female, category: system }
`
	if err := os.WriteFile(filepath.Join(dir, "mimo.yaml"), []byte(override), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cat.Reload(); err != nil {
		t.Fatal(err)
	}
	m, ok := cat.Model("mimo", "mimo-v3-beta")
	if !ok || m.DisplayName != "MiMo v3 Beta" {
		t.Fatalf("hot override model not loaded: %+v", m)
	}
	if voices := cat.Voices("mimo", "mimo-v3-beta"); len(voices) != 1 || voices[0].ID != "star" {
		t.Fatalf("hot override voices = %+v", voices)
	}
}

func TestAllEmbeddedCatalogsStrictYAML(t *testing.T) {
	entries, err := fs.ReadDir(catalog.Embedded, ".")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".yaml") {
			continue
		}
		count++
		raw, err := catalog.Embedded.ReadFile(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		var vc driver.VendorCatalog
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&vc); err != nil {
			t.Fatalf("%s strict yaml decode failed: %v", ent.Name(), err)
		}
		if vc.Driver == "" || len(vc.Models) == 0 {
			t.Fatalf("%s missing driver or models", ent.Name())
		}
		for modelID, vlist := range vc.Voices {
			for _, v := range vlist {
				if v.PreviewURL != "" && !strings.HasPrefix(v.PreviewURL, "https://") {
					t.Fatalf("%s %s/%s invalid preview_url %q", ent.Name(), modelID, v.ID, v.PreviewURL)
				}
			}
		}
		for _, m := range vc.Models {
			if m.Operation == "tts" && m.Audio.Default.SampleRate == 0 {
				t.Fatalf("%s model %s decoded audio.default.sample_rate = 0", ent.Name(), m.ID)
			}
			for k, ps := range m.ExtraParams {
				if ps.Type == "object" {
					for subK, subPS := range ps.Properties {
						if subPS.Type == "object" || len(subPS.Properties) > 0 {
							t.Fatalf("%s model %s extra_params.%s.%s exceeds max 1-layer object depth", ent.Name(), m.ID, k, subK)
						}
					}
				}
			}
		}
	}
	if count != 9 {
		t.Fatalf("expected 9 embedded vendor catalogs, got %d", count)
	}
}

func TestExtraMergeAndParamValidation(t *testing.T) {
	reg, cat := newTestRegistry(t, "")
	known := reg.KnownIDs()

	// 1. Direct flat extra passes through for direct model calls, and is dropped on routes
	direct := driver.ScopeExtra(
		map[string]any{"emotion": "happy", "brand_new_param": 42},
		"minimax", known, false,
	)
	if direct["emotion"] != "happy" || direct["brand_new_param"] != 42 {
		t.Fatalf("unexpected direct extra: %+v", direct)
	}
	if dropped := driver.ScopeExtra(map[string]any{"emotion": "happy"}, "minimax", known, true); len(dropped) != 0 {
		t.Fatalf("expected flat extra dropped on route, got %+v", dropped)
	}

	// 2. Multi-vendor namespaced extra isolates each driver safely on fallback
	ns := map[string]any{
		"minimax": map[string]any{"emotion": "happy"},
		"aliyun":  map[string]any{"volume": 75},
	}
	mm := driver.ScopeExtra(ns, "minimax", known, true)
	if mm["emotion"] != "happy" || mm["volume"] != nil {
		t.Fatalf("unexpected minimax slice: %+v", mm)
	}
	vc := driver.ScopeExtra(ns, "volcengine", known, true)
	if len(vc) != 0 {
		t.Fatalf("expected empty fallback slice for volcengine, got %+v", vc)
	}

	// 3. Known field validation returns actionable 422 message; unknown field passes through
	model, _ := cat.Model("minimax", "speech-2.6-hd")
	speed := 1.2
	if err := driver.ValidateTTSParams("minimax/speech-2.6-hd", model, nil, driver.TTSRequest{Speed: &speed, Extra: map[string]any{"emotion": "happy", "future_vendor_knob": true}}); err != nil {
		t.Fatalf("valid + unknown extra rejected: %v", err)
	}
	if err := driver.ValidateTTSParams("minimax/speech-2.6-hd", model, nil, driver.TTSRequest{Speed: &speed, Extra: map[string]any{"emotion": "excited"}}); err == nil || !strings.Contains(err.Error(), "可选值") {
		t.Fatalf("expected actionable enum error, got %v", err)
	}
	badSpeed := 9.0
	if err := driver.ValidateTTSParams("minimax/speech-2.6-hd", model, nil, driver.TTSRequest{Speed: &badSpeed}); err == nil || !strings.Contains(err.Error(), "最大值") {
		t.Fatalf("expected speed max error, got %v", err)
	}

	// 4. Structured extra_params validation: 1-layer object, array, and json
	if err := driver.ValidateTTSParams("minimax/speech-2.8-hd", model, nil, driver.TTSRequest{Extra: map[string]any{
		"voice_modify":       map[string]any{"pitch": 20, "sound_effects": "robotic"},
		"pronunciation_dict": map[string]any{"tone": []any{"处理/(chu3)(li3)"}},
		"timbre_weights":     []any{map[string]any{"voice_id": "v1", "weight": 100}},
	}}); err != nil {
		t.Fatalf("valid structured minimax params rejected: %v", err)
	}
	if err := driver.ValidateTTSParams("minimax/speech-2.8-hd", model, nil, driver.TTSRequest{Extra: map[string]any{
		"voice_modify": map[string]any{"pitch": 999},
	}}); err == nil || !strings.Contains(err.Error(), "voice_modify.pitch") {
		t.Fatalf("expected nested voice_modify.pitch range error, got %v", err)
	}
	if err := driver.ValidateTTSParams("minimax/speech-2.8-hd", model, nil, driver.TTSRequest{Extra: map[string]any{
		"voice_modify": "not-an-object",
	}}); err == nil || !strings.Contains(err.Error(), "必须为对象") {
		t.Fatalf("expected object type error, got %v", err)
	}

	gptTrans, _ := cat.Model("openai", "gpt-transcribe")
	if err := driver.ValidateASRParams("openai/gpt-transcribe", gptTrans, driver.ASRRequest{Extra: map[string]any{
		"keywords":  []any{"Dolphin", "OpenAI"},
		"languages": []any{"zh", "en"},
	}}); err != nil {
		t.Fatalf("valid array ASR params rejected: %v", err)
	}
	if err := driver.ValidateASRParams("openai/gpt-transcribe", gptTrans, driver.ASRRequest{Extra: map[string]any{
		"keywords": "not-an-array",
	}}); err == nil || !strings.Contains(err.Error(), "必须为数组") {
		t.Fatalf("expected array type error, got %v", err)
	}

	diarize, _ := cat.Model("openai", "gpt-4o-transcribe-diarize")
	for _, cs := range []any{"auto", map[string]any{"type": "server_vad", "threshold": 0.5}} {
		if err := driver.ValidateASRParams("openai/gpt-4o-transcribe-diarize", diarize, driver.ASRRequest{Extra: map[string]any{
			"chunking_strategy": cs,
		}}); err != nil {
			t.Fatalf("valid json chunking_strategy %#v rejected: %v", cs, err)
		}
	}
}

func TestDriversStreamingAndReservedKeyProtection(t *testing.T) {
	reg, _ := newTestRegistry(t, "")

	// OpenAI streaming + reserved key protection
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" || r.Header.Get("X-Custom") != "secret-1" {
			http.Error(w, "bad req", 400)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("chunk1"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		_, _ = w.Write([]byte("chunk2"))
	}))
	defer srv.Close()

	d, _ := reg.Get("openai_compat")
	rc, meta, err := d.Synthesize(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL + "/v1",
		Values:  map[string]any{"api_key": "secret-1", "auth_header": "X-Custom"},
	}, driver.TTSRequest{
		Model: "kokoro", Voice: "af_heart", Input: "hello",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		// Attempt to hijack reserved key "model" while passing a valid custom extra param
		Extra: map[string]any{"model": "hacked-expensive-model", "lang_code": "a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "chunk1chunk2" || meta.ContentType != "audio/mpeg" {
		t.Fatalf("stream output = %q meta=%+v", got, meta)
	}
	if captured["model"] != "kokoro" {
		t.Fatalf("reserved key model was overwritten: %v", captured["model"])
	}
	if captured["lang_code"] != "a" {
		t.Fatalf("extra field was not forwarded: %v", captured)
	}

	// Volcengine auto resource_id fallback to model ID + NDJSON streaming
	var volcHeader string
	volcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		volcHeader = r.Header.Get("X-Api-Resource-Id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":"QUJD"}` + "\n" + `{"code":0,"data":"REVGAQ=="}` + "\n" + `{"code":20000000}` + "\n"))
	}))
	defer volcSrv.Close()

	vd, _ := reg.Get("volcengine")
	vrc, _, err := vd.Synthesize(t.Context(), driver.ResolvedConfig{
		BaseURL: volcSrv.URL,
		Values:  map[string]any{"app_id": "app1", "api_key": "tok1"}, // Note: no resource_id needed!
	}, driver.TTSRequest{
		Model: "seed-tts-2.0", Voice: "zh_female_vv_uranus_bigtts", Input: "你好",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	vbytes, _ := io.ReadAll(vrc)
	_ = vrc.Close()
	if volcHeader != "seed-tts-2.0" {
		t.Fatalf("X-Api-Resource-Id = %q, want seed-tts-2.0", volcHeader)
	}
	if !bytes.Equal(vbytes, []byte{'A', 'B', 'C', 'D', 'E', 'F', 1}) {
		t.Fatalf("volcengine stream bytes = %v", vbytes)
	}
}

func TestCatalogPreviewURLs(t *testing.T) {
	_, cat := newTestRegistry(t, "")

	aliyunTotal := 0
	for _, m := range cat.Models("aliyun") {
		if m.Operation != "tts" {
			continue
		}
		for _, v := range cat.Voices("aliyun", m.ID) {
			aliyunTotal++
			if !strings.HasPrefix(v.PreviewURL, "https://") {
				t.Fatalf("aliyun %s/%s missing https preview_url: %q", m.ID, v.ID, v.PreviewURL)
			}
		}
	}
	if aliyunTotal != 367 {
		t.Fatalf("expected 367 aliyun voices with preview_url, got %d", aliyunTotal)
	}

	tts1Voices := cat.Voices("openai", "tts-1")
	if len(tts1Voices) != 9 {
		t.Fatalf("expected 9 openai tts-1 voices, got %d", len(tts1Voices))
	}
	for _, v := range tts1Voices {
		want := "https://cdn.openai.com/API/docs/audio/" + v.ID + ".wav"
		if v.PreviewURL != want {
			t.Fatalf("openai tts-1/%s preview_url = %q, want %q", v.ID, v.PreviewURL, want)
		}
	}
}
