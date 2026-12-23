package tencent

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func randomNonce() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	n := uint64(binary.BigEndian.Uint32(b[:]))%900000000 + 100000000
	return strconv.FormatUint(n, 10)
}

type asrWSStream struct {
	socket   upstream.Socket
	finished bool
	pending  []driver.StreamEvent
}

func asrVoiceFormatCode(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "pcm", "":
		return "1"
	case "speex":
		return "4"
	case "silk":
		return "6"
	case "mp3":
		return "8"
	case "opus", "ogg-opus":
		return "10"
	case "wav":
		return "12"
	case "m4a":
		return "14"
	case "aac":
		return "16"
	default:
		return "1"
	}
}

func (d Driver) openASRStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if start.Mode != "" && start.Mode != "realtime" {
		return nil, driver.ErrUnsupported
	}
	if d.Catalog != nil {
		if m, ok := d.Catalog.Model("tencent", start.Model); ok && !slices.Contains(m.Modes, "realtime") {
			return nil, driver.ErrUnsupported
		}
	}
	secretID := strings.TrimSpace(cfg.String("secret_id"))
	secretKey := strings.TrimSpace(cfg.String("secret_key"))
	if secretID == "" || secretKey == "" {
		return nil, fmt.Errorf("%w: tencent requires secret_id and secret_key", driver.ErrBadConfig)
	}
	appID, err := requireAppID(cfg)
	if err != nil {
		return nil, err
	}
	u, err := resolveAppIDEndpoint(cfg, "wss://asr.cloud.tencent.com/asr/v2/<appid>", "/asr/v2", appID)
	if err != nil {
		return nil, err
	}
	if err := driver.ToWSScheme(u); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Unix()
	params := map[string]string{
		"secretid":          secretID,
		"timestamp":         strconv.FormatInt(now, 10),
		"expired":           strconv.FormatInt(now+3600, 10),
		"nonce":             randomNonce(),
		"engine_model_type": start.Model,
		"voice_id":          driver.RandomHex(12),
		"voice_format":      asrVoiceFormatCode(start.Audio.Format),
	}
	if token := strings.TrimSpace(cfg.String("token")); token != "" {
		params["token"] = token
	}
	if start.Model == "16k_zh_en_speaker_2.0" {
		params["result_mod"] = "1"
	}
	for k, v := range start.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "secretid", "timestamp", "expired", "nonce", "signature", "token", "engine_model_type", "voice_id", "voice_format":
			continue
		}
		params[k] = formatQueryScalar(v)
	}
	rawQuery := buildSortedRawQuery(params)
	params["signature"] = hmacSHA1Base64(secretKey, u.Host+u.Path+"?"+rawQuery)
	u.RawQuery = buildEncodedQuery(params)

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u.String(), nil)
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	// Read initial handshake frame.
	_, b, err := sock.Read(initCtx)
	if err != nil {
		_ = sock.CloseNow()
		return nil, err
	}
	var ack struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(b, &ack); err != nil || ack.Code != 0 {
		_ = sock.CloseNow()
		if err != nil {
			return nil, fmt.Errorf("decode Tencent ASR handshake: %w", err)
		}
		return nil, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_ASR_WS_%d", ack.Code), Message: ack.Message}
	}
	return &asrWSStream{socket: sock}, nil
}

func (s *asrWSStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		return s.socket.Write(ctx, websocket.MessageBinary, in.Audio)
	case "commit":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"type":"end"}`))
	case "cancel":
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *asrWSStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		_, b, err := s.socket.Read(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return driver.StreamEvent{}, io.ErrUnexpectedEOF
			}
			var ce websocket.CloseError
			if errors.As(err, &ce) && ce.Code == websocket.StatusNormalClosure {
				return driver.StreamEvent{}, io.ErrUnexpectedEOF
			}
			return driver.StreamEvent{}, err
		}
		var msg struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Final   int    `json:"final"`
			Result  *struct {
				SliceType    int    `json:"slice_type"`
				Index        int    `json:"index"`
				StartTime    int64  `json:"start_time"`
				EndTime      int64  `json:"end_time"`
				VoiceTextStr string `json:"voice_text_str"`
				SpeakerId    any    `json:"speaker_id"`
				WordList     []any  `json:"word_list"`
			} `json:"result"`
			Sentences *struct {
				SentenceList []struct {
					SpeakerID    any    `json:"speaker_id"`
					Sentence     string `json:"sentence"`
					SentenceType int    `json:"sentence_type"`
					SentenceID   int    `json:"sentence_id"`
					StartTime    int64  `json:"start_time"`
					EndTime      int64  `json:"end_time"`
				} `json:"sentence_list"`
			} `json:"sentences"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Tencent ASR WS frame: %w", err)
		}
		if msg.Code != 0 {
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: fmt.Sprintf("TENCENT_ASR_WS_%d", msg.Code), Message: msg.Message}
		}
		if msg.Final == 1 {
			s.finished = true
		}
		if msg.Sentences != nil {
			for _, sent := range msg.Sentences.SentenceList {
				if sent.Sentence == "" {
					continue
				}
				evType := "partial"
				if sent.SentenceType == 1 {
					evType = "final"
				}
				spk := ""
				if sent.SpeakerID != nil {
					spk = formatQueryScalar(sent.SpeakerID)
				}
				s.pending = append(s.pending, driver.StreamEvent{
					Type:      evType,
					SegmentID: strconv.Itoa(sent.SentenceID),
					Text:      sent.Sentence,
					StartMS:   sent.StartTime,
					EndMS:     sent.EndTime,
					Speaker:   spk,
				})
			}
		}
		if msg.Result != nil && msg.Result.VoiceTextStr != "" {
			evType := "partial"
			if msg.Result.SliceType == 2 {
				evType = "final"
			}
			spk := ""
			if msg.Result.SpeakerId != nil {
				spk = formatQueryScalar(msg.Result.SpeakerId)
			}
			ev := driver.StreamEvent{
				Type:      evType,
				SegmentID: strconv.Itoa(msg.Result.Index),
				Text:      msg.Result.VoiceTextStr,
				StartMS:   msg.Result.StartTime,
				EndMS:     msg.Result.EndTime,
				Speaker:   spk,
			}
			if len(msg.Result.WordList) > 0 {
				ev.Extra = map[string]any{"words": msg.Result.WordList}
			}
			s.pending = append(s.pending, ev)
		}
		if len(s.pending) > 0 {
			ev := s.pending[0]
			s.pending = s.pending[1:]
			return ev, nil
		}
		if s.finished {
			return driver.StreamEvent{Type: "done"}, nil
		}
	}
}

func (s *asrWSStream) Close() error { return s.socket.CloseNow() }
