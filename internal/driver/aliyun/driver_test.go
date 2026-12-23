package aliyun

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func TestAliyunPitchContextAndAlignment(t *testing.T) {
	// Verify native pitch + volume pass-through to parameters
	p, err := buildRunTaskPayload(driver.StreamStart{
		Operation: "tts",
		Model:     "cosyvoice-v3-plus",
		TTS: driver.TTSRequest{
			Model: "cosyvoice-v3-plus",
			Voice: "longanyang",
			Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
			Extra: map[string]any{"pitch": 1.15, "volume": 65},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	params := p["parameters"].(map[string]any)
	if params["pitch"] != 1.15 || params["volume"] != 65 {
		t.Fatalf("expected pitch=1.15, volume=65; got %+v", params)
	}

	// Verify ASR context & nullable sentence_id + TTS alignment over WS
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var req struct {
			Header  header         `json:"header"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.Unmarshal(raw, &req)
		tid := req.Header.Task
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"task-started","task_id":"`+tid+`"}}`))
		if req.Payload["task"] == "asr" {
			_, _, _ = conn.Read(ctx) // audio or finish
			// Paraformer omits sentence_id & sends null end_time on partial
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"result-generated","task_id":"`+tid+`"},"payload":{"output":{"sentence":{"text":"你好","begin_time":100,"end_time":null,"sentence_begin":true,"sentence_end":false}}}}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"result-generated","task_id":"`+tid+`"},"payload":{"output":{"sentence":{"text":"你好世界","begin_time":100,"end_time":900,"sentence_begin":false,"sentence_end":true}}}}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"task-finished","task_id":"`+tid+`"}}`))
			return
		}
		_, _, _ = conn.Read(ctx) // continue-task
		_, _, _ = conn.Read(ctx) // finish-task
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"result-generated","task_id":"`+tid+`"},"payload":{"output":{"sentence":{"words":[{"text":"你","begin_time":0,"end_time":120}]}}}}`))
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("MP3DATA"))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"task-finished","task_id":"`+tid+`"}}`))
	}))
	defer srv.Close()

	tr := upstream.NewTransport()
	cat, _ := driver.NewCatalogStore("")
	drv := Driver{Transport: tr, Catalog: cat}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	// Test ASR nullable sentence_id & end_time
	sess, err := drv.OpenStream(context.Background(), driver.ResolvedConfig{
		BaseURL: wsURL,
		Values:  map[string]any{"api_key": "sk-test"},
	}, driver.StreamStart{
		Operation: "asr",
		Model:     "paraformer-realtime-v2",
		Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
		Extra:     map[string]any{"context": "专有名词"},
	})
	if err != nil {
		t.Fatalf("open asr: %v", err)
	}
	_ = sess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	var gotFinal bool
	for range 6 {
		ev, err := sess.Recv(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type == "final" && ev.Text == "你好世界" && ev.SegmentID == "1" {
			gotFinal = true
		}
		if ev.Type == "done" {
			break
		}
	}
	_ = sess.Close()
	if !gotFinal {
		t.Fatalf("expected final event with assigned SegmentID=1")
	}

	// Test TTS alignment event emitted from result-generated
	tsess, err := drv.OpenStream(context.Background(), driver.ResolvedConfig{
		BaseURL: wsURL,
		Values:  map[string]any{"api_key": "sk-test"},
	}, driver.StreamStart{
		Operation: "tts",
		Model:     "cosyvoice-v3-plus",
		TTS: driver.TTSRequest{
			Model: "cosyvoice-v3-plus",
			Voice: "longanyang",
			Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		},
	})
	if err != nil {
		t.Fatalf("open tts: %v", err)
	}
	_ = tsess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "你"})
	_ = tsess.Send(context.Background(), driver.StreamInput{Type: "finish"})
	var gotAlign, gotAudio bool
	for range 5 {
		ev, err := tsess.Recv(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type == "alignment" && ev.Text == "你" {
			gotAlign = true
		}
		if ev.Type == "audio" && string(ev.Audio) == "MP3DATA" {
			gotAudio = true
		}
		if ev.Type == "done" {
			break
		}
	}
	_ = tsess.Close()
	if !gotAlign || !gotAudio {
		t.Fatalf("expected alignment=%v audio=%v", gotAlign, gotAudio)
	}
}

func TestAliyunDedupTTSAlignmentSSMLGuardAndErrorStatus(t *testing.T) {
	if got := classifyDashScopeStatus("UNSUPPORTED_FORMAT"); got != 422 {
		t.Fatalf("classifyDashScopeStatus(UNSUPPORTED_FORMAT) = %d, want 422", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		_, raw, _ := conn.Read(ctx) // run-task
		var start frame
		_ = json.Unmarshal(raw, &start)
		tid := start.Header.Task
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"task-started","task_id":"`+tid+`"}}`))
		_, _, _ = conn.Read(ctx) // continue-task 1
		_, _, _ = conn.Read(ctx) // finish-task
		// Cumulative frames repeating earlier words + repeated character "哈" in same sentence.
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"result-generated","task_id":"`+tid+`"},"payload":{"output":{"sentence":{"index":0,"words":[{"text":"哈","begin_time":0,"end_time":100}]}}}}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"result-generated","task_id":"`+tid+`"},"payload":{"output":{"sentence":{"index":0,"words":[{"text":"哈","begin_time":0,"end_time":100},{"text":"哈","begin_time":100,"end_time":200}]}}}}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"result-generated","task_id":"`+tid+`"},"payload":{"output":{"sentence":{"index":0,"words":[{"text":"哈","begin_time":0,"end_time":100},{"text":"哈","begin_time":100,"end_time":200}]}}}}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"header":{"event":"task-finished","task_id":"`+tid+`"}}`))
	}))
	defer srv.Close()

	tr := upstream.NewTransport()
	cat, _ := driver.NewCatalogStore("")
	drv := Driver{Transport: tr, Catalog: cat}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	sess, err := drv.OpenStream(context.Background(), driver.ResolvedConfig{BaseURL: wsURL, Values: map[string]any{"api_key": "sk-test"}}, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		Model:     "cosyvoice-v3-flash",
		TTS:       driver.TTSRequest{Model: "cosyvoice-v3-flash", Voice: "longanyang", InputFormat: "ssml", Audio: media.Format{Format: "mp3", SampleRate: 22050, Channels: 1}},
	})
	if err != nil {
		t.Fatalf("OpenStream failed: %v", err)
	}
	defer sess.Close()
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "<speak>哈哈</speak>"}); err != nil {
		t.Fatalf("first SSML send failed: %v", err)
	}
	// Second SSML segment must be rejected before hitting upstream.
	if err := sess.Send(context.Background(), driver.StreamInput{Type: "text", Text: "<speak>二</speak>"}); err == nil {
		t.Fatal("expected error on second SSML segment")
	}
	_ = sess.Send(context.Background(), driver.StreamInput{Type: "finish"})

	var words []string
	for range 6 {
		ev, err := sess.Recv(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type == "alignment" {
			words = append(words, ev.Text)
		}
		if ev.Type == "done" {
			break
		}
	}
	if len(words) != 2 || words[0] != "哈" || words[1] != "哈" {
		t.Fatalf("expected exactly 2 deduplicated alignments [哈 哈], got %v", words)
	}
}
