package baidu

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

type ttsWSStream struct {
	socket   upstream.Socket
	finished bool
}

func (d Driver) openTTSWS(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "stream" && start.Mode != "duplex" {
		return nil, driver.ErrUnsupported
	}
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("baidu", start.TTS.Model); ok && !slices.Contains(m.Modes, "stream") && !slices.Contains(m.Modes, "duplex") {
			return nil, driver.ErrUnsupported
		}
	}
	aue, err := mapBaiduAUE(start.TTS.Audio)
	if err != nil {
		return nil, err
	}
	base := resolveBaiduBase(cfg, "wss://aip.baidubce.com/ws/2.0/speech/publiccloudspeech/v1/tts")
	ep, err := driver.Endpoint(base, "/ws/2.0/speech/publiccloudspeech/v1/tts")
	if err != nil {
		return nil, err
	}
	endpoint, headers, err := d.applyBearerOrQueryToken(ctx, cfg, start.TTS.Model, ep)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if err := driver.ToWSScheme(u); err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("per", start.TTS.Voice)
	u.RawQuery = q.Encode()

	spd := 5
	if start.TTS.Speed != nil {
		spd = int(math.Round(*start.TTS.Speed))
	}
	pit := toIntVal(start.TTS.Extra["pitch"], 5)
	vol := toIntVal(start.TTS.Extra["volume"], 5)
	if isBasicVoice(start.TTS.Voice) && vol > 9 {
		return nil, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "Baidu basic voices support volume 0..9 only"}
	}
	audioCtrl := map[string]any{"sampling_rate": start.TTS.Audio.SampleRate}
	if aigcObj, ok := start.TTS.Extra["aigc"].(map[string]any); ok && len(aigcObj) > 0 {
		audioCtrl["AIGC"] = aigcObj
	} else if prop := strings.TrimSpace(fmt.Sprint(start.TTS.Extra["aigc_content_propagator"])); start.TTS.Extra["aigc_content_propagator"] != nil && prop != "" {
		pid := strings.TrimSpace(fmt.Sprint(start.TTS.Extra["aigc_propagate_id"]))
		if start.TTS.Extra["aigc_propagate_id"] == nil {
			pid = ""
		}
		audioCtrl["AIGC"] = map[string]string{"ContentPropagator": prop, "PropagateID": pid}
	}
	acBytes, _ := json.Marshal(audioCtrl)

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), headers)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	payload := driver.ApplyExtraBase(start.TTS.Extra, "spd", "pit", "vol", "aue", "audio_ctrl", "pitch", "volume", "aigc", "aigc_content_propagator", "aigc_propagate_id")
	payload["spd"] = spd
	payload["pit"] = pit
	payload["vol"] = vol
	payload["aue"] = aue
	payload["audio_ctrl"] = string(acBytes)
	startFrame, _ := json.Marshal(map[string]any{
		"type":    "system.start",
		"payload": payload,
	})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	_, b, err := sock.Read(initCtx)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	var ack struct {
		Type    string `json:"type"`
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(b, &ack); err != nil || ack.Type != "system.started" || ack.Code != 0 {
		_ = sock.CloseNow()
		if ack.Code != 0 {
			return nil, classifyBaiduErr(ack.Code, ack.Message, "")
		}
		return nil, fmt.Errorf("Baidu TTS WS start rejected (type=%q)", ack.Type)
	}
	return &ttsWSStream{socket: sock}, nil
}

func (s *ttsWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "text":
		b, _ := json.Marshal(map[string]any{"type": "text", "payload": map[string]string{"text": in.Text}})
		return s.socket.Write(ctx, websocket.MessageText, b)
	case "flush":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"system.finish"}`))
	case "cancel":
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *ttsWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		k, b, err := s.socket.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		if k == websocket.MessageBinary {
			return driver.StreamEvent{Type: "audio", Audio: b}, nil
		}
		var msg struct {
			Type    string `json:"type"`
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Baidu TTS WS frame: %w", err)
		}
		switch msg.Type {
		case "system.finished":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		case "system.error":
			return driver.StreamEvent{}, classifyBaiduErr(msg.Code, msg.Message, "")
		default:
			if msg.Code != 0 {
				return driver.StreamEvent{}, classifyBaiduErr(msg.Code, msg.Message, "")
			}
		}
	}
}

func (s *ttsWSStream) Close() error { return s.socket.CloseNow() }
