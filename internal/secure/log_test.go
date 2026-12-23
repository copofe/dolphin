package secure

import (
	"bytes"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
)

func TestLogRedactsCredentialsAndNestedFields(t *testing.T) {
	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{ReplaceAttr: RedactLog}))
	logger.WithGroup("request").Warn("provider failure sk-dolphin-live_message", "error", errors.New("failed with vgs_cookie and sk-dolphin-realkey123 and adm_session999"), "Authorization", "private-auth", "config", map[string]any{"secret_ref": "private-ref", "nested": []any{map[string]string{"password": "private-pass", "detail": "ordinary sk-dolphin-adm_token"}}})
	out := log.String()
	for _, secret := range []string{"sk-dolphin-live_message", "vgs_cookie", "sk-dolphin-realkey123", "adm_session999", "private-auth", "private-ref", "private-pass", "sk-dolphin-adm_token"} {
		if strings.Contains(out, secret) {
			t.Fatalf("leaked %s: %s", secret, out)
		}
	}
	if !strings.Contains(out, "ordinary [REDACTED]") {
		t.Fatal(out)
	}
}

func TestLogRedactsSensitiveGroupsAndOpaqueValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		log     func(*slog.Logger)
		secrets []string
	}{
		{"WithGroup", func(logger *slog.Logger) {
			logger.WithGroup("secret").Info("upstream response", "value", "plain-secret")
		}, []string{"plain-secret"}},
		{"Group", func(logger *slog.Logger) {
			logger.Info("upstream response", slog.Group("authorization", "header", "Bearer xyz"))
		}, []string{"Bearer xyz"}},
		{"bytes", func(logger *slog.Logger) {
			logger.Info("upstream response", slog.Any("raw", []byte("sk-dolphin-live_secret123")))
		}, []string{"sk-dolphin-live_secret123", base64.StdEncoding.EncodeToString([]byte("sk-dolphin-live_secret123"))}},
		{"URL error", func(logger *slog.Logger) {
			logger.Info("upstream response", slog.Any("error", &url.Error{
				Op: "Post", URL: "https://vop.baidu.com/tts?access_token=REAL_TOKEN&api_key=REAL_KEY", Err: errors.New("eof"),
			}))
		}, []string{"REAL_TOKEN", "REAL_KEY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			tc.log(slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{ReplaceAttr: RedactLog})))
			if !strings.Contains(out.String(), "upstream response") {
				t.Fatalf("lost log message: %s", &out)
			}
			for _, secret := range tc.secrets {
				if strings.Contains(out.String(), secret) {
					t.Errorf("sensitive value survived redaction: %s", &out)
				}
			}
		})
	}
}
