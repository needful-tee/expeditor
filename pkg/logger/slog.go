// Package logger provides utilities for working with [slog] and [context.Context].
package logger

import (
	"context"
	"encoding"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
// [tint] quotes a value that contains any other control character (except DEL, which terminals ignore),
// but it writes the message as it is. So this function quotes such a message, line breaks included:
// they could make it look like several records.
// JSON logs don't need this: [slog.JSONHandler] escapes the C0 control characters, ESC included.
func sanitizeAttr(groups []string, a slog.Attr) slog.Attr {
	var s string
	switch a.Value.Kind() {
	case slog.KindString:
		s = a.Value.String()
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case slog.Level, *slog.Source:
			return a // The built-in attributes of every record, which [tint] formats by itself.
		case encoding.TextMarshaler:
			text, ok := marshalText(v) // [tint] prefers this text to the default format.
			if !ok {
				return a // [tint] writes nothing on an error.
			}
			s = string(text)
		default:
			s = fmt.Sprintf("%+v", v) // Like [tint] formats it.
		}
	default:
		return a // Numbers, booleans, durations, and times.
	}

	clean := escapes.Replace(s)
	if len(groups) == 0 && a.Key == slog.MessageKey && strings.ContainsFunc(clean, needsQuoting) {
		clean = strconv.Quote(clean)
	}
	if clean != s {
		a.Value = slog.StringValue(clean)
	}
	return a
}

// marshalText returns the text that [tint] writes for the given value: the result of
// [encoding.TextMarshaler.MarshalText], or a description of its panic. It reports
// false when MarshalText returns an error, because [tint] writes nothing then.
func marshalText(m encoding.TextMarshaler) (text []byte, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			// Like [tint] formats a panic. A nil pointer keeps this text clean, so [tint] writes "<nil>" by itself.
			text, ok = fmt.Appendf(nil, "!PANIC: %v", r), true
		}
	}()

	text, err := m.MarshalText()
	return text, err == nil
}

// needsQuoting reports whether a terminal could act on the given character of a message instead of showing it:
// a control character (e.g., a carriage return), an invisible formatting character (e.g., a bidirectional
// override), or a byte that isn't valid UTF-8. [strconv.Quote] escapes all of them, like [tint] does in values.
func needsQuoting(r rune) bool {
	return r == utf8.RuneError || !unicode.IsPrint(r)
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
