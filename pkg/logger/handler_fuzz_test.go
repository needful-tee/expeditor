package logger

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/lmittmann/tint"
)

// logRecord logs a record with the given text wherever untrusted input can end up: in the message, and in
// values of every kind that the handler formats as text. The text ends the message and each of those values,
// and the given marker follows it, to show that it's all there. Not after the error of the MarshalText
// method that fails: the handler writes that error only when it has to sanitize it ([marshalText]).
func logRecord(l *slog.Logger, text, marker string) {
	s := text + marker
	l.Warn("message "+s,
		slog.String("unquoted", s), slog.String("quoted", "a "+s), // The handler quotes values with spaces.
		slog.Any("error", fmt.Errorf("bad value %q: %s", s, s)),
		slog.Group("group", slog.String("nested", "a "+s)),
		slog.Any("text", &textValue{text: []byte("a " + s)}), slog.Any("nil_text", (*textValue)(nil)),
		slog.Any("panic_text", &textValue{panicText: "bad value " + s}),
		slog.Any("failed_text", &textValue{err: errors.New("bad value " + text)}),
		slog.String("err", "a "+s), tint.Err(errors.New("a "+s)), ErrAttr("a "+s),
	)
}

// terminalChars counts the characters of a record that a terminal could act on, instead of showing them.
// Not DEL: terminals ignore it, and the handler doesn't quote it. Not the replacement character either,
// which is printable, unlike a byte that isn't valid UTF-8 and decodes as that character.
func terminalChars(record string) (n int) {
	for i := 0; i < len(record); {
		r, size := utf8.DecodeRuneInString(record[i:])
		if invalid := r == utf8.RuneError && size == 1; invalid || (!unicode.IsPrint(r) && r != 0x7f) {
			n++
		}
		i += size
	}
	return n
}

// FuzzTextHandlerUntrustedText checks the text handler on any text, with and without colors, wherever
// untrusted input can end up in a record ([logRecord]). Compared with a record of harmless text:
//   - It has no more characters that a terminal could act on, so it's still a single line,
//     and only the handler styles it.
//   - It has as many copies of the marker that follows the text, so the text
//     can't make the handler drop the rest of the message or of a value.
func FuzzTextHandlerUntrustedText(f *testing.F) {
	const marker = "~END~"

	for _, seed := range []string{
		"text",
		clearScreen,
		quotedClearScreen,
		`\\x1b[2J`,
		esc + "]0;title" + esc + `\`,
		"a\rb\nc\bd\x00",
		"\u009b2J",
		"a\u202eb \u200b",
		"a\xffb\xc3",
		"a\ufffdb",
		"\x7f",
		`say "hi" key=value`,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {
		if strings.Contains(text, marker) {
			t.Skip("the text has the marker of its own end")
		}

		for _, noColor := range []bool{false, true} {
			var plain, got bytes.Buffer
			logRecord(slog.New(newTestHandler(&plain, slog.LevelDebug, noColor)), "text", marker)
			logRecord(slog.New(newTestHandler(&got, slog.LevelDebug, noColor)), text, marker)

			if n, want := terminalChars(got.String()), terminalChars(plain.String()); n != want {
				t.Errorf("no_color=%t: record of %q = %q with %d characters that a terminal could act on, "+
					"want %d as in the plain record", noColor, text, got.String(), n, want)
			}
			if n, want := strings.Count(got.String(), marker), strings.Count(plain.String(), marker); n != want {
				t.Errorf("no_color=%t: record of %q = %q with %d markers of the end of the text, "+
					"want %d as in the plain record", noColor, text, got.String(), n, want)
			}
		}
	})
}
