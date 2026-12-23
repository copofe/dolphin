package huawei

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

func mapASRFormat(format string, sampleRate int, isWS bool) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if sampleRate == 0 {
		sampleRate = 16000
	}
	switch f {
	case "pcm":
		if sampleRate == 8000 {
			return "pcm8k16bit", nil
		}
		if sampleRate == 16000 {
			return "pcm16k16bit", nil
		}
		return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei SIS PCM requires 8000 or 16000 Hz, got %d", sampleRate)}
	case "alaw":
		if sampleRate == 8000 {
			return "alaw8k8bit", nil
		}
		if sampleRate == 16000 {
			return "alaw16k8bit", nil
		}
		return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei SIS alaw requires 8000 or 16000 Hz, got %d", sampleRate)}
	case "mulaw", "ulaw":
		if sampleRate == 8000 {
			return "ulaw8k8bit", nil
		}
		if sampleRate == 16000 {
			return "ulaw16k8bit", nil
		}
		return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei SIS mulaw requires 8000 or 16000 Hz, got %d", sampleRate)}
	case "pcm8k16bit", "pcm16k16bit", "alaw8k8bit", "alaw16k8bit", "ulaw8k8bit", "ulaw16k8bit":
		return f, nil
	case "wav", "mp3", "aac", "amr", "amrwb", "auto":
		if isWS {
			return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei realtime WS ASR requires raw pcm/alaw/mulaw, got %q", format)}
		}
		return f, nil
	default:
		return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("unsupported Huawei SIS ASR audio format %q", format)}
	}
}

func (d Driver) Transcribe(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	if req.AudioInfo.Duration.Milliseconds() > maxShortAudioMS {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "AUDIO_TOO_LONG", Message: "Huawei SIS short-audio ASR supports up to 60s audio"}
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, media.MaxFile+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if base64.StdEncoding.EncodedLen(len(raw)) > maxShortAudioB64Bytes {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusRequestEntityTooLarge, Code: "FILE_TOO_LARGE", Message: "Huawei SIS short-audio Base64 payload exceeds 4 MB"}
	}
	wireFmt, err := mapASRFormat(req.AudioInfo.Format.Format, req.AudioInfo.Format.SampleRate, false)
	if err != nil {
		return driver.Transcript{}, err
	}

	c := driver.ApplyExtraBase(req.Extra, "audio_format", "property", "interim_results", "vad_head", "vad_tail", "max_seconds", "need_smooth", "stream_mode")
	c["audio_format"] = wireFmt
	c["property"] = req.Model
	if _, ok := c["need_word_info"]; !ok && req.Timestamps == "word" {
		c["need_word_info"] = "yes"
	}

	var r struct {
		TraceID string `json:"trace_id"`
		Result  struct {
			Text     *string `json:"text"`
			Score    float64 `json:"score"`
			WordInfo []struct {
				Word      string `json:"word"`
				StartTime int64  `json:"start_time"`
				EndTime   int64  `json:"end_time"`
			} `json:"word_info"`
		} `json:"result"`
	}
	if err := d.call(ctx, cfg, "asr/short-audio", map[string]any{"data": raw, "config": c}, &r); err != nil {
		return driver.Transcript{}, err
	}
	if r.Result.Text == nil {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "HUAWEI_ASR_EMPTY", Message: "Huawei SIS returned no transcript"}
	}
	out := driver.Transcript{
		Text:       *r.Result.Text,
		DurationMS: req.AudioInfo.Duration.Milliseconds(),
	}
	for _, w := range r.Result.WordInfo {
		out.Words = append(out.Words, driver.Word{
			Word:    w.Word,
			StartMS: w.StartTime,
			EndMS:   w.EndTime,
		})
	}
	extra := map[string]any{}
	if r.TraceID != "" {
		extra["trace_id"] = r.TraceID
	}
	if r.Result.Score > 0 {
		extra["score"] = r.Result.Score
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out, nil
}
