package baidu

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/media"
)

func (d Driver) transcribeHTTP(ctx context.Context, cfg driver.ResolvedConfig, req driver.ASRRequest, isPro bool) (driver.Transcript, error) {
	pid, err := strconv.Atoi(req.Model)
	if err != nil {
		return driver.Transcript{}, driver.ErrUnsupported
	}
	if req.AudioInfo.Duration > 60*time.Second {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "AUDIO_TOO_LONG", Message: "Baidu short ASR supports up to 60s audio"}
	}
	raw, err := io.ReadAll(io.LimitReader(req.Reader, media.MaxFile+1))
	if err != nil {
		return driver.Transcript{}, err
	}
	if int64(len(raw)) > media.MaxFile {
		return driver.Transcript{}, &driver.UpstreamError{Status: http.StatusRequestEntityTooLarge, Code: "FILE_TOO_LARGE", Message: "Baidu ASR audio exceeds gateway limit"}
	}

	path := "/server_api"
	if isPro {
		path = "/pro_api"
	}
	base := resolveBaiduBase(cfg, "https://vop.baidu.com")
	endpoint, err := driver.Endpoint(base, path)
	if err != nil {
		return driver.Transcript{}, err
	}

	authMode, err := d.resolveModelAuth(req.Model, cfg)
	if err != nil {
		return driver.Transcript{}, err
	}
	var headers http.Header
	var bodyToken string
	if authMode == "api_key" {
		headers = driver.Bearer(strings.TrimSpace(cfg.String("api_key")))
	} else {
		bodyToken, err = d.oauthToken(ctx, cfg)
		if err != nil {
			return driver.Transcript{}, err
		}
	}

	p := driver.ApplyExtraBase(req.Extra, "format", "rate", "channel", "cuid", "len", "speech", "dev_pid", "token", "lm_id")
	if (pid == 1537 || pid == 80001) && req.Extra["lm_id"] != nil {
		p["lm_id"] = toIntVal(req.Extra["lm_id"], 0)
	}
	p["format"] = req.AudioInfo.Format.Format
	p["rate"] = req.AudioInfo.Format.SampleRate
	p["channel"] = 1
	p["cuid"] = resolveCUID(cfg)
	p["len"] = len(raw)
	p["speech"] = raw
	p["dev_pid"] = pid
	if bodyToken != "" {
		p["token"] = bodyToken
	}

	var r struct {
		Code   *int     `json:"err_no"`
		Msg    string   `json:"err_msg"`
		SN     string   `json:"sn"`
		Result []string `json:"result"`
	}
	if err := driver.JSONPost(ctx, d.Transport, endpoint, "baidu.asr", headers, p, &r); err != nil {
		return driver.Transcript{}, err
	}
	if r.Code == nil {
		return driver.Transcript{}, &driver.UpstreamError{Status: 502, Code: "BAIDU_ASR_INVALID", Message: "missing err_no in Baidu ASR response"}
	}
	if *r.Code != 0 {
		return driver.Transcript{}, classifyBaiduErr(*r.Code, r.Msg, r.SN)
	}
	text := ""
	if len(r.Result) > 0 {
		text = r.Result[0]
	}
	return driver.Transcript{
		Text:       text,
		DurationMS: req.AudioInfo.Duration.Milliseconds(),
	}, nil
}
