package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

func newTestDriver(t *testing.T, compat bool) Driver {
	t.Helper()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := upstream.NewTransport("development", "production", "")
	if err != nil {
		t.Fatal(err)
	}
	return Driver{
		Transport: tr,
		Catalog:   cat,
		Compat:    compat,
	}
}

func TestOfficialAuthAndVoiceIsolation(t *testing.T) {
	official := newTestDriver(t, false)
	compat := newTestDriver(t, true)

	// Missing api_key rejected for official OpenAI.
	if err := official.HealthCheck(context.Background(), driver.ResolvedConfig{}); !errors.Is(err, driver.ErrBadConfig) {
		t.Fatalf("expected ErrBadConfig for official HealthCheck without key, got %v", err)
	}

	// Kokoro voices only exist in compat mode.
	ov, err := official.ListVoices(context.Background(), driver.ResolvedConfig{}, "kokoro")
	if err != nil || len(ov) != 0 {
		t.Fatalf("official driver must not return kokoro voices, got %v", ov)
	}
	cv, err := compat.ListVoices(context.Background(), driver.ResolvedConfig{}, "kokoro")
	if err != nil || len(cv) == 0 {
		t.Fatalf("compat driver must return kokoro voices")
	}
	// ASR model returns empty voices.
	av, err := official.ListVoices(context.Background(), driver.ResolvedConfig{}, "gpt-transcribe")
	if err != nil || len(av) != 0 {
		t.Fatalf("ASR model must return empty voices, got %v", av)
	}
}

func TestSynthesizeSSEAndValidation(t *testing.T) {
	d := newTestDriver(t, false)
	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.Header().Set("Content-Type", "text/event-stream")
		c1 := base64.StdEncoding.EncodeToString([]byte("part1-"))
		c2 := base64.StdEncoding.EncodeToString([]byte("part2"))
		_, _ = io.WriteString(w, "data: {\"type\":\"speech.audio.delta\",\"audio\":\""+c1+"\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"speech.audio.delta\",\"audio\":\""+c2+"\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"speech.audio.done\"}\n\n")
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "sk-test"}}

	// tts-1 rejects instructions.
	_, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model:        "tts-1",
		Voice:        "alloy",
		Input:        "hello",
		Instructions: "whisper",
		Audio:        media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for instructions on tts-1, got %v", err)
	}

	// gpt-4o-mini-tts with stream_format=sse decodes base64 audio deltas and encodes custom voice_ ID object.
	rc, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model:        "gpt-4o-mini-tts",
		Voice:        "voice_custom_123",
		Input:        "hello",
		Instructions: "calm",
		Audio:        media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		Extra:        map[string]any{"stream_format": "sse"},
	})
	if err != nil {
		t.Fatalf("Synthesize SSE failed: %v", err)
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "part1-part2" {
		t.Fatalf("got decoded audio %q, want %q", string(raw), "part1-part2")
	}
	vObj, ok := gotPayload["voice"].(map[string]any)
	if !ok || vObj["id"] != "voice_custom_123" {
		t.Fatalf("expected custom voice object, got %#v", gotPayload["voice"])
	}
}

func TestTranscribeGPTTranscribeAndDiarizeMultipart(t *testing.T) {
	d := newTestDriver(t, false)
	var lastForm map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		lastForm = r.MultipartForm.Value
		model := r.FormValue("model")
		w.Header().Set("Content-Type", "application/json")
		switch model {
		case "gpt-transcribe":
			_, _ = io.WriteString(w, `{"text":"你好","languages":[{"code":"zh"}]}`)
		case "gpt-4o-transcribe-diarize":
			_, _ = io.WriteString(w, `{"text":"hello world","duration":35.0,"segments":[{"start":0.0,"end":2.0,"text":"hello","speaker":"A"},{"start":2.0,"end":4.0,"text":"world","speaker":"B"}]}`)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "sk-test"}}

	// 1) gpt-transcribe: sends languages[] & keywords[], NEVER singular language.
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:    "gpt-transcribe",
		Reader:   bytes.NewReader([]byte("wav")),
		Filename: "a.wav",
		Language: "zh",
		Extra:    map[string]any{"keywords": `["VoiceGateway","OpenAI"]`},
	})
	if err != nil {
		t.Fatalf("gpt-transcribe failed: %v", err)
	}
	if len(lastForm["language"]) != 0 {
		t.Fatalf("gpt-transcribe must not send singular language, got %v", lastForm["language"])
	}
	if !reflect.DeepEqual(lastForm["languages[]"], []string{"zh"}) {
		t.Fatalf("expected languages[]=[zh], got %v", lastForm["languages[]"])
	}
	if !reflect.DeepEqual(lastForm["keywords[]"], []string{"VoiceGateway", "OpenAI"}) {
		t.Fatalf("expected keywords[], got %v", lastForm["keywords[]"])
	}
	if tr.Language != "zh" || tr.Text != "你好" {
		t.Fatalf("unexpected transcript: %#v", tr)
	}

	// 2) gpt-4o-transcribe-diarize: rejects prompt.
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:    "gpt-4o-transcribe-diarize",
		Reader:   bytes.NewReader([]byte("wav")),
		Filename: "a.wav",
		Prompt:   "bad",
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for prompt on diarize, got %v", err)
	}

	// 3) gpt-4o-transcribe-diarize: bracketed server_vad object & speaker segments.
	tr2, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:     "gpt-4o-transcribe-diarize",
		Reader:    bytes.NewReader([]byte("wav")),
		Filename:  "a.wav",
		Diarize:   true,
		AudioInfo: media.Info{Duration: 35 * time.Second},
		Extra: map[string]any{
			"chunking_strategy": `{"type":"server_vad","threshold":0.5}`,
		},
	})
	if err != nil {
		t.Fatalf("diarize failed: %v", err)
	}
	if !reflect.DeepEqual(lastForm["response_format"], []string{"diarized_json"}) {
		t.Fatalf("expected diarized_json, got %v", lastForm["response_format"])
	}
	if !reflect.DeepEqual(lastForm["chunking_strategy[type]"], []string{"server_vad"}) || !reflect.DeepEqual(lastForm["chunking_strategy[threshold]"], []string{"0.5"}) {
		t.Fatalf("expected bracketed server_vad fields, got %v", lastForm)
	}
	if len(tr2.Segments) != 2 || tr2.Segments[0].Speaker != "A" || tr2.Segments[1].Speaker != "B" {
		t.Fatalf("expected speaker segments, got %#v", tr2.Segments)
	}
}
