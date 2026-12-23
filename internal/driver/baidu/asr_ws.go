package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

type asrWSStream struct {
	socket      upstream.Socket
	finished    bool
	maxChunk    int // 200ms PCM16LE upper bound
	targetChunk int // 160ms PCM16LE chunk size
}

func (d Driver) openASRWS(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "realtime" {
		return nil, driver.ErrUnsupported
	}
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("baidu", start.Model); ok && !slices.Contains(m.Modes, "realtime") {
			return nil, driver.ErrUnsupported
		}
	}
	isQianfan := d.modelProtocol(start.Model) == "asr_qianfan_ws"
	var u *url.URL
	var headers http.Header
	var startData map[string]any

	sample := start.Audio.SampleRate
	if sample == 0 {
		sample = 16000
	}

	if isQianfan {
		base := resolveBaiduBase(cfg, "wss://aip.baidubce.com/ws/2.0/speech/publiccloudspeech/v1/asr")
		ep, err := driver.Endpoint(base, "/ws/2.0/speech/publiccloudspeech/v1/asr")
		if err != nil {
			return nil, err
		}
		endpoint, h, err := d.applyBearerOrQueryToken(ctx, cfg, start.Model, ep)
		if err != nil {
			return nil, err
		}
		u, err = url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		headers = h
		startData = driver.ApplyExtraBase(start.Extra, "model", "format", "sample")
		startData["model"] = start.Model
		startData["format"] = "pcm"
		startData["sample"] = sample
	} else {
		pid, err := strconv.Atoi(start.Model)
		if err != nil {
			return nil, driver.ErrUnsupported
		}
		if _, err := d.resolveModelAuth(start.Model, cfg); err != nil {
			return nil, err
		}
		appIDStr := strings.TrimSpace(cfg.String("app_id"))
		appID, err := strconv.Atoi(appIDStr)
		if err != nil || appID <= 0 {
			return nil, fmt.Errorf("%w: baidu classic realtime ASR requires numeric app_id", driver.ErrBadConfig)
		}
		appKey := strings.TrimSpace(cfg.String("client_id"))
		if appKey == "" {
			return nil, fmt.Errorf("%w: baidu classic realtime ASR requires client_id (appkey)", driver.ErrBadConfig)
		}
		base := resolveBaiduBase(cfg, "wss://vop.baidu.com/realtime_asr")
		if parsed, parseErr := url.Parse(base); parseErr == nil && (parsed.Path == "/server_api" || parsed.Path == "/pro_api") {
			parsed.Path = "/realtime_asr"
			base = parsed.String()
		}
		ep, err := driver.Endpoint(base, "/realtime_asr")
		if err != nil {
			return nil, err
		}
		u, err = url.Parse(ep)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		if !q.Has("sn") {
			q.Set("sn", randomSN())
		}
		u.RawQuery = q.Encode()
		startData = driver.ApplyExtraBase(start.Extra, "appid", "appkey", "dev_pid", "cuid", "format", "sample", "lm_id", "user")
		startData["appid"] = appID
		startData["appkey"] = appKey
		startData["dev_pid"] = pid
		startData["cuid"] = resolveCUID(cfg)
		startData["format"] = "pcm"
		startData["sample"] = 16000
		if start.Extra["lm_id"] != nil {
			startData["lm_id"] = toIntVal(start.Extra["lm_id"], 0)
		}
		user := ""
		if start.Extra["user"] != nil {
			user = strings.TrimSpace(fmt.Sprint(start.Extra["user"]))
		}
		if pid == 15376 && user == "" {
			return nil, &driver.ParamError{Field: "extra.user", Message: "Baidu model 15376 requires extra.user"}
		}
		if user != "" {
			startData["user"] = user
		}
	}

	if err := driver.ToWSScheme(u); err != nil {
		return nil, err
	}
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), headers)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{"type": "START", "data": startData})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	sr := sample
	if !isQianfan {
		sr = 16000
	}
	return &asrWSStream{
		socket:      sock,
		maxChunk:    sr * 2 * 200 / 1000,
		targetChunk: sr * 2 * 160 / 1000,
	}, nil
}

func (s *asrWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		if s.maxChunk <= 0 || len(in.Audio) <= s.maxChunk {
			return s.socket.Write(ctx, websocket.MessageBinary, in.Audio)
		}
		for off := 0; off < len(in.Audio); {
			rem := len(in.Audio) - off
			n := s.targetChunk
			if rem <= s.maxChunk {
				n = rem
			} else if rem-n < s.targetChunk/8 {
				// Avoid leaving a tiny <20ms trailing sliver when splitting a large client frame.
				n = (rem / 2) &^ 1
			}
			if err := s.socket.Write(ctx, websocket.MessageBinary, in.Audio[off:off+n]); err != nil {
				return err
			}
			off += n
		}
		return nil
	case "commit":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"FINISH"}`))
	case "cancel":
		_ = s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"CANCEL"}`))
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *asrWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		_, b, err := s.socket.Read(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			var ce websocket.CloseError
			if errors.As(err, &ce) && ce.Code == websocket.StatusNormalClosure {
				s.finished = true
				return driver.StreamEvent{Type: "done"}, nil
			}
			return driver.StreamEvent{}, err
		}
		var msg struct {
			Type      string `json:"type"`
			ErrNo     int    `json:"err_no"`
			ErrMsg    string `json:"err_msg"`
			SN        string `json:"sn"`
			Result    string `json:"result"`
			StartTime int64  `json:"start_time"`
			EndTime   int64  `json:"end_time"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Baidu ASR WS frame: %w", err)
		}
		if msg.ErrNo != 0 && msg.ErrNo != -3005 {
			return driver.StreamEvent{}, classifyBaiduErr(msg.ErrNo, msg.ErrMsg, msg.SN)
		}
		switch msg.Type {
		case "HEARTBEAT":
			continue
		case "MID_TEXT":
			return driver.StreamEvent{
				Type:    "partial",
				Text:    msg.Result,
				StartMS: msg.StartTime,
				EndMS:   msg.EndTime,
			}, nil
		case "FIN_TEXT":
			return driver.StreamEvent{
				Type:    "final",
				Text:    msg.Result,
				StartMS: msg.StartTime,
				EndMS:   msg.EndTime,
			}, nil
		case "FINISH", "FIN_FINISH":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		}
	}
}

func (s *asrWSStream) Close() error { return s.socket.CloseNow() }
