package volcengine

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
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
	return Driver{Transport: upstream.NewTransport(), Catalog: cat}
}

func TestSeedASRRealtimeWSLifecycleVADAndManual(t *testing.T) {
	drv := newTestDriver(t)

	t.Run("server_vad_full_lifecycle", func(t *testing.T) {
		var gotAPIKey string
		var gotCreate map[string]any
		var gotAudioChunks [][]byte
		var gotClose bool

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != seedASRRealtimePath {
				http.Error(w, "wrong path: "+r.URL.Path, http.StatusNotFound)
				return
			}
			gotAPIKey = r.Header.Get("X-Api-Key")
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()

			// 1. Read session.create
			mt, raw, err := c.Read(r.Context())
			if err != nil || mt != websocket.MessageText {
				return
			}
			_ = json.Unmarshal(raw, &gotCreate)

			// 2. Reply session.created
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"session.created","event_id":"srv_1","session":{"id":"sess_1"}}`))

			// 3. Receive audio + close
			for {
				_, msg, err := c.Read(r.Context())
				if err != nil {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(msg, &ev)
				switch ev["type"] {
				case "input_audio_buffer.append":
					b, _ := base64.StdEncoding.DecodeString(ev["audio"].(string))
					gotAudioChunks = append(gotAudioChunks, b)
					if len(gotAudioChunks) == 1 {
						_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"input_audio_buffer.speech_started","item_id":"item_1","audio_start_ms":120}`))
						_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"conversation.item.input_audio_transcription.partial","item_id":"item_1","partial_transcript":"你好"}`))
						// Recoverable error should NOT terminate session
						_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"error","error":{"type":"invalid_request_error","code":"input_audio_buffer_commit_empty","message":"too short"}}`))
					}
				case "session.close":
					gotClose = true
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"input_audio_buffer.speech_stopped","item_id":"item_1","audio_end_ms":1800}`))
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"input_audio_buffer.committed","item_id":"item_1"}`))
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"conversation.item.done","item":{"id":"item_1"}}`))
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{
						"type":"conversation.item.input_audio_transcription.completed",
						"item_id":"item_1",
						"transcript":"你好世界。",
						"words":[{"text":"你好","start_ms":120,"end_ms":900},{"text":"世界","start_ms":900,"end_ms":1800}],
						"extension":{"segments":[{"start_ms":120,"end_ms":1800,"text":"你好世界。","speaker":"1"}],"emotion":"happy"},
						"usage":{"type":"duration","audio_duration_ms":2000}
					}`))
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"session.closed","event_id":"srv_end"}`))
					return
				}
			}
		}))
		defer srv.Close()

		sess, err := drv.OpenStream(t.Context(), driver.ResolvedConfig{
			BaseURL: srv.URL,
			Values:  map[string]any{"api_key": "rt-key-1"},
		}, driver.StreamStart{
			Operation: "asr",
			Mode:      "realtime",
			Model:     seedASRRealtime2Model,
			Audio:     media.Format{Format: "opus", SampleRate: 16000, Channels: 1},
			Extra: map[string]any{
				"type":                  "hijack",
				"delay":                 "medium",
				"silence_duration_ms":   900,
				"show_words_timestamps": true,
				"enable_speaker_info":   true,
				"keywords":              []string{"Dolphin"},
				"city_name":             "北京市",
			},
		})
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		defer sess.Close()

		if gotAPIKey != "rt-key-1" {
			t.Fatalf("X-Api-Key = %q, want rt-key-1", gotAPIKey)
		}
		if gotCreate["type"] != "session.create" {
			t.Fatalf("reserved type hijacked: %v", gotCreate["type"])
		}
		input := gotCreate["session"].(map[string]any)["audio"].(map[string]any)["input"].(map[string]any)
		if input["format"].(map[string]any)["type"] != "ogg" {
			t.Fatalf("opus format should map to ogg, got %+v", input["format"])
		}
		if input["transcription"].(map[string]any)["model"] != seedASRRealtime2Model {
			t.Fatalf("unexpected model: %+v", input["transcription"])
		}
		if input["turn_detection"].(map[string]any)["type"] != "server_vad" {
			t.Fatalf("unexpected turn_detection: %+v", input["turn_detection"])
		}

		if err := sess.Send(t.Context(), driver.StreamInput{Type: "audio", Audio: []byte{1, 2, 3, 4}}); err != nil {
			t.Fatalf("Send audio: %v", err)
		}
		if err := sess.Send(t.Context(), driver.StreamInput{Type: "finish"}); err != nil {
			t.Fatalf("Send finish: %v", err)
		}

		var types []string
		var finalEv driver.StreamEvent
		for {
			ev, err := sess.Recv(t.Context())
			if err != nil {
				t.Fatalf("Recv: %v", err)
			}
			types = append(types, ev.Type)
			if ev.Type == "final" {
				finalEv = ev
			}
			if ev.Type == "done" {
				break
			}
		}
		wantTypes := "vad_start,partial,vad_end,final,done"
		if strings.Join(types, ",") != wantTypes {
			t.Fatalf("events = %v, want %s", types, wantTypes)
		}
		if !gotClose || len(gotAudioChunks) != 1 || !bytes.Equal(gotAudioChunks[0], []byte{1, 2, 3, 4}) {
			t.Fatalf("audio/close mismatch: gotClose=%v chunks=%v", gotClose, gotAudioChunks)
		}
		if finalEv.Text != "你好世界。" || finalEv.Speaker != "1" || finalEv.StartMS != 120 || finalEv.EndMS != 1800 {
			t.Fatalf("unexpected final event: %+v", finalEv)
		}
		if finalEv.Extra["emotion"] != "happy" || finalEv.Extra["audio_duration_ms"] != int64(2000) {
			t.Fatalf("unexpected final extra: %+v", finalEv.Extra)
		}
	})

	t.Run("manual_mode_commit_and_conflicts", func(t *testing.T) {
		// Reject invalid manual + emotion combo before dialing
		_, err := drv.OpenStream(t.Context(), driver.ResolvedConfig{
			Values: map[string]any{"api_key": "rt-key"},
		}, driver.StreamStart{
			Operation: "asr",
			Mode:      "realtime",
			Model:     seedASRRealtime2Model,
			Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
			Extra:     map[string]any{"turn_detection_mode": "manual", "enable_emotion_detection": true},
		})
		var pe *driver.ParamError
		if !errors.As(err, &pe) {
			t.Fatalf("expected ParamError for manual+emotion, got %v", err)
		}

		// Reject delay=low + enable_speaker_info
		_, err = drv.OpenStream(t.Context(), driver.ResolvedConfig{
			Values: map[string]any{"api_key": "rt-key"},
		}, driver.StreamStart{
			Operation: "asr",
			Mode:      "realtime",
			Model:     seedASRRealtime2Model,
			Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
			Extra:     map[string]any{"delay": "low", "enable_speaker_info": true},
		})
		if !errors.As(err, &pe) {
			t.Fatalf("expected ParamError for low+speaker_info, got %v", err)
		}

		// Reject legacy access_token only (realtime requires api_key)
		_, err = drv.OpenStream(t.Context(), driver.ResolvedConfig{
			Values: map[string]any{"app_id": "app1", "access_token": "tok1"},
		}, driver.StreamStart{
			Operation: "asr",
			Mode:      "realtime",
			Model:     seedASRRealtime2Model,
			Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
		})
		if !errors.Is(err, driver.ErrBadConfig) {
			t.Fatalf("expected ErrBadConfig for access_token on realtime, got %v", err)
		}

		var sawNullTurn bool
		var sawCommit bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			_, raw, _ := c.Read(r.Context())
			var create map[string]any
			_ = json.Unmarshal(raw, &create)
			in := create["session"].(map[string]any)["audio"].(map[string]any)["input"].(map[string]any)
			if v, exists := in["turn_detection"]; exists && v == nil {
				sawNullTurn = true
			}
			_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"session.created","session":{"id":"s2"}}`))
			for {
				_, msg, err := c.Read(r.Context())
				if err != nil {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(msg, &ev)
				if ev["type"] == "input_audio_buffer.commit" {
					sawCommit = true
					_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"session.failed","error":{"type":"server_error","code":"server_overloaded","message":"busy"}}`))
					return
				}
			}
		}))
		defer srv.Close()

		sess, err := drv.OpenStream(t.Context(), driver.ResolvedConfig{
			BaseURL: srv.URL,
			Values:  map[string]any{"api_key": "rt-key"},
		}, driver.StreamStart{
			Operation: "asr",
			Mode:      "realtime",
			Model:     seedASRRealtime2Model,
			Audio:     media.Format{Format: "pcm", SampleRate: 16000, Channels: 1},
			Extra:     map[string]any{"turn_detection_mode": "manual"},
		})
		if err != nil {
			t.Fatalf("OpenStream manual: %v", err)
		}
		defer sess.Close()
		if err := sess.Send(t.Context(), driver.StreamInput{Type: "commit"}); err != nil {
			t.Fatalf("Send commit: %v", err)
		}
		_, err = sess.Recv(t.Context())
		var ue *driver.UpstreamError
		if !errors.As(err, &ue) || ue.Status != http.StatusServiceUnavailable || ue.Code != "server_overloaded" {
			t.Fatalf("expected 503 server_overloaded UpstreamError, got %v", err)
		}
		if !sawNullTurn || !sawCommit {
			t.Fatalf("expected turn_detection:null (%v) and commit (%v)", sawNullTurn, sawCommit)
		}
	})
}

func TestSeedASR2FlashHTTP(t *testing.T) {
	drv := newTestDriver(t)

	t.Run("success_and_legacy_access_token_headers", func(t *testing.T) {
		var gotHeaders http.Header
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != aucFlashPath {
				http.Error(w, "bad path", http.StatusNotFound)
				return
			}
			gotHeaders = r.Header.Clone()
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Api-Status-Code", "20000000")
			w.Header().Set("X-Api-Message", "OK")
			_, _ = w.Write([]byte(`{
				"audio_info":{"duration":2500},
				"result":{
					"text":"测试极速版。",
					"utterances":[{"text":"测试极速版。","start_time":100,"end_time":2400,"words":[{"text":"测试","start_time":100,"end_time":800}]}]
				}
			}`))
		}))
		defer srv.Close()

		tr, err := drv.Transcribe(t.Context(), driver.ResolvedConfig{
			BaseURL: srv.URL,
			// Include a TTS provider resource_id to prove it does NOT leak into ASR!
			Values: map[string]any{"app_id": "app123", "access_token": "tok456", "resource_id": "seed-tts-2.0"},
		}, driver.ASRRequest{
			Model:      seedASR2FlashModel,
			Reader:     bytes.NewReader([]byte("RIFFfakewav")),
			AudioInfo:  media.Info{Format: media.Format{Format: "wav", SampleRate: 16000, Channels: 1}},
			Language:   "zh-CN",
			Timestamps: "word",
			Extra: map[string]any{
				"model_name":             "hacked",
				"enable_ddc":             true,
				"boosting_table_id":      "bt-1",
				"sensitive_words_filter": map[string]any{"system_reserved_filter": true},
			},
		})
		if err != nil {
			t.Fatalf("Transcribe flash: %v", err)
		}
		// Legacy ASR headers must be X-Api-App-Key + X-Api-Access-Key (NOT X-Api-App-Id)
		if gotHeaders.Get("X-Api-App-Key") != "app123" || gotHeaders.Get("X-Api-Access-Key") != "tok456" || gotHeaders.Get("X-Api-App-Id") != "" {
			t.Fatalf("unexpected legacy ASR auth headers: %+v", gotHeaders)
		}
		if gotHeaders.Get("X-Api-Resource-Id") != defaultAUCFlashResource || gotHeaders.Get("X-Api-Sequence") != "-1" {
			t.Fatalf("unexpected resource/seq headers: resource=%q seq=%q", gotHeaders.Get("X-Api-Resource-Id"), gotHeaders.Get("X-Api-Sequence"))
		}
		reqObj := gotBody["request"].(map[string]any)
		if reqObj["model_name"] != "bigmodel" || reqObj["show_utterances"] != true || reqObj["enable_ddc"] != true {
			t.Fatalf("unexpected request body: %+v", reqObj)
		}
		if _, ok := reqObj["sensitive_words_filter"].(string); !ok {
			t.Fatalf("expected sensitive_words_filter serialized as JSON string, got %T", reqObj["sensitive_words_filter"])
		}
		if tr.Text != "测试极速版。" || tr.DurationMS != 2500 || len(tr.Segments) != 1 || len(tr.Words) != 1 {
			t.Fatalf("unexpected transcript: %+v", tr)
		}
	})

	t.Run("silent_audio_and_header_error_codes", func(t *testing.T) {
		code := "20000003"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Api-Status-Code", code)
			w.Header().Set("X-Api-Message", "status-"+code)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		tr, err := drv.Transcribe(t.Context(), driver.ResolvedConfig{
			BaseURL: srv.URL,
			Values:  map[string]any{"api_key": "k1"},
		}, driver.ASRRequest{
			Model:     seedASR2FlashModel,
			Reader:    bytes.NewReader([]byte("silent")),
			AudioInfo: media.Info{Format: media.Format{Format: "wav"}, Duration: 1200 * time.Millisecond},
		})
		if err != nil || tr.Text != "" || tr.DurationMS != 1200 {
			t.Fatalf("silent audio should return empty transcript without error: tr=%+v err=%v", tr, err)
		}

		code = "45000151"
		_, err = drv.Transcribe(t.Context(), driver.ResolvedConfig{
			BaseURL: srv.URL,
			Values:  map[string]any{"api_key": "k1"},
		}, driver.ASRRequest{
			Model:     seedASR2FlashModel,
			Reader:    bytes.NewReader([]byte("bad")),
			AudioInfo: media.Info{Format: media.Format{Format: "wav"}},
		})
		var ue *driver.UpstreamError
		if !errors.As(err, &ue) || ue.Status != http.StatusUnprocessableEntity || ue.Code != "DOUBAO_ASR_45000151" {
			t.Fatalf("expected 422 DOUBAO_ASR_45000151, got %v", err)
		}
	})
}

func buildTestSAUCServerFrame(msgType, flags, ser, comp byte, seq int32, errCode uint32, body []byte) []byte {
	payload := body
	if comp == saucCompGZIP && len(payload) > 0 {
		payload, _ = gzipCompress(payload)
	}
	var buf bytes.Buffer
	buf.WriteByte((saucProtoVersion << 4) | saucHeaderSizeWords)
	buf.WriteByte((msgType << 4) | (flags & 0x0f))
	buf.WriteByte((ser << 4) | (comp & 0x0f))
	buf.WriteByte(0x00)
	if flags&0x01 != 0 {
		_ = binary.Write(&buf, binary.BigEndian, seq)
	}
	if msgType == saucMsgServerError {
		_ = binary.Write(&buf, binary.BigEndian, errCode)
	}
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(payload)))
	buf.Write(payload)
	return buf.Bytes()
}

func TestSeedASR2NoStreamBinaryWS(t *testing.T) {
	drv := newTestDriver(t)

	// Verify enable_auto_lang + corpus mutual exclusion
	_, err := drv.Transcribe(t.Context(), driver.ResolvedConfig{
		Values: map[string]any{"api_key": "k1"},
	}, driver.ASRRequest{
		Model:     seedASR2NoStreamModel,
		Reader:    bytes.NewReader([]byte("pcmdata")),
		AudioInfo: media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
		Extra:     map[string]any{"enable_auto_lang": true, "boosting_table_id": "t1"},
	})
	var pe *driver.ParamError
	if !errors.As(err, &pe) {
		t.Fatalf("expected ParamError for enable_auto_lang+corpus, got %v", err)
	}

	var gotHeaders http.Header
	var gotInit map[string]any
	var receivedAudio bytes.Buffer
	var sawNegSeq bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != saucNoStreamPath {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		gotHeaders = r.Header.Clone()
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()

		// 1. Read full client request
		_, initRaw, err := c.Read(r.Context())
		if err != nil {
			return
		}
		comp := initRaw[2] & 0x0f
		payloadSize := binary.BigEndian.Uint32(initRaw[8:12])
		payload := initRaw[12 : 12+payloadSize]
		if comp == saucCompGZIP {
			payload, _ = gzipDecompress(payload)
		}
		_ = json.Unmarshal(payload, &gotInit)

		// Send initial ACK (uncompressed JSON to verify parser handles non-gzip responses cleanly!)
		ack := buildTestSAUCServerFrame(saucMsgServerFull, saucFlagPosSeq, saucSerJSON, saucCompNone, 1, 0, []byte(`{}`))
		_ = c.Write(r.Context(), websocket.MessageBinary, ack)

		// 2. Read audio chunks until NEG_WITH_SEQUENCE
		for {
			_, raw, err := c.Read(r.Context())
			if err != nil {
				return
			}
			flags := raw[1] & 0x0f
			seq := int32(binary.BigEndian.Uint32(raw[4:8]))
			pLen := binary.BigEndian.Uint32(raw[8:12])
			chunk := raw[12 : 12+pLen]
			if raw[2]&0x0f == saucCompGZIP {
				chunk, _ = gzipDecompress(chunk)
			}
			receivedAudio.Write(chunk)
			if flags == saucFlagNegWithSeq && seq < 0 {
				sawNegSeq = true
				finalJSON := []byte(`{
					"audio_info":{"duration":3200},
					"result":{
						"text":"你好，我是说话人一。",
						"utterances":[{
							"text":"你好，我是说话人一。",
							"start_time":0,"end_time":3100,"definite":true,
							"additions":{"speaker_id":"spk_1","emotion":"neutral"},
							"words":[{"text":"你好","start_time":0,"end_time":500}]
						}]
					}
				}`)
				respFrame := buildTestSAUCServerFrame(saucMsgServerFull, saucFlagNegWithSeq, saucSerJSON, saucCompGZIP, -2, 0, finalJSON)
				_ = c.Write(r.Context(), websocket.MessageBinary, respFrame)
				return
			}
		}
	}))
	defer srv.Close()

	inputPCM := bytes.Repeat([]byte{0x11, 0x22}, saucChunkBytes) // > 1 chunk
	tr, err := drv.Transcribe(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "sauc-key"},
	}, driver.ASRRequest{
		Model:      seedASR2NoStreamModel,
		Reader:     bytes.NewReader(inputPCM),
		AudioInfo:  media.Info{Format: media.Format{Format: "pcm", SampleRate: 16000, Channels: 1}},
		Language:   "zh-CN",
		Timestamps: "word",
		Diarize:    true,
		Extra:      map[string]any{"resource_id": "volc.seedasr.sauc.concurrent"},
	})
	if err != nil {
		t.Fatalf("Transcribe nostream: %v", err)
	}
	if gotHeaders.Get("X-Api-Key") != "sauc-key" || gotHeaders.Get("X-Api-Resource-Id") != "volc.seedasr.sauc.concurrent" {
		t.Fatalf("unexpected headers: %+v", gotHeaders)
	}
	reqObj := gotInit["request"].(map[string]any)
	if reqObj["enable_speaker_info"] != true || reqObj["show_utterances"] != true || reqObj["model_name"] != "bigmodel" {
		t.Fatalf("unexpected init request: %+v", reqObj)
	}
	if !sawNegSeq || !bytes.Equal(receivedAudio.Bytes(), inputPCM) {
		t.Fatalf("audio roundtrip mismatch: sawNegSeq=%v gotLen=%d wantLen=%d", sawNegSeq, receivedAudio.Len(), len(inputPCM))
	}
	if tr.Text != "你好，我是说话人一。" || tr.DurationMS != 3200 || len(tr.Segments) != 1 || tr.Segments[0].Speaker != "spk_1" || len(tr.Words) != 1 {
		t.Fatalf("unexpected nostream transcript: %+v", tr)
	}
}
