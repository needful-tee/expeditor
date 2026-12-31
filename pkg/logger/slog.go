package logger

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/lmittmann/tint"
)

// InitSlogDefault initializes a new [slog.Logger] to act as the process's [slog.Default], based on
// the given configuration flags. It drops the records that are less severe than the given level.
func InitSlogDefault(minLevel slog.Level, structured bool, info *debug.BuildInfo) {
	var h slog.Handler
	if structured {
		h = newJSONHandler(os.Stderr, minLevel)
	} else {
		h = NewTextHandler(os.Stdout, minLevel)
	}

	slog.SetDefault(slog.New(h))
	slog.Info("build versions", slog.String("expeditor", info.Main.Version), slog.String("go", info.GoVersion))
	slog.Debug("build settings", buildAttrs(info)...)
}

func buildAttrs(info *debug.BuildInfo) []any {
	attrs := []any{}
	for _, s := range info.Settings {
		switch {
		case strings.HasPrefix(s.Key, "CGO") && s.Value != "":
			attrs = append(attrs, slog.String(strings.ToLower(s.Key), s.Value))
		case strings.HasPrefix(s.Key, "GO") && s.Value != "":
			attrs = append(attrs, slog.String(strings.ToLower(s.Key), s.Value))
		case strings.HasPrefix(s.Key, "vcs.") && s.Value != "":
			attrs = append(attrs, slog.String(strings.ReplaceAll(s.Key, ".", "_"), s.Value))
		case s.Key == "-tags" && s.Value != "":
			attrs = append(attrs, slog.String("tags", s.Value))
		}
	}
	return attrs
}

// ErrAttr returns an attribute with the key "err" for an error that
// is only a message, not an error value, styled like [tint.Err].
func ErrAttr(err string) slog.Attr {
	return tint.Attr(9, slog.String("err", err)) //nolint:sloglint // The only place that may use this key.
}

// Fatal logs an error message with the given attributes and exits the program with status 1.
func Fatal(ctx context.Context, msg string, err error, attrs ...slog.Attr) {
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:]) // Discard wrapper frames (runtime.Callers and Fatal).

	r := slog.NewRecord(time.Now(), slog.LevelError, msg, pcs[0])
	if err != nil {
		r.AddAttrs(tint.Err(err))
	}
	r.AddAttrs(attrs...)

	_ = FromContext(ctx).Handler().Handle(ctx, r)
	os.Exit(1)
}
