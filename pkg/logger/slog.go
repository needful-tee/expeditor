// Package logger provides utilities for working with [slog] and [context.Context].
package logger

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/lmittmann/tint"
)

// InitSlogDefault initializes a new [slog.Logger] to act as the
// process's [slog.Default], based on the given configuration flags.
func InitSlogDefault(debugLog, structured bool, info *debug.BuildInfo) {
	l := slog.LevelInfo
	if debugLog {
		l = slog.LevelDebug
	}

	var h slog.Handler
	if structured {
		h = slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{AddSource: true, Level: l})
	} else {
		h = tint.NewTextHandler(os.Stdout, &tint.Options{
			AddSource:   true,
			Level:       l,
			ReplaceAttr: sanitizeAttr,
			TimeFormat:  "15:04:05.000",
			NoColor:     os.Getenv("NO_COLOR") != "",
		})
	}

	slog.SetDefault(slog.New(h))
	slog.Info("build versions", slog.String("go", info.GoVersion), slog.String("expeditor", info.Main.Version))
	if debugLog {
		slog.Debug("build settings", buildAttrs(info)...)
	}
}

// escapes neutralizes whatever [tint] would write to the terminal as the ESC control character: the character
// itself, and the 4 printable characters `\x1b`. With colors, [tint] turns that text into the control character
// wherever a quoted value contains it, even when it's just what a quoted control character looks like.
var escapes = strings.NewReplacer("\x1b", "\u241b", `\x1b`, `\x1B`)

// sanitizeAttr keeps text in log records from controlling the terminal of whoever reads the text logs:
// messages, strings, errors, and other formatted values can all contain untrusted input (e.g., from an
// HTTP request), and an escape sequence in it could clear the screen or overwrite other log lines.
// JSON logs don't need this: [slog.JSONHandler] escapes control characters.
func sanitizeAttr(_ []string, a slog.Attr) slog.Attr { //nolint:unused // Required by [tint.Options.ReplaceAttr].
	var s string
	switch a.Value.Kind() {
	case slog.KindString:
		s = a.Value.String()
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case slog.Level, *slog.Source:
			return a // The built-in attributes of every record, which [tint] formats by itself.
		default:
			s = fmt.Sprintf("%+v", v) // Like [tint] formats it.
		}
	default:
		return a // Numbers, booleans, durations, and times.
	}

	if clean := escapes.Replace(s); clean != s {
		a.Value = slog.StringValue(clean)
	}
	return a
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

// Fatal logs an error message with the given attributes and exits the program with status 1.
func Fatal(ctx context.Context, msg string, err error, attrs ...slog.Attr) {
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:]) // Discard wrapper frames (runtime.Callers and Fatal).

	r := slog.NewRecord(time.Now(), slog.LevelError, msg, pcs[0])
	if err != nil {
		r.AddAttrs(slog.Any("error", err))
	}
	r.AddAttrs(attrs...)

	_ = FromContext(ctx).Handler().Handle(ctx, r)
	os.Exit(1)
}
