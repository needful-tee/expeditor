package logger

import (
	"encoding"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lmittmann/tint"
	"golang.org/x/term"
)

const (
	// TimeFormat specifies the format for local time with millisecond granularity, but without a date prefix or a time
	// zone suffix, because it's intended for watching logs in real time.
	TimeFormat = "15:04:05.000"

	// LevelTrace is the level of noisy debug data. It's lower than [slog.LevelDebug], and like any such level, text
	// logs name it "TRC" and JSON logs name it "TRACE". The --verbose flag relies on it being twice [slog.LevelDebug],
	// so that passing the flag twice selects it (see [needful-t.ee/expeditor/pkg/config.ParseFlags]).
	LevelTrace = slog.LevelDebug - 4
)

// newJSONHandler returns a new JSON-based [slog.Handler] for production output. It's a [slog.JSONHandler] that adds
// the source location to each record, and names levels below [slog.LevelDebug] "TRACE", in line with the names of the
// other levels in JSON (e.g., "DEBUG"), where [slog] would write an offset (e.g., "DEBUG-4").
func newJSONHandler(w io.Writer, l slog.Leveler) slog.Handler {
	return slog.NewJSONHandler(w, &slog.HandlerOptions{
		AddSource: true,
		Level:     l,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if isTraceLevel(groups, a) {
				return slog.String(a.Key, "TRACE")
			}
			return a
		},
	})
}

// NewTextHandler returns a new text-based [slog.Handler] for console output. It uses [tint] and applies a few cosmetic
// changes in its default styling. However, it automatically disables ANSI escape sequences if the NO_COLOR environment
// variable is set, or if the given [io.Writer] isn't a terminal.
func NewTextHandler(w io.Writer, l slog.Leveler) slog.Handler {
	noColor := os.Getenv("NO_COLOR") != "" || !isTerminal(w)
	return tint.NewTextHandler(w, &tint.Options{
		AddSource:   true,
		Level:       l,
		ReplaceAttr: replaceAttr(noColor),
		TimeFormat:  TimeFormat,
		NoColor:     noColor,
	})
}

type fder interface {
	Fd() uintptr
}

// isTerminal reports whether the given [io.Writer] is a terminal. Only an [os.File] can be one ([os.Stdout] in
// practice), not a buffer or the output of a test.
func isTerminal(w io.Writer) bool {
	f, ok := w.(fder)
	if !ok {
		return false
	}
	fd := f.Fd()
	if fd > math.MaxInt {
		return false // A nil or closed file: its descriptor is invalid.
	}
	return term.IsTerminal(int(fd))
}

func isTraceLevel(groups []string, a slog.Attr) bool {
	if a.Key != slog.LevelKey || len(groups) != 0 {
		return false
	}
	l, ok := a.Value.Any().(slog.Level)
	return ok && l < slog.LevelDebug
}

func replaceAttr(noColor bool) func([]string, slog.Attr) slog.Attr {
	return func(groups []string, a slog.Attr) slog.Attr {
		a = sanitizeAttr(groups, a, noColor)

		switch {
		// Non-standard TRACE logging level (lower than DEBUG): bright blue ("\x1b[94m").
		case isTraceLevel(groups, a):
			return tint.Attr(12, slog.String(a.Key, "TRC"))

		// The rest is styling, which is only for colors.
		case noColor:
			return a

		// Message: default foreground color, but bold ("\x1b[1m").
		case a.Key == slog.MessageKey && a.Value.Kind() == slog.KindString && len(groups) == 0:
			return slog.String(a.Key, fmt.Sprintf("\x1b[1m%s\x1b[0m", a.Value.String()))

		// Error attribute values (not just [tint.Err]): *bold* bright red ("\x1b[1;91m").
		// In any letter case, because the key of the Temporal SDK is "Error".
		case strings.EqualFold(a.Key, "err") || strings.EqualFold(a.Key, "error"):
			switch a.Value.Kind() {
			case slog.KindString:
				return slog.String(a.Key, fmt.Sprintf("\x1b[1;91m%s\x1b[0m", a.Value.String()))
			case slog.KindAny:
				if _, ok := a.Value.Any().(encoding.TextMarshaler); ok {
					// [tint] prefers that text to the error's message, if available,
					// so [sanitizeAttr] checked only that text.
					break
				}
				if err, ok := a.Value.Any().(error); ok {
					// Format the error like [sanitizeAttr] and [tint] do, instead of calling [error.Error],
					// otherwise the results can differ, and the method of a nil pointer can panic.
					return slog.String(a.Key, fmt.Sprintf("\x1b[1;91m%+v\x1b[0m", err))
				}
			}
		}

		return a
	}
}

// escapes neutralizes whatever [tint] would write to the terminal as the ESC control character: the character itself,
// and the 4 printable characters `\x1b`. With colors, [tint] turns that text into the control character wherever a
// quoted value contains it, even when it's just what a quoted control character looks like.
//
// After the next release of [tint] (the first one with its pull requests 126 and 127), which leaves that text as it
// is: remove the second pair, and the part of this comment about that text.
var escapes = strings.NewReplacer("\x1b", "\u241b", `\x1b`, `\x1B`)

// sanitizeAttr keeps text in log records from controlling the terminal of whoever reads the text logs: messages,
// strings, errors, and other formatted values can all contain untrusted input (e.g., from an HTTP request), and an
// escape sequence in it could clear the screen or overwrite other log lines. [tint] quotes a value that contains any
// other control character (except DEL, which terminals ignore), but it writes the message as it is. So this function
// quotes such a message, line breaks included: they could make it look like several records. JSON logs don't need
// this: [slog.JSONHandler] escapes the C0 control characters, ESC included.
//
// Without colors, it also keeps [tint] from dropping the end of a value: see [showRuneErrors].
func sanitizeAttr(groups []string, a slog.Attr, noColor bool) slog.Attr {
	var s string
	switch a.Value.Kind() {
	case slog.KindString:
		s = a.Value.String()
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case slog.Level, *slog.Source:
			return a // No op: built-in attributes of every record, which [tint] formats by itself.
		case encoding.TextMarshaler:
			s = marshalText(v) // [tint] prefers this text to the default format.
		default:
			s = fmt.Sprintf("%+v", v) // Like [tint] formats it.
		}
	default:
		return a // No op: numbers, booleans, durations, and times.
	}

	clean := escapes.Replace(s)
	switch isMessage := len(groups) == 0 && a.Key == slog.MessageKey; {
	case isMessage && strings.ContainsFunc(clean, needsQuoting):
		clean = strconv.Quote(clean)
	case !isMessage && noColor:
		clean = showRuneErrors(clean)
	}
	if clean != s {
		a.Value = slog.StringValue(clean)
	}
	return a
}

// showRuneErrors replaces whatever decodes as [utf8.RuneError] with printable text in Go's escape syntax: a byte that
// isn't valid UTF-8 (e.g., `\xff`), and the replacement character itself (`\ufffd`). Without colors, [tint] drops the
// rest of a value from the first of them, so untrusted input could hide what follows it in a record.
//
// After the next release of [tint] (the first one with its pull request 118), which keeps the whole value: remove this
// function, and the noColor parameter of [sanitizeAttr].
func showRuneErrors(s string) string {
	if !strings.ContainsRune(s, utf8.RuneError) {
		return s
	}

	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r != utf8.RuneError:
			b.WriteString(s[i : i+size])
		case size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		default:
			b.WriteString(`\ufffd`)
		}
		i += size
	}
	return b.String()
}

// marshalText returns the text to check for the given value: the result of [encoding.TextMarshaler.MarshalText], or a
// description of its panic or its error, like [slog.TextHandler] formats them. [tint] formats the panic in the same
// way, but writes nothing for the error. So only an error that needs sanitizing shows in the logs.
//
// After the next release of [tint] (the first one with its pull requests 126 and 127), which formats the error in the
// same way too: say so here, instead of what [tint] writes for the error today.
func marshalText(m encoding.TextMarshaler) (text string) {
	defer func() {
		if r := recover(); r != nil {
			// Like [tint] formats a panic. A nil pointer keeps this text clean, so [tint] writes "<nil>" by itself.
			text = fmt.Sprintf("!PANIC: %v", r)
		}
	}()

	b, err := m.MarshalText()
	if err != nil {
		return fmt.Sprintf("!ERROR:%v", err)
	}
	return string(b)
}

// needsQuoting reports whether a terminal could act on the given character of a message instead of showing it:
// a control character (e.g., a carriage return), an invisible formatting character (e.g., a bidirectional override),
// or a byte that isn't valid UTF-8. [strconv.Quote] escapes all of them, like [tint] does in values.
func needsQuoting(r rune) bool {
	return r == utf8.RuneError || !unicode.IsPrint(r)
}
