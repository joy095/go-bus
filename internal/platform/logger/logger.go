package logger

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

var exactBlockedKeys = map[string]struct{}{
	"lat":               {},
	"lng":               {},
	"lon":               {},
	"latitude":          {},
	"longitude":         {},
	"coordinates":       {},
	"coord":             {},
	"coords":            {},
	"token":             {},
	"access_token":      {},
	"refresh_token":     {},
	"id_token":          {},
	"attestation_token": {},
	"authorization":     {},
	"ticket":            {},
	"jwt":               {},
	"secret":            {},
	"password":          {},
	"cookie":            {},
}

var blockedKeySubstrings = []string{
	"token",
	"secret",
	"password",
	"authorization",
	"cookie",
	"latitude",
	"longitude",
	"coord",
}

// New constructs a JSON slog.Logger that scrubs coordinates, tokens, and secrets.
func New(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stdout
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			return redactAttr(a)
		},
	})
	return slog.New(h)
}

// NewWithFile creates a JSON logger that writes to both stdout and an append-only log file (0600).
// Call the returned close function during graceful shutdown to flush and close the file descriptor.
func NewWithFile(filePath string, level slog.Level) (*slog.Logger, func() error, error) {
	cleanPath := filepath.Clean(filePath)
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o750); err != nil {
		return nil, nil, fmt.Errorf("create log directory: %w", err)
	}

	f, err := os.OpenFile(cleanPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open log file: %w", err)
	}

	mw := io.MultiWriter(os.Stdout, f)
	return New(mw, level), f.Close, nil
}

// ParseLevel converts a string env value (debug, info, warn, error) into a slog.Level.
func ParseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func redactAttr(a slog.Attr) slog.Attr {
	if isSensitiveKey(a.Key) {
		return slog.String(a.Key, "[REDACTED]")
	}

	val := a.Value.Resolve()
	switch val.Kind() {
	case slog.KindGroup:
		attrs := val.Group()
		cleaned := make([]slog.Attr, len(attrs))
		for i, child := range attrs {
			cleaned[i] = redactAttr(child)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(cleaned...)}
	case slog.KindString:
		s := val.String()
		if hasSensitiveValue(s) {
			return slog.String(a.Key, "[REDACTED]")
		}
	}
	return a
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if _, exact := exactBlockedKeys[k]; exact {
		return true
	}
	for _, sub := range blockedKeySubstrings {
		if strings.Contains(k, sub) {
			return true
		}
	}
	return false
}

func hasSensitiveValue(v string) bool {
	lower := strings.ToLower(strings.TrimSpace(v))
	return strings.HasPrefix(lower, "bearer ") || strings.HasPrefix(lower, "eyj")
}