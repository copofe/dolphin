package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"voice-gateway/internal/media"
	"voice-gateway/internal/upstream"
)

func Endpoint(base, path string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: invalid endpoint URL %q", ErrBadConfig, base)
	}
	if path == "" || path == "/" {
		u.Path = strings.TrimRight(u.Path, "/")
		return u.String(), nil
	}
	want := "/" + strings.TrimLeft(path, "/")
	cur := strings.TrimRight(u.Path, "/")
	switch {
	case cur == want || strings.HasSuffix(cur, want):
		u.Path = cur
	case cur != "" && strings.HasPrefix(want, cur+"/"):
		u.Path = want
	default:
		u.Path = cur + want
	}
	return u.String(), nil
}

func Bearer(token string) http.Header {
	h := http.Header{}
	if s := strings.TrimSpace(token); s != "" {
		h.Set("Authorization", "Bearer "+s)
	}
	return h
}

func ContentTypeForFormat(format string) string {
	switch strings.ToLower(format) {
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "opus":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	case "pcm", "alaw", "mulaw":
		return "audio/pcm"
	default:
		return "application/octet-stream"
	}
}

func MapUpstreamErr(err error) error {
	if err == nil {
		return nil
	}
	var he *upstream.HTTPError
	if errors.As(err, &he) {
		return &UpstreamError{Status: he.Status, Code: "UPSTREAM_HTTP_ERROR", Message: he.Error(), RetryAfter: he.After}
	}
	return err
}

func JSONPost(ctx context.Context, tr *upstream.Transport, endpoint, op string, headers http.Header, payload, dst any) error {
	req, data, err := upstream.JSONRequest(ctx, endpoint, "", payload)
	if err != nil {
		return err
	}
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	res, err := tr.Do(req, op, endpoint+"\n"+string(data), 48<<20)
	if err != nil {
		return MapUpstreamErr(err)
	}
	if res.Status/100 != 2 {
		return &UpstreamError{
			Status:     res.Status,
			Code:       "UPSTREAM_HTTP_ERROR",
			Message:    truncateMsg(res.Body),
			RetryAfter: res.RetryAfter,
		}
	}
	if dst == nil {
		return nil
	}
	return json.Unmarshal(res.Body, dst)
}

func BytesReader(b []byte, f media.Format) (io.ReadCloser, AudioMeta) {
	return io.NopCloser(bytes.NewReader(b)), AudioMeta{
		Format:      f,
		ContentType: ContentTypeForFormat(f.Format),
	}
}

// StreamFromSession converts a bidirectional TTS stream session into a true streaming io.ReadCloser
// so HTTP clients receive the first audio bytes immediately without full-utterance buffering.
func StreamFromSession(ctx context.Context, session StreamSession, input string, f media.Format) (io.ReadCloser, AudioMeta, error) {
	if err := session.Send(ctx, StreamInput{Type: "text", Text: input}); err != nil {
		_ = session.Close()
		return nil, AudioMeta{}, err
	}
	if err := session.Send(ctx, StreamInput{Type: "finish"}); err != nil {
		_ = session.Close()
		return nil, AudioMeta{}, err
	}
	// Read until first audio chunk (or error/done) so auth/bad-request failures return proper HTTP errors before 200 headers.
	var first []byte
	done := false
	for {
		ev, err := session.Recv(ctx)
		if err != nil {
			_ = session.Close()
			return nil, AudioMeta{}, err
		}
		if ev.Type == "audio" && len(ev.Audio) > 0 {
			first = ev.Audio
			break
		}
		if ev.Type == "done" {
			done = true
			break
		}
	}
	if done {
		_ = session.Close()
		if len(first) == 0 {
			return nil, AudioMeta{}, errors.New("upstream returned empty audio stream")
		}
		r, meta := BytesReader(first, f)
		return r, meta, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer session.Close()
		if _, err := pw.Write(first); err != nil {
			return
		}
		for {
			ev, err := session.Recv(ctx)
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			switch ev.Type {
			case "audio":
				if len(ev.Audio) > 0 {
					if _, err := pw.Write(ev.Audio); err != nil {
						return
					}
				}
			case "done":
				_ = pw.Close()
				return
			}
		}
	}()
	return pr, AudioMeta{Format: f, ContentType: ContentTypeForFormat(f.Format)}, nil
}

// ApplyExtraBase returns a copy of extra skipping any reserved keys, so drivers always apply extra FIRST
// and then write gateway-controlled fields LAST.
func ApplyExtraBase(extra map[string]any, reserved ...string) map[string]any {
	out := make(map[string]any, len(extra)+4)
	skip := make(map[string]bool, len(reserved))
	for _, r := range reserved {
		skip[r] = true
	}
	for k, v := range extra {
		if !skip[k] {
			out[k] = v
		}
	}
	return out
}

func ResolveRegionEndpoint(m Manifest, region, baseURL, modelEndpoint string) string {
	if s := strings.TrimSpace(baseURL); s != "" {
		return s
	}
	if s := strings.TrimSpace(modelEndpoint); s != "" {
		return s
	}
	for _, r := range m.Regions {
		if r.ID == region && r.Endpoint != "" {
			return r.Endpoint
		}
	}
	return m.DefaultEndpoint
}

func truncateMsg(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 240 {
		return s[:240] + "..."
	}
	return s
}
