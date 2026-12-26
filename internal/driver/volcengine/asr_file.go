package volcengine

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"dolphin/internal/driver"
	"dolphin/internal/media"
)

const (
	aucFlashPath            = "/api/v3/auc/bigmodel/recognize/flash"
	saucNoStreamPath        = "/api/v3/sauc/bigmodel_nostream"
	defaultAUCFlashResource = "volc.bigasr.auc_turbo"
	defaultSAUCResource     = "volc.seedasr.sauc.duration"
	maxAUCFlashBytes        = 100 << 20
	saucChunkBytes          = 16 << 10
)

var errVolcSilentAudio = errors.New("volcengine silent audio")

func applyASRAuthHeaders(h http.Header, mode, appID, secret, resourceID string) {
	if mode == "access_token" {
		// Legacy Volcengine ASR auth uses X-Api-App-Key + X-Api-Access-Key (distinct from TTS X-Api-App-Id).
		h.Set("X-Api-App-Key", appID)
		h.Set("X-Api-Access-Key", secret)
	} else {
		h.Set("X-Api-Key", secret)
	}
	h.Set("X-Api-Resource-Id", resourceID)
	h.Set("X-Api-Request-Id", uuid.NewString())
}

func resolveASRResourceID(extra map[string]any, fallback string) string {
	if v, ok := extra["resource_id"].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func mapVolcASRCode(code int, msg string, retryAfter time.Duration) error {
	switch code {
	case 20000000:
		return nil
	case 20000003:
		return errVolcSilentAudio
	}
	status := http.StatusBadGateway
	switch code {
	case 45000001, 45000002, 45000006, 45000091, 45000130, 45000132, 45000151:
		status = http.StatusUnprocessableEntity
	case 45000081:
		status = http.StatusRequestTimeout
	case 45000131:
		status = http.StatusTooManyRequests
	case 55000000, 55000001, 55000031:
		status = http.StatusServiceUnavailable
	case 55001010, 55001011:
		status = http.StatusGatewayTimeout
	}
	if msg == "" {
		msg = fmt.Sprintf("Volcengine ASR failed with status code %d", code)
	}
	return &driver.UpstreamError{
		Status:     status,
		Code:       fmt.Sprintf("DOUBAO_ASR_%d", code),
		Message:    msg,
		RetryAfter: retryAfter,
	}
}

func normalizeVolcASRFormat(format string) (wireFmt, codec string) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "opus", "ogg", "ogg-opus", "ogg_opus":
		return "ogg", "opus"
	case "mp3", "mpeg":
		return "mp3", "raw"
	case "wav":
		return "wav", "raw"
	case "pcm", "":
		return "pcm", "raw"
	default:
		return strings.ToLower(strings.TrimSpace(format)), "raw"
	}
}

func serializeJSONString(field string, v any) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", &driver.ParamError{Field: field, Message: fmt.Sprintf("序列化 %s 失败: %v", field, err)}
	}
	return string(raw), nil
}

func buildVolcASRRequestSection(req driver.ASRRequest, allowDiarize bool) (map[string]any, error) {
	extra := driver.ApplyExtraBase(req.Extra, "resource_id", "user", "audio", "model_name", "data", "url", "format", "codec", "rate", "bits", "channel")
	reqObj := map[string]any{}
	corpus := map[string]any{}

	for k, v := range extra {
		if v == nil {
			continue
		}
		switch k {
		case "boosting_table_id", "boosting_table_name", "correct_table_id", "correct_table_name",
			"regex_correct_table_id", "regex_correct_table_name":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				corpus[k] = strings.TrimSpace(s)
			}
		case "corpus_context":
			s, err := serializeJSONString("extra.corpus_context", v)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(s) != "" {
				corpus["context"] = s
			}
		case "sensitive_words_filter":
			s, err := serializeJSONString("extra.sensitive_words_filter", v)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(s) != "" {
				reqObj["sensitive_words_filter"] = s
			}
		case "corpus":
			if m, ok := v.(map[string]any); ok {
				for ck, cv := range m {
					if ck == "context" && cv != nil {
						s, err := serializeJSONString("extra.corpus.context", cv)
						if err != nil {
							return nil, err
						}
						corpus["context"] = s
					} else if cv != nil {
						corpus[ck] = cv
					}
				}
			}
		default:
			reqObj[k] = v
		}
	}

	if boolValue(reqObj["enable_auto_lang"]) && len(corpus) > 0 {
		return nil, &driver.ParamError{Field: "extra.enable_auto_lang", Message: "enable_auto_lang 与热词/上下文 (corpus) 互斥，不能同时设置"}
	}
	if len(corpus) > 0 {
		reqObj["corpus"] = corpus
	}

	if req.Timestamps == "segment" || req.Timestamps == "word" {
		reqObj["show_utterances"] = true
	}
	if allowDiarize && req.Diarize {
		reqObj["enable_speaker_info"] = true
		reqObj["show_utterances"] = true
	}
	reqObj["model_name"] = "bigmodel"
	return reqObj, nil
}

type volcASRWord struct {
	Text      string `json:"text"`
	StartTime int64  `json:"start_time"`
	EndTime   int64  `json:"end_time"`
}

type volcASRUtterance struct {
	Text           string        `json:"text"`
	TranslatedText string        `json:"translated_text"`
	StartTime      int64         `json:"start_time"`
	EndTime        int64         `json:"end_time"`
	Definite       bool          `json:"definite"`
	Words          []volcASRWord `json:"words"`
	Additions      map[string]any `json:"additions"`
}

type volcASRResponseBody struct {
	AudioInfo struct {
		Duration int64 `json:"duration"`
	} `json:"audio_info"`
	Result struct {
		Text           string             `json:"text"`
		TranslatedText string             `json:"translated_text"`
		Utterances     []volcASRUtterance `json:"utterances"`
		Additions      map[string]any     `json:"additions"`
	} `json:"result"`
	Error string `json:"error"`
}

func (b volcASRResponseBody) toTranscript(req driver.ASRRequest) driver.Transcript {
	dur := b.AudioInfo.Duration
	if dur == 0 {
		dur = req.AudioInfo.Duration.Milliseconds()
	}
	out := driver.Transcript{
		Text:       b.Result.Text,
		Language:   req.Language,
		DurationMS: dur,
	}
	wantSegments := req.Timestamps == "segment" || req.Timestamps == "word" || req.Diarize
	wantWords := req.Timestamps == "word"

	var uttExtras []map[string]any
	for _, u := range b.Result.Utterances {
		spk := ""
		if u.Additions != nil {
			if s, ok := u.Additions["speaker_id"].(string); ok && s != "" {
				spk = s
			} else if s, ok := u.Additions["speaker"].(string); ok && s != "" {
				spk = s
			}
		}
		if wantSegments {
			out.Segments = append(out.Segments, driver.Segment{
				StartMS: u.StartTime,
				EndMS:   u.EndTime,
				Text:    u.Text,
				Speaker: spk,
			})
		}
		if wantWords {
			for _, w := range u.Words {
				out.Words = append(out.Words, driver.Word{
					StartMS: w.StartTime,
					EndMS:   w.EndTime,
					Word:    w.Text,
					Speaker: spk,
				})
			}
		}
		if u.TranslatedText != "" || len(u.Additions) > 0 {
			item := map[string]any{}
			if u.TranslatedText != "" {
				item["translated_text"] = u.TranslatedText
			}
			for _, key := range []string{"emotion", "gender", "age", "speech_rate", "volume", "channel_id", "language"} {
				if v, ok := u.Additions[key]; ok && v != nil && v != "" {
					item[key] = v
				}
			}
			if len(item) > 0 {
				uttExtras = append(uttExtras, item)
			}
		}
	}
	extra := map[string]any{}
	if b.Result.TranslatedText != "" {
		extra["translated_text"] = b.Result.TranslatedText
	}
	if len(uttExtras) > 0 {
		extra["utterance_additions"] = uttExtras
	}
	if len(extra) > 0 {
		out.Extra = extra
	}
	return out
}

func (d Driver) transcribeFlash(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	mode, appID, secret, err := d.resolveModelAuth(req.Model, cfg)
	if err != nil {
		return driver.Transcript{}, err
	}
	raw, err := driver.ReadLimitedAudio(req.Reader, maxAUCFlashBytes, "豆包录音文件识别极速版音频超出 100 MB 上限")
	if err != nil {
		return driver.Transcript{}, err
	}
	if len(raw) == 0 {
		return driver.Transcript{}, &driver.ParamError{Field: "file", Message: "上传音频不能为空"}
	}

	reqObj, err := buildVolcASRRequestSection(req, false)
	if err != nil {
		return driver.Transcript{}, err
	}
	wireFmt, codec := normalizeVolcASRFormat(req.AudioInfo.Format.Format)
	audioObj := map[string]any{
		"data":   base64.StdEncoding.EncodeToString(raw),
		"format": wireFmt,
	}
	if codec == "opus" {
		audioObj["codec"] = "opus"
	}
	if lang := strings.TrimSpace(req.Language); lang != "" {
		audioObj["language"] = lang
	}
	uid := appID
	if uid == "" {
		uid = "dolphin"
	}
	payload := map[string]any{
		"user":    map[string]string{"uid": uid},
		"audio":   audioObj,
		"request": reqObj,
	}

	base := d.resolveOpenspeechEndpoint(cfg)
	endpoint, err := driver.Endpoint(base, aucFlashPath)
	if err != nil {
		return driver.Transcript{}, err
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return driver.Transcript{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyASRAuthHeaders(httpReq.Header, mode, appID, secret, resolveASRResourceID(req.Extra, defaultAUCFlashResource))
	httpReq.Header.Set("X-Api-Sequence", "-1")

	res, err := d.Transport.Do(httpReq, 32<<20)
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return driver.Transcript{}, parseVolcError(res.Status, res.Body, res.Header)
	}
	if rawCode := strings.TrimSpace(res.Header.Get("X-Api-Status-Code")); rawCode != "" {
		code, convErr := strconv.Atoi(rawCode)
		if convErr == nil {
			if cerr := mapVolcASRCode(code, strings.TrimSpace(res.Header.Get("X-Api-Message")), res.RetryAfter); cerr != nil {
				if errors.Is(cerr, errVolcSilentAudio) {
					return driver.Transcript{
						Text:       "",
						Language:   req.Language,
						DurationMS: req.AudioInfo.Duration.Milliseconds(),
					}, nil
				}
				return driver.Transcript{}, cerr
			}
		}
	}
	var parsed volcASRResponseBody
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return driver.Transcript{}, fmt.Errorf("decode Doubao flash ASR response: %w", err)
	}
	return parsed.toTranscript(req), nil
}

// --- SAUC binary WebSocket protocol (bigmodel_nostream) ---

const (
	saucProtoVersion    byte = 0x01
	saucHeaderSizeWords byte = 0x01

	saucMsgClientFull  byte = 0x01
	saucMsgClientAudio byte = 0x02
	saucMsgServerFull  byte = 0x09
	saucMsgServerError byte = 0x0f

	saucFlagPosSeq     byte = 0x01
	saucFlagNegWithSeq byte = 0x03

	saucSerNone byte = 0x00
	saucSerJSON byte = 0x01

	saucCompNone byte = 0x00
	saucCompGZIP byte = 0x01
)

func gzipCompress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gzipDecompress(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, 32<<20))
}

func buildSAUCBinaryFrame(msgType, flags, ser, comp byte, seq int32, payload []byte) ([]byte, error) {
	body := payload
	if comp == saucCompGZIP {
		var err error
		body, err = gzipCompress(payload)
		if err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	buf.Grow(12 + len(body))
	buf.WriteByte((saucProtoVersion << 4) | saucHeaderSizeWords)
	buf.WriteByte((msgType << 4) | (flags & 0x0f))
	buf.WriteByte((ser << 4) | (comp & 0x0f))
	buf.WriteByte(0x00)
	_ = binary.Write(&buf, binary.BigEndian, seq)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(body)))
	buf.Write(body)
	return buf.Bytes(), nil
}

type saucParsedFrame struct {
	code          int
	isLastPackage bool
	payload       volcASRResponseBody
}

func parseSAUCBinaryFrame(raw []byte) (saucParsedFrame, error) {
	if len(raw) < 4 {
		return saucParsedFrame{}, errors.New("truncated Doubao SAUC binary frame")
	}
	headerBytes := int(raw[0]&0x0f) * 4
	if headerBytes < 4 || len(raw) < headerBytes {
		return saucParsedFrame{}, errors.New("invalid Doubao SAUC header size")
	}
	msgType := raw[1] >> 4
	flags := raw[1] & 0x0f
	ser := raw[2] >> 4
	comp := raw[2] & 0x0f
	rest := raw[headerBytes:]

	var out saucParsedFrame
	if flags&0x01 != 0 {
		if len(rest) < 4 {
			return saucParsedFrame{}, errors.New("truncated Doubao SAUC sequence")
		}
		rest = rest[4:]
	}
	if flags&0x02 != 0 {
		out.isLastPackage = true
	}
	if flags&0x04 != 0 {
		if len(rest) < 4 {
			return saucParsedFrame{}, errors.New("truncated Doubao SAUC event")
		}
		rest = rest[4:]
	}

	var payloadSize uint32
	switch msgType {
	case saucMsgServerFull:
		if len(rest) < 4 {
			return saucParsedFrame{}, errors.New("truncated Doubao SAUC payload size")
		}
		payloadSize = binary.BigEndian.Uint32(rest[:4])
		rest = rest[4:]
	case saucMsgServerError:
		if len(rest) < 8 {
			return saucParsedFrame{}, errors.New("truncated Doubao SAUC error frame")
		}
		out.code = int(binary.BigEndian.Uint32(rest[:4]))
		payloadSize = binary.BigEndian.Uint32(rest[4:8])
		rest = rest[8:]
	default:
		return saucParsedFrame{}, fmt.Errorf("unexpected Doubao SAUC message type %d", msgType)
	}
	if uint32(len(rest)) < payloadSize {
		return saucParsedFrame{}, errors.New("truncated Doubao SAUC payload")
	}
	payload := rest[:payloadSize]
	if len(payload) == 0 {
		return out, nil
	}
	if comp == saucCompGZIP {
		var err error
		payload, err = gzipDecompress(payload)
		if err != nil {
			return saucParsedFrame{}, fmt.Errorf("decompress Doubao SAUC payload: %w", err)
		}
	}
	if ser == saucSerJSON || msgType == saucMsgServerError {
		if err := json.Unmarshal(payload, &out.payload); err != nil && msgType != saucMsgServerError {
			return saucParsedFrame{}, fmt.Errorf("decode Doubao SAUC JSON: %w", err)
		}
		if out.payload.Error == "" && msgType == saucMsgServerError {
			out.payload.Error = strings.TrimSpace(string(payload))
		}
	}
	return out, nil
}

func (d Driver) transcribeNoStream(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest) (driver.Transcript, error) {
	mode, appID, secret, err := d.resolveModelAuth(req.Model, cfg)
	if err != nil {
		return driver.Transcript{}, err
	}
	raw, err := driver.ReadLimitedAudio(req.Reader, media.MaxFile, "音频文件超出网关上限")
	if err != nil {
		return driver.Transcript{}, err
	}
	if len(raw) == 0 {
		return driver.Transcript{}, &driver.ParamError{Field: "file", Message: "上传音频不能为空"}
	}

	reqObj, err := buildVolcASRRequestSection(req, true)
	if err != nil {
		return driver.Transcript{}, err
	}
	wireFmt, codec := normalizeVolcASRFormat(req.AudioInfo.Format.Format)
	rate := req.AudioInfo.Format.SampleRate
	if rate <= 0 {
		rate = 16000
	}
	channels := req.AudioInfo.Format.Channels
	if channels <= 0 {
		channels = 1
	}
	audioObj := map[string]any{
		"format":  wireFmt,
		"codec":   codec,
		"rate":    rate,
		"bits":    16,
		"channel": channels,
	}
	if lang := strings.TrimSpace(req.Language); lang != "" {
		audioObj["language"] = lang
	}
	uid := appID
	if uid == "" {
		uid = "dolphin"
	}
	fullJSON, err := json.Marshal(map[string]any{
		"user":    map[string]string{"uid": uid},
		"audio":   audioObj,
		"request": reqObj,
	})
	if err != nil {
		return driver.Transcript{}, err
	}

	wsURL, err := d.resolveOpenspeechWSURL(cfg, saucNoStreamPath)
	if err != nil {
		return driver.Transcript{}, err
	}
	headers := http.Header{}
	applyASRAuthHeaders(headers, mode, appID, secret, resolveASRResourceID(req.Extra, defaultSAUCResource))

	dialCtx, cancelDial := context.WithTimeout(ctx, 10*time.Second)
	sock, err := d.Transport.Dial(dialCtx, wsURL, headers)
	cancelDial()
	if err != nil {
		return driver.Transcript{}, driver.MapUpstreamErr(err)
	}
	defer sock.CloseNow()

	// 1. Send full client request (seq=1) and wait for initial server ACK.
	initFrame, err := buildSAUCBinaryFrame(saucMsgClientFull, saucFlagPosSeq, saucSerJSON, saucCompGZIP, 1, fullJSON)
	if err != nil {
		return driver.Transcript{}, err
	}
	if err := sock.Write(ctx, websocket.MessageBinary, initFrame); err != nil {
		return driver.Transcript{}, err
	}
	if _, ackRaw, err := sock.Read(ctx); err != nil {
		return driver.Transcript{}, err
	} else {
		ack, perr := parseSAUCBinaryFrame(ackRaw)
		if perr != nil {
			return driver.Transcript{}, perr
		}
		if ack.code != 0 {
			if cerr := mapVolcASRCode(ack.code, ack.payload.Error, 0); cerr != nil && !errors.Is(cerr, errVolcSilentAudio) {
				return driver.Transcript{}, cerr
			}
		}
	}

	// 2. Stream audio chunks concurrently while reading responses until is_last_package.
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	sendErrCh := make(chan error, 1)
	go func() {
		var seq int32 = 2
		for offset := 0; offset < len(raw); {
			end := offset + saucChunkBytes
			isLast := end >= len(raw)
			if isLast {
				end = len(raw)
			}
			flags := saucFlagPosSeq
			frameSeq := seq
			if isLast {
				flags = saucFlagNegWithSeq
				frameSeq = -seq
			}
			frame, ferr := buildSAUCBinaryFrame(saucMsgClientAudio, flags, saucSerNone, saucCompGZIP, frameSeq, raw[offset:end])
			if ferr != nil {
				sendErrCh <- ferr
				return
			}
			if werr := sock.Write(streamCtx, websocket.MessageBinary, frame); werr != nil {
				sendErrCh <- werr
				return
			}
			offset = end
			seq++
		}
		sendErrCh <- nil
	}()

	var lastBody volcASRResponseBody
	for {
		_, msgRaw, rerr := sock.Read(streamCtx)
		if rerr != nil {
			cancelStream()
			if serr := <-sendErrCh; serr != nil && ctx.Err() == nil {
				return driver.Transcript{}, serr
			}
			return driver.Transcript{}, rerr
		}
		parsed, perr := parseSAUCBinaryFrame(msgRaw)
		if perr != nil {
			cancelStream()
			return driver.Transcript{}, perr
		}
		if parsed.code != 0 {
			cancelStream()
			cerr := mapVolcASRCode(parsed.code, parsed.payload.Error, 0)
			if errors.Is(cerr, errVolcSilentAudio) {
				return driver.Transcript{
					Text:       "",
					Language:   req.Language,
					DurationMS: req.AudioInfo.Duration.Milliseconds(),
				}, nil
			}
			return driver.Transcript{}, cerr
		}
		lastBody = parsed.payload
		if parsed.isLastPackage {
			cancelStream()
			return lastBody.toTranscript(req), nil
		}
	}
}
