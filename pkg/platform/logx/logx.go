// Package logx builds the service logger: JSON lines, fixed service fields, request and
// trace ids from the context, and redaction of secrets by key name.
package logx

import (
	"context"
	"io"
	"log/slog"
	"os"
	"time"
)

// Config describes one service's logger. Callers fill it from their own settings.
type Config struct {
	Service string
	Version string
	Env     string
	Level   slog.Level // zero value is info, so debug is off unless asked for
	Writer  io.Writer  // defaults to os.Stdout
}

// New returns a JSON logger that writes one object per line.
func New(c Config) *slog.Logger {
	w := c.Writer
	if w == nil {
		w = os.Stdout
	}
	jh := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: c.Level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
				return slog.Time(a.Key, a.Value.Time().UTC().Truncate(time.Microsecond))
			}
			return redactAttr(groups, a)
		},
	})
	h := jh.WithAttrs([]slog.Attr{
		slog.String("service", c.Service),
		slog.String("version", c.Version),
		slog.String("env", c.Env),
	})
	return slog.New(ctxHandler{h})
}

type loggerKey struct{}

// WithLogger returns ctx carrying l.
func WithLogger(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, l)
}

// FromContext returns the logger in ctx, or slog.Default() when none was set.
func FromContext(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok && l != nil {
		return l
	}
	return slog.Default()
}
