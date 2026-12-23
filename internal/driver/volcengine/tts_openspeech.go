package volcengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"dolphin/internal/driver"
)

func resolveResourceAndModel(cfg driver.ResolvedConfig, req driver.TTSRequest) (resourceID, reqModel string) {
	resourceID = strings.TrimSpace(cfg.String("resource_id"))
	if v, ok := req.Extra["resource_id"].(string); ok && strings.TrimSpace(v) != "" {
		resourceID = strings.TrimSpace(v)
	}
	if resourceID == "" {
		if req.Model == "seed-tts-1.1" {
			resourceID = "seed-tts-1.0"
		} else {
			resourceID = req.Model
		}
	}
	// Only send req_params.model for explicit ICL 2.0 sub-versions (via extra.model) or legacy seed-tts-1.1.
	if req.Model == "seed-tts-1.1" {
		reqModel = "seed-tts-1.1"
	}
	return resourceID, reqModel
}

var audioParamKeys = map[string]bool{
	"loudness_rate":    true,
	"speech_rate":      true,
	"bit_rate":         true,
	"emotion":          true,
	"emotion_scale":    true,
	"enable_timestamp": true,
	"enable_subtitle":  true,
}

var reqParamKeys = map[string]bool{
	"mix_speaker": true,
	"ssml":        true,
}

func buildVolcPayload(appID, resourceID, reqModel string, req driver.TTSRequest) (map[string]any, error) {
	audioParams := map[string]any{}
	additions := map[string]any{}
	reqParams := map[string]any{}
	rootExtra := map[string]any{}

	// Phase 1: apply explicit container objects first so deterministic flat overrides win cleanly.
	if req.Extra != nil {
		if m, ok := req.Extra["audio_params"].(map[string]any); ok {
			for ak, av := range m {
				if ak != "format" && ak != "sample_rate" {
					audioParams[ak] = av
				}
			}
		}
		if rawAdd, exists := req.Extra["additions"]; exists && rawAdd != nil {
			switch av := rawAdd.(type) {
			case map[string]any:
				for ak, aval := range av {
					additions[ak] = aval
				}
			case string:
				if strings.TrimSpace(av) != "" {
					var parsed map[string]any
					if err := json.Unmarshal([]byte(av), &parsed); err != nil {
						return nil, &driver.ParamError{Field: "extra.additions", Message: "volcengine extra.additions 不是合法 JSON 字符串: " + err.Error()}
					}
					for ak, aval := range parsed {
						additions[ak] = aval
					}
				}
			}
		}
		if m, ok := req.Extra["req_params"].(map[string]any); ok {
			for rk, rv := range m {
				if rk != "text" && rk != "speaker" && rk != "audio_params" && rk != "additions" {
					reqParams[rk] = rv
				}
			}
		}
	}

	// Phase 2: apply flat keys deterministically on top of container keys.
	for k, v := range req.Extra {
		switch k {
		case "resource_id", "format", "sample_rate", "text", "speaker", "audio_params", "additions", "req_params":
			continue
		case "namespace":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				rootExtra["namespace"] = strings.TrimSpace(s)
			}
		case "pitch":
			pp := map[string]any{}
			if existing, ok := additions["post_process"].(map[string]any); ok {
				maps.Copy(pp, existing)
			}
			pp["pitch"] = v
			additions["post_process"] = pp
		case "context_texts":
			if s, ok := v.(string); ok {
				if strings.TrimSpace(s) != "" {
					additions["context_texts"] = []string{s}
				}
			} else {
				additions["context_texts"] = v
			}
		case "model":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				reqParams["model"] = strings.TrimSpace(s)
			}
		default:
			if audioParamKeys[k] {
				audioParams[k] = v
			} else if reqParamKeys[k] {
				reqParams[k] = v
			} else {
				additions[k] = v
			}
		}
	}

	// Phase 3: apply standard gateway fields if not already explicitly overridden.
	if strings.TrimSpace(req.Instructions) != "" && (strings.HasPrefix(resourceID, "seed-tts-2") || strings.HasPrefix(resourceID, "seed-icl-2")) {
		if _, has := additions["context_texts"]; !has {
			additions["context_texts"] = []string{strings.TrimSpace(req.Instructions)}
		}
	}
	if strings.TrimSpace(req.Language) != "" {
		// Never auto-inject explicit_language when explicit_dialect is requested (avoids Volcengine dialect/language conflict).
		if _, hasLang := additions["explicit_language"]; !hasLang {
			if _, hasDialect := additions["explicit_dialect"]; !hasDialect {
				additions["explicit_language"] = strings.TrimSpace(req.Language)
			}
		}
	}

	// Phase 4: enforce gateway-controlled audio & synthesis fields last.
	format := req.Audio.Format
	if format == "opus" {
		format = "ogg_opus"
	}
	audioParams["format"] = format
	audioParams["sample_rate"] = req.Audio.SampleRate
	if format == "pcm" {
		if audioParams["bit_rate"] != nil {
			return nil, &driver.ParamError{Field: "extra.bit_rate", Message: "火山引擎 PCM 格式不支持设置 bit_rate"}
		}
		delete(audioParams, "bit_rate")
	}
	if req.Speed != nil {
		rate := math.Round((*req.Speed - 1) * 100)
		audioParams["speech_rate"] = int(rate)
	}

	reqParams["text"] = req.Input
	reqParams["speaker"] = req.Voice
	reqParams["audio_params"] = audioParams
	if reqModel != "" {
		if _, has := reqParams["model"]; !has {
			reqParams["model"] = reqModel
		}
	}
	if len(additions) > 0 {
		rawAdd, err := json.Marshal(additions)
		if err != nil {
			return nil, &driver.ParamError{Field: "extra.additions", Message: "序列化 additions 失败: " + err.Error()}
		}
		reqParams["additions"] = string(rawAdd)
	}

	uid := appID
	if uid == "" {
		uid = "dolphin"
	}
	out := map[string]any{
		"user":       map[string]string{"uid": uid},
		"req_params": reqParams,
	}
	for k, v := range rootExtra {
		out[k] = v
	}
	return out, nil
}

func (d Driver) synthesizeOpenspeech(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	mode, appID, secret, err := d.resolveModelAuth(req.Model, cfg)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if req.Audio.Channels > 1 {
		return nil, driver.AudioMeta{}, driver.ErrUnsupported
	}
	resourceID, reqModel := resolveResourceAndModel(cfg, req)
	payload, err := buildVolcPayload(appID, resourceID, reqModel, req)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}

	base := d.resolveOpenspeechEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, "/api/v3/tts/unidirectional")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	httpReq, err := http.NewRequestWithContext(streamCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		cancel()
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if mode == "access_token" {
		httpReq.Header.Set("X-Api-App-Id", appID)
		httpReq.Header.Set("X-Api-Access-Key", secret)
	} else {
		httpReq.Header.Set("X-Api-Key", secret)
	}
	httpReq.Header.Set("X-Api-Request-Id", uuid.NewString())
	httpReq.Header.Set("X-Api-Resource-Id", resourceID)

	resp, err := d.Transport.DoStream(httpReq)
	if err != nil {
		cancel()
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if resp.StatusCode/100 != 2 {
		defer cancel()
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, driver.AudioMeta{}, parseVolcError(resp.StatusCode, errBody, resp.Header)
	}

	// Stream NDJSON audio chunks directly through driver.StreamChunks for low-TTFA streaming.
	dec := json.NewDecoder(resp.Body)
	type frame struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
		Data    []byte `json:"data"`
		Header  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"header"`
	}

	audioFmt := req.Audio
	return driver.StreamChunks(
		&audioFmt,
		errors.New("incomplete Doubao synthesis"),
		func() {
			cancel()
			_ = resp.Body.Close()
		},
		func() ([]byte, bool, error) {
			for {
				var f frame
				err := dec.Decode(&f)
				if err == io.EOF {
					return nil, false, io.ErrUnexpectedEOF
				}
				if err != nil {
					return nil, false, errors.New("malformed Doubao audio stream")
				}
				if f.Code == nil && f.Header != nil {
					return nil, false, &driver.UpstreamError{
						Status:  502,
						Code:    fmt.Sprintf("DOUBAO_%d", f.Header.Code),
						Message: f.Header.Message,
					}
				}
				if f.Code == nil {
					return nil, false, errors.New("malformed Doubao audio stream")
				}
				switch *f.Code {
				case 0:
					if len(f.Data) > 0 {
						return f.Data, false, nil
					}
				case 20000000:
					return nil, true, nil
				default:
					return nil, false, &driver.UpstreamError{
						Status:  502,
						Code:    fmt.Sprintf("DOUBAO_%d", *f.Code),
						Message: f.Message,
					}
				}
			}
		},
	)
}
