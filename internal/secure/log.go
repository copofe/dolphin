package secure

import (
	"encoding/json"
	"log/slog"
	"regexp"
	"slices"
	"strings"
)

var credentialText = regexp.MustCompile(`\b(?:sk-dolphin-[A-Za-z0-9_-]+|(?:vg|adm|vgs)_[A-Za-z0-9_-]+)`)

var credentialQuery = regexp.MustCompile(`(?i)((?:^|[?&\s])(?:access_token|refresh_token|id_token|api[_-]?key|token|secret|key|client_secret|secret_key|api_secret|password)=)[^&#\s"']*`)

func RedactText(value string) string {
	return credentialQuery.ReplaceAllString(credentialText.ReplaceAllString(value, "[REDACTED]"), "${1}[REDACTED]")
}

func sensitiveLogKey(name string) bool {
	key := strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(name))
	switch key {
	case "authorization", "api_key", "apikey", "token", "access_token", "refresh_token", "id_token", "secret", "password", "cookie", "set_cookie", "secret_ref", "key_hash", "token_hash", "password_hash", "session_hash", "client_secret", "x_auth_token", "secret_key", "api_secret":
		return true
	}
	return false
}

func cleanLogValue(value any) any {
	switch value := value.(type) {
	case string:
		return RedactText(value)
	case map[string]any:
		for k, item := range value {
			if sensitiveLogKey(k) {
				value[k] = "[REDACTED]"
			} else {
				value[k] = cleanLogValue(item)
			}
		}
	case []any:
		for i, item := range value {
			value[i] = cleanLogValue(item)
		}
	}
	return value
}

func RedactJSON(data []byte) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(cleanLogValue(value))
}

func RedactLog(groups []string, attr slog.Attr) slog.Attr {
	if sensitiveLogKey(attr.Key) || slices.ContainsFunc(groups, sensitiveLogKey) {
		return slog.String(attr.Key, "[REDACTED]")
	}
	switch attr.Value.Kind() {
	case slog.KindString:
		return slog.String(attr.Key, RedactText(attr.Value.String()))
	case slog.KindAny:
		switch value := attr.Value.Any().(type) {
		case error:
			return slog.String(attr.Key, RedactText(value.Error()))
		case []byte:
			if json.Valid(value) {
				if clean, err := RedactJSON(value); err == nil {
					return slog.String(attr.Key, string(clean))
				}
			}
			return slog.String(attr.Key, RedactText(string(value)))
		}
		if data, err := json.Marshal(attr.Value.Any()); err == nil {
			var value any
			if json.Unmarshal(data, &value) == nil {
				return slog.Any(attr.Key, cleanLogValue(value))
			}
		}
		return slog.String(attr.Key, "[REDACTED]")
	}
	return attr
}
