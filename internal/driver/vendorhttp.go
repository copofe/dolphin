package driver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"dolphin/internal/media"
	"dolphin/internal/upstream"
)

func Endpoint(base, path string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: invalid upstream base_url", ErrBadConfig)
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

// ToWSScheme converts http(s) URL schemes to ws(s) in place.
func ToWSScheme(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: nil websocket URL", ErrBadConfig)
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return fmt.Errorf("%w: invalid websocket scheme %q", ErrBadConfig, u.Scheme)
	}
	return nil
}

func RandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func Bearer(token string) http.Header {
	h := http.Header{}
	if s := strings.TrimSpace(token); s != "" {
		h.Set("Authorization", "Bearer "+s)
	}
	return h
}

func ContentTypeForFormat(format string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "m4a", "mp4":
		return "audio/mp4"
	case "opus", "ogg":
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

func RedactURLError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		safeURL := "<invalid-url>"
		if parsed, perr := url.Parse(ue.URL); perr == nil {
			parsed.RawQuery = ""
			parsed.Fragment = ""
			parsed.User = nil
			safeURL = parsed.String()
		}
		return &url.Error{Op: ue.Op, URL: safeURL, Err: ue.Err}
	}
	return err
}

func MapUpstreamErr(err error) error {
	if err == nil {
		return nil
	}
	var he *upstream.HTTPError
	if errors.As(err, &he) {
		return &UpstreamError{Status: he.Status, Code: "UPSTREAM_HTTP_ERROR", Message: he.Error(), RetryAfter: he.After}
	}
	return RedactURLError(err)
}

// StreamHTTPError drains a bounded error body, closes resp.Body, and returns a normalized UpstreamError
// preserving Retry-After for non-2xx streaming responses.
func StreamHTTPError(resp *http.Response, code string) error {
	errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if code == "" {
		code = "UPSTREAM_HTTP_ERROR"
	}
	return &UpstreamError{
		Status:     resp.StatusCode,
		Code:       code,
		Message:    strings.TrimSpace(string(errBody)),
		RetryAfter: upstream.ParseRetryAfter(resp.Header),
	}
}

// ReadLimitedAudio reads up to maxBytes from r, returning a 413 UpstreamError if exceeded.
func ReadLimitedAudio(r io.Reader, maxBytes int64, limitMsg string) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		if limitMsg == "" {
			limitMsg = fmt.Sprintf("audio file exceeds %d bytes limit", maxBytes)
		}
		return nil, &UpstreamError{
			Status:  http.StatusRequestEntityTooLarge,
			Code:    "FILE_TOO_LARGE",
			Message: limitMsg,
		}
	}
	return raw, nil
}

func JSONPost(ctx context.Context, tr *upstream.Transport, endpoint, _ string, headers http.Header, payload, dst any) error {
	req, _, err := upstream.JSONRequest(ctx, endpoint, "", payload)
	if err != nil {
		return err
	}
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	res, err := tr.Do(req, 48<<20)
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

type cancelPipeReader struct {
	*io.PipeReader
	closeUpstream func()
}

func (r *cancelPipeReader) Close() error {
	r.closeUpstream()
	return r.PipeReader.Close()
}

// StreamChunks pulls the first audio chunk synchronously (so auth/upstream errors surface before HTTP 200),
// then streams remaining chunks through an io.Pipe whose Close immediately closes/cancels the upstream source.
// The format pointer is read after the first chunk so drivers may refine sample rate/channels from stream headers.
func StreamChunks(
	format *media.Format,
	emptyErr error,
	closeUpstream func(),
	next func() (chunk []byte, done bool, err error),
) (io.ReadCloser, AudioMeta, error) {
	closeOnce := sync.OnceFunc(func() {
		if closeUpstream != nil {
			closeUpstream()
		}
	})
	first, done, err := next()
	if err != nil {
		closeOnce()
		return nil, AudioMeta{}, err
	}
	f := *format
	if done {
		closeOnce()
		if len(first) == 0 {
			if emptyErr == nil {
				emptyErr = errors.New("upstream returned empty audio stream")
			}
			return nil, AudioMeta{}, emptyErr
		}
		r, meta := BytesReader(first, f)
		return r, meta, nil
	}

	pr, pw := io.Pipe()
	go func() {
		defer closeOnce()
		if len(first) > 0 {
			if _, err := pw.Write(first); err != nil {
				return
			}
		}
		for {
			chunk, finished, err := next()
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if len(chunk) > 0 {
				if _, err := pw.Write(chunk); err != nil {
					return
				}
			}
			if finished {
				_ = pw.Close()
				return
			}
		}
	}()
	return &cancelPipeReader{PipeReader: pr, closeUpstream: closeOnce}, AudioMeta{
		Format:      f,
		ContentType: ContentTypeForFormat(f.Format),
	}, nil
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
	return StreamChunks(
		&f,
		errors.New("upstream returned empty audio stream"),
		func() { _ = session.Close() },
		func() ([]byte, bool, error) {
			for {
				ev, err := session.Recv(ctx)
				if err != nil {
					return nil, false, err
				}
				switch ev.Type {
				case "audio":
					if len(ev.Audio) > 0 {
						return ev.Audio, false, nil
					}
				case "done":
					return nil, true, nil
				}
			}
		},
	)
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

// ResolveEndpoint picks the effective upstream endpoint without constructing a full Manifest.
func ResolveEndpoint(defaultEndpoint string, regions []RegionOption, region, customBaseURL, modelEndpoint string) string {
	customBaseURL = strings.TrimSpace(customBaseURL)
	modelEndpoint = strings.TrimSpace(modelEndpoint)

	if customBaseURL != "" {
		if strings.HasPrefix(modelEndpoint, "/") {
			if joined, err := Endpoint(customBaseURL, modelEndpoint); err == nil {
				return joined
			}
		}
		return customBaseURL
	}

	regionBase := defaultEndpoint
	for _, r := range regions {
		if r.ID == region && r.Endpoint != "" {
			regionBase = r.Endpoint
			break
		}
	}

	if modelEndpoint != "" {
		if strings.HasPrefix(modelEndpoint, "/") && regionBase != "" {
			if joined, err := Endpoint(regionBase, modelEndpoint); err == nil {
				return joined
			}
		}
		return modelEndpoint
	}
	return regionBase
}

func ResolveRegionEndpoint(m Manifest, region, customBaseURL, modelEndpoint string) string {
	return ResolveEndpoint(m.DefaultEndpoint, m.Regions, region, customBaseURL, modelEndpoint)
}

func ModelSupportsRegion(spec ModelSpec, region string) bool {
	return len(spec.Regions) == 0 || region == "" || slices.Contains(spec.Regions, region)
}

func truncateMsg(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 240 {
		return s[:240] + "..."
	}
	return s
}
