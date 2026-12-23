package huawei

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
	return Driver{
		Transport: tr,
		Tokens:    upstream.NewTokenManager(),
		Catalog:   cat,
	}
}

func TestManifestIAMNoHardcodedDefaultAndRiyadhGuard(t *testing.T) {
	d := newTestDriver(t)
	m := d.Manifest()
	for _, f := range m.ConfigSchema {
		if f.Key == "iam_endpoint" && f.Default != "" {
			t.Fatalf("iam_endpoint must not hardcode Beijing default, got %q", f.Default)
		}
	}
	hasRiyadh := false
	for _, r := range m.Regions {
		if r.ID == "me-east-1" {
			hasRiyadh = true
		}
	}
	if !hasRiyadh {
		t.Fatalf("expected me-east-1 region in Huawei manifest")
	}

	// Riyadh without static token or iam_endpoint fails cleanly with ErrBadConfig.
	_, err := d.token(context.Background(), driver.ResolvedConfig{
		Region: "me-east-1",
		Values: map[string]any{"project_id": "p1", "iam_domain": "d", "iam_username": "u", "iam_password": "pw"},
	})
	if !errors.Is(err, driver.ErrBadConfig) {
		t.Fatalf("expected ErrBadConfig for me-east-1 without iam_endpoint, got %v", err)
	}
}

func TestSynthesizeAndTranscribeHTTP(t *testing.T) {
	d := newTestDriver(t)
	var gotTTSBody, gotASRBody map[string]any
	var gotEPHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEPHeader = r.Header.Get("Enterprise-Project-Id")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/proj-1/tts":
			gotTTSBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotTTSBody)
			b64 := base64.StdEncoding.EncodeToString([]byte("hw-wav"))
			_, _ = io.WriteString(w, `{"trace_id":"t-tts","result":{"data":"`+b64+`"}}`)
		case "/v1/proj-1/asr/short-audio":
			gotASRBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotASRBody)
			_, _ = io.WriteString(w, `{"trace_id":"t-asr","result":{"text":"华为识别","score":0.95,"word_info":[{"word":"华为","start_time":0,"end_time":400},{"word":"识别","start_time":400,"end_time":900}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values: map[string]any{
			"project_id":            "proj-1",
			"auth_token":            "tok-static",
			"enterprise_project_id": "ep-99",
		},
	}

	// 1) HTTP TTS rejects mulaw, accepts wav and strips WS-only subtitle.
	_, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "sis-tts",
		Voice: "chinese_xiaoyan_common",
		Input: "你好",
		Audio: media.Format{Format: "mulaw", SampleRate: 8000, Channels: 1},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for mulaw on HTTP TTS, got %v", err)
	}

	spd := 2.0
	rc, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "sis-tts",
		Voice: "",
		Input: "你好",
		Audio: media.Format{Format: "wav", SampleRate: 16000, Channels: 1},
		Speed: &spd,
		Extra: map[string]any{"subtitle": "word_level", "volume": 60},
	})
	if err != nil {
		t.Fatalf("Synthesize HTTP failed: %v", err)
	}
	raw, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(raw) != "hw-wav" || gotEPHeader != "ep-99" {
		t.Fatalf("unexpected audio=%q ep=%q", string(raw), gotEPHeader)
	}
	ttsCfg := gotTTSBody["config"].(map[string]any)
	if _, hasProp := ttsCfg["property"]; hasProp {
		t.Fatalf("empty voice must omit config.property")
	}
	if _, hasSub := ttsCfg["subtitle"]; hasSub {
		t.Fatalf("HTTP TTS must strip WS-only subtitle")
	}
	if ttsCfg["speed"] != float64(500) || ttsCfg["sample_rate"] != "16000" {
		t.Fatalf("unexpected TTS config: %#v", ttsCfg)
	}

	// 2) HTTP Short-Audio ASR maps pcm -> pcm16k16bit and decodes word_info.
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:      "chinese_16k_general",
		Reader:     bytes.NewReader([]byte("pcmraw")),
		AudioInfo:  media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
		Timestamps: "word",
		Extra:      map[string]any{"interim_results": "yes", "add_punc": "yes"},
	})
	if err != nil {
		t.Fatalf("Transcribe failed: %v", err)
	}
	asrCfg := gotASRBody["config"].(map[string]any)
	if asrCfg["audio_format"] != "pcm16k16bit" || asrCfg["need_word_info"] != "yes" {
		t.Fatalf("unexpected ASR config: %#v", asrCfg)
	}
	if _, hasWS := asrCfg["interim_results"]; hasWS {
		t.Fatalf("HTTP ASR must strip WS-only interim_results")
	}
	if tr.Text != "华为识别" || len(tr.Words) != 2 || tr.Words[1].EndMS != 900 || tr.Extra["trace_id"] != "t-asr" {
		t.Fatalf("unexpected transcript: %#v", tr)
	}
}

func TestOpenStreamRTTSAndRASR(t *testing.T) {
	d := newTestDriver(t)
	var gotRTTSStart, gotRASRStart map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		switch r.URL.Path {
		case "/v1/proj-1/rtts":
			_, raw, _ := conn.Read(ctx)
			_ = json.Unmarshal(raw, &gotRTTSStart)
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"START"}`))
			_ = conn.Write(ctx, websocket.MessageBinary, []byte("ulaw-bytes"))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"RESULT","result":[{"word":"你好","start_time":0,"end_time":300}]}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"END"}`))
		case "/v1/proj-1/rasr/continue-stream":
			_, raw, _ := conn.Read(ctx)
			_ = json.Unmarshal(raw, &gotRASRStart)
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"START"}`))
			for {
				k, b, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if k == websocket.MessageBinary {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"RESULT","segments":[{"index":0,"start_time":0,"end_time":200,"is_final":false,"result":{"text":"华"}}]}`))
				} else if bytes.Contains(b, []byte(`"END"`)) {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"RESULT","segments":[{"index":0,"start_time":0,"end_time":500,"is_final":true,"result":{"text":"华为云"}}]}`))
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"END"}`))
					return
				}
			}
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"project_id": "proj-1", "auth_token": "tok"},
	}

	// RTTS: maps mulaw -> ulaw, receives audio + alignment + done.
	rtts, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		TTS: driver.TTSRequest{
			Model: "sis-tts",
			Voice: "chinese_huaxiaomei_common",
			Audio: media.Format{Format: "mulaw", SampleRate: 8000, Channels: 1},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream RTTS failed: %v", err)
	}
	defer rtts.Close()
	_ = rtts.Send(context.Background(), driver.StreamInput{Type: "text", Text: "你好"})
	evAudio, err := rtts.Recv(context.Background())
	if err != nil || evAudio.Type != "audio" || string(evAudio.Audio) != "ulaw-bytes" {
		t.Fatalf("expected ulaw-bytes, got %#v err=%v", evAudio, err)
	}
	evAlign, err := rtts.Recv(context.Background())
	if err != nil || evAlign.Type != "alignment" || evAlign.Text != "你好" {
		t.Fatalf("expected alignment, got %#v err=%v", evAlign, err)
	}
	evDone, err := rtts.Recv(context.Background())
	if err != nil || evDone.Type != "done" {
		t.Fatalf("expected done, got %#v err=%v", evDone, err)
	}
	if gotRTTSStart["config"].(map[string]any)["audio_format"] != "ulaw" {
		t.Fatalf("expected mulaw mapped to ulaw in RTTS START, got %#v", gotRTTSStart)
	}

	// RASR: maps mulaw@8k -> ulaw8k8bit, receives partial + final + done.
	rasr, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "chinese_8k_general",
		Audio:     media.Format{Format: "mulaw", SampleRate: 8000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream RASR failed: %v", err)
	}
	defer rasr.Close()
	_ = rasr.Send(context.Background(), driver.StreamInput{Type: "audio", Audio: make([]byte, 320)})
	_ = rasr.Send(context.Background(), driver.StreamInput{Type: "finish"})
	pEv, err := rasr.Recv(context.Background())
	if err != nil || pEv.Type != "partial" || pEv.Text != "华" {
		t.Fatalf("expected partial, got %#v err=%v", pEv, err)
	}
	fEv, err := rasr.Recv(context.Background())
	if err != nil || fEv.Type != "final" || fEv.Text != "华为云" || fEv.EndMS != 500 {
		t.Fatalf("expected final, got %#v err=%v", fEv, err)
	}
	dEv, err := rasr.Recv(context.Background())
	if err != nil || dEv.Type != "done" {
		t.Fatalf("expected done, got %#v err=%v", dEv, err)
	}
	if gotRASRStart["config"].(map[string]any)["audio_format"] != "ulaw8k8bit" {
		t.Fatalf("expected ulaw8k8bit in RASR START, got %#v", gotRASRStart)
	}

	// Verify RTTS Recv called concurrently BEFORE Send("text") receives audio without returning early done.
	rtts2, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		TTS: driver.TTSRequest{
			Model: "sis-tts",
			Voice: "chinese_huaxiaomei_common",
			Audio: media.Format{Format: "mulaw", SampleRate: 8000, Channels: 1},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream RTTS2 failed: %v", err)
	}
	defer rtts2.Close()
	ch := make(chan []byte, 1)
	go func() {
		var buf []byte
		for {
			ev, err := rtts2.Recv(context.Background())
			if err != nil || ev.Type == "done" {
				break
			}
			if ev.Type == "audio" {
				buf = append(buf, ev.Audio...)
			}
		}
		ch <- buf
	}()
	if err := rtts2.Send(context.Background(), driver.StreamInput{Type: "text", Text: "并发测试"}); err != nil {
		t.Fatalf("Send text failed: %v", err)
	}
	if audio := <-ch; string(audio) != "ulaw-bytes" {
		t.Fatalf("RTTS Recv raced before Send: got %q, want ulaw-bytes", string(audio))
	}
}

func TestHuaweiRTTSSubtitleTextFieldAndRASRWordInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		switch r.URL.Path {
		case "/v1/proj-1/rtts":
			_, _, _ = conn.Read(ctx) // START
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"START"}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"RESULT","result":[{"text":"你好","word_index":0,"start_time":0,"end_time":300,"phonemes":[{"phoneme":"n"}]}]}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"END"}`))
		case "/v1/proj-1/rasr/continue-stream":
			_, _, _ = conn.Read(ctx) // START
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"START"}`))
			_, _, _ = conn.Read(ctx) // END
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"RESULT","segments":[{"index":0,"start_time":0,"end_time":500,"is_final":true,"result":{"text":"华为","word_info":[{"word":"华为","start_time":0,"end_time":500}]}}]}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"resp_type":"END"}`))
		}
	}))
	defer srv.Close()

	d := newTestDriver(t)
	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"auth_token": "tok", "project_id": "proj-1"}}

	rtts, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		Model:     "sis-tts",
		TTS:       driver.TTSRequest{Model: "sis-tts", Voice: "chinese_huaxiaomei_common", Audio: media.Format{Format: "pcm", SampleRate: 8000, Channels: 1}},
	})
	if err != nil {
		t.Fatalf("OpenStream RTTS failed: %v", err)
	}
	defer rtts.Close()
	if err := rtts.Send(context.Background(), driver.StreamInput{Type: "text", Text: "你好"}); err != nil {
		t.Fatal(err)
	}
	ev, err := rtts.Recv(context.Background())
	if err != nil || ev.Type != "alignment" || ev.Text != "你好" || ev.Extra["phonemes"] == nil {
		t.Fatalf("expected RTTS alignment text=你好 with phonemes, got %+v err=%v", ev, err)
	}

	rasr, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "chinese_16k_general",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
		Extra:     map[string]any{"need_word_info": "yes"},
	})
	if err != nil {
		t.Fatalf("OpenStream RASR failed: %v", err)
	}
	defer rasr.Close()
	_ = rasr.Send(context.Background(), driver.StreamInput{Type: "finish"})
	ev2, err := rasr.Recv(context.Background())
	if err != nil || ev2.Type != "final" || ev2.Text != "华为" || ev2.Extra["word_info"] == nil {
		t.Fatalf("expected RASR final with word_info, got %+v err=%v", ev2, err)
	}
}
