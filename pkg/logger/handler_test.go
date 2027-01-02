package logger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lmittmann/tint"
)

const (
	// The ESC control character, which starts terminal escape sequences.
	esc = "\x1b"

	// An escape sequence that clears the screen of a terminal, and the printable
	// text that a colored [tint] handler would turn into the same sequence.
	//
	// After the next release of [tint] (the first one with its pull requests 126 and 127), which leaves
	// that text as it is: say that the tests check this, instead of what [tint] does with the text today.
	clearScreen       = esc + "[2J"
	quotedClearScreen = `\x1b[2J`

	// The escape sequences that style a record with colors.
	bold    = esc + "[1m"
	boldRed = esc + "[1;91m"
	faint   = esc + "[2m"
	reset   = esc + "[0m"
)

// recordPattern matches a record of the text handler, with or without colors: its time in
// [TimeFormat], its level (the first submatch), its source location, and the rest (the second submatch).
var recordPattern = regexp.MustCompile(
	`(?s)^(?:\x1b\[2m)?\d\d:\d\d:\d\d\.\d{3}(?:\x1b\[0m)? (.+?) (?:\x1b\[2m)?logger/handler_test\.go:\d+(?:\x1b\[0m)? (.*)\n$`,
)

// newTestHandler returns the text handler with or without colors. Without them, it's what [NewTextHandler]
// returns for a writer that isn't a terminal. With them, it's the same [tint] handler in its other mode,
// which [NewTextHandler] can't return here: a test has no terminal to write to.
func newTestHandler(w io.Writer, l slog.Leveler, noColor bool) slog.Handler {
	if noColor {
		return NewTextHandler(w, l)
	}
	return tint.NewTextHandler(w, &tint.Options{
		AddSource:   true,
		Level:       l,
		ReplaceAttr: replaceAttr(false),
		TimeFormat:  TimeFormat,
	})
}

// writeRecord returns the level and the message with its attributes, as the text handler writes them.
func writeRecord(t *testing.T, noColor bool, level slog.Level, msg string, attrs ...slog.Attr) (gotLevel, rest string) {
	t.Helper()

	var buf bytes.Buffer
	slog.New(newTestHandler(&buf, LevelTrace-4, noColor)).LogAttrs(t.Context(), level, msg, attrs...)

	m := recordPattern.FindStringSubmatch(buf.String())
	if m == nil {
		t.Fatalf("record = %q, want a time, a level, a source location, and a message on a single line", buf.String())
	}
	return m[1], m[2]
}

func TestNewTextHandlerLevels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		level slog.Level
		color string
		plain string
	}{
		// The handler names the levels below debug, where [tint] would write an offset (e.g., "DBG-4").
		{name: "trace", level: LevelTrace, color: esc + "[94mTRC" + reset, plain: "TRC"},
		{name: "below_debug", level: slog.LevelDebug - 1, color: esc + "[94mTRC" + reset, plain: "TRC"},
		{name: "debug", level: slog.LevelDebug, color: "DBG", plain: "DBG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got, _ := writeRecord(t, false, tt.level, "message"); got != tt.color {
				t.Errorf("level with colors = %q, want %q", got, tt.color)
			}
			if got, _ := writeRecord(t, true, tt.level, "message"); got != tt.plain {
				t.Errorf("level without colors = %q, want %q", got, tt.plain)
			}
		})
	}
}

func TestNewJSONHandler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		level slog.Level
		want  string
	}{
		{name: "trace", level: LevelTrace, want: "TRACE"},
		{name: "below_debug", level: slog.LevelDebug - 1, want: "TRACE"},
		{name: "debug", level: slog.LevelDebug, want: "DEBUG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			l := slog.New(newJSONHandler(&buf, LevelTrace-4))
			// Only the level of the record gets a name, not an attribute that looks like it:
			// one with a level for its value, or with the key of the record's level too, in a group.
			l.Log(t.Context(), tt.level, "message",
				slog.Any("other", LevelTrace), slog.Group("group", slog.Any(slog.LevelKey, LevelTrace)),
			)

			var record struct {
				Level  string `json:"level"`
				Other  string `json:"other"`
				Source struct {
					File string `json:"file"`
				} `json:"source"`
				Group struct {
					Level string `json:"level"`
				} `json:"group"`
			}
			if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
				t.Fatalf("failed to decode the log record %q: %v", buf.String(), err)
			}
			if record.Level != tt.want {
				t.Errorf("level = %q, want %q", record.Level, tt.want)
			}
			if want := LevelTrace.String(); record.Other != want || record.Group.Level != want {
				t.Errorf("level attributes = %q and %q (in a group), want %q", record.Other, record.Group.Level, want)
			}
			if got, want := filepath.Base(record.Source.File), "handler_test.go"; got != want {
				t.Errorf("source file = %q, want %q", got, want)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	t.Parallel()

	file, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })

	closed, err := os.Create(filepath.Join(t.TempDir(), "closed"))
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}

	// Nothing here is a terminal: a test can't count on having one.
	tests := []struct {
		name string
		w    io.Writer
	}{
		{name: "not_a_file", w: new(bytes.Buffer)},
		{name: "regular_file", w: file},
		{name: "closed_file", w: closed}, // Its descriptor is invalid.
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if isTerminal(tt.w) {
				t.Error("isTerminal() = true, want false")
			}
		})
	}
}

// textError is an error whose Error method panics when the pointer is nil.
type textError struct{ msg string }

func (e *textError) Error() string { return e.msg }

// marshaledError is an error that [tint] writes as the text of its MarshalText method, not as its message.
type marshaledError struct{ text, msg string }

// Disambiguate that marshaledError implements the error interface, not *marshaledError.
var _ error = marshaledError{}

func (e marshaledError) Error() string { return e.msg }

func (e marshaledError) MarshalText() ([]byte, error) { return []byte(e.text), nil }

func TestNewTextHandlerMessageAndAttrs(t *testing.T) {
	t.Parallel()

	err := errors.New("an error")
	key := func(k string) string { return faint + k + "=" + reset }                    // How [tint] colors an attribute's key.
	redKey := func(k string) string { return esc + "[2;91m" + k + "=" + esc + "[22m" } // And the key of [tint.Err].

	tests := []struct {
		name  string
		msg   string
		attrs []slog.Attr
		color string
		plain string
	}{
		{
			name:  "message_and_other_attributes",
			msg:   "message",
			attrs: []slog.Attr{slog.String("k", "v"), slog.Int("n", 7)},
			color: bold + "message" + reset + " " + key("k") + "v " + key("n") + "7",
			plain: "message k=v n=7",
		},
		{
			name:  "error_key_of_temporal_sdk",
			msg:   "m",
			attrs: []slog.Attr{slog.Any("Error", err)}, //nolint:sloglint // Not snake case: that's the SDK's key.
			color: bold + "m" + reset + " " + key("Error") + `"` + boldRed + "an error" + reset + `"`,
			plain: `m Error="an error"`,
		},
		{
			name:  "error_string",
			msg:   "m",
			attrs: []slog.Attr{slog.String("err", "word")},
			color: bold + "m" + reset + " " + key("err") + boldRed + "word" + reset,
			plain: "m err=word",
		},
		{
			name:  "nil_pointer_error",
			msg:   "m",
			attrs: []slog.Attr{slog.Any("error", (*textError)(nil))},
			color: bold + "m" + reset + " " + key("error") + boldRed + "<nil>" + reset,
			plain: "m error=<nil>",
		},
		{
			name:  "error_with_marshaled_text",
			msg:   "m",
			attrs: []slog.Attr{slog.Any("error", marshaledError{text: "text", msg: "message" + clearScreen})},
			color: bold + "m" + reset + " " + key("error") + "text",
			plain: "m error=text",
		},
		{
			name:  "tint_error",
			msg:   "m",
			attrs: []slog.Attr{tint.Err(err)},
			color: bold + "m" + reset + " " + redKey("err") + `"` + boldRed + "an error" + reset + `"` + reset,
			plain: `m err="an error"`,
		},
		{
			name:  "other_value_with_error_key",
			msg:   "m",
			attrs: []slog.Attr{slog.Int("error", 7)},
			color: bold + "m" + reset + " " + key("error") + "7",
			plain: "m error=7",
		},
		{
			name:  "attributes_in_group",
			msg:   "m",
			attrs: []slog.Attr{slog.Group("g", slog.String(slog.MessageKey, "in group"), slog.Any("error", err))},
			color: bold + "m" + reset + " " + key("g.msg") + `"in group" ` +
				key("g.error") + `"` + boldRed + "an error" + reset + `"`,
			plain: `m g.msg="in group" g.error="an error"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, got := writeRecord(t, false, slog.LevelInfo, tt.msg, tt.attrs...); got != tt.color {
				t.Errorf("record with colors = %q, want %q", got, tt.color)
			}
			if _, got := writeRecord(t, true, slog.LevelInfo, tt.msg, tt.attrs...); got != tt.plain {
				t.Errorf("record without colors = %q, want %q", got, tt.plain)
			}
		})
	}
}

// Loggers that derive from the handler's logger ([slog.Logger.With], [slog.Logger.WithGroup]) must keep its hook.
func TestNewTextHandlerDerivedLoggers(t *testing.T) {
	t.Parallel()

	for _, noColor := range []bool{false, true} {
		t.Run(fmt.Sprintf("no_color=%t", noColor), func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			l := slog.New(newTestHandler(&buf, slog.LevelDebug, noColor))
			l = l.With(slog.Any("error", errors.New("an error"+clearScreen))).WithGroup("group")
			l.Warn("message"+clearScreen, slog.String("k", "a "+clearScreen))

			got := buf.String()
			if strings.Contains(got, clearScreen) {
				t.Errorf("record = %q, want it not to contain the escape sequence %q", got, clearScreen)
			}
			if styled := strings.Contains(got, boldRed+"an error␛[2J"+reset); styled == noColor {
				t.Errorf("record = %q with a styled error = %t, want %t", got, styled, !noColor)
			}
		})
	}
}

// textValue is an [encoding.TextMarshaler] whose text doesn't show in its default format (`%+v`).
type textValue struct {
	text      []byte
	err       error
	panicText string
}

func (v *textValue) MarshalText() ([]byte, error) {
	if v.panicText != "" {
		panic(v.panicText)
	}
	return v.text, v.err
}

func TestSanitizeAttr(t *testing.T) {
	t.Parallel()

	plainErr := errors.New("plain error")
	type wrapper struct{ S string }

	failedText := &textValue{text: []byte(clearScreen), err: errors.New("marshal error")}
	var nilText *textValue // Its MarshalText method panics.

	tests := []struct {
		name    string
		groups  []string
		attr    slog.Attr
		noColor bool
		want    slog.Attr
	}{
		{name: "plain_string", attr: slog.String("k", "plain text"), want: slog.String("k", "plain text")},
		{name: "escape_sequence", attr: slog.String("k", "a"+clearScreen+"b"), want: slog.String("k", "a␛[2Jb")},
		// After the next release of [tint] (the first one with its pull requests 126 and 127):
		// the 2 cases that want the text `\x1B` should want their input unchanged instead.
		{name: "quoted_escape_sequence", attr: slog.String("k", "a"+quotedClearScreen+"b"), want: slog.String("k", `a\x1B[2Jb`)},

		{name: "plain_error", attr: slog.Any("error", plainErr), want: slog.Any("error", plainErr)},
		{
			name: "error_that_quotes_an_escape_sequence",
			attr: slog.Any("error", fmt.Errorf("bad value %q", "x"+clearScreen)),
			want: slog.String("error", `bad value "x\x1B[2J"`),
		},
		{
			name: "struct_with_escape_sequence",
			attr: slog.Any("k", wrapper{S: "x" + clearScreen}),
			want: slog.String("k", "{S:x␛[2J}"),
		},

		{
			name: "text_marshaler_with_escape_sequence",
			attr: slog.Any("k", &textValue{text: []byte("a" + clearScreen)}),
			want: slog.String("k", "a␛[2J"),
		},
		{name: "text_marshaler_error", attr: slog.Any("k", failedText), want: slog.Any("k", failedText)},
		{
			name: "text_marshaler_error_with_escape_sequence",
			attr: slog.Any("k", &textValue{err: errors.New("bad" + clearScreen)}),
			want: slog.String("k", "!ERROR:bad␛[2J"),
		},
		{name: "text_marshaler_panic", attr: slog.Any("k", nilText), want: slog.Any("k", nilText)},
		{
			name: "text_marshaler_panic_with_escape_sequence",
			attr: slog.Any("k", &textValue{panicText: "bad" + clearScreen}),
			want: slog.String("k", "!PANIC: bad␛[2J"),
		},

		{name: "plain_message", attr: slog.String(slog.MessageKey, `say "hi"`), want: slog.String(slog.MessageKey, `say "hi"`)},
		{
			name: "message_with_escape_sequence",
			attr: slog.String(slog.MessageKey, "a"+clearScreen),
			want: slog.String(slog.MessageKey, "a␛[2J"),
		},
		{
			name: "message_with_control_characters",
			attr: slog.String(slog.MessageKey, "a\rb\nc"),
			want: slog.String(slog.MessageKey, `"a\rb\nc"`),
		},
		{
			name: "message_with_invalid_utf8",
			attr: slog.String(slog.MessageKey, "a\x9bb"),
			want: slog.String(slog.MessageKey, `"a\x9bb"`),
		},
		{
			// An invisible character: a bidirectional override.
			name: "message_with_formatting_character",
			attr: slog.String(slog.MessageKey, "a\u202eb"),
			want: slog.String(slog.MessageKey, `"a\u202eb"`),
		},
		{
			name:   "attribute_in_group_with_message_key",
			groups: []string{"group"},
			attr:   slog.String(slog.MessageKey, "a\rb"),
			want:   slog.String(slog.MessageKey, "a\rb"),
		},

		// Without colors, [tint] drops the rest of a value from the first byte that isn't valid UTF-8,
		// or the first replacement character. With colors, it quotes them.
		//
		// After the next release of [tint] (the first one with its pull request 118),
		// which keeps the whole value: remove these cases, and the field noColor.
		{name: "invalid_utf8_with_colors", attr: slog.String("k", "a\xffb"), want: slog.String("k", "a\xffb")},
		{
			name:    "invalid_utf8_without_colors",
			attr:    slog.String("k", "\u00e9t\u00e9\xffb\xc3"), // Valid characters stay as they are.
			noColor: true,
			want:    slog.String("k", "\u00e9t\u00e9"+`\xffb\xc3`),
		},
		{
			name:    "replacement_character_without_colors",
			attr:    slog.String("k", "a\ufffdb"),
			noColor: true,
			want:    slog.String("k", `a\ufffdb`),
		},

		{name: "int", attr: slog.Int("k", 7), want: slog.Int("k", 7)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := sanitizeAttr(tt.groups, tt.attr, tt.noColor); !got.Equal(tt.want) {
				t.Errorf("sanitizeAttr() = %v (%s), want %v (%s)", got, got.Value.Kind(), tt.want, tt.want.Value.Kind())
			}
		})
	}
}
