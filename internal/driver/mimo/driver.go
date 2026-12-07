package mimo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

const maxMiMoEncodedBytes = 10 << 20

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "mimo",
		Name:            "小米 MiMo 语音",
		Description:     "小米 MiMo V2.5 语音合成（预置音色同步与低延迟 SSE / 音色设计 / 音色复刻）与中英双语语音转写（MiMo-V2.5-ASR）",
		Category:        "builtin",
		Homepage:        "https://platform.xiaomimimo.com",
		DefaultEndpoint: "https://api.xiaomimimo.com",
		Regions: []driver.RegionOption{
			{ID: "cn", Label: "中国内地 (api.xiaomimimo.com)", Endpoint: "https://api.xiaomimimo.com"},
			{ID: "token-plan-cn", Label: "Token Plan 中国 (token-plan-cn.xiaomimimo.com/v1)", Endpoint: "https://token-plan-cn.xiaomimimo.com/v1"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "输入小米 MiMo API Key"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
		},
		StaticModels: d.Catalog.Models("mimo"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("mimo"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	if modelID != "mimo-v2.5-tts" {
		return nil, nil
	}
	return d.Catalog.Voices("mimo", modelID), nil
}

func toBoolExtra(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		if s == "true" {
			return true, true
		}
		if s == "false" {
			return false, true
		}
	}
	return false, false
}

func checkFinishReason(reason string) error {
	switch reason {
	case "", "stop":
		return nil
	case "content_filter":
		return &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "MIMO_CONTENT_FILTERED", Message: "MiMo refused content due to safety filter"}
	case "length":
		return &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "MIMO_LENGTH_TRUNCATED", Message: "MiMo output truncated due to max length limit"}
	default:
		return &driver.UpstreamError{Status: http.StatusBadGateway, Code: "MIMO_INCOMPLETE", Message: fmt.Sprintf("MiMo returned unexpected finish_reason %q", reason)}
	}
}

func buildTTSPayload(req driver.TTSRequest) (map[string]any, bool, error) {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	audioObj := map[string]any{}
	if rawAudio, ok := req.Extra["audio"].(map[string]any); ok {
		for k, v := range rawAudio {
			audioObj[k] = v
		}
	}

	var messages []msg
	useStream := false

	switch req.Model {
	case "mimo-v2.5-tts-voicedesign":
		if strings.TrimSpace(req.Instructions) == "" {
			return nil, false, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "mimo-v2.5-tts-voicedesign requires instructions (voice design description)",
			}
		}
		optPreview := false
		if rawOpt, ok := req.Extra["optimize_text_preview"]; ok && rawOpt != nil {
			if b, ok := toBoolExtra(rawOpt); ok {
				optPreview = b
				audioObj["optimize_text_preview"] = b
			}
		}
		messages = append(messages, msg{Role: "user", Content: req.Instructions})
		if strings.TrimSpace(req.Input) != "" {
			messages = append(messages, msg{Role: "assistant", Content: req.Input})
		} else if !optPreview {
			return nil, false, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "mimo-v2.5-tts-voicedesign requires input text unless extra.optimize_text_preview=true",
			}
		}
		delete(audioObj, "voice")

	case "mimo-v2.5-tts-voiceclone":
		sample := ""
		if rawSample, ok := req.Extra["voice_sample"]; ok && rawSample != nil {
			sample = strings.TrimSpace(fmt.Sprint(rawSample))
		}
		if sample == "" {
			return nil, false, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "mimo-v2.5-tts-voiceclone requires extra.voice_sample (Base64 WAV/MP3 Data URL)",
			}
		}
		lowerSample := strings.ToLower(sample)
		if !strings.HasPrefix(lowerSample, "data:audio/wav;base64,") &&
			!strings.HasPrefix(lowerSample, "data:audio/mpeg;base64,") &&
			!strings.HasPrefix(lowerSample, "data:audio/mp3;base64,") {
			return nil, false, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "extra.voice_sample must be a WAV or MP3 Base64 Data URL (data:audio/wav;base64,... or data:audio/mpeg;base64,...)",
			}
		}
		if len(sample) > maxMiMoEncodedBytes {
			return nil, false, &driver.UpstreamError{
				Status:  http.StatusRequestEntityTooLarge,
				Code:    "FILE_TOO_LARGE",
				Message: "extra.voice_sample exceeds 10 MB encoded limit",
			}
		}
		if strings.TrimSpace(req.Instructions) != "" {
			messages = append(messages, msg{Role: "user", Content: req.Instructions})
		}
		messages = append(messages, msg{Role: "assistant", Content: req.Input})
		audioObj["voice"] = sample

	default:
		// mimo-v2.5-tts (preset voices)
		if strings.TrimSpace(req.Instructions) != "" {
			messages = append(messages, msg{Role: "user", Content: req.Instructions})
		}
		messages = append(messages, msg{Role: "assistant", Content: req.Input})
		if strings.TrimSpace(req.Voice) != "" {
			audioObj["voice"] = req.Voice
		} else {
			delete(audioObj, "voice")
		}
		if rawStream, ok := req.Extra["stream"]; ok {
			if b, ok := toBoolExtra(rawStream); ok {
				useStream = b
			}
		} else if strings.EqualFold(req.Audio.Format, "pcm") {
			useStream = true
		}
	}

	audioObj["format"] = req.Audio.Format
	payload := driver.ApplyExtraBase(req.Extra, "model", "messages", "stream", "audio", "optimize_text_preview", "voice_sample")
	payload["model"] = req.Model
	payload["messages"] = messages
	payload["stream"] = useStream
	payload["audio"] = audioObj
	return payload, useStream, nil
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, driver.AudioMeta{}, fmt.Errorf("%w: missing mimo api_key", driver.ErrBadConfig)
	}
	payload, useStream, err := buildTTSPayload(req)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	u, err := driver.Endpoint(base, "/v1/chat/completions")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	if useStream {
		return d.synthesizeSSE(ctx, u, apiKey, payload, req.Audio)
	}

	var out struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Audio *struct {
					Data string `json:"data"`
				} `json:"audio"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "mimo.speech", http.Header{"Api-Key": {apiKey}}, payload, &out); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if len(out.Choices) == 0 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "MIMO_EMPTY", Message: "MiMo returned empty choices"}
	}
	if err := checkFinishReason(out.Choices[0].Finish); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if out.Choices[0].Message.Audio == nil || out.Choices[0].Message.Audio.Data == "" {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "MIMO_EMPTY_AUDIO", Message: "MiMo returned empty audio data"}
	}
	raw, err := base64.StdEncoding.DecodeString(out.Choices[0].Message.Audio.Data)
	if err != nil {
		return nil, driver.AudioMeta{}, fmt.Errorf("decode MiMo audio: %w", err)
	}
	rc, meta := driver.BytesReader(raw, req.Audio)
	return rc, meta, nil
}

func (d Driver) synthesizeSSE(ctx context.Context, endpoint, apiKey string, payload map[string]any, f media.Format) (io.ReadCloser, driver.AudioMeta, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Api-Key", apiKey)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode/100 != 2 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  resp.StatusCode,
			Code:    "MIMO_HTTP_ERROR",
			Message: string(bytes.TrimSpace(errBody)),
		}
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	nextChunk := func() ([]byte, bool, error) {
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			if data == "[DONE]" {
				return nil, true, nil
			}
			var ev struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
				Choices []struct {
					FinishReason string `json:"finish_reason"`
					Delta        struct {
						Audio *struct {
							Data string `json:"data"`
						} `json:"audio"`
					} `json:"delta"`
				} `json:"choices"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				return nil, false, fmt.Errorf("decode MiMo SSE frame: %w", err)
			}
			if ev.Error != nil && ev.Error.Message != "" {
				return nil, false, &driver.UpstreamError{Status: 502, Code: "MIMO_SSE_ERROR", Message: ev.Error.Message}
			}
			if len(ev.Choices) == 0 {
				continue
			}
			ch := ev.Choices[0]
			if ch.FinishReason != "" {
				if err := checkFinishReason(ch.FinishReason); err != nil {
					return nil, false, err
				}
			}
			if ch.Delta.Audio != nil && ch.Delta.Audio.Data != "" {
				b, err := base64.StdEncoding.DecodeString(ch.Delta.Audio.Data)
				if err != nil {
					return nil, false, fmt.Errorf("decode MiMo SSE audio: %w", err)
				}
				if len(b) > 0 {
					return b, false, nil
				}
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}

	first, done, err := nextChunk()
	if err != nil {
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, err
	}
	if done {
		_ = resp.Body.Close()
		if len(first) == 0 {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "MIMO_EMPTY_AUDIO", Message: "MiMo SSE stream returned no audio"}
		}
		rc, meta := driver.BytesReader(first, f)
		return rc, meta, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer resp.Body.Close()
		if _, err := pw.Write(first); err != nil {
			return
		}
		for {
			chunk, finished, err := nextChunk()
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if len(chunk) > 0 {
				if _, err := pw.Write(chunk); err != nil {
					return
				}
			}
			if finished {
				_ = pw.Close()
				return
			}
		}
	}()
	return pr, driver.AudioMeta{
		Format:      f,
		ContentType: driver.ContentTypeForFormat(f.Format),
	}, nil
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return driver.Transcript{}, fmt.Errorf("%w: missing mimo api_key", driver.ErrBadConfig)
	}
	audioFmt := strings.ToLower(strings.TrimSpace(req.AudioInfo.Format.Format))
	if audioFmt == "" && req.Filename != "" {
		audioFmt = strings.TrimPrefix(strings.ToLower(filepath.Ext(req.Filename)), ".")
	}
	var mimeType string
	switch audioFmt {
	case "wav":
		mimeType = "audio/wav"
	case "mp3":
		mimeType = "audio/mpeg"
	default:
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("MiMo ASR only supports wav and mp3, got %q", audioFmt),
		}
	}

	raw, err := io.ReadAll(io.LimitReader(req.Reader, media.MaxFile+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	dataPrefix := "data:" + mimeType + ";base64,"
	if len(dataPrefix)+base64.StdEncoding.EncodedLen(len(raw)) > maxMiMoEncodedBytes {
		return driver.Transcript{}, &driver.UpstreamError{
			Status:  http.StatusRequestEntityTooLarge,
			Code:    "FILE_TOO_LARGE",
			Message: "MiMo ASR audio exceeds 10 MB Base64 Data URL limit",
		}
	}
	dataURL := dataPrefix + base64.StdEncoding.EncodeToString(raw)

	lang := "auto"
	l := strings.ToLower(strings.TrimSpace(req.Language))
	if strings.HasPrefix(l, "zh") {
		lang = "zh"
	} else if strings.HasPrefix(l, "en") {
		lang = "en"
	}

	model := req.Model
	if model == "" {
		model = "mimo-v2.5-asr"
	}
	payload := driver.ApplyExtraBase(req.Extra, "model", "messages", "asr_options", "stream")
	payload["model"] = model
	payload["messages"] = []map[string]any{
		{
			"role": "user",
			"content": []map[string]any{
				{
					"type": "input_audio",
					"input_audio": map[string]string{
						"data":   dataURL,
						"format": audioFmt,
					},
				},
			},
		},
	}
	payload["asr_options"] = map[string]string{"language": lang}
	payload["stream"] = false

	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	u, err := driver.Endpoint(base, "/v1/chat/completions")
	if err != nil {
		return driver.Transcript{}, err
	}
	var out struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := driver.JSONPost(ctx, d.Transport, u, "mimo.asr", http.Header{"Api-Key": {apiKey}}, payload, &out); err != nil {
		return driver.Transcript{}, err
	}
	if len(out.Choices) == 0 {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "MIMO_ASR_EMPTY", Message: "MiMo ASR returned empty choices"}
	}
	if err := checkFinishReason(out.Choices[0].Finish); err != nil {
		return driver.Transcript{}, err
	}
	resLang := lang
	if resLang == "auto" {
		resLang = ""
	}
	return driver.Transcript{
		Text:       strings.TrimSpace(out.Choices[0].Message.Content),
		Language:   resLang,
		DurationMS: req.AudioInfo.Duration.Milliseconds(),
	}, nil
}

type sseSession struct {
	mu       sync.Mutex
	driver   Driver
	cfg      driver.ResolvedConfig
	req      driver.TTSRequest
	reader   io.ReadCloser
	finished bool
}

func (d Driver) OpenStream(_ context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Operation != "tts" || start.TTS.Model != "mimo-v2.5-tts" {
		return nil, driver.ErrUnsupported
	}
	reqCopy := start.TTS
	if reqCopy.Extra == nil {
		reqCopy.Extra = map[string]any{}
	}
	reqCopy.Extra["stream"] = true
	return &sseSession{driver: d, cfg: cfg, req: reqCopy}, nil
}

func (s *sseSession) Send(ctx context.Context, in driver.StreamInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch in.Type {
	case "text":
		if s.reader != nil {
			return nil
		}
		req := s.req
		req.Input = in.Text
		rc, _, err := s.driver.Synthesize(ctx, s.cfg, req)
		if err != nil {
			return err
		}
		s.reader = rc
		return nil
	case "flush", "finish":
		return nil
	case "cancel":
		if s.reader != nil {
			return s.reader.Close()
		}
		return nil
	default:
		return driver.ErrUnsupported
	}
}

func (s *sseSession) Recv(_ context.Context) (driver.StreamEvent, error) {
	s.mu.Lock()
	rc := s.reader
	done := s.finished
	s.mu.Unlock()
	if done || rc == nil {
		return driver.StreamEvent{Type: "done"}, nil
	}
	buf := make([]byte, 8192)
	n, err := rc.Read(buf)
	if n > 0 {
		chunk := make([]byte, n)
		copy(chunk, buf[:n])
		return driver.StreamEvent{Type: "audio", Audio: chunk}, nil
	}
	if errors.Is(err, io.EOF) {
		s.mu.Lock()
		s.finished = true
		s.mu.Unlock()
		return driver.StreamEvent{Type: "done"}, nil
	}
	return driver.StreamEvent{}, err
}

func (s *sseSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader != nil {
		return s.reader.Close()
	}
	return nil
}
