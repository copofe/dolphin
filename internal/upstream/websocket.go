package upstream

import (
	"context"
	"net/http"
	stdurl "net/url"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"dolphin/internal/telemetry"
)

type Socket interface {
	Write(context.Context, websocket.MessageType, []byte) error
	Read(context.Context) (websocket.MessageType, []byte, error)
	CloseNow() error
}

func (t *Transport) Dial(ctx context.Context, url string, headers http.Header) (Socket, error) {
	headers = headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	if endpoint, err := stdurl.Parse(url); err == nil {
		telemetry.InjectUpstream(ctx, endpoint, headers)
	}
	c, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader: headers,
		HTTPClient: t.streamClient,
	})
	if err != nil {
		if resp != nil {
			return nil, &HTTPError{Status: resp.StatusCode, After: ParseRetryAfter(resp.Header)}
		}
		return nil, err
	}
	c.SetReadLimit(2 << 20)
	return c, nil
}

func TaskID() string { return uuid.NewString() }
