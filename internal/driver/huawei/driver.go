package huawei

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

const (
	maxShortAudioB64Bytes = 4 << 20
	maxShortAudioMS       = 60000
)

type Driver struct {
	Transport *upstream.Transport
	Tokens    *upstream.TokenManager
	Catalog   *driver.CatalogStore
}

func (d Driver) Manifest() driver.Manifest {
	return driver.Manifest{
		ID:              "huawei",
		Name:            "华为云语音交互 SIS",
		Description:     "华为云 SIS 语音合成（短文本 HTTP / 实时 RTTS）与语音识别（短音频 HTTP / 实时连续流式），支持静态 Token 或 IAM 自动换取",
		Category:        "builtin",
		Homepage:        "https://console.huaweicloud.com/sis",
		DefaultEndpoint: "https://sis-ext.cn-north-4.myhuaweicloud.com",
		Regions: []driver.RegionOption{
			{ID: "cn-north-4", Label: "华北-北京四", Endpoint: "https://sis-ext.cn-north-4.myhuaweicloud.com"},
			{ID: "cn-east-3", Label: "华东-上海一", Endpoint: "https://sis-ext.cn-east-3.myhuaweicloud.com"},
			{ID: "ap-southeast-3", Label: "亚太-新加坡（国际站）", Endpoint: "https://sis-ext.ap-southeast-3.myhuaweicloud.com"},
			{ID: "me-east-1", Label: "中东-利雅得（国际站）", Endpoint: "https://sis-ext.me-east-1.myhuaweicloud.com"},
		},
		ConfigSchema: []driver.ConfigField{
			{Key: "project_id", Label: "项目 ID (project_id)", Type: "string", Required: true, Placeholder: "华为云我的凭证 → 项目列表"},
			{Key: "auth_token", Label: "静态 X-Auth-Token（与下方 IAM 账密二选一）", Type: "string", Secret: true, Placeholder: "输入静态 Token 或留空改用 IAM 自动换取"},
			{Key: "iam_endpoint", Label: "IAM 端点（可选覆盖）", Type: "string", Advanced: true, Placeholder: "留空按区域自动推导（利雅得需手动填写）"},
			{Key: "iam_domain", Label: "IAM 租户名 (domain)", Type: "string", Advanced: true},
			{Key: "iam_username", Label: "IAM 用户名", Type: "string", Advanced: true},
			{Key: "iam_password", Label: "IAM 密码", Type: "string", Secret: true, Advanced: true},
			{Key: "enterprise_project_id", Label: "企业项目 ID（可选）", Type: "string", Advanced: true, Placeholder: "Enterprise-Project-Id"},
		},
		Capabilities: driver.Capabilities{
			StreamingTTS: true,
			RealtimeASR:  true,
		},
		StaticModels: d.Catalog.Models("huawei"),
	}
}

func (d Driver) ListModels(_ context.Context, _ driver.ResolvedConfig) ([]driver.ModelSpec, error) {
	return d.Catalog.Models("huawei"), nil
}

func (d Driver) ListVoices(_ context.Context, _ driver.ResolvedConfig, modelID string) ([]driver.VoiceSpec, error) {
	return d.Catalog.Voices("huawei", modelID), nil
}

func (d Driver) token(ctx context.Context, cfg driver.ResolvedConfig) (string, error) {
	if static := strings.TrimSpace(cfg.String("auth_token")); static != "" {
		return static, nil
	}
	domain := strings.TrimSpace(cfg.String("iam_domain"))
	username := strings.TrimSpace(cfg.String("iam_username"))
	password := strings.TrimSpace(cfg.String("iam_password"))
	projectID := strings.TrimSpace(cfg.String("project_id"))
	if domain == "" || username == "" || password == "" {
		return "", fmt.Errorf("%w: huawei requires auth_token or IAM credentials", driver.ErrBadConfig)
	}
	iamEndpoint := strings.TrimSpace(cfg.String("iam_endpoint"))
	if iamEndpoint == "" {
		region := strings.TrimSpace(cfg.Region)
		if region == "" {
			region = "cn-north-4"
		}
		if region == "me-east-1" {
			return "", fmt.Errorf("%w: huawei me-east-1 requires explicit iam_endpoint or static auth_token", driver.ErrBadConfig)
		}
		iamEndpoint = "https://iam." + region + ".myhuaweicloud.com"
	}
	endpoint, err := driver.Endpoint(iamEndpoint, "/v3/auth/tokens")
	if err != nil {
		return "", err
	}
	cacheKey := fmt.Sprintf("%s/%x/%s", cfg.KeyID, sha256.Sum256([]byte(endpoint+"|"+domain+":"+username+":"+password)), projectID)
	return d.Tokens.Get(ctx, cacheKey, func(ctx context.Context) (upstream.Token, error) {
		payload := map[string]any{
			"auth": map[string]any{
				"identity": map[string]any{
					"methods":  []string{"password"},
					"password": map[string]any{"user": map[string]any{"name": username, "password": password, "domain": map[string]string{"name": domain}}},
				},
				"scope": map[string]any{"project": map[string]string{"id": projectID}},
			},
		}
		req, _, err := upstream.JSONRequest(ctx, endpoint, "", payload)
		if err != nil {
			return upstream.Token{}, err
		}
		res, val, err := d.Transport.DoPrivateWithHeader(req, "huawei.iam", 1<<20, "X-Subject-Token")
		if err != nil {
			return upstream.Token{}, driver.MapUpstreamErr(err)
		}
		if res.Status/100 != 2 {
			return upstream.Token{}, &driver.UpstreamError{Status: res.Status, Code: "HUAWEI_IAM_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
		}
		var out struct {
			Token struct {
				ExpiresAt time.Time `json:"expires_at"`
			} `json:"token"`
		}
		if json.Unmarshal(res.Body, &out) != nil || val == "" || out.Token.ExpiresAt.IsZero() {
			return upstream.Token{}, errors.New("malformed Huawei IAM response (missing token or expires_at)")
		}
		return upstream.Token{Value: val, Expiry: out.Token.ExpiresAt}, nil
	})
}

func (d Driver) authHeaders(ctx context.Context, cfg driver.ResolvedConfig) (http.Header, error) {
	tok, err := d.token(ctx, cfg)
	if err != nil {
		return nil, err
	}
	h := http.Header{"X-Auth-Token": {tok}}
	if epID := strings.TrimSpace(cfg.String("enterprise_project_id")); epID != "" {
		h.Set("Enterprise-Project-Id", epID)
	}
	return h, nil
}

func (d Driver) resolveSISURL(cfg driver.ResolvedConfig, path string, asWS bool) (string, error) {
	projectID := strings.TrimSpace(cfg.String("project_id"))
	if projectID == "" || strings.ContainsAny(projectID, "/?#") {
		return "", fmt.Errorf("%w: invalid Huawei project_id", driver.ErrBadConfig)
	}
	base := driver.ResolveRegionEndpoint(d.Manifest(), cfg.Region, cfg.BaseURL, "")
	ep, err := driver.Endpoint(base, "/v1/"+url.PathEscape(projectID)+"/"+strings.TrimLeft(path, "/"))
	if err != nil {
		return "", err
	}
	if !asWS {
		return ep, nil
	}
	u, err := url.Parse(ep)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("%w: invalid Huawei endpoint scheme %q", driver.ErrBadConfig, u.Scheme)
	}
	return u.String(), nil
}

func (d Driver) call(ctx context.Context, cfg driver.ResolvedConfig, path string, body, out any) error {
	u, err := d.resolveSISURL(cfg, path, false)
	if err != nil {
		return err
	}
	h, err := d.authHeaders(ctx, cfg)
	if err != nil {
		return err
	}
	req, data, err := upstream.JSONRequest(ctx, u, "", body)
	if err != nil {
		return err
	}
	for k, vals := range h {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	res, err := d.Transport.Do(req, "huawei."+path, u+"\n"+string(data), 48<<20)
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		code, msg := "HUAWEI_HTTP_ERROR", strings.TrimSpace(string(res.Body))
		var sisErr struct {
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
		}
		if json.Unmarshal(res.Body, &sisErr) == nil && sisErr.ErrorCode != "" {
			code = sisErr.ErrorCode
			if sisErr.ErrorMsg != "" {
				msg = sisErr.ErrorMsg
			}
		}
		return &driver.UpstreamError{Status: res.Status, Code: code, Message: msg, RetryAfter: res.RetryAfter}
	}
	return json.Unmarshal(res.Body, out)
}

func mapSpeedToSIS(speed float64) (int, error) {
	if math.IsNaN(speed) || math.IsInf(speed, 0) || speed <= 0 {
		return 0, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "Huawei TTS speed must be a finite positive number"}
	}
	val := int(math.Round(500 * math.Log2(speed)))
	if val < -500 {
		val = -500
	}
	if val > 500 {
		val = 500
	}
	return val, nil
}

func mapTTSFormat(format string, isWS bool) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if !isWS {
		switch f {
		case "wav", "mp3", "pcm":
			return f, nil
		default:
			return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei HTTP TTS only supports wav/mp3/pcm, got %q", format)}
		}
	}
	switch f {
	case "pcm", "alaw", "mp3":
		return f, nil
	case "mulaw", "ulaw":
		return "ulaw", nil
	default:
		return "", &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Huawei RTTS WS only supports pcm/alaw/mulaw/mp3, got %q", format)}
	}
}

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

func (d Driver) Synthesize(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	wireFmt, err := mapTTSFormat(req.Audio.Format, false)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	c := driver.ApplyExtraBase(req.Extra, "audio_format", "sample_rate", "property", "speed", "subtitle")
	c["audio_format"] = wireFmt
	c["sample_rate"] = strconv.Itoa(req.Audio.SampleRate)
	if strings.TrimSpace(req.Voice) != "" {
		c["property"] = req.Voice
	}
	if req.Speed != nil {
		sisSpeed, err := mapSpeedToSIS(*req.Speed)
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
		c["speed"] = sisSpeed
	}
	var out struct {
		TraceID string `json:"trace_id"`
		Result  struct {
			Data []byte `json:"data"`
		} `json:"result"`
	}
	if err := d.call(ctx, cfg, "tts", map[string]any{"text": req.Input, "config": c}, &out); err != nil {
		return nil, driver.AudioMeta{}, err
	}
	if len(out.Result.Data) == 0 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "HUAWEI_EMPTY_AUDIO", Message: "Huawei SIS returned no audio"}
	}
	rc, meta := driver.BytesReader(out.Result.Data, req.Audio)
	return rc, meta, nil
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

func (d Driver) OpenStream(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	switch start.Operation {
	case "tts":
		return d.openRTTS(ctx, cfg, start)
	case "asr":
		return d.openRASR(ctx, cfg, start)
	default:
		return nil, driver.ErrUnsupported
	}
}

type rttsStream struct {
	mu       sync.Mutex
	driver   Driver
	cfg      driver.ResolvedConfig
	req      driver.TTSRequest
	socket   upstream.Socket
	finished bool
	pending  []driver.StreamEvent
}

func (d Driver) openRTTS(_ context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	if _, err := mapTTSFormat(start.TTS.Audio.Format, true); err != nil {
		return nil, err
	}
	return &rttsStream{
		driver: d,
		cfg:    cfg,
		req:    start.TTS,
	}, nil
}

func (s *rttsStream) startSession(ctx context.Context, text string) error {
	u, err := s.driver.resolveSISURL(s.cfg, "rtts", true)
	if err != nil {
		return err
	}
	h, err := s.driver.authHeaders(ctx, s.cfg)
	if err != nil {
		return err
	}
	wireFmt, err := mapTTSFormat(s.req.Audio.Format, true)
	if err != nil {
		return err
	}
	c := driver.ApplyExtraBase(s.req.Extra, "audio_format", "sample_rate", "property", "speed")
	c["audio_format"] = wireFmt
	c["sample_rate"] = strconv.Itoa(s.req.Audio.SampleRate)
	if strings.TrimSpace(s.req.Voice) != "" {
		c["property"] = s.req.Voice
	}
	if s.req.Speed != nil {
		sisSpeed, err := mapSpeedToSIS(*s.req.Speed)
		if err != nil {
			return err
		}
		c["speed"] = sisSpeed
	}
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := s.driver.Transport.Dial(initCtx, u, h, "huawei.rtts", u+"/"+s.req.Voice, "")
	if err != nil {
		return driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{
		"command": "START",
		"text":    text,
		"config":  c,
	})
	if err := sock.Write(initCtx, websocket.MessageText, startFrame); err != nil {
		_ = sock.CloseNow()
		return err
	}
	s.socket = sock
	return nil
}

func (s *rttsStream) Send(ctx context.Context, in driver.StreamInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch in.Type {
	case "text":
		if s.socket == nil {
			return s.startSession(ctx, in.Text)
		}
		return nil
	case "flush", "finish":
		return nil
	case "cancel":
		if s.socket != nil {
			return s.socket.CloseNow()
		}
		return nil
	default:
		return driver.ErrUnsupported
	}
}

func (s *rttsStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.finished {
		return driver.StreamEvent{Type: "done"}, nil
	}
	s.mu.Lock()
	sock := s.socket
	s.mu.Unlock()
	if sock == nil {
		return driver.StreamEvent{Type: "done"}, nil
	}
	for {
		k, b, err := sock.Read(ctx)
		if err != nil {
			return driver.StreamEvent{}, err
		}
		if k == websocket.MessageBinary {
			return driver.StreamEvent{Type: "audio", Audio: b}, nil
		}
		var msg struct {
			RespType  string `json:"resp_type"`
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
			Result    []struct {
				Word      string `json:"word"`
				StartTime int64  `json:"start_time"`
				EndTime   int64  `json:"end_time"`
			} `json:"result"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Huawei RTTS frame: %w", err)
		}
		switch msg.RespType {
		case "START", "EVENT":
			continue
		case "RESULT":
			for _, item := range msg.Result {
				s.pending = append(s.pending, driver.StreamEvent{
					Type:    "alignment",
					Text:    item.Word,
					StartMS: item.StartTime,
					EndMS:   item.EndTime,
				})
			}
			if len(s.pending) > 0 {
				ev := s.pending[0]
				s.pending = s.pending[1:]
				return ev, nil
			}
		case "END":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		case "ERROR", "FATAL_ERROR":
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: msg.ErrorCode, Message: msg.ErrorMsg}
		}
	}
}

func (s *rttsStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.socket != nil {
		return s.socket.CloseNow()
	}
	return nil
}

type rasrStream struct {
	socket   upstream.Socket
	finished bool
	pending  []driver.StreamEvent
}

func (d Driver) openRASR(ctx context.Context, cfg driver.ResolvedConfig, start driver.StreamStart) (driver.StreamSession, error) {
	wireFmt, err := mapASRFormat(start.Audio.Format, start.Audio.SampleRate, true)
	if err != nil {
		return nil, err
	}
	wsPath := "rasr/continue-stream"
	if mode, ok := start.Extra["stream_mode"].(string); ok {
		switch mode {
		case "short":
			wsPath = "rasr/short-stream"
		case "sentence":
			wsPath = "rasr/sentence-stream"
		}
	}
	u, err := d.resolveSISURL(cfg, wsPath, true)
	if err != nil {
		return nil, err
	}
	h, err := d.authHeaders(ctx, cfg)
	if err != nil {
		return nil, err
	}
	c := driver.ApplyExtraBase(start.Extra, "audio_format", "property", "auto_language_detect", "stream_mode")
	c["audio_format"] = wireFmt
	c["property"] = start.Model
	if _, ok := c["interim_results"]; !ok {
		c["interim_results"] = "yes"
	}

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sock, err := d.Transport.Dial(initCtx, u, h, "huawei.rasr", u+"/"+start.Model, "")
	if err != nil {
		return nil, driver.MapUpstreamErr(err)
	}
	startFrame, _ := json.Marshal(map[string]any{
		"command": "START",
		"config":  c,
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
		RespType  string `json:"resp_type"`
		ErrorCode string `json:"error_code"`
		ErrorMsg  string `json:"error_msg"`
	}
	if err := json.Unmarshal(b, &ack); err != nil || ack.RespType != "START" {
		_ = sock.CloseNow()
		if ack.ErrorCode != "" {
			return nil, &driver.UpstreamError{Status: 502, Code: ack.ErrorCode, Message: ack.ErrorMsg}
		}
		return nil, fmt.Errorf("Huawei RASR START not acknowledged (resp_type=%q)", ack.RespType)
	}
	return &rasrStream{socket: sock}, nil
}

func (s *rasrStream) Send(ctx context.Context, in driver.StreamInput) error {
	switch in.Type {
	case "audio":
		if len(in.Audio) == 0 {
			return nil
		}
		return s.socket.Write(ctx, websocket.MessageBinary, in.Audio)
	case "commit":
		return nil
	case "finish":
		return s.socket.Write(ctx, websocket.MessageText, []byte(`{"command":"END","cancel":false}`))
	case "cancel":
		_ = s.socket.Write(ctx, websocket.MessageText, []byte(`{"command":"END","cancel":true}`))
		return s.socket.CloseNow()
	default:
		return driver.ErrUnsupported
	}
}

func (s *rasrStream) Recv(ctx context.Context) (driver.StreamEvent, error) {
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
			return driver.StreamEvent{}, err
		}
		var msg struct {
			RespType  string `json:"resp_type"`
			Event     string `json:"event"`
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
			Segments  []struct {
				Index     int   `json:"index"`
				StartTime int64 `json:"start_time"`
				EndTime   int64 `json:"end_time"`
				IsFinal   bool  `json:"is_final"`
				Result    struct {
					Text string `json:"text"`
				} `json:"result"`
			} `json:"segments"`
		}
		if err := json.Unmarshal(b, &msg); err != nil {
			return driver.StreamEvent{}, fmt.Errorf("decode Huawei RASR frame: %w", err)
		}
		switch msg.RespType {
		case "START":
			continue
		case "EVENT":
			switch msg.Event {
			case "VOICE_START":
				return driver.StreamEvent{Type: "vad_start"}, nil
			case "VOICE_END":
				return driver.StreamEvent{Type: "vad_end"}, nil
			}
			continue
		case "RESULT":
			for _, seg := range msg.Segments {
				if seg.Result.Text == "" {
					continue
				}
				evType := "partial"
				if seg.IsFinal {
					evType = "final"
				}
				s.pending = append(s.pending, driver.StreamEvent{
					Type:      evType,
					SegmentID: strconv.Itoa(seg.Index),
					Text:      seg.Result.Text,
					StartMS:   seg.StartTime,
					EndMS:     seg.EndTime,
				})
			}
			if len(s.pending) > 0 {
				ev := s.pending[0]
				s.pending = s.pending[1:]
				return ev, nil
			}
		case "END":
			s.finished = true
			return driver.StreamEvent{Type: "done"}, nil
		case "ERROR", "FATAL_ERROR":
			return driver.StreamEvent{}, &driver.UpstreamError{Status: 502, Code: msg.ErrorCode, Message: msg.ErrorMsg}
		}
	}
}

func (s *rasrStream) Close() error { return s.socket.CloseNow() }
