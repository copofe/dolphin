package aliyun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/upstream"
)

type Driver struct {
	Transport *upstream.Transport
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "aliyun",
		Name:            "阿里云百炼 DashScope",
		Description:     "阿里云百炼语音服务，支持 CosyVoice v2/v3/v3.5、Qwen-Audio 同步/流式/双工合成与 Fun-ASR / Paraformer / Qwen-Audio 实时语音识别",
		Category:        "builtin",
		Homepage:        "https://bailian.console.aliyun.com",
		DefaultEndpoint: "wss://dashscope.aliyuncs.com/api-ws/v1/inference",
		Regions: []driver.RegionOption{
			{ID: "cn-beijing", Label: "中国内地（北京）", Endpoint: "wss://dashscope.aliyuncs.com/api-ws/v1/inference"},
			{ID: "ap-southeast-1", Label: "国际（新加坡）", Endpoint: "wss://dashscope-intl.aliyuncs.com/api-ws/v1/inference"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "api_key", Label: "API Key", Type: "string", Secret: true, Required: true, Placeholder: "sk-...", Hint: "在阿里云百炼控制台获取 DashScope API Key"},
			{Key: "workspace_id", Label: "Workspace ID（可选）", Type: "string", Advanced: true, Placeholder: "企业业务空间 ID，可选"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			DuplexTTS:    true,
			RealtimeASR:  true,
		},
		StaticModels: d.Catalog.Models("aliyun"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("aliyun"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("aliyun", modelID), nil
}

type header struct {
	Action    string `json:"action,omitempty"`
	Task      string `json:"task_id"`
	Streaming string `json:"streaming,omitempty"`
	Event     string `json:"event,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	ErrorMsg  string `json:"error_message,omitempty"`
}

type frame struct {
	Header  header `json:"header"`
	Payload any    `json:"payload"`
}

type session struct {
	socket  upstream.Socket
	id, op  string
	nextSeg int
	pending []driver.StreamEvent
}

func buildRunTaskPayload(start driver.StreamStart) (map[string]any, error) {
	rawExtra := start.Extra
	if start.Operation == "tts" {
		rawExtra = start.TTS.Extra
	}
	params := driver.ApplyExtraBase(rawExtra,
		"format", "sample_rate", "voice", "text_type", "rate", "instruction", "enable_ssml", "language_hints",
		"context", "input", "pitch_rate",
	)
	// Compat alias: map legacy extra.pitch_rate -> parameters.pitch (native pitch wins).
	if rawExtra != nil {
		if _, hasNative := params["pitch"]; !hasNative {
			if pr, ok := rawExtra["pitch_rate"]; ok && pr != nil {
				params["pitch"] = pr
			}
		}
	}

	input := map[string]any{}
	if rawExtra != nil {
		if rawCtx, ok := rawExtra["context"]; ok && rawCtx != nil {
			switch cv := rawCtx.(type) {
			case string:
				trimmed := strings.TrimSpace(cv)
				if trimmed != "" {
					var parsed any
					if json.Unmarshal([]byte(trimmed), &parsed) == nil {
						input["context"] = parsed
					} else {
						input["context"] = []map[string]any{{
							"role":    "user",
							"content": []map[string]string{{"type": "input_text", "text": trimmed}},
						}}
					}
				}
			default:
				input["context"] = cv
			}
		}
		if vocab, ok := rawExtra["vocabulary"]; ok && vocab != nil {
			if s, ok := vocab.(string); ok {
				var parsed map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(s)), &parsed) == nil {
					params["vocabulary"] = parsed
				}
			}
		}
		if lh, ok := rawExtra["language_hints"]; ok && lh != nil {
			switch lv := lh.(type) {
			case string:
				var arr []string
				if json.Unmarshal([]byte(strings.TrimSpace(lv)), &arr) == nil && len(arr) > 0 {
					params["language_hints"] = arr
				} else if trimmed := strings.TrimSpace(lv); trimmed != "" {
					parts := strings.Split(trimmed, ",")
					clean := make([]string, 0, len(parts))
					for _, p := range parts {
						if p = strings.TrimSpace(p); p != "" {
							clean = append(clean, p)
						}
					}
					if len(clean) > 0 {
						params["language_hints"] = clean
					}
				}
			default:
				params["language_hints"] = lv
			}
		}
	}

	audio := start.Audio
	if start.Operation == "tts" && start.TTS.Audio.Format != "" {
		audio = start.TTS.Audio
	}
	if audio.Channels > 1 {
		return nil, driver.ErrUnsupported
	}
	params["format"] = audio.Format
	params["sample_rate"] = audio.SampleRate

	task, function := "tts", "SpeechSynthesizer"
	model := start.Model
	if start.Operation == "tts" {
		if start.TTS.Model != "" {
			model = start.TTS.Model
		}
		params["text_type"] = "PlainText"
		params["voice"] = start.TTS.Voice
		if start.TTS.Speed != nil {
			params["rate"] = *start.TTS.Speed
		}
		if start.TTS.Instructions != "" {
			params["instruction"] = start.TTS.Instructions
		}
		if start.TTS.InputFormat == "ssml" {
			params["enable_ssml"] = true
		}
		if start.TTS.Language != "" {
			params["language_hints"] = []string{start.TTS.Language}
		}
	} else {
		task, function = "asr", "recognition"
		if start.Language != "" {
			params["language_hints"] = []string{start.Language}
		}
		if swf, ok := params["special_word_filter"]; ok && swf != nil {
			if _, isStr := swf.(string); !isStr {
				if b, err := json.Marshal(swf); err == nil {
					params["special_word_filter"] = string(b)
				}
			}
		}
	}

	return map[string]any{
		"task_group": "audio",
		"task":       task,
		"function":   function,
		"model":      model,
		"parameters": params,
		"input":      input,
	}, nil
}

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	apiKey := strings.TrimSpace(cfg.String("api_key"))
	if apiKey == "" {
		return nil, fmt.Errorf("%w: missing aliyun api_key", driver.ErrBadConfig)
	}
	endpoint := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")

	payload, err := buildRunTaskPayload(start)
	if err != nil {
		return nil, err
	}

	taskID := upstream.TaskID()
	h := http.Header{"Authorization": {"Bearer " + apiKey}}
	if wsID := strings.TrimSpace(cfg.String("workspace_id")); wsID != "" {
		h.Set("X-DashScope-WorkSpace", wsID)
	}
	shape, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(handshake, endpoint, h, "aliyun."+start.Operation, endpoint+"\n"+string(shape), taskID)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	st := &session{socket: sock, id: taskID, op: start.Operation}
	if err := st.write(handshake, "run-task", payload); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	ev, err := st.Recv(handshake)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	if ev.Type != "ready" {
		_ = sock.CloseNow()
		return nil, errors.New("DashScope did not acknowledge run-task")
	}
	return st, nil
}

func (s *session) write(ctx context.Context, action string, payload any) error {
	b, err := json.Marshal(frame{Header: header{Action: action, Task: s.id, Streaming: "duplex"}, Payload: payload})
	if err != nil {
		return err
	}
	return s.socket.Write(ctx, websocket.MessageText, b)
}

func (s *session) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		return s.write(ctx, "continue-task", map[string]any{"input": map[string]string{"text": in.Text}})
	case "flush":
		return nil
	case "audio":
		return s.socket.Write(ctx, websocket.MessageBinary, in.Audio)
	case "commit", "finish":
		return s.write(ctx, "finish-task", map[string]any{"input": map[string]any{}})
	case "cancel":
		if s.op == "tts" {
			return s.write(ctx, "finish-task", map[string]any{"input": map[string]string{"directive": "cancel"}})
		}
		return s.Close()
	default:
		return driver.ErrUnsupported
	}
}

func classifyDashScopeStatus(code string) int {
	upper := strings.ToUpper(code)
	switch {
	case strings.Contains(upper, "AUTH") || strings.Contains(upper, "APIKEY") || strings.Contains(upper, "ACCESSDENIED"):
		return 401
	case strings.Contains(upper, "THROTTL") || strings.Contains(upper, "QUOTA") || strings.Contains(upper, "LIMIT"):
		return 429
	case strings.Contains(upper, "INVALID") || strings.Contains(upper, "BADREQUEST") || strings.Contains(upper, "PARAMETER"):
		return 422
	default:
		return 502
	}
}

func (s *session) Recv(ctx context.Context) (driver.StreamEvent, error) {
	for {
		if len(s.pending) > 0 {
			ev := s.pending[0]
			s.pending = s.pending[1:]
			return ev, nil
		}
		typ, b, err := s.socket.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		if typ == websocket.MessageBinary {
			if s.op != "tts" {
				return driver.StreamEvent{}, errors.New("unexpected binary frame on ASR session")
			}
			return driver.StreamEvent{Type: "audio", Audio: b}, nil
		}
		var msg struct {
			Header  header `json:"header"`
			Payload struct {
				Output struct {
					Sentence struct {
						ID        *int   `json:"sentence_id"`
						Text      string `json:"text"`
						Heartbeat bool   `json:"heartbeat"`
						StartMS   *int64 `json:"begin_time"`
						EndMS     *int64 `json:"end_time"`
						First     bool   `json:"sentence_begin"`
						Final     bool   `json:"sentence_end"`
						Words     []struct {
							Text    string `json:"text"`
							StartMS int64  `json:"begin_time"`
							EndMS   int64  `json:"end_time"`
						} `json:"words"`
					} `json:"sentence"`
				} `json:"output"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, err
		}
		if msg.Header.Task != "" && msg.Header.Task != s.id {
			return driver.StreamEvent{}, errors.New("unexpected upstream task ID")
		}
		switch msg.Header.Event {
		case "task-started":
			return driver.StreamEvent{Type: "ready"}, nil
		case "task-finished":
			return driver.StreamEvent{Type: "done"}, nil
		case "task-failed":
			return driver.StreamEvent{}, &driver.UpstreamError{
				Status:  classifyDashScopeStatus(msg.Header.ErrorCode),
				Code:    msg.Header.ErrorCode,
				Message: fmt.Sprintf("DashScope task failed (%s): %s %s", s.id, msg.Header.ErrorCode, msg.Header.ErrorMsg),
			}
		case "result-generated":
			x := msg.Payload.Output.Sentence
			if x.Heartbeat {
				continue
			}
			if s.op == "tts" {
				for _, w := range x.Words {
					if w.Text != "" {
						s.pending = append(s.pending, driver.StreamEvent{
							Type:    "alignment",
							Text:    w.Text,
							StartMS: w.StartMS,
							EndMS:   w.EndMS,
						})
					}
				}
				continue
			}
			var seg string
			if x.ID != nil {
				seg = strconv.Itoa(*x.ID)
			} else {
				if x.First || s.nextSeg == 0 {
					s.nextSeg++
				}
				seg = strconv.Itoa(s.nextSeg)
			}
			var startMS, endMS int64
			if x.StartMS != nil {
				startMS = *x.StartMS
			}
			if x.EndMS != nil {
				endMS = *x.EndMS
			}
			ev := driver.StreamEvent{Type: "partial", SegmentID: seg, Text: x.Text, StartMS: startMS, EndMS: endMS}
			if len(x.Words) > 0 {
				ev.Extra = map[string]any{"words": x.Words}
			}
			if x.First {
				s.pending = append(s.pending, driver.StreamEvent{Type: "vad_start", SegmentID: seg, StartMS: startMS})
			}
			if x.Final {
				ev.Type = "final"
				s.pending = append(s.pending, driver.StreamEvent{Type: "vad_end", SegmentID: seg, EndMS: endMS})
			}
			s.pending = append(s.pending, ev)
		}
	}
}

func (s *session) Close() error { return s.socket.CloseNow() }

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	st, err := d.OpenStream(ctx, cfg, driver.StreamStart{
		Operation: "tts",
		Mode:      "stream",
		Model:     req.Model,
		TTS:       req,
		Audio:     req.Audio,
		Language:  req.Language,
		Extra:     req.Extra,
	})
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	return driver.StreamFromSession(ctx, st, req.Input, req.Audio)
}

func (d Driver) Transcribe(_ context.Context, _ driver.ResolvedConfig, _ driver.ASRRequest) (driver.Transcript, error) {
	return driver.Transcript{}, driver.ErrUnsupported
}
