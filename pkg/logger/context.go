// Package logger implements custom [slog.Handler]s for interactive terminal sessions, and provides utilities for
// working with [slog] and [context.Context] together.
package logger

import (
	"context"
	"log/slog"
)

type ctxKey struct{}

var ctxLoggerKey = ctxKey{}

// WithContext returns a [context.Context] derived from the given parent, with the given [slog.Logger] attached to it.
func WithContext(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, ctxLoggerKey, l)
}

// FromContext returns the [slog.Logger] attached to the given [context.Context], or [slog.Default] if there is none.
func FromContext(ctx context.Context) *slog.Logger {
	if ctx == nil {
		return slog.Default()
	}
	ctxLogger, ok := ctx.Value(ctxLoggerKey).(*slog.Logger)
	if !ok || ctxLogger == nil {
		return slog.Default()
	}
	return ctxLogger
}
