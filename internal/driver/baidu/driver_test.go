package baidu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func newTestDriver(t *testing.T, oauthURL string) Driver {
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
		OAuthURL:  oauthURL,
	}
}

func TestSynthesizeJSONAndFormText2Audio(t *testing.T) {
	var gotJSONBody map[string]any
	var gotForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/2.0/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"tok-123","expires_in":3600}`)
		case "/rest/2.0/speech/publiccloudspeech/v1/tts":
			_ = json.NewDecoder(r.Body).Decode(&gotJSONBody)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("mp3-json"))
		case "/text2audio":
			_ = r.ParseForm()
			gotForm = r.PostForm
			w.Header().Set("Content-Type", "audio/mp3")
			_, _ = w.Write([]byte("mp3-form"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d := newTestDriver(t, srv.URL+"/oauth/2.0/token")
	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values: map[string]any{
			"app_id":        "12345",
			"client_id":     "cid",
			"client_secret": "csec",
			"api_key":       "bce-bearer-key",
		},
	}

	// 1) baidu-tts JSON sync with real float speed + metadata object.
	spd := 1.25
	rc, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "baidu-tts",
		Voice: "4189",
		Input: "你好",
		Audio: media.Format{Format: "mp3", SampleRate: 16000, Channels: 1},
		Speed: &spd,
		Extra: map[string]any{
			"pitch":                       2.5,
			"volume":                      1.5,
			"emotion":                     "happy",
			"metadata_content_propagator": "svc",
			"metadata_propagate_id":       "p1",
		},
	})
	if err != nil {
		t.Fatalf("baidu-tts failed: %v", err)
	}
	raw, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(raw) != "mp3-json" {
		t.Fatalf("got %q", string(raw))
	}
	if gotJSONBody["speed"] != 1.25 || gotJSONBody["pitch"] != 2.5 || gotJSONBody["emotion"] != "happy" {
		t.Fatalf("unexpected JSON body: %#v", gotJSONBody)
	}
	meta, ok := gotJSONBody["metadata"].(map[string]any)
	if !ok || meta["ContentPropagator"] != "svc" || meta["PropagateID"] != "p1" {
		t.Fatalf("unexpected metadata: %#v", gotJSONBody["metadata"])
	}

	// Reject mp3 + 8000 on JSON sync.
	_, _, err = d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "baidu-tts",
		Voice: "4189",
		Input: "你好",
		Audio: media.Format{Format: "mp3", SampleRate: 8000, Channels: 1},
	})
	var ue *driver.UpstreamError
	if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for mp3@8000, got %v", err)
	}

	// 2) text2audio form sync: OAuth tok, per, spd/pit/vol, audio_ctrl (with native aigc object), text_ctrl.
	spdInt := 7.0
	rc2, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "text2audio",
		Voice: "4189",
		Input: "你好",
		Audio: media.Format{Format: "mp3", SampleRate: 16000, Channels: 1},
		Speed: &spdInt,
		Extra: map[string]any{
			"pitch":   6,
			"volume":  8,
			"emotion": "happy",
			"aigc":    map[string]any{"ContentPropagator": "svc-form", "PropagateID": "p2"},
		},
	})
	if err != nil {
		t.Fatalf("text2audio failed: %v", err)
	}
	raw2, _ := io.ReadAll(rc2)
	_ = rc2.Close()
	if string(raw2) != "mp3-form" {
		t.Fatalf("got %q", string(raw2))
	}
	if gotForm.Get("tok") != "tok-123" || gotForm.Get("per") != "4189" || gotForm.Get("spd") != "7" || gotForm.Get("aue") != "3" {
		t.Fatalf("unexpected form: %v", gotForm)
	}
	if gotForm.Get("text_ctrl") != `{"emo":"happy"}` {
		t.Fatalf("unexpected text_ctrl: %q", gotForm.Get("text_ctrl"))
	}
	var acParsed map[string]any
	if err := json.Unmarshal([]byte(gotForm.Get("audio_ctrl")), &acParsed); err != nil {
		t.Fatalf("invalid audio_ctrl: %v", err)
	}
	if aigc, ok := acParsed["AIGC"].(map[string]any); !ok || aigc["ContentPropagator"] != "svc-form" {
		t.Fatalf("expected AIGC object in audio_ctrl, got %#v", acParsed)
	}
}

func TestTranscribeProAPIRouting(t *testing.T) {
	var paths []string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/2.0/token" {
			_, _ = io.WriteString(w, `{"access_token":"tok-pro","expires_in":3600}`)
			return
		}
		paths = append(paths, r.URL.Path)
		lastBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastBody)
		_, _ = io.WriteString(w, `{"err_no":0,"err_msg":"success.","result":["百度识别结果"]}`)
	}))
	defer srv.Close()

	d := newTestDriver(t, srv.URL+"/oauth/2.0/token")
	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values: map[string]any{
			"app_id":        "12345",
			"client_id":     "cid",
			"client_secret": "csec",
			"api_key":       "bce-bearer-key",
		},
	}

	// 80001 MUST route to /pro_api and use OAuth token in body.
	tr, err := d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:     "80001",
		Reader:    bytes.NewReader([]byte("pcm")),
		AudioInfo: media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
		Extra:     map[string]any{"lm_id": 99},
	})
	if err != nil {
		t.Fatalf("Transcribe 80001 failed: %v", err)
	}
	if tr.Text != "百度识别结果" || paths[0] != "/pro_api" || lastBody["token"] != "tok-pro" || lastBody["lm_id"] != float64(99) {
		t.Fatalf("unexpected 80001 routing: paths=%v body=%#v", paths, lastBody)
	}

	// 1737 routes to /server_api and strips lm_id.
	_, err = d.Transcribe(context.Background(), cfg, driver.ASRRequest{
		Model:     "1737",
		Reader:    bytes.NewReader([]byte("pcm")),
		AudioInfo: media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
		Extra:     map[string]any{"lm_id": 99},
	})
	if err != nil {
		t.Fatalf("Transcribe 1737 failed: %v", err)
	}
	if paths[1] != "/server_api" {
		t.Fatalf("expected /server_api for 1737, got %s", paths[1])
	}
	if _, hasLM := lastBody["lm_id"]; hasLM {
		t.Fatalf("1737 must not include lm_id")
	}
}

func TestOpenStreamTTSAndQianfanASRWS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		switch r.URL.Path {
		case "/ws/2.0/speech/publiccloudspeech/v1/tts":
			_, _, _ = conn.Read(ctx) // system.start
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"system.started","code":0}`))
			for {
				_, raw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var m map[string]any
				_ = json.Unmarshal(raw, &m)
				if m["type"] == "text" {
					_ = conn.Write(ctx, websocket.MessageBinary, []byte("baidu-audio"))
				} else if m["type"] == "system.finish" {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"system.finished","code":0}`))
					return
				}
			}
		case "/ws/2.0/speech/publiccloudspeech/v1/asr":
			_, _, _ = conn.Read(ctx) // START
			for {
				k, raw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if k == websocket.MessageBinary {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"MID_TEXT","err_no":0,"result":"千帆"}`))
				} else if bytes.Contains(raw, []byte("FINISH")) {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"FIN_TEXT","err_no":0,"result":"千帆实时识别","start_time":0,"end_time":800}`))
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"FINISH","err_no":0}`))
					return
				}
			}
		}
	}))
	defer srv.Close()

	d := newTestDriver(t, "")
	cfg := driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "bce-bearer"},
	}

	// WS TTS
	ttsSess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		TTS: driver.TTSRequest{
			Model: "流式文本在线合成",
			Voice: "5003",
			Audio: media.Format{Format: "mp3", SampleRate: 16000, Channels: 1},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream TTS failed: %v", err)
	}
	defer ttsSess.Close()
	_ = ttsSess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "你好"})
	_ = ttsSess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	ev, err := ttsSess.Recv(context.Background())
	if err != nil || ev.Type != "audio" || string(ev.Audio) != "baidu-audio" {
		t.Fatalf("unexpected TTS WS event: %#v err=%v", ev, err)
	}
	evDone, err := ttsSess.Recv(context.Background())
	if err != nil || evDone.Type != "done" {
		t.Fatalf("expected done, got %#v err=%v", evDone, err)
	}

	// Qianfan Realtime ASR WS
	asrSess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "qianfan-asr-v1",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream ASR failed: %v", err)
	}
	defer asrSess.Close()
	_ = asrSess.Send(context.Background(), driver.StreamInput{Type: "audio", Audio: make([]byte, 320)})
	_ = asrSess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	ev1, err := asrSess.Recv(context.Background())
	if err != nil || ev1.Type != "partial" || ev1.Text != "千帆" {
		t.Fatalf("unexpected ASR partial: %#v err=%v", ev1, err)
	}
	ev2, err := asrSess.Recv(context.Background())
	if err != nil || ev2.Type != "final" || ev2.Text != "千帆实时识别" || ev2.EndMS != 800 {
		t.Fatalf("unexpected ASR final: %#v err=%v", ev2, err)
	}
	ev3, err := asrSess.Recv(context.Background())
	if err != nil || ev3.Type != "done" {
		t.Fatalf("expected done, got %#v err=%v", ev3, err)
	}
}

func TestBaiduJSONNumberAndURLErrorRedaction(t *testing.T) {
	if got, want := toIntVal(json.Number("8"), 5), 8; got != want {
		t.Fatalf("toIntVal(json.Number(8)) = %d, want %d", got, want)
	}
	if got, want := toIntVal(json.Number("99"), 0), 99; got != want {
		t.Fatalf("toIntVal(json.Number(99)) = %d, want %d", got, want)
	}
	redacted := driver.MapUpstreamErr(&url.Error{
		Op:  "Post",
		URL: "https://aip.baidubce.com/rest/2.0/speech/tts?access_token=SECRET_BAIDU_TOK_123",
		Err: errors.New("connection reset"),
	})
	if strings.Contains(redacted.Error(), "SECRET_BAIDU_TOK_123") {
		t.Fatalf("MapUpstreamErr leaked access_token in error: %s", redacted.Error())
	}
}

func TestBaiduText2AudioBearerAndRealtimeChunking(t *testing.T) {
	var gotAuth string
	var gotForm url.Values
	var rxFrameSizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/text2audio":
			gotAuth = r.Header.Get("Authorization")
			raw, _ := io.ReadAll(r.Body)
			gotForm, _ = url.ParseQuery(string(raw))
			w.Header().Set("Content-Type", "audio/mp3")
			_, _ = w.Write([]byte("MP3-BEARER"))
		case "/ws/2.0/speech/publiccloudspeech/v1/asr":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			ctx := r.Context()
			_, _, _ = conn.Read(ctx) // START
			for {
				k, raw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if k == websocket.MessageBinary {
					rxFrameSizes = append(rxFrameSizes, len(raw))
				} else if bytes.Contains(raw, []byte("FINISH")) {
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"FINISH","err_no":0}`))
					return
				}
			}
		}
	}))
	defer srv.Close()

	d := newTestDriver(t, "")
	cfg := driver.ResolvedConfig{BaseURL: srv.URL, Values: map[string]any{"api_key": "bce-key-only"}}

	// 1) text2audio works with Bearer-only config (no OAuth token).
	rc, _, err := d.Synthesize(context.Background(), cfg, driver.TTSRequest{
		Model: "text2audio",
		Voice: "4189",
		Input: "测试 Bearer",
		Audio: media.Format{Format: "mp3", SampleRate: 16000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("text2audio Bearer failed: %v", err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "MP3-BEARER" || gotAuth != "Bearer bce-key-only" || gotForm.Get("tok") != "" {
		t.Fatalf("unexpected text2audio Bearer result: body=%q auth=%q tok=%q", string(b), gotAuth, gotForm.Get("tok"))
	}

	// 2) Realtime ASR splits a 1-second (32000B @ 16kHz) client frame into <=6400B chunks.
	sess, err := d.OpenStream(context.Background(), cfg, driver.StreamStart{
		Operation: "asr",
		Mode:      "realtime",
		Model:     "qianfan-asr-v1",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("OpenStream qianfan failed: %v", err)
	}
	defer sess.Close()
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "audio", Audio: make([]byte, 32000)}); err != nil {
		t.Fatalf("Send oversized frame failed: %v", err)
	}
	_ = sess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	_, _ = sess.Recv(context.Background())

	total := 0
	for _, sz := range rxFrameSizes {
		if sz > 6400 || sz < 640 {
			t.Fatalf("chunk size %d out of 20..200ms range (640..6400B): %v", sz, rxFrameSizes)
		}
		total += sz
	}
	if total != 32000 || len(rxFrameSizes) < 5 {
		t.Fatalf("expected 32000B split across >=5 frames, got total=%d frames=%v", total, rxFrameSizes)
	}
}
