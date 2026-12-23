package volcengine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"gopkg.in/yaml.v3"
	"dolphin/catalog"
	"dolphin/internal/driver"
	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

const (
	seedTTS3Ready = "{\"event\":\"ready\",\"session_id\":\"upstream-session\"}\n"
	seedTTS3Audio = "{\"event\":\"audio\",\"audio\":\"YWJj\"}\n"
	seedTTS3Final = "{\"event\":\"final\",\"is_final\":true,\"reason\":\"TTS_STREAM_FINAL_REASON_CLOSED\"}\n"
)

func TestSeedTTS3StreamingRequest(t *testing.T) {
	endpoint, err := buildSeedTTS3URL("", "StudioVoice_01", "/streaming", false)
	if err != nil || endpoint != "https://voice.cn-beijing.volces.com/api/v3/text-to-speech/StudioVoice_01/streaming" {
		t.Fatalf("default endpoint = %q, %v", endpoint, err)
	}

	tr := upstream.NewTransport()
	type request struct {
		method, uri string
		header      http.Header
		body        []byte
	}
	gotRequest := make(chan request, 1)
	sendRest := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotRequest <- request{r.Method, r.RequestURI, r.Header.Clone(), body}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, seedTTS3Ready, seedTTS3Audio[:20])
		w.(http.Flusher).Flush()
		fmt.Fprint(w, seedTTS3Audio[20:])
		w.(http.Flusher).Flush()
		select {
		case <-sendRest:
			fmt.Fprintln(w, `{"event":"alignment","text":"示例","words":[{"word":"示例","startTime":0,"endTime":0.5,"phonemes":[]}]}`)
			fmt.Fprintln(w, `{"event":"audio","audio":"ZGVm"}`)
			fmt.Fprint(w, seedTTS3Final)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	speed := 1.25
	audio := media.Format{Format: "opus", SampleRate: 48000, Channels: 1}
	extra := map[string]any{
		"model_id": "other", "voice_id": "other", "text": "other", "ssml": "other", "resource_id": "legacy",
		"language_code": "en", "speed": 0.5, "instructions": []string{"ignored"},
		"voice_settings": map[string]any{"volume": 0.8, "pitch": 2, "fidelity_boost": false, "future_style": "keep"},
		"volume":         1.5, "dialect_boost": true, "similarity_boost": true,
		"output_format":            map[string]any{"format": "pcm", "sample_rate": 8000, "bit_rate": 64000, "future_codec": "keep"},
		"bit_rate":                 160000,
		"watermark":                map[string]any{"aigc_watermark": false, "aigc_metadata": map[string]any{"enable": true}},
		"aigc_watermark":           true,
		"pronunciation_dictionary": map[string]any{"tone": []string{"a/b"}},
		"tone":                     []string{"omg/oh my god"},
		"session_id":               "session-1", "enable_subtitle": true, "text_normalization": false,
		"enable_markdown_filter": true, "enable_inline_tag": false, "silence_duration": 12.5, "future_option": true,
	}
	drv := Driver{Transport: tr}
	r, meta, err := drv.Synthesize(ctx, driver.ResolvedConfig{
		BaseURL: srv.URL + "/proxy/",
		Values:  map[string]any{"auth_mode": "auto", "api_key": "independent-key", "app_id": "legacy-app"},
	}, driver.TTSRequest{Model: seedTTS3Model, Voice: "限定/one?% x", Input: "你好", Audio: audio,
		Language: " zh-CN-x-sichuan ", Speed: &speed, Instructions: " 自然一些 ", Extra: extra})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var first [3]byte
	if _, err := io.ReadFull(r, first[:]); err != nil || string(first[:]) != "abc" {
		t.Fatalf("first audio before upstream final = %q, %v", first, err)
	}
	close(sendRest)
	rest, err := io.ReadAll(r)
	if err != nil || string(rest) != "def" || meta.Format != audio || meta.ContentType != "audio/ogg" {
		t.Fatalf("remaining audio = %q, meta = %+v, err = %v", rest, meta, err)
	}
	got := <-gotRequest
	if got.method != "POST" || got.uri != "/proxy/api/v3/text-to-speech/%E9%99%90%E5%AE%9A%2Fone%3F%25%20x/streaming" {
		t.Fatalf("request = %s %s", got.method, got.uri)
	}
	if got.header.Get("Content-Type") != "application/json" || got.header.Get("X-Api-Key") != "independent-key" ||
		got.header.Get("X-Request-Id") == "" {
		t.Fatalf("missing 3.0 headers: %+v", got.header)
	}
	for _, name := range []string{"X-Api-App-Id", "X-Api-Access-Key", "X-Api-Resource-Id", "X-Api-Request-Id"} {
		if got.header.Get(name) != "" {
			t.Errorf("legacy header sent: %s", name)
		}
	}
	var gotBody, wantBody map[string]any
	if err := json.Unmarshal(got.body, &gotBody); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{
		"model_id": "doubao-seed-tts-3.0", "text": "你好", "language_code": "zh-CN-x-sichuan",
		"voice_settings": {"speed": 1.25, "instructions": ["自然一些"], "volume": 1.5, "pitch": 2,
			"fidelity_boost": false, "dialect_boost": true, "similarity_boost": true, "future_style": "keep"},
		"output_format": {"format": "ogg_opus", "sample_rate": 48000, "bit_rate": 160000, "future_codec": "keep"},
		"watermark": {"aigc_watermark": true, "aigc_metadata": {"enable": true}},
		"pronunciation_dictionary": {"tone": ["omg/oh my god"]}, "session_id": "session-1", "enable_subtitle": true,
		"text_normalization": false, "enable_markdown_filter": true, "enable_inline_tag": false,
		"silence_duration": 12.5, "future_option": true
	}`), &wantBody); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotBody, wantBody) {
		t.Fatalf("request body = %s, want %+v", got.body, wantBody)
	}
	if extra["voice_settings"].(map[string]any)["volume"] != 0.8 ||
		extra["output_format"].(map[string]any)["format"] != "pcm" {
		t.Fatalf("request extras mutated: %+v", extra)
	}
}

func TestSeedTTS3AuthAndInput(t *testing.T) {
	drv := Driver{}
	for _, spec := range []struct {
		name string
		cfg  map[string]any
	}{
		{"access token only", map[string]any{"auth_mode": "access_token", "app_id": "id", "access_token": "token"}},
		{"auto access token only", map[string]any{"app_id": "id", "access_token": "token"}},
		{"access token without app id", map[string]any{"access_token": "token"}},
		{"empty credentials", map[string]any{}},
		{"unknown mode", map[string]any{"auth_mode": "bogus", "api_key": "key"}},
	} {
		t.Run(spec.name, func(t *testing.T) {
			_, _, err := drv.Synthesize(t.Context(), driver.ResolvedConfig{Values: spec.cfg}, driver.TTSRequest{Model: seedTTS3Model})
			if !errors.Is(err, driver.ErrBadConfig) {
				t.Fatalf("expected ErrBadConfig, got %v", err)
			}
		})
	}
	// When auth_mode prefers access_token for legacy models, 3.0 still selects api_key if api_key is filled.
	mode, appID, secret, err := drv.resolveModelAuth(seedTTS3Model, driver.ResolvedConfig{
		Values: map[string]any{
			"auth_mode":    "access_token",
			"app_id":       "id",
			"access_token": "tok-old",
			"api_key":      "key-v3",
		},
	})
	if err != nil || mode != "api_key" || appID != "" || secret != "key-v3" {
		t.Fatalf("3.0 with preferred access_token + filled api_key = (%q, %q, %q, %v), want api_key", mode, appID, secret, err)
	}
	out, err := buildSeedTTS3Payload(driver.TTSRequest{
		Model: seedTTS3Model, InputFormat: "ssml", Input: "<speak>hello</speak>",
		Audio: media.Format{Format: "pcm", SampleRate: 16000},
		Extra: map[string]any{
			"text": "ignored", "ssml": "ignored", "language_code": "en-GB",
			"voice_settings": map[string]any{"instructions": []string{"slow", "calm"}},
			"aigc_metadata":  map[string]any{"enable": true},
		},
	})
	if err != nil || out["ssml"] != "<speak>hello</speak>" || out["text"] != nil ||
		out["language_code"] != "en-GB" ||
		!reflect.DeepEqual(out["voice_settings"], map[string]any{"instructions": []string{"slow", "calm"}}) ||
		!reflect.DeepEqual(out["watermark"], map[string]any{"aigc_metadata": map[string]any{"enable": true}}) {
		t.Fatalf("SSML payload = %+v, %v", out, err)
	}
}

func TestSeedTTS3StreamFailures(t *testing.T) {
	tr := upstream.NewTransport()
	drv := Driver{Transport: tr}
	const authError = `{"event":"error","error":{"type":"authentication_error","code":"invalid_api_key","message":"key rejected","param":null,"request_id":"auth"}}`
	const limitError = `{"event":"error","error":{"type":"rate_limit_error","code":"concurrent_limit_exceeded","message":"limit reached","param":null,"request_id":"limit"}}`
	for _, spec := range []struct {
		name, response string
		status         int
		wantAudio      string
		wantCode       string
		wantStatus     int
		wantEOF        bool
	}{
		{name: "HTTP error", response: authError, status: 401, wantCode: "invalid_api_key", wantStatus: 401},
		{name: "error before audio", response: seedTTS3Ready + limitError, wantCode: "concurrent_limit_exceeded", wantStatus: 429},
		{name: "error after audio", response: seedTTS3Ready + seedTTS3Audio + limitError, wantAudio: "abc", wantCode: "concurrent_limit_exceeded", wantStatus: 429},
		{name: "missing final", response: seedTTS3Ready + seedTTS3Audio, wantAudio: "abc", wantEOF: true},
		{name: "EOF before first audio", response: seedTTS3Ready, wantEOF: true},
		{name: "flushed final", response: seedTTS3Ready + seedTTS3Audio +
			strings.Replace(seedTTS3Final, "REASON_CLOSED", "REASON_FLUSHED", 1), wantAudio: "abc"},
		{name: "false final", response: seedTTS3Ready + seedTTS3Audio + strings.Replace(seedTTS3Final, "true", "false", 1), wantAudio: "abc"},
		{name: "empty synthesis", response: seedTTS3Ready + seedTTS3Final},
		{name: "invalid base64", response: seedTTS3Ready + `{"event":"audio","audio":"?"}` + "\n" + seedTTS3Final},
		{name: "invalid JSONL", response: seedTTS3Ready + seedTTS3Audio + "{\n", wantAudio: "abc"},
	} {
		t.Run(spec.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if spec.status != 0 {
					w.WriteHeader(spec.status)
				}
				fmt.Fprint(w, spec.response)
			}))
			defer srv.Close()
			rc, _, err := drv.Synthesize(t.Context(), driver.ResolvedConfig{
				BaseURL: srv.URL, Values: map[string]any{"api_key": "standalone"},
			}, driver.TTSRequest{Model: seedTTS3Model, Voice: "v", Input: "hello"})
			if (rc != nil) != (spec.wantAudio != "") {
				t.Fatalf("unexpected reader state, err = %v", err)
			}
			if rc != nil {
				defer rc.Close()
				var data []byte
				data, err = io.ReadAll(rc)
				if string(data) != spec.wantAudio {
					t.Fatalf("audio = %q, want %q", data, spec.wantAudio)
				}
			}
			if err == nil || (spec.wantEOF && !errors.Is(err, io.ErrUnexpectedEOF)) {
				t.Fatalf("unexpected stream result: %v", err)
			}
			if spec.wantCode != "" {
				var ue *driver.UpstreamError
				if !errors.As(err, &ue) || ue.Code != spec.wantCode || ue.Status != spec.wantStatus {
					t.Fatalf("upstream error = %v, want %s (%d)", err, spec.wantCode, spec.wantStatus)
				}
			}
		})
	}
}

func TestSeedTTS3Catalog(t *testing.T) {
	raw, err := catalog.Embedded.ReadFile("volcengine.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var vendor driver.VendorCatalog
	if err := dec.Decode(&vendor); err != nil {
		t.Fatal(err)
	}
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	model, ok := cat.Model("volcengine", seedTTS3Model)
	if !ok || model.Endpoint != seedTTS3Base || !slices.Equal(model.Modes, []string{"sync", "stream", "duplex"}) ||
		!slices.Equal(model.AuthModes, []string{"api_key"}) ||
		!slices.Equal(model.InputFormats, []string{"text", "ssml"}) ||
		!slices.Equal(model.Audio.Formats, []string{"mp3", "pcm", "opus"}) ||
		!slices.Equal(model.Audio.SampleRates, []int{8000, 16000, 22050, 24000, 32000, 44100, 48000}) ||
		model.Audio.Default != (media.Format{Format: "mp3", SampleRate: 24000, Channels: 1}) {
		t.Fatalf("unexpected 3.0 model: %+v", model)
	}
	if opusFmt, err := driver.ResolveAudioFormatForMode(model, "stream", media.Format{Format: "opus"}); err != nil || opusFmt.SampleRate != 48000 {
		t.Fatalf("expected opus without sample_rate to resolve to 48000, got (%+v, %v)", opusFmt, err)
	}
	if _, err := driver.ResolveAudioFormatForMode(model, "stream", media.Format{Format: "opus", SampleRate: 24000}); err == nil {
		t.Fatal("expected opus@24000 to fail ResolveAudioFormatForMode")
	}
	if m2, ok := cat.Model("volcengine", "seed-tts-2.0"); !ok || !slices.Equal(m2.AuthModes, []string{"api_key", "access_token"}) {
		t.Fatalf("unexpected 2.0 auth_modes: %+v", m2.AuthModes)
	}
	lang := model.Params["language"]
	if len(model.Languages) != 119 || len(lang.Enum) != 120 || lang.Default != "auto" ||
		!slices.Contains(model.Languages, "zh-CN-x-sichuan") || !slices.Contains(model.Languages, "en-GB") {
		t.Fatalf("unexpected language metadata")
	}
	if err := driver.ValidateTTSParams(model.ID, model, nil, driver.TTSRequest{
		Extra: map[string]any{"bit_rate": 32000},
	}); err == nil {
		t.Fatal("expected catalog to reject undocumented bit rate")
	}
	for _, v := range cat.Voices("volcengine", seedTTS3Model) {
		if v.ParamOverrides != nil || !slices.Equal(v.Languages, model.Languages) {
			t.Errorf("unexpected 3.0 voice metadata for %s", v.ID)
		}
	}
	byID := map[string]driver.VoiceSpec{}
	for _, v := range vendor.Voices[seedTTS3Model] {
		if _, duplicate := byID[v.ID]; duplicate {
			t.Errorf("duplicate 3.0 voice %s", v.ID)
		}
		byID[v.ID] = v
	}
	for _, want := range []struct{ id, name, gender, tag string }{
		{"multi_female_tuanzi_v3_uranus_bigtts", "团子 3.0", "female", "通用场景"},
		{"multi_male_taocheng_v3_uranus_bigtts", "小天 3.0", "male", "通用场景"},
		{"multi_female_xiaoxue_v3_uranus_bigtts", "儿童绘本 3.0", "female", "有声阅读"},
		{"multi_female_stokie_v3_uranus_bigtts", "Stokie 3.0", "female", "英语（英式口音）"},
		{"multi_male_tim_v3_uranus_bigtts", "Tim 3.0", "male", "英语（美式口音）"},
		{"multi_female_sichuandialectfemalevoicedb_3_v3_uranus_bigtts", "安逸川妹 3.0", "female", "四川话"},
		{"multi_male_cantonesemalevoicedb_3_v3_uranus_bigtts", "粤语小滨 3.0", "male", "粤语（香港口音）"},
	} {
		got := byID[want.id]
		if got.Name != want.name || got.Gender != want.gender || got.PreviewURL == "" || !slices.Contains(got.Tags, want.tag) {
			t.Errorf("unexpected voice %s: %+v", want.id, got)
		}
	}
}

func TestVolcengineAuthModesAndResourceMapping(t *testing.T) {
	tr := upstream.NewTransport()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	drv := Driver{Transport: tr, Catalog: cat}

	var gotHeaders http.Header
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		chunk := base64.StdEncoding.EncodeToString([]byte("mock-mp3-audio"))
		_, _ = w.Write([]byte(`{"code":0,"data":"` + chunk + `"}` + "\n" + `{"code":20000000,"message":"ok"}` + "\n"))
	}))
	defer srv.Close()

	// 1) Access Token only (App ID + Access Token) -> X-Api-App-Id + X-Api-Access-Key (NO X-Api-Key!)
	rc, _, err := drv.Synthesize(context.Background(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"app_id": "1234567890", "access_token": "tok-access-secret"},
	}, driver.TTSRequest{
		Model: "seed-tts-2.0",
		Voice: "zh_female_vv_uranus_bigtts",
		Input: "hello",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("access_token mode failed: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "mock-mp3-audio" {
		t.Fatalf("unexpected audio bytes: %q", string(data))
	}
	if gotHeaders.Get("X-Api-App-Id") != "1234567890" || gotHeaders.Get("X-Api-Access-Key") != "tok-access-secret" {
		t.Fatalf("expected X-Api-App-Id + X-Api-Access-Key, got %+v", gotHeaders)
	}
	if gotHeaders.Get("X-Api-Key") != "" {
		t.Fatalf("X-Api-Key MUST NOT be set in access_token mode, got %q", gotHeaders.Get("X-Api-Key"))
	}
	if gotHeaders.Get("X-Api-Resource-Id") != "seed-tts-2.0" {
		t.Fatalf("expected X-Api-Resource-Id seed-tts-2.0, got %q", gotHeaders.Get("X-Api-Resource-Id"))
	}

	// 1b) Both api_key and access_token filled: auto follows model auth_modes priority (api_key first),
	//     while preferred auth_mode=access_token picks access_token first for 2.0.
	bothVals := map[string]any{"app_id": "1234567890", "access_token": "tok-access-secret", "api_key": "standalone-api-key"}
	if mode, _, secret, err := drv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: bothVals}); err != nil || mode != "api_key" || secret != "standalone-api-key" {
		t.Fatalf("auto with both creds = (%q, %q, %v), want api_key", mode, secret, err)
	}
	bothPreferTok := map[string]any{"auth_mode": "access_token", "app_id": "1234567890", "access_token": "tok-access-secret", "api_key": "standalone-api-key"}
	if mode, appID, secret, err := drv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: bothPreferTok}); err != nil || mode != "access_token" || appID != "1234567890" || secret != "tok-access-secret" {
		t.Fatalf("prefer access_token with both creds = (%q, %q, %q, %v), want access_token", mode, appID, secret, err)
	}
	// Prefer api_key when only access_token is filled -> falls back to access_token for 2.0.
	preferKeyOnlyTok := map[string]any{"auth_mode": "api_key", "app_id": "1234567890", "access_token": "tok-access-secret"}
	if mode, appID, secret, err := drv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: preferKeyOnlyTok}); err != nil || mode != "access_token" || appID != "1234567890" || secret != "tok-access-secret" {
		t.Fatalf("prefer api_key with only access_token = (%q, %q, %q, %v), want fallback access_token", mode, appID, secret, err)
	}

	// 2) Auto mode with standalone API Key only (no App ID) + seed-tts-1.1 -> X-Api-Key + X-Api-Resource-Id: seed-tts-1.0
	rc, _, err = drv.Synthesize(context.Background(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "standalone-api-key"},
	}, driver.TTSRequest{
		Model: "seed-tts-1.1",
		Voice: "zh_female_cancan_mars_bigtts",
		Input: "hello 1.1",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatalf("api_key mode failed: %v", err)
	}
	_, _ = io.ReadAll(rc)
	_ = rc.Close()
	if gotHeaders.Get("X-Api-Key") != "standalone-api-key" {
		t.Fatalf("expected X-Api-Key, got %+v", gotHeaders)
	}
	if gotHeaders.Get("X-Api-App-Id") != "" || gotHeaders.Get("X-Api-Access-Key") != "" {
		t.Fatalf("App-Id/Access-Key MUST NOT be set in api_key mode: %+v", gotHeaders)
	}
	if gotHeaders.Get("X-Api-Resource-Id") != "seed-tts-1.0" {
		t.Fatalf("expected seed-tts-1.0 resource id for seed-tts-1.1, got %q", gotHeaders.Get("X-Api-Resource-Id"))
	}
	reqParams := gotBody["req_params"].(map[string]any)
	if reqParams["model"] != "seed-tts-1.1" {
		t.Fatalf("expected req_params.model=seed-tts-1.1, got %v", reqParams["model"])
	}

	// 3) Verify Seed-TTS 2.0 parameter routing: instructions -> additions.context_texts (JSON string!),
	//    pitch -> additions.post_process.pitch, audio_params vs additions vs req_params, and custom future params!
	rc, _, err = drv.Synthesize(context.Background(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"app_id": "1234567890", "access_token": "tok-access-secret"},
	}, driver.TTSRequest{
		Model:        "seed-tts-2.0",
		Voice:        "zh_female_vv_uranus_bigtts",
		Input:        "今天天气真好",
		Instructions: "你可以用特别欢快的语气说",
		Audio:        media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{
			"loudness_rate":           30,
			"enable_timestamp":        true,
			"pitch":                   4,
			"disable_markdown_filter": true,
			"silence_duration":        500,
			"custom_vendor_flag":      "hello-custom",
			"additions":               map[string]any{"section_id": "sec-1"},
			"mix_speaker":             map[string]any{"speakers": []any{}},
		},
	})
	if err != nil {
		t.Fatalf("seed-tts-2.0 extra routing failed: %v", err)
	}
	_, _ = io.ReadAll(rc)
	_ = rc.Close()

	rp2 := gotBody["req_params"].(map[string]any)
	ap2 := rp2["audio_params"].(map[string]any)
	if ap2["loudness_rate"] != float64(30) || ap2["enable_timestamp"] != true {
		t.Fatalf("audio_params missing loudness_rate/enable_timestamp: %+v", ap2)
	}
	if _, leaked := ap2["disable_markdown_filter"]; leaked {
		t.Fatalf("additions key leaked into audio_params: %+v", ap2)
	}
	if _, hasMix := rp2["mix_speaker"]; !hasMix {
		t.Fatalf("expected mix_speaker at req_params top-level: %+v", rp2)
	}
	addStr, ok := rp2["additions"].(string)
	if !ok || addStr == "" {
		t.Fatalf("expected req_params.additions to be a JSON string, got %T %v", rp2["additions"], rp2["additions"])
	}
	var addObj map[string]any
	if err := json.Unmarshal([]byte(addStr), &addObj); err != nil {
		t.Fatalf("additions is not valid JSON string: %q (%v)", addStr, err)
	}
	ctxTexts, _ := addObj["context_texts"].([]any)
	if len(ctxTexts) != 1 || ctxTexts[0] != "你可以用特别欢快的语气说" {
		t.Fatalf("expected context_texts from instructions, got %+v", addObj)
	}
	pp, _ := addObj["post_process"].(map[string]any)
	if pp["pitch"] != float64(4) {
		t.Fatalf("expected post_process.pitch=4, got %+v", addObj)
	}
	if addObj["disable_markdown_filter"] != true || addObj["silence_duration"] != float64(500) ||
		addObj["section_id"] != "sec-1" || addObj["custom_vendor_flag"] != "hello-custom" {
		t.Fatalf("unexpected additions content: %+v", addObj)
	}

	// 4) Verify explicit_dialect works in all 3 input styles (flat, nested additions map, JSON string)
	//    AND that gateway Language is not injected when explicit_dialect is present!
	for _, ex := range []map[string]any{
		{"explicit_dialect": "dongbei"},
		{"additions": map[string]any{"explicit_dialect": "dongbei"}},
		{"additions": `{"explicit_dialect":"dongbei"}`},
	} {
		p, err := buildVolcPayload("1234567890", "seed-tts-2.0", "", driver.TTSRequest{
			Model:    "seed-tts-2.0",
			Voice:    "zh_female_vv_uranus_bigtts",
			Input:    "老铁你嘎哈呢",
			Language: "zh",
			Audio:    media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
			Extra:    ex,
		})
		if err != nil {
			t.Fatalf("buildVolcPayload err: %v", err)
		}
		rp := p["req_params"].(map[string]any)
		if rp["additions"] != `{"explicit_dialect":"dongbei"}` {
			t.Fatalf("for extra=%+v got req_params.additions=%#v", ex, rp["additions"])
		}
	}

	// 5) Verify invalid auth_mode, incomplete access_token creds, custom model auth_modes priority & invalid JSON additions string
	if _, _, _, err := drv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: map[string]any{"auth_mode": "bogus", "api_key": "k"}}); !errors.Is(err, driver.ErrBadConfig) {
		t.Fatalf("expected ErrBadConfig for bogus auth_mode, got %v", err)
	}
	if _, _, _, err := drv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: map[string]any{"access_token": "tok-only"}}); !errors.Is(err, driver.ErrBadConfig) {
		t.Fatalf("expected ErrBadConfig for access_token without app_id, got %v", err)
	}
	if _, _, _, err := drv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: map[string]any{"app_id": "id-only"}}); !errors.Is(err, driver.ErrBadConfig) {
		t.Fatalf("expected ErrBadConfig for app_id without access_token, got %v", err)
	}
	// Custom catalog model auth_modes priority: ["access_token", "api_key"] picks access_token first when both filled, falls back to api_key.
	overrideDir := t.TempDir()
	overrideYAML := `driver: volcengine
models:
  - id: seed-tts-2.0
    display_name: "豆包语音合成 2.0"
    operation: "tts"
    modes: ["sync", "stream"]
    auth_modes: ["access_token", "api_key"]
    audio: {"formats": ["mp3"], "default": {"format": "mp3", "sample_rate": 24000, "channels": 1}}
`
	if err := os.WriteFile(filepath.Join(overrideDir, "volcengine.yaml"), []byte(overrideYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	overrideCat, err := driver.NewCatalogStore(overrideDir)
	if err != nil {
		t.Fatal(err)
	}
	overrideDrv := Driver{Transport: tr, Catalog: overrideCat}
	if mode, appID, secret, err := overrideDrv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: bothVals}); err != nil || mode != "access_token" || appID != "1234567890" || secret != "tok-access-secret" {
		t.Fatalf("catalog-overridden priority = (%q, %q, %q, %v), want access_token", mode, appID, secret, err)
	}
	if mode, _, secret, err := overrideDrv.resolveModelAuth("seed-tts-2.0", driver.ResolvedConfig{Values: map[string]any{"api_key": "standalone-api-key"}}); err != nil || mode != "api_key" || secret != "standalone-api-key" {
		t.Fatalf("catalog-overridden fallback = (%q, %q, %v), want api_key", mode, secret, err)
	}
	if _, err := buildVolcPayload("1", "seed-tts-2.0", "", driver.TTSRequest{
		Model: "seed-tts-2.0", Voice: "v", Input: "hi",
		Audio: media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{"additions": "{not-json"},
	}); err == nil {
		t.Fatalf("expected error for invalid JSON string additions")
	}
}

func TestVolcengineSeedTTS20CatalogDialectOverrides(t *testing.T) {
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	voices := cat.Voices("volcengine", "seed-tts-2.0")
	byID := make(map[string]driver.VoiceSpec, len(voices))
	for _, v := range voices {
		byID[v.ID] = v
	}

	wantDialects := []string{"beijing", "dongbei", "henan", "shaanxi", "shanghai", "sichuan", "tianjin", "yue"}
	dialectVoices := map[string]bool{
		"zh_female_vv_uranus_bigtts":     true,
		"zh_female_xiaohe_uranus_bigtts": true,
		"zh_male_m191_uranus_bigtts":     true,
		"zh_male_taocheng_uranus_bigtts": true,
	}

	for id := range dialectVoices {
		v, ok := byID[id]
		if !ok {
			t.Fatalf("missing seed-tts-2.0 voice %s", id)
		}
		if v.ParamOverrides == nil {
			t.Fatalf("expected explicit_dialect param_overrides for %s", id)
		}
		spec, ok := v.ParamOverrides.ExtraParams["explicit_dialect"]
		if !ok {
			t.Fatalf("missing explicit_dialect spec for %s", id)
		}
		if len(spec.Enum) != len(wantDialects) {
			t.Fatalf("%s explicit_dialect enum len=%d, want %d: %v", id, len(spec.Enum), len(wantDialects), spec.Enum)
		}
		for i, w := range wantDialects {
			if spec.Enum[i] != w {
				t.Fatalf("%s explicit_dialect enum[%d]=%v, want %s", id, i, spec.Enum[i], w)
			}
		}
	}

	for _, id := range []string{"zh_male_liufei_uranus_bigtts", "zh_female_xiaoxue_uranus_bigtts", "zh_female_tianmeitaozi_uranus_bigtts"} {
		v, ok := byID[id]
		if !ok {
			t.Fatalf("missing seed-tts-2.0 voice %s", id)
		}
		if v.ParamOverrides != nil && v.ParamOverrides.ExtraParams != nil {
			if _, has := v.ParamOverrides.ExtraParams["explicit_dialect"]; has {
				t.Fatalf("voice %s should not declare explicit_dialect override", id)
			}
		}
	}
	if byID["zh_female_xiaoxue_uranus_bigtts"].Name != "儿童绘本 2.0" {
		t.Fatalf("unexpected display name for zh_female_xiaoxue_uranus_bigtts: %q", byID["zh_female_xiaoxue_uranus_bigtts"].Name)
	}
}

func TestSeedTTS3DuplexWebSocket(t *testing.T) {
	tr := upstream.NewTransport()
	cat, err := driver.NewCatalogStore("")
	if err != nil {
		t.Fatal(err)
	}
	drv := Driver{Transport: tr, Catalog: cat}

	var gotPath, gotAPIKey string
	var gotEvents []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotAPIKey = r.Header.Get("X-Api-Key")
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(raw, &msg) != nil {
				return
			}
			gotEvents = append(gotEvents, msg)
			switch msg["event"] {
			case "init":
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"event":"ready","session_id":"ws-sess-1"}`))
			case "flush":
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"event":"audio","audio":"YWJj"}`))
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"event":"final","is_final":true,"reason":"TTS_STREAM_FINAL_REASON_FLUSHED"}`))
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"event":"alignment","text":"你好","words":[{"word":"你好","startTime":0.1,"endTime":0.5}]}`))
			case "close":
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"event":"audio","audio":"ZGVm"}`))
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"event":"final","is_final":true,"reason":"TTS_STREAM_FINAL_REASON_CLOSED"}`))
				return
			}
		}
	}))
	defer srv.Close()

	speed := 1.1
	sess, err := drv.OpenStream(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "v3-ws-key"},
	}, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		Model:     seedTTS3Model,
		Audio:     media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		TTS: driver.TTSRequest{
			Model:        seedTTS3Model,
			Voice:        "multi_female_tuanzi_v3_uranus_bigtts",
			Speed:        &speed,
			Language:     "zh-CN-x-sichuan",
			Instructions: "轻松自然",
			Extra:        map[string]any{"enable_subtitle": true},
		},
	})
	if err != nil {
		t.Fatalf("OpenStream failed: %v", err)
	}
	defer sess.Close()

	if err := sess.Send(t.Context(), driver.StreamInput{Type: "text", Text: "你好"}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(t.Context(), driver.StreamInput{Type: "flush"}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(t.Context(), driver.StreamInput{Type: "text", Text: "世界"}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Send(t.Context(), driver.StreamInput{Type: "finish"}); err != nil {
		t.Fatal(err)
	}

	var audio bytes.Buffer
	var gotAlign driver.StreamEvent
	for {
		ev, err := sess.Recv(t.Context())
		if err != nil {
			t.Fatalf("Recv failed: %v", err)
		}
		switch ev.Type {
		case "audio":
			audio.Write(ev.Audio)
		case "alignment":
			gotAlign = ev
		case "done":
			goto DONE
		}
	}
DONE:
	if gotPath != "/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming-input" || gotAPIKey != "v3-ws-key" {
		t.Fatalf("ws handshake path=%q key=%q", gotPath, gotAPIKey)
	}
	if audio.String() != "abcdef" {
		t.Fatalf("audio = %q, want abcdef", audio.String())
	}
	if gotAlign.Text != "你好" || gotAlign.StartMS != 100 || gotAlign.EndMS != 500 {
		t.Fatalf("unexpected alignment event: %+v", gotAlign)
	}
	initMsg := gotEvents[0]
	if initMsg["event"] != "init" {
		t.Fatalf("expected init frame first: %+v", initMsg)
	}

	// HTTP-only params (silence_duration / fidelity_boost): duplex must reject with ParamError, stream must return ErrUnsupported to bridge HTTP.
	_, err = drv.OpenStream(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "v3-ws-key"},
	}, driver.StreamStart{
		Operation: "tts",
		Mode:      "duplex",
		Model:     seedTTS3Model,
		Audio:     media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		TTS: driver.TTSRequest{
			Model: seedTTS3Model,
			Voice: "multi_female_tuanzi_v3_uranus_bigtts",
			Extra: map[string]any{"silence_duration": 200},
		},
	})
	var pe *driver.ParamError
	if !errors.As(err, &pe) {
		t.Fatalf("expected ParamError for duplex + silence_duration, got %v", err)
	}
	_, err = drv.OpenStream(t.Context(), driver.ResolvedConfig{
		BaseURL: srv.URL,
		Values:  map[string]any{"api_key": "v3-ws-key"},
	}, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		Model:     seedTTS3Model,
		Audio:     media.Format{Format: "mp3", SampleRate: 24000, Channels: 1},
		TTS: driver.TTSRequest{
			Model: seedTTS3Model,
			Voice: "multi_female_tuanzi_v3_uranus_bigtts",
			Input: "你好",
			Extra: map[string]any{"fidelity_boost": true},
		},
	})
	if !errors.Is(err, driver.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for stream + fidelity_boost HTTP bridge, got %v", err)
	}
}

func TestVolcengineBitRateValidation(t *testing.T) {
	// 3.0 MP3 8000 Hz only supports 64000 bps.
	if _, err := buildSeedTTS3Payload(driver.TTSRequest{
		Model: seedTTS3Model,
		Input: "hi",
		Audio: media.Format{Format: "mp3", SampleRate: 8000, Channels: 1},
		Extra: map[string]any{"bit_rate": 160000},
	}); err == nil {
		t.Fatal("expected error for 3.0 mp3@8000Hz with bit_rate=160000")
	}
	if _, err := buildSeedTTS3Payload(driver.TTSRequest{
		Model: seedTTS3Model,
		Input: "hi",
		Audio: media.Format{Format: "mp3", SampleRate: 8000, Channels: 1},
		Extra: map[string]any{"bit_rate": 64000},
	}); err != nil {
		t.Fatalf("expected 3.0 mp3@8000Hz with bit_rate=64000 to pass, got %v", err)
	}
	// Legacy V3 PCM must reject bit_rate.
	if _, err := buildVolcPayload("app", "seed-tts-2.0", "", driver.TTSRequest{
		Model: "seed-tts-2.0",
		Voice: "zh_female_vv_uranus_bigtts",
		Input: "hi",
		Audio: media.Format{Format: "pcm", SampleRate: 24000, Channels: 1},
		Extra: map[string]any{"bit_rate": 64000},
	}); err == nil {
		t.Fatal("expected error for legacy pcm with bit_rate")
	}
}
