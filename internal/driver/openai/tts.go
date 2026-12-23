package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

func isMiniTTSModel(model string) bool {
	return strings.HasPrefix(model, "gpt-4o-mini-tts")
}

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	if err := d.requireOfficialKey(cfg); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if !d.Compat {
		if utf8.RuneCountInString(req.Input) > openAIMaxInputRunes {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: "OpenAI TTS input exceeds 4096 characters limit",
			}
		}
		if req.Instructions != "" && !isMiniTTSModel(req.Model) {
			return nil, driver.AudioMeta{}, &driver.UpstreamError{
				Status:  http.StatusUnprocessableEntity,
				Code:    "INVALID_PARAMS",
				Message: fmt.Sprintf("model %q does not support instructions", req.Model),
			}
		}
	}

	path := "/audio/speech"
	if d.Compat {
		if custom := strings.TrimSpace(cfg.String("speech_path")); custom != "" {
			path = custom
		}
	}
	base := d.resolveEndpoint(cfg)
	u, err := driver.Endpoint(base, path)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	payload := driver.ApplyExtraBase(req.Extra, "model", "input", "voice", "response_format", "speed", "instructions", "voice_id_object")
	streamFmt := strings.TrimSpace(fmt.Sprint(payload["stream_format"]))
	if payload["stream_format"] == nil {
		streamFmt = ""
	}
	if !d.Compat && streamFmt == "sse" && !isMiniTTSModel(req.Model) {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("model %q only supports stream_format=audio", req.Model),
		}
	}

	payload["model"] = req.Model
	payload["input"] = req.Input
	if req.Voice != "" || !d.Compat {
		if useVoiceObj(req, d.Compat) {
			payload["voice"] = map[string]string{"id": req.Voice}
		} else {
			payload["voice"] = req.Voice
		}
	}
	payload["response_format"] = req.Audio.Format
	if req.Speed != nil {
		payload["speed"] = *req.Speed
	}
	if req.Instructions != "" {
		payload["instructions"] = req.Instructions
	}
	if d.Compat && strings.TrimSpace(req.Language) != "" {
		if _, exists := payload["language"]; !exists {
			payload["language"] = strings.TrimSpace(req.Language)
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	d.applyHeaders(httpReq.Header, cfg)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, driver.AudioMeta{}, driver.StreamHTTPError(resp, "OPENAI_HTTP_ERROR")
	}

	ct := resp.Header.Get("Content-Type")
	if streamFmt == "sse" || strings.Contains(strings.ToLower(ct), "text/event-stream") {
		return decodeSpeechSSE(resp.Body, req.Audio)
	}
	if ct == "" {
		ct = driver.ContentTypeForFormat(req.Audio.Format)
	}
	return resp.Body, driver.AudioMeta{Format: req.Audio, ContentType: ct}, nil
}

func useVoiceObj(req driver.TTSRequest, compat bool) bool {
	if b, ok := req.Extra["voice_id_object"].(bool); ok && b {
		return true
	}
	return !compat && strings.HasPrefix(req.Voice, "voice_")
}

func decodeSpeechSSE(body io.ReadCloser, f media.Format) (io.ReadCloser, driver.AudioMeta, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	return driver.StreamChunks(
		&f,
		&driver.UpstreamError{Status: 502, Code: "OPENAI_EMPTY_STREAM", Message: "OpenAI SSE stream returned no audio"},
		func() { _ = body.Close() },
		func() ([]byte, bool, error) {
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
					Type  string `json:"type"`
					Audio string `json:"audio"`
					Error *struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					return nil, false, fmt.Errorf("decode OpenAI speech SSE: %w", err)
				}
				if ev.Error != nil && ev.Error.Message != "" {
					return nil, false, &driver.UpstreamError{Status: 502, Code: "OPENAI_SSE_ERROR", Message: ev.Error.Message}
				}
				switch ev.Type {
				case "speech.audio.delta":
					if ev.Audio != "" {
						b, err := base64.StdEncoding.DecodeString(ev.Audio)
						if err != nil {
							return nil, false, fmt.Errorf("decode OpenAI speech SSE audio: %w", err)
						}
						if len(b) > 0 {
							return b, false, nil
						}
					}
				case "speech.audio.done":
					return nil, true, nil
				}
			}
			if err := scanner.Err(); err != nil {
				return nil, false, err
			}
			return nil, false, io.ErrUnexpectedEOF
		},
	)
}
