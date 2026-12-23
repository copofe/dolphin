package baidu

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"dolphin/internal/driver"
	"dolphin/internal/upstream"
)

func (d Driver) synthesizeJSON(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	fmtLower := strings.ToLower(req.Audio.Format)
	if (fmtLower == "mp3" || fmtLower == "wav") && req.Audio.SampleRate == 8000 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Code:    "INVALID_PARAMS",
			Message: fmt.Sprintf("Baidu JSON TTS %s only supports 16000/24000 Hz, got 8000", fmtLower),
		}
	}

	p := driver.ApplyExtraBase(req.Extra, "text", "voice", "format", "sample_rate", "speed", "lang", "metadata_content_propagator", "metadata_propagate_id")
	if _, hasMeta := p["metadata"]; !hasMeta {
		if prop := strings.TrimSpace(fmt.Sprint(req.Extra["metadata_content_propagator"])); req.Extra["metadata_content_propagator"] != nil && prop != "" {
			pid := strings.TrimSpace(fmt.Sprint(req.Extra["metadata_propagate_id"]))
			if req.Extra["metadata_propagate_id"] == nil {
				pid = ""
			}
			p["metadata"] = map[string]string{
				"ContentPropagator": prop,
				"PropagateID":       pid,
			}
		}
	}
	p["text"] = req.Input
	p["voice"] = req.Voice
	p["format"] = fmtLower
	p["sample_rate"] = req.Audio.SampleRate
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "zh"
	} else if strings.HasPrefix(strings.ToLower(lang), "en") {
		lang = "en"
	} else {
		lang = "zh"
	}
	p["lang"] = lang
	if req.Speed != nil {
		p["speed"] = *req.Speed
	}

	base := resolveBaiduBase(cfg, "https://aip.baidubce.com")
	u, err := driver.Endpoint(base, "/rest/2.0/speech/publiccloudspeech/v1/tts")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	endpoint, h, err := d.applyBearerOrQueryToken(ctx, cfg, req.Model, u)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq, _, err := upstream.JSONRequest(ctx, endpoint, "", p)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	for k := range h {
		httpReq.Header.Set(k, h.Get(k))
	}
	res, err := d.Transport.Do(httpReq, 48<<20)
	if err != nil {
		return nil, driver.AudioMeta{}, driver.MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: res.Status, Code: "BAIDU_HTTP_ERROR", Message: strings.TrimSpace(string(res.Body)), RetryAfter: res.RetryAfter}
	}
	if !strings.HasPrefix(res.ContentType, "audio/") && res.ContentType != "application/octet-stream" {
		var errJSON struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			ErrNo   int    `json:"err_no"`
			ErrMsg  string `json:"err_msg"`
			SN      string `json:"sn"`
		}
		if json.Unmarshal(res.Body, &errJSON) == nil {
			if errJSON.Code != 0 {
				return nil, driver.AudioMeta{}, classifyBaiduErr(errJSON.Code, errJSON.Message, errJSON.SN)
			}
			if errJSON.ErrNo != 0 {
				return nil, driver.AudioMeta{}, classifyBaiduErr(errJSON.ErrNo, errJSON.ErrMsg, errJSON.SN)
			}
		}
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "BAIDU_NON_AUDIO", Message: strings.TrimSpace(string(res.Body))}
	}
	rc, meta := driver.BytesReader(res.Body, req.Audio)
	return rc, meta, nil
}
