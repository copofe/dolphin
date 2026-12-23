package minimax

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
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

func TestBuildPayloadGroupingAndValidation(t *testing.T) {
	speed := 1.2
	p, err := buildPayload(driver.TTSRequest{
		Model: "speech-2.8-hd",
		Voice: "Cantonese_GentleLady",
		Audio: media.Format{Format: "mp3", SampleRate: 32000, Channels: 1},
		Speed: &speed,
		Extra: map[string]any{
			"emotion":                    "happy",
			"vol":                        2.0,
			"volume":                     3.5,
			"pitch":                      2,
			"bitrate":                    256000,
			"force_cbr":                  true,
			"voice_modify_pitch":         10,
			"voice_modify_sound_effects": "robotic",
			"pronunciation_dict":         `{"tone":["处理/(chu3)(li3)"]}`,
			"aigc_watermark":             true,
		},
	}, false, false, false)
	if err != nil {
		t.Fatalf("buildPayload failed: %v", err)
	}
	vs := p["voice_setting"].(map[string]any)
	if vs["vol"] != 3.5 || vs["emotion"] != "happy" || vs["speed"] != 1.2 || vs["voice_id"] != "Cantonese_GentleLady" {
		t.Fatalf("unexpected voice_setting: %#v", vs)
	}
	as := p["audio_setting"].(map[string]any)
	if as["bitrate"] != 256000 || as["force_cbr"] != true {
		t.Fatalf("unexpected audio_setting: %#v", as)
	}
	vm := p["voice_modify"].(map[string]any)
	if vm["pitch"] != 10 || vm["sound_effects"] != "robotic" {
		t.Fatalf("unexpected voice_modify: %#v", vm)
	}
	if p["language_boost"] != "Chinese,Yue" {
		t.Fatalf("expected Cantonese language_boost=Chinese,Yue, got %v", p["language_boost"])
	}
	pd, ok := p["pronunciation_dict"].(map[string]any)
	if !ok || pd["tone"] == nil {
		t.Fatalf("expected decoded pronunciation_dict object, got %#v", p["pronunciation_dict"])
	}
	if p["aigc_watermark"] != true {
		t.Fatalf("expected aigc_watermark on cn endpoint")
	}

	// Global endpoint omits aigc_watermark; timbre_weights clears voice_id.
	pg, err := buildPayload(driver.TTSRequest{
		Model: "speech-2.8-hd",
		Voice: "Chinese (Mandarin)_News_Anchor",
		Audio: media.Format{Format: "mp3", SampleRate: 32000, Channels: 1},
		Extra: map[string]any{
			"aigc_watermark": true,
			"timbre_weights": `[{"voice_id":"Chinese (Mandarin)_News_Anchor","weight":100}]`,
		},
	}, false, false, true)
	if err != nil {
		t.Fatalf("buildPayload global failed: %v", err)
	}
	if _, exists := pg["aigc_watermark"]; exists {
		t.Fatalf("expected aigc_watermark omitted on global endpoint")
	}
	if pg["voice_setting"].(map[string]any)["voice_id"] != "" {
		t.Fatalf("expected empty voice_id when timbre_weights is set")
	}

	// Reject vol <= 0.
	_, err = buildPayload(driver.TTSRequest{
		Model: "speech-2.8-hd",
		Voice: "v",
		Audio: media.Format{Format: "mp3", SampleRate: 32000, Channels: 1},
		Extra: map[string]any{"volume": 0},
	}, false, false, false)
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for volume=0, got %v", err)
	}
}

func TestSynthesizeSSEStreaming(t *testing.T) {
	d := newTestDriver(t)
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/t2a_v2" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"base_resp\":{\"status_code\":0},\"data\":{\"status\":1,\"audio\":\""+hex.EncodeToString([]byte("chunk1-"))+"\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"base_resp\":{\"status_code\":0},\"data\":{\"status\":1,\"audio\":\""+hex.EncodeToString([]byte("chunk2"))+"\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"base_resp\":{\"status_code\":0},\"data\":{\"status\":2,\"audio\":\"\"},\"extra_info\":{\"audio_sample_rate\":32000,\"audio_channel\":1}}\n\n")
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "k"}}
	rc, meta, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "speech-2.8-hd",
		Voice: "Chinese (Mandarin)_News_Anchor",
		Input: "你好",
		Audio: media.Format{Format: "mp3", SampleRate: 32000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("Synthesize SSE failed: %v", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "chunk1-chunk2" {
		t.Fatalf("got audio %q, want %q", string(data), "chunk1-chunk2")
	}
	if meta.Format.SampleRate != 32000 {
		t.Fatalf("unexpected meta %#v", meta)
	}
	if gotBody["stream"] != true {
		t.Fatalf("expected stream=true, got %#v", gotBody["stream"])
	}
	opts := gotBody["stream_options"].(map[string]any)
	if opts["exclude_aggregated_audio"] != true {
		t.Fatalf("expected exclude_aggregated_audio=true, got %#v", opts)
	}
}

func TestOpenStreamBidiWS(t *testing.T) {
	d := newTestDriver(t)
	var gotPath string
	var gotEvents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"connected_success","base_resp":{"status_code":0}}`))
		_, rawStart, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var startMsg map[string]any
		_ = json.Unmarshal(rawStart, &startMsg)
		gotEvents = append(gotEvents, startMsg["event"].(string))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"task_started","base_resp":{"status_code":0}}`))

		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			ev, _ := m["event"].(string)
			gotEvents = append(gotEvents, ev)
			switch ev {
			case "task_continue":
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"sentence_start"}`))
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"task_continued","data":{"audio":"`+hex.EncodeToString([]byte("hi"))+`","subtitle":{"text":"你好","time_begin":0,"time_end":400}}}`))
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"sentence_end"}`))
			case "task_flush":
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"task_flushed"}`))
			case "task_finish":
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"task_finished"}`))
				return
			}
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "k"}}
	sess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		TTS: driver.TTSRequest{
			Model: "speech-2.8-turbo",
			Voice: "Chinese (Mandarin)_News_Anchor",
			Audio: media.Format{Format: "mp3", SampleRate: 32000, Channels: 1},
			Extra: map[string]any{"session_id": "sess-1"},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream duplex failed: %v", err)
	}
	defer sess.Close()
	if gotPath != "/ws/v1/t2a_v2_bidi" {
		t.Fatalf("expected bidi path, got %s", gotPath)
	}
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "你好"}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "flush"}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "finish"}); err != nil {
		t.Fatal(err)
	}

	var gotAudio []byte
	var gotAlign string
	for {
		ev, err := sess.Recv(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type == "audio" {
			gotAudio = append(gotAudio, ev.Audio...)
		} else if ev.Type == "alignment" {
			gotAlign = ev.Text
		} else if ev.Type == "done" {
			break
		}
	}
	if string(gotAudio) != "hi" || gotAlign != "你好" {
		t.Fatalf("got audio=%q align=%q", string(gotAudio), gotAlign)
	}
	if strings.Join(gotEvents, ",") != "task_start,task_continue,task_flush,task_finish" {
		t.Fatalf("unexpected events sent: %v", gotEvents)
	}
}

func TestTranscribeASR10AndListVoices(t *testing.T) {
	d := newTestDriver(t)
	var gotLangHeader, gotRespFmt, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/speech_to_text":
			gotLangHeader = r.Header.Get("language")
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v", err)
			}
			gotModel = r.FormValue("model")
			gotRespFmt = r.FormValue("response_format")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"你好世界","duration":2.5,"trace_id":"t-1","n_speakers":1,"segments":[{"start":0.0,"end":2.5,"text":"你好世界","speaker":0}]}`)
		case "/v1/get_voice":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"base_resp":{"status_code":0},"system_voice":[{"voice_id":"Cantonese_GentleLady","voice_name":"温柔女声"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "k"}}
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:      "asr-1.0",
		Reader:     bytes.NewReader([]byte("RIFFmockwav")),
		Filename:   "sample.wav",
		Language:   "zh",
		Diarize:    true,
		Timestamps: "segment",
	})
	if err != nil {
		t.Fatalf("Transcribe failed: %v", err)
	}
	if gotLangHeader != "zh" || gotModel != "asr-1.0" || gotRespFmt != "verbose_json" {
		t.Fatalf("unexpected request lang=%q model=%q fmt=%q", gotLangHeader, gotModel, gotRespFmt)
	}
	if tr.Text != "你好世界" || tr.DurationMS != 2500 || len(tr.Segments) != 1 || tr.Segments[0].Speaker != "0" {
		t.Fatalf("unexpected transcript: %#v", tr)
	}

	// ASR ListVoices must return nil, TTS preserves Cantonese ParamOverrides.
	asrVoices, err := d.ListVoices(context.Background(), cfg, "asr-1.0")
	if err != nil || len(asrVoices) != 0 {
		t.Fatalf("expected empty voices for asr-1.0, got %v err=%v", asrVoices, err)
	}
	ttsVoices, err := d.ListVoices(context.Background(), cfg, "speech-2.8-hd")
	if err != nil || len(ttsVoices) != 1 || ttsVoices[0].ParamOverrides == nil {
		t.Fatalf("expected merged ParamOverrides for Cantonese_GentleLady, got %#v err=%v", ttsVoices, err)
	}
	// HealthCheck rejects missing key.
	if err := d.HealthCheck(context.Background(), driver.ResolvedConfig{BaseURL: srv.URL}); !errors.Is(err, driver.ErrBadConfig) {
		t.Fatalf("expected ErrBadConfig for missing api_key, got %v", err)
	}
}

func TestMiniMaxLanguageBoostAndWSFloatSubtitleOmittedEvent(t *testing.T) {
	if got := mapLanguageBoost("th"); got != "Thai" {
		t.Fatalf("mapLanguageBoost(th) = %q, want Thai", got)
	}
	if got := mapLanguageBoost("vi"); got != "Vietnamese" {
		t.Fatalf("mapLanguageBoost(vi) = %q, want Vietnamese", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"connected_success"}`))
		_, _, _ = conn.Read(ctx) // task_start
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"task_started"}`))
		_, _, _ = conn.Read(ctx) // task_continue
		// Official ReceiveTaskContinued frame omitting "event" with decimal subtitle timestamps.
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"data":{"audio":"`+hex.EncodeToString([]byte("abc"))+`","subtitle":{"text":"测试","time_begin":12.4,"time_end":45.6}},"is_final":false}`))
		_, _, _ = conn.Read(ctx) // task_finish
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"event":"task_finished"}`))
	}))
	defer srv.Close()

	d := newTestDriver(t)
	sess, err := d.OpenStream(context.Background(), driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "k"}}, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		Model:     "speech-2.8-hd",
		TTS:       driver.TTSRequest{Model: "speech-2.8-hd", Voice: "male-qn-qingse", Audio: media.Format{Format: "mp3", SampleRate: 32000, Channels: 1}},
	})
	if err != nil {
		t.Fatalf("OpenStream failed: %v", err)
	}
	defer sess.Close()
	_ = sess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "测试"})
	_ = sess.Send(context.Background(), driver.StreamInput{Type: "finish"})

	ev1, err := sess.Recv(context.Background())
	if err != nil || ev1.Type != "audio" || string(ev1.Audio) != "abc" {
		t.Fatalf("expected audio abc, got %+v err=%v", ev1, err)
	}
	ev2, err := sess.Recv(context.Background())
	if err != nil || ev2.Type != "alignment" || ev2.Text != "测试" || ev2.StartMS != 12 || ev2.EndMS != 46 {
		t.Fatalf("expected rounded alignment 12..46, got %+v err=%v", ev2, err)
	}
	ev3, err := sess.Recv(context.Background())
	if err != nil || ev3.Type != "done" {
		t.Fatalf("expected done, got %+v err=%v", ev3, err)
	}
}
