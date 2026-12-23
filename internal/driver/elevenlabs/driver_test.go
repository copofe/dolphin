package elevenlabs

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
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func newTestDriver(t *testing.T) Driver {
	t.Helper()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatalf("NewCatalogStore: %v", err)
	}
	return Driver{
		Transport: upstream.NewTransport(),
		Catalog:   cat,
	}
}

func TestResolveEndpointAndOutputFormat(t *testing.T) {
	d := newTestDriver(t)
	if got := d.resolveEndpoint(driver.ResolvedConfig{}); got != "https://api.elevenlabs.io" {
		t.Fatalf("default endpoint = %q", got)
	}
	if got := d.resolveEndpoint(driver.ResolvedConfig{Region: "us"}); got != "https://api.us.elevenlabs.io" {
		t.Fatalf("us endpoint = %q", got)
	}
	if got := d.resolveEndpoint(driver.ResolvedConfig{Region: "eu"}); got != "https://api.eu.residency.elevenlabs.io" {
		t.Fatalf("eu endpoint = %q", got)
	}
	if got := d.resolveEndpoint(driver.ResolvedConfig{Region: "sg"}); got != "https://api.sg.residency.elevenlabs.io" {
		t.Fatalf("sg endpoint = %q", got)
	}
	if got := d.resolveEndpoint(driver.ResolvedConfig{Region: "eu", BaseURL: "https://proxy.example.com"}); got != "https://proxy.example.com" {
		t.Fatalf("custom base_url = %q", got)
	}

	cases := []struct {
		fmt   media.Format
		extra map[string]any
		want  string
	}{
		{media.Format{Format: "mp3", SampleRate: 44100}, nil, "mp3_44100_128"},
		{media.Format{Format: "mp3", SampleRate: 44100}, map[string]any{"bitrate": 192000}, "mp3_44100_192"},
		{media.Format{Format: "mp3", SampleRate: 22050}, map[string]any{"bitrate": 128000}, "mp3_22050_32"},
		{media.Format{Format: "mp3", SampleRate: 24000}, nil, "mp3_24000_48"},
		{media.Format{Format: "pcm", SampleRate: 24000}, nil, "pcm_24000"},
		{media.Format{Format: "pcm", SampleRate: 32000}, nil, "pcm_32000"},
		{media.Format{Format: "wav", SampleRate: 16000}, nil, "wav_16000"},
		{media.Format{Format: "wav", SampleRate: 32000}, nil, "wav_32000"},
		{media.Format{Format: "opus", SampleRate: 48000}, map[string]any{"bitrate": 64000}, "opus_48000_64"},
		{media.Format{Format: "mulaw", SampleRate: 8000}, nil, "ulaw_8000"},
		{media.Format{Format: "alaw", SampleRate: 8000}, nil, "alaw_8000"},
		{media.Format{Format: "mp3", SampleRate: 44100}, map[string]any{"output_format": "pcm_48000"}, "pcm_48000"},
	}
	for _, tc := range cases {
		got, err := resolveOutputFormat(tc.fmt, tc.extra)
		if err != nil {
			t.Fatalf("resolveOutputFormat(%+v, %+v) err = %v", tc.fmt, tc.extra, err)
		}
		if got != tc.want {
			t.Fatalf("resolveOutputFormat(%+v, %+v) = %q, want %q", tc.fmt, tc.extra, got, tc.want)
		}
	}

	if _, err := resolveOutputFormat(media.Format{Format: "mp3", SampleRate: 16000}, nil); err == nil {
		t.Fatalf("expected error for mp3@16000")
	}
	if _, err := resolveOutputFormat(media.Format{Format: "flac", SampleRate: 44100}, nil); err == nil {
		t.Fatalf("expected error for unsupported flac")
	}
}

func TestSynthesizeHTTPAndErrors(t *testing.T) {
	d := newTestDriver(t)

	var gotPath, gotQuery, gotKey string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotKey = r.Header.Get("xi-api-key")
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		if gotKey == "rate-limited" {
			w.Header().Set("Retry-After", "17")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":{"status":"quota_exceeded","message":"Monthly character limit reached"}}`))
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3-audio-bytes"))
	}))
	defer srv.Close()

	speed := 1.15
	rc, meta, err := d.Synthesize(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sk_test_1"},
	}, driver.TTSRequest{
		Model:    "eleven_flash_v2_5",
		Voice:    "JBFqnCBsd6RMkjVDRZzb",
		Input:    "Hello Dolphin",
		Mode:     "stream",
		Language: "en",
		Speed:    &speed,
		Audio:    media.Format{Format: "mp3", SampleRate: 44100, Channels: 1},
		Extra: map[string]any{
			"model_id":         "hijacked",
			"text":             "hijacked",
			"stability":        0.4,
			"similarity_boost": 0.8,
			"clone_strength":   0.7,
			"bitrate":          192000,
			"enable_logging":   false,
			"seed":             42,
		},
	})
	if err != nil {
		t.Fatalf("Synthesize stream: %v", err)
	}
	raw, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(raw) != "ID3-audio-bytes" || meta.ContentType != "audio/mpeg" {
		t.Fatalf("unexpected audio=%q meta=%+v", raw, meta)
	}
	if gotPath != "/v1/text-to-speech/JBFqnCBsd6RMkjVDRZzb/stream" {
		t.Fatalf("path = %q", gotPath)
	}
	if !strings.Contains(gotQuery, "output_format=mp3_44100_192") || !strings.Contains(gotQuery, "enable_logging=false") {
		t.Fatalf("query = %q", gotQuery)
	}
	if gotKey != "sk_test_1" {
		t.Fatalf("xi-api-key = %q", gotKey)
	}
	if gotBody["model_id"] != "eleven_flash_v2_5" || gotBody["text"] != "Hello Dolphin" || gotBody["language_code"] != "en" {
		t.Fatalf("unexpected body: %#v", gotBody)
	}
	if _, leaked := gotBody["clone_strength"]; leaked {
		t.Fatalf("clone_strength leaked to top-level payload: %#v", gotBody)
	}
	vs, _ := gotBody["voice_settings"].(map[string]any)
	if vs["speed"] != 1.15 || vs["stability"] != 0.4 || vs["similarity_boost"] != 0.8 || vs["clone_strength"] != 0.7 {
		t.Fatalf("unexpected voice_settings: %#v", vs)
	}

	// eleven_multilingual_v2 must omit language_code even if caller passed Language.
	rc2, _, err := d.Synthesize(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sk_test_1"},
	}, driver.TTSRequest{
		Model:    "eleven_multilingual_v2",
		Voice:    "EXAVITQu4vr4xnSDxMaL",
		Input:    "Bonjour",
		Mode:     "sync",
		Language: "fr",
		Audio:    media.Format{Format: "pcm", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("Synthesize sync: %v", err)
	}
	_ = rc2.Close()
	if gotPath != "/v1/text-to-speech/EXAVITQu4vr4xnSDxMaL" {
		t.Fatalf("sync path = %q", gotPath)
	}
	if _, exists := gotBody["language_code"]; exists {
		t.Fatalf("eleven_multilingual_v2 should not send language_code: %#v", gotBody)
	}

	// 429 error parsing + Retry-After preservation
	_, _, err = d.Synthesize(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "rate-limited"},
	}, driver.TTSRequest{
		Model: "eleven_v3",
		Input: "hi",
		Audio: media.Format{Format: "mp3", SampleRate: 44100, Channels: 1},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != 429 || ue.Code != "ELEVENLABS_QUOTA_EXCEEDED" || ue.RetryAfter != 17*time.Second {
		t.Fatalf("expected parsed 429 UpstreamError, got %#v (err=%v)", ue, err)
	}
}

func TestTTSWebSocketDuplex(t *testing.T) {
	d := newTestDriver(t)

	var seenPath, seenQuery, seenKey string
	var seenMsgs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery
		seenKey = r.Header.Get("xi-api-key")
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()

		ctx := r.Context()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg map[string]any
			_ = json.Unmarshal(data, &msg)
			seenMsgs = append(seenMsgs, msg)

			text, _ := msg["text"].(string)
			if text == "Hello world " {
				frame := map[string]any{
					"audio": base64.StdEncoding.EncodeToString([]byte("PCM1")),
					"normalizedAlignment": map[string]any{
						"chars":            []string{"H", "i"},
						"charStartTimesMs": []int64{0, 50},
						"charDurationsMs":  []int64{50, 70},
					},
				}
				b, _ := json.Marshal(frame)
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
			if flush, _ := msg["flush"].(bool); flush {
				frame := map[string]any{
					"audio": base64.StdEncoding.EncodeToString([]byte("PCM2")),
				}
				b, _ := json.Marshal(frame)
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
			if text == "" {
				b, _ := json.Marshal(map[string]any{"isFinal": true})
				_ = conn.Write(ctx, websocket.MessageText, b)
				_ = conn.Close(websocket.StatusNormalClosure, "done")
				return
			}
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sk_ws"},
	}

	speed := 1.05
	sess, err := d.OpenStream(t.Context(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		Model:     "eleven_flash_v2_5",
		TTS: driver.TTSRequest{
			Model:    "eleven_flash_v2_5",
			Voice:    "JBFqnCBsd6RMkjVDRZzb",
			Speed:    &speed,
			Language: "en",
			Audio:    media.Format{Format: "pcm", SampleRate: 24000, Channels: 1},
			Extra:    map[string]any{"stability": 0.6, "inactivity_timeout": 30},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream TTS: %v", err)
	}
	defer sess.Close()

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "text", Text: "Hello world "}); err != nil {
		t.Fatal(err)
	}
	ev1, err := sess.Recv(t.Context())
	if err != nil || ev1.Type != "audio" || string(ev1.Audio) != "PCM1" {
		t.Fatalf("ev1 = %+v err=%v", ev1, err)
	}
	ev2, err := sess.Recv(t.Context())
	if err != nil || ev2.Type != "alignment" || ev2.Text != "Hi" || ev2.StartMS != 0 || ev2.EndMS != 120 {
		t.Fatalf("ev2 = %+v err=%v", ev2, err)
	}

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "flush"}); err != nil {
		t.Fatal(err)
	}
	ev3, err := sess.Recv(t.Context())
	if err != nil || ev3.Type != "audio" || string(ev3.Audio) != "PCM2" {
		t.Fatalf("ev3 = %+v err=%v", ev3, err)
	}

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "finish"}); err != nil {
		t.Fatal(err)
	}
	ev4, err := sess.Recv(t.Context())
	if err != nil || ev4.Type != "done" {
		t.Fatalf("ev4 = %+v err=%v", ev4, err)
	}

	if seenPath != "/v1/text-to-speech/JBFqnCBsd6RMkjVDRZzb/stream-input" || seenKey != "sk_ws" {
		t.Fatalf("path=%q key=%q", seenPath, seenKey)
	}
	if !strings.Contains(seenQuery, "model_id=eleven_flash_v2_5") || !strings.Contains(seenQuery, "output_format=pcm_24000") || !strings.Contains(seenQuery, "inactivity_timeout=30") {
		t.Fatalf("query = %q", seenQuery)
	}
	if len(seenMsgs) < 4 {
		t.Fatalf("expected BOS + text + flush + EOS, got %d messages", len(seenMsgs))
	}
}

func TestTTSWebSocketDialogueV4(t *testing.T) {
	d := newTestDriver(t)

	var seenPath, seenQuery string
	var seenMsgs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg map[string]any
			_ = json.Unmarshal(data, &msg)
			seenMsgs = append(seenMsgs, msg)

			if _, ok := msg["inputs"]; ok {
				b, _ := json.Marshal(map[string]any{
					"audio": base64.StdEncoding.EncodeToString([]byte("V4PCM1")),
					"alignment": map[string]any{
						"chars":               []string{"O", "K"},
						"char_start_times_ms": []int64{10, 40},
						"char_durations_ms":   []int64{30, 50},
					},
				})
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
			if flush, _ := msg["flush"].(bool); flush {
				b, _ := json.Marshal(map[string]any{
					"audio": base64.StdEncoding.EncodeToString([]byte("V4PCM2")),
				})
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
			if closeSock, _ := msg["close_socket"].(bool); closeSock {
				b, _ := json.Marshal(map[string]any{"is_final": true})
				_ = conn.Write(ctx, websocket.MessageText, b)
				_ = conn.Close(websocket.StatusNormalClosure, "done")
				return
			}
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sk_v4"},
	}
	sess, err := d.OpenStream(t.Context(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		Model:     "eleven_v4_turbo",
		TTS: driver.TTSRequest{
			Model:    "eleven_v4_turbo",
			Voice:    "JBFqnCBsd6RMkjVDRZzb",
			Language: "en",
			Audio:    media.Format{Format: "pcm", SampleRate: 24000, Channels: 1},
			Extra:    map[string]any{"similarity_boost": 0.85, "clone_strength": 0.65, "sync_alignment": true},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream v4 dialogue: %v", err)
	}
	defer sess.Close()

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "text", Text: "Hello [warm] world"}); err != nil {
		t.Fatal(err)
	}
	ev1, err := sess.Recv(t.Context())
	if err != nil || ev1.Type != "audio" || string(ev1.Audio) != "V4PCM1" {
		t.Fatalf("ev1 = %+v err=%v", ev1, err)
	}
	evAlign, err := sess.Recv(t.Context())
	if err != nil || evAlign.Type != "alignment" || evAlign.Text != "OK" || evAlign.StartMS != 10 || evAlign.EndMS != 90 {
		t.Fatalf("evAlign = %+v err=%v", evAlign, err)
	}
	if err := sess.Send(t.Context(), driver.StreamInput{Type: "flush"}); err != nil {
		t.Fatal(err)
	}
	ev2, err := sess.Recv(t.Context())
	if err != nil || ev2.Type != "audio" || string(ev2.Audio) != "V4PCM2" {
		t.Fatalf("ev2 = %+v err=%v", ev2, err)
	}
	if err := sess.Send(t.Context(), driver.StreamInput{Type: "finish"}); err != nil {
		t.Fatal(err)
	}
	ev3, err := sess.Recv(t.Context())
	if err != nil || ev3.Type != "done" {
		t.Fatalf("ev3 = %+v err=%v", ev3, err)
	}

	if seenPath != "/v1/text-to-dialogue/stream-input" {
		t.Fatalf("path = %q, want /v1/text-to-dialogue/stream-input", seenPath)
	}
	if !strings.Contains(seenQuery, "model_id=eleven_v4_turbo") || !strings.Contains(seenQuery, "output_format=pcm_24000") || !strings.Contains(seenQuery, "sync_alignment=true") {
		t.Fatalf("query = %q", seenQuery)
	}
	if len(seenMsgs) != 4 {
		t.Fatalf("expected 4 frames (init, inputs, flush, close_socket), got %d: %#v", len(seenMsgs), seenMsgs)
	}
	voicesArr, ok := seenMsgs[0]["voices"].([]any)
	if !ok || len(voicesArr) != 1 || voicesArr[0] != "JBFqnCBsd6RMkjVDRZzb" {
		t.Fatalf("init frame voices should be []string, got: %#v", seenMsgs[0]["voices"])
	}
	vs, _ := seenMsgs[0]["voice_settings"].(map[string]any)
	if vs["clone_strength"] != 0.65 || vs["similarity"] != 0.85 {
		t.Fatalf("init frame voice_settings = %#v", vs)
	}

	// HTTP Synthesize on WS-only eleven_v4_turbo must transparently bridge via TTD WebSocket.
	rc, _, err := d.Synthesize(t.Context(), cfg, driver.TTSRequest{
		Model: "eleven_v4_turbo",
		Voice: "JBFqnCBsd6RMkjVDRZzb",
		Input: "Hello via HTTP bridge",
		Mode:  "stream",
		Audio: media.Format{Format: "pcm", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("Synthesize eleven_v4_turbo bridge: %v", err)
	}
	bridged, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(bridged) != "V4PCM1" {
		t.Fatalf("bridged audio = %q, want V4PCM1", bridged)
	}
}

func TestTranscribeHTTP(t *testing.T) {
	d := newTestDriver(t)

	var gotFields map[string][]string
	var gotFile []byte
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("xi-api-key")
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		gotFields = r.MultipartForm.Value
		f, _, err := r.FormFile("file")
		if err == nil {
			gotFile, _ = io.ReadAll(f)
			_ = f.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"text": "Hello there. Hi back!",
			"language_code": "eng",
			"language_probability": 0.99,
			"audio_duration_secs": 3.5,
			"transcription_id": "tr_123",
			"words": [
				{"text": "Hello", "start": 0.0, "end": 0.5, "type": "word", "speaker_id": "speaker_0"},
				{"text": " ", "start": 0.5, "end": 0.55, "type": "spacing", "speaker_id": "speaker_0"},
				{"text": "there.", "start": 0.55, "end": 1.0, "type": "word", "speaker_id": "speaker_0"},
				{"text": " ", "start": 1.0, "end": 1.2, "type": "spacing", "speaker_id": "speaker_1"},
				{"text": "Hi", "start": 1.2, "end": 1.6, "type": "word", "speaker_id": "speaker_1"},
				{"text": " ", "start": 1.6, "end": 1.65, "type": "spacing", "speaker_id": "speaker_1"},
				{"text": "back!", "start": 1.65, "end": 2.2, "type": "word", "speaker_id": "speaker_1"}
			]
		}`))
	}))
	defer srv.Close()

	tr, err := d.Transcribe(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sk_asr"},
	}, driver.ASRRequest{
		Model:      "scribe_v2",
		Reader:     bytes.NewReader([]byte("WAVDATA")),
		Filename:   "clip.wav",
		Language:   "en",
		Timestamps: "segment",
		Diarize:    true,
		Extra: map[string]any{
			"keyterms":         []any{"Dolphin", "ElevenLabs"},
			"tag_audio_events": true,
			"num_speakers":     2,
		},
	})
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if gotKey != "sk_asr" || string(gotFile) != "WAVDATA" {
		t.Fatalf("key=%q file=%q", gotKey, gotFile)
	}
	if gotFields["model_id"][0] != "scribe_v2" || gotFields["diarize"][0] != "true" || gotFields["timestamps_granularity"][0] != "word" {
		t.Fatalf("unexpected multipart fields: %#v", gotFields)
	}
	if len(gotFields["keyterms"]) != 2 || gotFields["keyterms"][0] != "Dolphin" {
		t.Fatalf("unexpected keyterms: %#v", gotFields["keyterms"])
	}
	if tr.Text != "Hello there. Hi back!" || tr.Language != "eng" || tr.DurationMS != 3500 {
		t.Fatalf("unexpected transcript: %+v", tr)
	}
	if len(tr.Words) != 4 || tr.Words[0].Word != "Hello" || tr.Words[0].Speaker != "speaker_0" {
		t.Fatalf("unexpected words: %+v", tr.Words)
	}
	if len(tr.Segments) != 2 || tr.Segments[0].Text != "Hello there." || tr.Segments[1].Speaker != "speaker_1" {
		t.Fatalf("unexpected segments: %+v", tr.Segments)
	}
}

func TestASRRealtimeWebSocket(t *testing.T) {
	d := newTestDriver(t)

	var seenQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.RawQuery
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()

		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"message_type":"session_started","session_id":"s1"}`))

		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg struct {
				MessageType string `json:"message_type"`
				AudioBase64 string `json:"audio_base_64"`
				Commit      bool   `json:"commit"`
			}
			_ = json.Unmarshal(data, &msg)
			if msg.MessageType == "input_audio_chunk" && msg.AudioBase64 != "" {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"message_type":"partial_transcript","text":"hel"}`))
			}
			if msg.Commit {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{
					"message_type": "committed_transcript_with_timestamps",
					"text": "hello world",
					"language_code": "en",
					"words": [
						{"text": "hello", "start": 0.1, "end": 0.4, "type": "word"},
						{"text": "world", "start": 0.5, "end": 0.9, "type": "word"}
					]
				}`))
			}
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sk_rt"},
	}

	// Non-realtime model must be rejected.
	if _, err := d.OpenStream(t.Context(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "scribe_v2",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
	}); !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for scribe_v2 realtime, got %v", err)
	}

	sess, err := d.OpenStream(t.Context(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "scribe_v2_realtime",
		Language:  "en",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
		Extra: map[string]any{
			"commit_strategy":    "manual",
			"include_timestamps": true,
			"keyterms":           []any{"Dolphin"},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream ASR: %v", err)
	}
	defer sess.Close()

	if !strings.Contains(seenQuery, "model_id=scribe_v2_realtime") || !strings.Contains(seenQuery, "audio_format=pcm_16000") || !strings.Contains(seenQuery, "commit_strategy=manual") {
		t.Fatalf("unexpected query: %q", seenQuery)
	}

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "audio", Audio: []byte{1, 2, 3, 4}}); err != nil {
		t.Fatal(err)
	}
	ev1, err := sess.Recv(t.Context())
	if err != nil || ev1.Type != "partial" || ev1.Text != "hel" {
		t.Fatalf("ev1 = %+v err=%v", ev1, err)
	}

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "finish"}); err != nil {
		t.Fatal(err)
	}
	ev2, err := sess.Recv(t.Context())
	if err != nil || ev2.Type != "final" || ev2.Text != "hello world" || ev2.StartMS != 100 || ev2.EndMS != 900 {
		t.Fatalf("ev2 = %+v err=%v", ev2, err)
	}
	ev3, err := sess.Recv(t.Context())
	if err != nil || ev3.Type != "done" {
		t.Fatalf("ev3 = %+v err=%v", ev3, err)
	}

	// Finish with zero uncommitted audio must terminate immediately without hanging.
	sess2, err := d.OpenStream(t.Context(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "scribe_v2_realtime",
		Audio:     media.Format{Format: "mulaw", SampleRate: 8000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream ASR 2: %v", err)
	}
	defer sess2.Close()
	if err := sess2.Send(t.Context(), driver.StreamInput{Type: "finish"}); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel2()
	evDone, err := sess2.Recv(ctx2)
	if err != nil || evDone.Type != "done" {
		t.Fatalf("expected immediate done, got %+v err=%v", evDone, err)
	}
}

func TestVoicesAndVoiceLifecycle(t *testing.T) {
	d := newTestDriver(t)

	var deletedID string
	var voicePageQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("xi-api-key") != "sk_v" {
			http.Error(w, `{"detail":{"status":"invalid_api_key","message":"bad key"}}`, 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/voices":
			voicePageQueries = append(voicePageQueries, r.URL.RawQuery)
			if r.URL.Query().Get("page_size") == "1" {
				_, _ = w.Write([]byte(`{"voices":[{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"George","category":"premade"}],"has_more":true,"next_page_token":"tok_unused"}`))
				return
			}
			if r.URL.Query().Get("next_page_token") == "" {
				_, _ = w.Write([]byte(`{"voices":[
					{"voice_id":"JBFqnCBsd6RMkjVDRZzb","name":"George","category":"premade","preview_url":"https://storage.googleapis.com/george.mp3","labels":{"gender":"male","accent":"British"}},
					{"voice_id":"v_cloned_1","name":"My Clone","category":"cloned","description":"Custom voice"}
				],"has_more":true,"next_page_token":"page_2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"voices":[
				{"voice_id":"v_cloned_1","name":"My Clone","category":"cloned","description":"Duplicate across snapshot"},
				{"voice_id":"v_zh_saved","name":"中文主播","category":"professional","preview_url":"https://storage.googleapis.com/zh.mp3","verified_languages":[{"language":"zh","locale":"zh-CN"}]}
			],"has_more":false}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/voices/add":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			if r.FormValue("name") != "Studio Host" || r.FormValue("remove_background_noise") != "true" {
				http.Error(w, "bad clone form", 400)
				return
			}
			_, _ = w.Write([]byte(`{"voice_id":"v_new_clone","requires_verification":false}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/text-to-voice/design":
			_, _ = w.Write([]byte(`{"previews":[{"generated_voice_id":"gen_123","audio_base_64":"TVAzREVNT0FVRElP","media_type":"audio/mpeg"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/text-to-voice":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["generated_voice_id"] != "gen_123" || body["voice_name"] != "Warm Narrator" {
				http.Error(w, "bad create voice payload", 400)
				return
			}
			_, _ = w.Write([]byte(`{"voice_id":"v_designed_9","name":"Warm Narrator","preview_url":"https://storage.googleapis.com/designed.mp3"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/voices/v_designed_9":
			_, _ = w.Write([]byte(`{"voice_id":"v_designed_9","name":"Warm Narrator","preview_url":"https://storage.googleapis.com/designed.mp3"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/voices/"):
			deletedID = strings.TrimPrefix(r.URL.Path, "/v1/voices/")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			http.Error(w, "not found", 404)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL:   srv.URL,
		AccountID: "acc_1",
		Values:    map[string]any{"api_key": "sk_v"},
	}

	// HealthCheck must request only page_size=1 without paginating all voices.
	if err := d.HealthCheck(t.Context(), cfg); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if len(voicePageQueries) != 1 || !strings.Contains(voicePageQueries[0], "page_size=1") {
		t.Fatalf("HealthCheck queries = %v", voicePageQueries)
	}

	// ListVoices returns nil for ASR models
	asrVoices, err := d.ListVoices(t.Context(), cfg, "scribe_v2")
	if err != nil || len(asrVoices) != 0 {
		t.Fatalf("expected empty voices for ASR model, got %+v err=%v", asrVoices, err)
	}

	// ListVoices dynamic paginated fetch + deduplication
	voices, err := d.ListVoices(t.Context(), cfg, "eleven_v4")
	if err != nil || len(voices) != 3 {
		t.Fatalf("voices = %+v err=%v", voices, err)
	}
	if voices[0].Category != "system" || voices[0].PreviewURL != "https://storage.googleapis.com/george.mp3" {
		t.Fatalf("voice[0] = %+v", voices[0])
	}
	if voices[1].Category != "cloned" || voices[1].AccountID != "acc_1" {
		t.Fatalf("voice[1] = %+v", voices[1])
	}
	if voices[2].ID != "v_zh_saved" || len(voices[2].Languages) != 1 || voices[2].Languages[0] != "zh" {
		t.Fatalf("voice[2] = %+v", voices[2])
	}

	// CloneVoice
	cloned, err := d.CloneVoice(t.Context(), cfg, driver.VoiceCloneRequest{
		Name:     "Studio Host",
		Audio:    []byte("FAKE_MP3"),
		Filename: "host.mp3",
		Language: "en",
		Extra:    map[string]any{"remove_background_noise": true},
	})
	if err != nil || cloned.VoiceID != "v_new_clone" || cloned.Source != "clone" || cloned.Status != "ready" {
		t.Fatalf("CloneVoice = %+v err=%v", cloned, err)
	}

	// DesignVoice
	designed, err := d.DesignVoice(t.Context(), cfg, driver.VoiceDesignRequest{
		Name:        "Warm Narrator",
		Prompt:      "A warm, calm storyteller with a gentle British accent.",
		PreviewText: "Once upon a time in a quiet valley.",
		Language:    "en",
	})
	if err != nil || designed.VoiceID != "v_designed_9" || string(designed.PreviewAudio) != "MP3DEMOAUDIO" || designed.PreviewFormat != "mp3" {
		t.Fatalf("DesignVoice = %+v err=%v", designed, err)
	}

	// GetVoiceStatus & DeleteVoice
	st, err := d.GetVoiceStatus(t.Context(), cfg, "eleven_v3", "v_designed_9", nil)
	if err != nil || st.Status != "ready" || st.Name != "Warm Narrator" {
		t.Fatalf("GetVoiceStatus = %+v err=%v", st, err)
	}
	if err := d.DeleteVoice(t.Context(), cfg, "eleven_v3", "v_designed_9", "design", nil); err != nil {
		t.Fatalf("DeleteVoice: %v", err)
	}
	if deletedID != "v_designed_9" {
		t.Fatalf("deletedID = %q", deletedID)
	}
}
