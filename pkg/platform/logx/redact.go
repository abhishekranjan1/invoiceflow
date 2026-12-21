package logx

import (
	"log/slog"
	"strings"
)

const masked = "***"

// sensitiveKeys are matched on the lower-cased attribute key.
var sensitiveKeys = map[string]bool{
	"authorization": true,
	"password":      true,
	"token":         true,
	"secret":        true,
	"email":         true,
}

// redactAttr masks the value of sensitive keys; it is used as slog's ReplaceAttr so it also
// reaches grouped attributes and attributes added with Logger.With.
func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if sensitiveKeys[strings.ToLower(a.Key)] {
		return slog.String(a.Key, masked)
	}
	return a
}

// MaskEmail keeps the first character and the domain ("alice@x.com" -> "a***@x.com").
// Anything that is not a plausible address becomes "***" so nothing leaks by accident.
func MaskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 1 || at == len(email)-1 {
		return masked
	}
	first := []rune(email[:at])[0]
	return string(first) + "***" + email[at:]
}
