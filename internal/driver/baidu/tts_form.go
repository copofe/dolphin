package baidu

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dolphin/internal/driver"
)

func (d Driver) synthesizeForm(ctx context.Context, cfg driver.ResolvedConfig, req driver.TTSRequest) (io.ReadCloser, driver.AudioMeta, error) {
	modelID := req.Model
	if modelID == "" {
		modelID = "text2audio"
	}
	authMode, err := d.resolveModelAuth(modelID, cfg)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	var tok string
	if authMode == "oauth" {
		tok, err = d.oauthToken(ctx, cfg)
		if err != nil {
			return nil, driver.AudioMeta{}, err
		}
	}
	aue, err := mapBaiduAUE(req.Audio)
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	per, err := strconv.Atoi(strings.TrimSpace(req.Voice))
	if err != nil {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: fmt.Sprintf("Baidu text2audio voice (per) must be integer, got %q", req.Voice)}
	}
	spd := 5
	if req.Speed != nil {
		spd = int(math.Round(*req.Speed))
	}
	pit := toIntVal(req.Extra["pitch"], 5)
	vol := toIntVal(req.Extra["volume"], 5)
	if isBasicVoice(req.Voice) && vol > 9 {
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: http.StatusUnprocessableEntity, Code: "INVALID_PARAMS", Message: "Baidu basic voices (0/1/3/4) support volume 0..9 only"}
	}

	form := url.Values{
		"tex":  {url.QueryEscape(req.Input)},
		"cuid": {resolveCUID(cfg)},
		"ctp":  {"1"},
		"lan":  {"zh"},
		"per":  {strconv.Itoa(per)},
		"spd":  {strconv.Itoa(spd)},
		"pit":  {strconv.Itoa(pit)},
		"vol":  {strconv.Itoa(vol)},
		"aue":  {strconv.Itoa(aue)},
	}
	if authMode == "oauth" {
		form.Set("tok", tok)
	}
	audioCtrl := map[string]any{"sampling_rate": req.Audio.SampleRate}
	if aigcObj, ok := req.Extra["aigc"].(map[string]any); ok && len(aigcObj) > 0 {
		audioCtrl["AIGC"] = aigcObj
	} else if prop := strings.TrimSpace(fmt.Sprint(req.Extra["aigc_content_propagator"])); req.Extra["aigc_content_propagator"] != nil && prop != "" {
		pid := strings.TrimSpace(fmt.Sprint(req.Extra["aigc_propagate_id"]))
		if req.Extra["aigc_propagate_id"] == nil {
			pid = ""
		}
		audioCtrl["AIGC"] = map[string]string{
			"ContentPropagator": prop,
			"PropagateID":       pid,
		}
	}
	if b, err := json.Marshal(audioCtrl); err == nil {
		form.Set("audio_ctrl", string(b))
	}
	if emo := strings.TrimSpace(fmt.Sprint(req.Extra["emotion"])); req.Extra["emotion"] != nil && emo != "" {
		if b, err := json.Marshal(map[string]string{"emo": emo}); err == nil {
			form.Set("text_ctrl", string(b))
		}
	}
	for k, v := range req.Extra {
		if v == nil {
			continue
		}
		switch k {
		case "tex", "tok", "cuid", "ctp", "lan", "per", "spd", "pit", "vol", "aue", "audio_ctrl", "text_ctrl",
			"pitch", "volume", "aigc", "aigc_content_propagator", "aigc_propagate_id", "emotion":
			continue
		}
		switch val := v.(type) {
		case map[string]any, []any, []string:
			if b, err := json.Marshal(val); err == nil {
				form.Set(k, string(b))
			}
		default:
			form.Set(k, fmt.Sprint(v))
		}
	}

	base := resolveBaiduBase(cfg, "https://tsn.baidu.com")
	u, err := driver.Endpoint(base, "/text2audio")
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	encoded := form.Encode()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(encoded))
	if err != nil {
		return nil, driver.AudioMeta{}, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if authMode == "api_key" {
		httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.String("api_key")))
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
			ErrNo  int    `json:"err_no"`
			ErrMsg string `json:"err_msg"`
			SN     string `json:"sn"`
		}
		if json.Unmarshal(res.Body, &errJSON) == nil && errJSON.ErrNo != 0 {
			return nil, driver.AudioMeta{}, classifyBaiduErr(errJSON.ErrNo, errJSON.ErrMsg, errJSON.SN)
		}
		return nil, driver.AudioMeta{}, &driver.UpstreamError{Status: 502, Code: "BAIDU_NON_AUDIO", Message: strings.TrimSpace(string(res.Body))}
	}
	rc, meta := driver.BytesReader(res.Body, req.Audio)
	return rc, meta, nil
}
