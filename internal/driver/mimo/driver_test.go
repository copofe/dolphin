package mimo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func newTestDriver(t *testing.T) Driver {
	t.Helper()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	tr := upstream.NewTransport()
	return Driver{Transport: tr, Catalog: cat}
}

func TestSynthesizePresetSSEAndVoiceDesignClone(t *testing.T) {
	d := newTestDriver(t)
	var lastPath string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastBody)
		if lastBody["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			c1 := base64.StdEncoding.EncodeToString([]byte("pcmA-"))
			c2 := base64.StdEncoding.EncodeToString([]byte("pcmB"))
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"audio\":{\"data\":\""+c1+"\"}}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"audio\":{\"data\":\""+c2+"\"}},\"finish_reason\":\"stop\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		b64 := base64.StdEncoding.EncodeToString([]byte("wav-bytes"))
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"audio":{"data":"`+b64+`"}}}]}`)
	}))
	defer srv.Close()

	// Note BaseURL ending with /v1 must NOT duplicate /v1/v1/chat/completions!
	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL + "/v1",
		Values:  map[string]any{"api_key": "mimo-key"},
	}

	// 1) mimo-v2.5-tts with PCM auto-streams SSE and decodes base64 chunks.
	rc, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model:        "mimo-v2.5-tts",
		Voice:        "冰糖",
		Input:        "今天天气不错",
		Instructions: "轻松活泼",
		Audio:        media.Format{Format: "pcm", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("Synthesize SSE failed: %v", err)
	}
	raw, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(raw) != "pcmA-pcmB" {
		t.Fatalf("got SSE audio %q, want pcmA-pcmB", string(raw))
	}
	if lastPath != "/v1/chat/completions" {
		t.Fatalf("expected single /v1/chat/completions path, got %q", lastPath)
	}

	// 2) mimo-v2.5-tts-voicedesign with optimize_text_preview=true allows empty input and moves flag into audio.
	rc2, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model:        "mimo-v2.5-tts-voicedesign",
		Input:        "",
		Instructions: "年轻女声，清亮柔和",
		Audio:        media.Format{Format: "wav", SampleRate: 24000, Channels: 1},
		Extra:        map[string]any{"optimize_text_preview": true},
	})
	if err != nil {
		t.Fatalf("voicedesign failed: %v", err)
	}
	_, _ = io.ReadAll(rc2)
	_ = rc2.Close()
	if _, hasTop := lastBody["optimize_text_preview"]; hasTop {
		t.Fatalf("optimize_text_preview must be inside audio, not top-level")
	}
	audioObj := lastBody["audio"].(map[string]any)
	if audioObj["optimize_text_preview"] != true {
		t.Fatalf("expected audio.optimize_text_preview=true, got %#v", audioObj)
	}
	if _, hasVoice := audioObj["voice"]; hasVoice {
		t.Fatalf("voicedesign must omit audio.voice")
	}
	msgs := lastBody["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["role"] != "user" {
		t.Fatalf("expected single user message when input empty, got %#v", msgs)
	}

	// 3) mimo-v2.5-tts-voiceclone maps extra.voice_sample to audio.voice and rejects invalid sample.
	_, _, err = d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "mimo-v2.5-tts-voiceclone",
		Input: "你好",
		Audio: media.Format{Format: "wav", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{"voice_sample": "not-a-data-url"},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid voice_sample, got %v", err)
	}

	sampleURL := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString([]byte("RIFFsample"))
	rc3, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "mimo-v2.5-tts-voiceclone",
		Input: "你好",
		Audio: media.Format{Format: "wav", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{"voice_sample": sampleURL},
	})
	if err != nil {
		t.Fatalf("voiceclone failed: %v", err)
	}
	_, _ = io.ReadAll(rc3)
	_ = rc3.Close()
	if lastBody["audio"].(map[string]any)["voice"] != sampleURL {
		t.Fatalf("expected voice_sample mapped to audio.voice")
	}
}

func TestTranscribeMiMoV25ASR(t *testing.T) {
	d := newTestDriver(t)
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		if gotBody["asr_options"].(map[string]any)["language"] == "en" {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"content_filter","message":{"content":""}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"小米语音识别结果"}}]}`)
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "k"}}
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:     "mimo-v2.5-asr",
		Reader:    bytes.NewReader([]byte("RIFFwav")),
		Filename:  "test.wav",
		Language:  "zh",
		AudioInfo: media.Info{Format: media.Format{Format: "wav"}},
	})
	if err != nil {
		t.Fatalf("Transcribe failed: %v", err)
	}
	if tr.Text != "小米语音识别结果" || tr.Language != "zh" {
		t.Fatalf("unexpected transcript: %#v", tr)
	}
	msgs := gotBody["messages"].([]any)
	content := msgs[0].(map[string]any)["content"].([]any)
	inputAudio := content[0].(map[string]any)["input_audio"].(map[string]any)
	if !strings.HasPrefix(inputAudio["data"].(string), "data:audio/wav;base64,") || inputAudio["format"] != "wav" {
		t.Fatalf("unexpected input_audio: %#v", inputAudio)
	}

	// content_filter returns 422.
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:     "mimo-v2.5-asr",
		Reader:    bytes.NewReader([]byte("RIFFwav")),
		Filename:  "test.wav",
		Language:  "en",
		AudioInfo: media.Info{Format: media.Format{Format: "wav"}},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for content_filter, got %v", err)
	}
}

func TestMiMoV25TTSFormatRulesByMode(t *testing.T) {
	d := newTestDriver(t)
	spec, ok := d.Catalog.Model("mimo", "mimo-v2.5-tts")
	if !ok {
		t.Fatal("mimo-v2.5-tts missing from catalog")
	}

	// sync defaults to wav and allows wav, mp3, pcm.
	defSync, err := driver.ResolveAudioFormatForMode(spec, "sync", media.Format{})
	if err != nil || defSync.Format != "wav" || defSync.SampleRate != 24000 {
		t.Fatalf("sync default = %+v, err=%v; want wav@24000", defSync, err)
	}
	for _, f := range []string{"wav", "mp3", "pcm"} {
		if _, err := driver.ResolveAudioFormatForMode(spec, "sync", media.Format{Format: f}); err != nil {
			t.Fatalf("sync should allow %s, got err=%v", f, err)
		}
	}

	// stream defaults to pcm and rejects wav/mp3 (MiMo SSE wraps each chunk with its own RIFF/Xing header).
	defStream, err := driver.ResolveAudioFormatForMode(spec, "stream", media.Format{})
	if err != nil || defStream.Format != "pcm" || defStream.SampleRate != 24000 {
		t.Fatalf("stream default = %+v, err=%v; want pcm@24000", defStream, err)
	}
	for _, disallowed := range []string{"wav", "mp3"} {
		if _, err := driver.ResolveAudioFormatForMode(spec, "stream", media.Format{Format: disallowed}); err == nil {
			t.Fatalf("stream should reject %s, got nil error", disallowed)
		}
	}
}
