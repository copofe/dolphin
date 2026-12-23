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
	"strings"
	"testing"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func newTestDriver(t *testing.T, compat bool) Driver {
	t.Helper()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	tr := upstream.NewTransport()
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

	// Official OpenAI must not return kokoro voices; compat without base_url returns ErrUnsupported (no fake OpenAI fallback).
	ov, err := official.ListVoices(context.Background(), driver.ResolvedConfig{}, "kokoro")
	if err != nil || len(ov) != 0 {
		t.Fatalf("official driver must not return kokoro voices, got %v", ov)
	}
	if _, err := compat.ListVoices(context.Background(), driver.ResolvedConfig{}, "kokoro"); !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("compat driver without base_url must return ErrUnsupported, got %v", err)
	}
	if len(compat.Manifest().StaticModels) != 0 {
		t.Fatalf("compat driver must not hardcode fake static_models, got %d", len(compat.Manifest().StaticModels))
	}
	// ASR model returns empty voices.
	av, err := official.ListVoices(context.Background(), driver.ResolvedConfig{}, "gpt-transcribe")
	if err != nil || len(av) != 0 {
		t.Fatalf("ASR model must return empty voices, got %v", av)
	}
}

func TestCompatProbeModelsVoicesAndParams(t *testing.T) {
	compat := newTestDriver(t, true)
	var gotSpeech map[string]any
	var gotASR map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"kokoro-v1"},{"id":"SenseVoiceSmall"},{"id":"custom-engine-x"}]}`)
		case "/v1/audio/voices":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"voices":["af_heart",{"id":"zf_xiaobei","name":"小北","language":"zh"}]}`)
		case "/v1/audio/speech":
			_ = json.NewDecoder(r.Body).Decode(&gotSpeech)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("audio-bytes"))
		case "/v1/audio/transcriptions":
			_ = r.ParseMultipartForm(4 << 20)
			gotASR = r.MultipartForm.Value
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"ok"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL + "/v1"}
	discovered, err := compat.ProbeModels(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ProbeModels failed: %v", err)
	}
	if len(discovered) != 3 {
		t.Fatalf("expected all 3 models preserved, got %+v", discovered)
	}
	if discovered[0].SuggestedOperation != "tts" || discovered[1].SuggestedOperation != "asr" || discovered[2].SuggestedOperation != "" {
		t.Fatalf("unexpected suggested operations: %+v", discovered)
	}

	voices, err := compat.ListVoices(context.Background(), cfg, "kokoro-v1")
	if err != nil || len(voices) != 2 || voices[0].ID != "af_heart" || voices[1].Name != "小北" {
		t.Fatalf("unexpected probed voices: %+v err=%v", voices, err)
	}

	// Custom voices_path returning 404 maps to ErrUnsupported.
	if _, err := compat.ListVoices(context.Background(), driver.ResolvedConfig{BaseURL: srv.URL + "/v1", Values: map[string]any{"voices_path": "/missing"}}, "kokoro-v1"); !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for 404 voices endpoint, got %v", err)
	}

	// Compat TTS forwards language and omits empty voice.
	rc, _, err := compat.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model:    "custom-engine-x",
		Input:    "hello",
		Language: "zh",
		Audio:    media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("compat Synthesize failed: %v", err)
	}
	_ = rc.Close()
	if _, hasVoice := gotSpeech["voice"]; hasVoice {
		t.Fatalf("expected empty voice omitted in compat payload, got %#v", gotSpeech)
	}
	if gotSpeech["language"] != "zh" {
		t.Fatalf("expected language=zh in compat payload, got %#v", gotSpeech)
	}

	// Compat ASR forwards diarize=true.
	if _, err := compat.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:    "SenseVoiceSmall",
		Reader:   bytes.NewReader([]byte("wav")),
		Filename: "a.wav",
		Diarize:  true,
	}); err != nil {
		t.Fatalf("compat Transcribe failed: %v", err)
	}
	if !reflect.DeepEqual(gotASR["diarize"], []string{"true"}) {
		t.Fatalf("expected diarize=true in compat ASR multipart, got %v", gotASR)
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
		Extra:    map[string]any{"keywords": `["Dolphin","OpenAI"]`},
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
	if !reflect.DeepEqual(lastForm["keywords[]"], []string{"Dolphin", "OpenAI"}) {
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

func TestOpenAIAuditRegressions(t *testing.T) {
	var lastForm map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/audio/speech") {
			w.Header().Set("Retry-After", "42")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limit"}}`)
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		lastForm = r.MultipartForm.Value
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"ok","words":[{"word":"ok","start":0.1,"end":0.3}]}`)
	}))
	defer srv.Close()

	d := newTestDriver(t, false)
	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "sk-test"}}

	// 1) TTS 429 must propagate Retry-After.
	_, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "gpt-4o-mini-tts",
		Voice: "alloy",
		Input: "hi",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusTooManyRequests || ue.RetryAfter != 42*time.Second {
		t.Fatalf("expected 429 with RetryAfter=42s, got %#v err=%v", ue, err)
	}

	// 2) whisper-1 with extra.timestamp_granularities defaults response_format to verbose_json.
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:    "whisper-1",
		Reader:   bytes.NewReader([]byte("wav")),
		Filename: "a.wav",
		Extra:    map[string]any{"timestamp_granularities": []string{"word"}},
	})
	if err != nil {
		t.Fatalf("whisper extra.timestamp_granularities failed: %v", err)
	}
	if !reflect.DeepEqual(lastForm["response_format"], []string{"verbose_json"}) {
		t.Fatalf("expected verbose_json, got %v", lastForm["response_format"])
	}

	// 3) Conflicting timestamps + explicit response_format=json must return 422 instead of silently dropping timestamps.
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:      "whisper-1",
		Reader:     bytes.NewReader([]byte("wav")),
		Filename:   "a.wav",
		Timestamps: "word",
		Extra:      map[string]any{"response_format": "json"},
	})
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for whisper timestamps+json conflict, got %v", err)
	}

	// 4) Diarize with unknown duration (Duration==0) must auto-send chunking_strategy=auto; conflicting json must 422.
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:    "gpt-4o-transcribe-diarize",
		Reader:   bytes.NewReader([]byte("wav")),
		Filename: "a.wav",
		Diarize:  true,
		Extra:    map[string]any{"response_format": "json"},
	})
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for diarize+json conflict, got %v", err)
	}
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:    "gpt-4o-transcribe-diarize",
		Reader:   bytes.NewReader([]byte("wav")),
		Filename: "a.wav",
		Diarize:  true,
	})
	if err != nil {
		t.Fatalf("diarize unknown duration failed: %v", err)
	}
	if !reflect.DeepEqual(lastForm["chunking_strategy"], []string{"auto"}) {
		t.Fatalf("expected chunking_strategy=auto for unknown duration, got %v", lastForm["chunking_strategy"])
	}
}
