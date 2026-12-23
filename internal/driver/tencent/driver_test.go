package tencent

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

func TestMapSpeedAnchors(t *testing.T) {
	cases := [][2]float64{
		{0.6, -2.0},
		{0.8, -1.0},
		{0.9, -0.5},
		{1.0, 0.0},
		{1.2, 1.0},
		{1.5, 2.0},
		{2.5, 6.0},
	}
	for _, tc := range cases {
		if got := mapSpeed(tc[0]); got != tc[1] {
			t.Fatalf("mapSpeed(%v) = %v, want %v", tc[0], got, tc[1])
		}
	}
}

func TestSynthesizeTextToVoiceAndErrorClassification(t *testing.T) {
	d := newTestDriver(t)
	var gotAction, gotVersion string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAction = r.Header.Get("X-TC-Action")
		gotVersion = r.Header.Get("X-TC-Version")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		if gotBody["Text"] == "bad-auth" {
			_, _ = io.WriteString(w, `{"Response":{"Error":{"Code":"AuthFailure.SecretIdNotFound","Message":"bad key"},"RequestId":"req-err"}}`)
			return
		}
		audioB64 := base64.StdEncoding.EncodeToString([]byte("RIFFwavdata"))
		_, _ = io.WriteString(w, `{"Response":{"Audio":"`+audioB64+`","SessionId":"s1","RequestId":"req-1"}}`)
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"secret_id": "AKID", "secret_key": "SECRET"},
	}
	spd := 1.2
	rc, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "TextToVoice",
		Voice: "601008",
		Input: "你好",
		Audio: media.Format{Format: "wav", SampleRate: 16000, Channels: 1},
		Speed: &spd,
		Extra: map[string]any{"emotion_category": "happy", "emotion_intensity": 120},
	})
	if err != nil {
		t.Fatalf("Synthesize TextToVoice failed: %v", err)
	}
	defer rc.Close()
	raw, _ := io.ReadAll(rc)
	if string(raw) != "RIFFwavdata" {
		t.Fatalf("got %q, want RIFFwavdata", string(raw))
	}
	if gotAction != "TextToVoice" || gotVersion != "2019-08-23" {
		t.Fatalf("unexpected headers action=%q version=%q", gotAction, gotVersion)
	}
	if gotBody["VoiceType"] != float64(601008) || gotBody["Speed"] != float64(1) || gotBody["EmotionCategory"] != "happy" || gotBody["SessionId"] == "" {
		t.Fatalf("unexpected body: %#v", gotBody)
	}

	// Verify AuthFailure maps to HTTP 401.
	_, _, err = d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "TextToVoice",
		Voice: "601008",
		Input: "bad-auth",
		Audio: media.Format{Format: "wav", SampleRate: 16000, Channels: 1},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnauthorized {
		t.Fatalf("expected 401 for AuthFailure, got %v", err)
	}
}

func TestTranscribeSentenceAndFlash(t *testing.T) {
	d := newTestDriver(t)
	var gotSentBody map[string]any
	var gotFlashPath, gotFlashAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/asr/flash/v1/") {
			gotFlashPath = r.URL.Path
			gotFlashAuth = r.Header.Get("Authorization")
			_, _ = io.WriteString(w, `{"code":0,"audio_duration":1500,"flash_result":[{"text":"hello flash","sentence_list":[{"text":"hello flash","start_time":0,"end_time":1500,"speaker_id":1}]}]}`)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotSentBody)
		_, _ = io.WriteString(w, `{"Response":{"Result":"你好腾讯","AudioDuration":1200,"WordList":[{"Word":"你好","OffsetStartMs":0,"OffsetEndMs":500}],"RequestId":"r1"}}`)
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"secret_id": "AKID", "secret_key": "SECRET", "app_id": "1250000001"},
	}

	// 1) SentenceRecognition drops SubServiceType and maps snake_case extra + WordList.
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:      "16k_zh",
		Reader:     bytes.NewReader([]byte("pcmdata")),
		AudioInfo:  media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
		Timestamps: "word",
		Extra:      map[string]any{"hotword_id": "hw-1"},
	})
	if err != nil {
		t.Fatalf("SentenceRecognition failed: %v", err)
	}
	if _, hasSub := gotSentBody["SubServiceType"]; hasSub {
		t.Fatalf("obsolete SubServiceType must not be sent")
	}
	if gotSentBody["HotwordId"] != "hw-1" || gotSentBody["WordInfo"] != float64(2) {
		t.Fatalf("unexpected SentenceRecognition body: %#v", gotSentBody)
	}
	if tr.Text != "你好腾讯" || tr.DurationMS != 1200 || len(tr.Words) != 1 || tr.Words[0].Word != "你好" {
		t.Fatalf("unexpected transcript: %#v", tr)
	}

	// 2) Flash ASR (16k_multi_lang).
	tr2, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:     "16k_multi_lang",
		Reader:    bytes.NewReader([]byte("wavdata")),
		AudioInfo: media.Info{Format: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}},
		Diarize:   true,
	})
	if err != nil {
		t.Fatalf("Flash ASR failed: %v", err)
	}
	if gotFlashPath != "/asr/flash/v1/1250000001" || gotFlashAuth == "" {
		t.Fatalf("unexpected flash path=%q auth=%q", gotFlashPath, gotFlashAuth)
	}
	if tr2.Text != "hello flash" || len(tr2.Segments) != 1 || tr2.Segments[0].Speaker != "1" {
		t.Fatalf("unexpected flash transcript: %#v", tr2)
	}
}

func TestOpenStreamTTSDuplexAndRealtimeASR(t *testing.T) {
	d := newTestDriver(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		if r.URL.Path == "/stream_wsv2" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"ready":1}`))
			for {
				_, raw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var m map[string]string
				_ = json.Unmarshal(raw, &m)
				switch m["action"] {
				case "ACTION_SYNTHESIS":
					_ = conn.Write(ctx, websocket.MessageBinary, []byte("pcm1"))
				case "ACTION_COMPLETE":
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"final":1}`))
					return
				}
			}
		}
		if r.URL.Path == "/asr/v2/1250000001" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"message":"success"}`))
			for {
				k, raw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if k == websocket.MessageBinary {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"result":{"slice_type":1,"index":0,"start_time":0,"end_time":300,"voice_text_str":"你"}}`))
				} else if strings.Contains(string(raw), `"end"`) {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"result":{"slice_type":2,"index":0,"start_time":0,"end_time":600,"voice_text_str":"你好"}}`))
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"final":1}`))
					return
				}
			}
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"secret_id": "AKID", "secret_key": "SECRET", "app_id": "1250000001"},
	}

	// Duplex TTS WS
	ttsSess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		TTS: driver.TTSRequest{
			Model: "TextToStreamAudioWSv2",
			Voice: "501000",
			Audio: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream TTS failed: %v", err)
	}
	defer ttsSess.Close()
	_ = ttsSess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "测试"})
	_ = ttsSess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	ev, err := ttsSess.Recv(context.Background())
	if err != nil || ev.Type != "audio" || string(ev.Audio) != "pcm1" {
		t.Fatalf("expected pcm1 audio event, got %#v err=%v", ev, err)
	}
	evDone, err := ttsSess.Recv(context.Background())
	if err != nil || evDone.Type != "done" {
		t.Fatalf("expected done event, got %#v err=%v", evDone, err)
	}

	// Realtime ASR WS
	asrSess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "16k_zh_en",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream ASR failed: %v", err)
	}
	defer asrSess.Close()
	_ = asrSess.Send(context.Background(), driver.StreamInput{Type: "audio", Audio: make([]byte, 320)})
	_ = asrSess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	ev1, err := asrSess.Recv(context.Background())
	if err != nil || ev1.Type != "partial" || ev1.Text != "你" {
		t.Fatalf("expected partial event, got %#v err=%v", ev1, err)
	}
	ev2, err := asrSess.Recv(context.Background())
	if err != nil || ev2.Type != "final" || ev2.Text != "你好" {
		t.Fatalf("expected final event, got %#v err=%v", ev2, err)
	}
	ev3, err := asrSess.Recv(context.Background())
	if err != nil || ev3.Type != "done" {
		t.Fatalf("expected done event, got %#v err=%v", ev3, err)
	}
}

func TestTencentWSRecvBeforeSendAndFinalFrameText(t *testing.T) {
	d := newTestDriver(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		if r.URL.Path == "/stream_ws" {
			_ = conn.Write(ctx, websocket.MessageBinary, []byte("single-pcm"))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"final":1}`))
			return
		}
		if r.URL.Path == "/asr/v2/1250000001" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"message":"ok"}`))
			_, _, _ = conn.Read(ctx)
			// Final sentence arrives in the SAME frame as final:1.
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"code":0,"final":1,"result":{"slice_type":2,"index":0,"start_time":0,"end_time":400,"voice_text_str":"末句不能丢"}}`))
		}
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"secret_id": "AKID", "secret_key": "SECRET", "app_id": "1250000001"},
	}

	// Start Recv goroutine BEFORE Send("text") on lazy-dial TextToStreamAudioWS.
	sess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		TTS: driver.TTSRequest{
			Model: "TextToStreamAudioWS",
			Voice: "501000",
			Audio: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream TextToStreamAudioWS failed: %v", err)
	}
	defer sess.Close()
	gotAudio := make(chan []byte, 1)
	go func() {
		var buf []byte
		for {
			ev, err := sess.Recv(context.Background())
			if err != nil || ev.Type == "done" {
				break
			}
			if ev.Type == "audio" {
				buf = append(buf, ev.Audio...)
			}
		}
		gotAudio <- buf
	}()
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "并发测试"}); err != nil {
		t.Fatalf("Send text failed: %v", err)
	}
	if audio := <-gotAudio; string(audio) != "single-pcm" {
		t.Fatalf("Recv raced before Send: got %q, want single-pcm", string(audio))
	}

	// Verify ASR final:1 frame with result does NOT drop text.
	asr, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "16k_zh_en",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream ASR failed: %v", err)
	}
	defer asr.Close()
	_ = asr.Send(context.Background(), driver.StreamInput{Type: "finish"})
	ev1, err := asr.Recv(context.Background())
	if err != nil || ev1.Type != "final" || ev1.Text != "末句不能丢" {
		t.Fatalf("expected final text before done, got %#v err=%v", ev1, err)
	}
	ev2, err := asr.Recv(context.Background())
	if err != nil || ev2.Type != "done" {
		t.Fatalf("expected done after final text, got %#v err=%v", ev2, err)
	}
}

func TestTencentSentenceWordTimesAndSpeakerV2(t *testing.T) {
	d := newTestDriver(t)
	var gotResultMod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/asr/v2") {
			gotResultMod = r.URL.Query().Get("result_mod")
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"code":0,"speaker_context_id":"ctx-1"}`))
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"code":0,"sentences":{"sentence_list":[{"speaker_id":0,"sentence":"第一句","sentence_type":1,"sentence_id":1,"start_time":100,"end_time":400},{"speaker_id":2,"sentence":"第二句","sentence_type":1,"sentence_id":2,"start_time":500,"end_time":900}]}}`))
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"code":0,"final":1}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"Response":{"RequestId":"req-1","Result":"腾讯云","WordList":[{"Word":"腾讯云","StartTime":120,"EndTime":810}]}}`)
	}))
	defer srv.Close()

	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"secret_id": "sid", "secret_key": "skey", "app_id": "123"}}
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:      "16k_zh",
		Timestamps: "word",
		Reader:     strings.NewReader("audio"),
		AudioInfo:  media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
	})
	if err != nil || len(tr.Words) != 1 || tr.Words[0].StartMS != 120 || tr.Words[0].EndMS != 810 {
		t.Fatalf("expected WordList 120..810 ms, got %+v err=%v", tr.Words, err)
	}

	sess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "16k_zh_en_speaker_2.0",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream speaker 2.0 failed: %v", err)
	}
	defer sess.Close()
	if gotResultMod != "1" {
		t.Fatalf("expected result_mod=1 for speaker 2.0, got %q", gotResultMod)
	}
	ev1, err := sess.Recv(context.Background())
	if err != nil || ev1.Type != "final" || ev1.Speaker != "0" || ev1.Text != "第一句" {
		t.Fatalf("unexpected ev1: %+v err=%v", ev1, err)
	}
	ev2, err := sess.Recv(context.Background())
	if err != nil || ev2.Type != "final" || ev2.Speaker != "2" || ev2.Text != "第二句" {
		t.Fatalf("unexpected ev2: %+v err=%v", ev2, err)
	}
	ev3, err := sess.Recv(context.Background())
	if err != nil || ev3.Type != "done" {
		t.Fatalf("expected done, got %+v err=%v", ev3, err)
	}
}
