package logger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log" //nolint:depguard // To restore its output, which [slog.SetDefault] redirects.
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lmittmann/tint"
)

const (
	// The ESC control character, which starts every terminal escape sequence.
	esc = "\x1b"

	// An escape sequence that clears the screen of a terminal, and the printable
	// text that a colored [tint] handler would turn into the same sequence.
	clearScreen       = esc + "[2J"
	quotedClearScreen = `\x1b[2J`

	// Tells the child process of [TestFatal] what to do.
	fatalEnv = "EXPO_TEST_FATAL"
)

func TestInitSlogDefault(t *testing.T) {
	info := &debug.BuildInfo{
		GoVersion: "go0.test",
		Main:      debug.Module{Version: "v0.0.0-test"},
		Settings:  []debug.BuildSetting{{Key: "vcs.revision", Value: "test-revision"}},
	}

	tests := []struct {
		name       string
		debugLog   bool
		structured bool
		noColor    string
	}{
		{name: "text"},
		{name: "text_debug", debugLog: true},
		{name: "text_no_color", noColor: "1"},
		{name: "json", structured: true},
		{name: "json_debug", structured: true, debugLog: true},
		{name: "json_no_color", structured: true, noColor: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tt.noColor)
			stdout, stderr := redirectOutput(t)

			InitSlogDefault(tt.debugLog, tt.structured, info)
			slog.Warn("test record", slog.String("untrusted", "clear "+clearScreen))

			// Colored text goes to STDOUT, and JSON goes to STDERR: never both.
			logs, other := stdout(), stderr()
			if tt.structured {
				logs, other = other, logs
			}
			if other != "" {
				t.Errorf("output on the other stream = %q, want none", other)
			}

			// The build's versions are always logged, and its settings only at the debug level.
			for _, want := range []string{info.GoVersion, info.Main.Version} {
				if !strings.Contains(logs, want) {
					t.Errorf("logs = %q, want them to contain %q", logs, want)
				}
			}
			if got := strings.Contains(logs, info.Settings[0].Value); got != tt.debugLog {
				t.Errorf("build settings are logged = %t, want %t", got, tt.debugLog)
			}
			if got := slog.Default().Enabled(t.Context(), slog.LevelDebug); got != tt.debugLog {
				t.Errorf("debug level is enabled = %t, want %t", got, tt.debugLog)
			}

			// Text has colors unless NO_COLOR is set. JSON never has them, and every line is a record with its source.
			if got, want := strings.Contains(logs, esc), !tt.structured && tt.noColor == ""; got != want {
				t.Errorf("logs have colors = %t, want %t", got, want)
			}
			if tt.structured {
				for line := range strings.Lines(logs) {
					var record map[string]any
					if err := json.Unmarshal([]byte(line), &record); err != nil || record[slog.SourceKey] == nil {
						t.Errorf("log line %q: decoding error = %v, source = %v, want a JSON record with a source",
							line, err, record[slog.SourceKey])
					}
				}
			}

			// No mode lets logged text control the terminal.
			if strings.Contains(logs, clearScreen) {
				t.Errorf("logs = %q, want them not to contain the escape sequence %q", logs, clearScreen)
			}
		})
	}
}

// redirectOutput replaces [os.Stdout] and [os.Stderr] with files until the end of the test, and returns
// functions that read what was written to them so far. It also restores the default loggers at that point.
func redirectOutput(t *testing.T) (stdout, stderr func() string) {
	t.Helper()

	oldStdout, oldStderr := os.Stdout, os.Stderr
	oldLogger, oldWriter, oldFlags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		os.Stdout, os.Stderr = oldStdout, oldStderr
		slog.SetDefault(oldLogger)
		log.SetOutput(oldWriter) // [slog.SetDefault] redirects the [log] package too, but doesn't restore it.
		log.SetFlags(oldFlags)
	})

	open := func() (*os.File, func() string) {
		f, err := os.CreateTemp(t.TempDir(), "output")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })

		return f, func() string {
			b, err := io.ReadAll(io.NewSectionReader(f, 0, 1<<20))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}

	os.Stdout, stdout = open()
	os.Stderr, stderr = open()
	return stdout, stderr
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
	source := &slog.Source{File: "file.go", Line: 1}
	type wrapper struct{ S string }

	plainText := &textValue{text: []byte("plain text")}
	failedText := &textValue{text: []byte(clearScreen), err: errors.New("marshal error")}
	var nilText *textValue // Its MarshalText method panics.

	tests := []struct {
		name   string
		groups []string
		attr   slog.Attr
		want   slog.Attr
	}{
		{name: "plain_string", attr: slog.String("k", "plain text"), want: slog.String("k", "plain text")},
		{name: "empty_string", attr: slog.String("k", ""), want: slog.String("k", "")},
		{name: "escape_sequence", attr: slog.String("k", "a"+clearScreen+"b"), want: slog.String("k", "a␛[2Jb")},
		{name: "quoted_escape_sequence", attr: slog.String("k", "a"+quotedClearScreen+"b"), want: slog.String("k", `a\x1B[2Jb`)},
		{
			name: "both",
			attr: slog.String("k", clearScreen+quotedClearScreen+clearScreen),
			want: slog.String("k", `␛[2J\x1B[2J␛[2J`),
		},
		{name: "escaped_backslash", attr: slog.String("k", `a\\x1b[2J`), want: slog.String("k", `a\\x1B[2J`)},
		{name: "backslash_before_escape", attr: slog.String("k", `a\`+clearScreen), want: slog.String("k", `a\␛[2J`)},
		{name: "string_with_control_characters", attr: slog.String("k", "a\rb"), want: slog.String("k", "a\rb")},

		{name: "plain_error", attr: slog.Any("error", plainErr), want: slog.Any("error", plainErr)},
		{
			name: "error_with_escape_sequence",
			attr: slog.Any("error", errors.New("bad"+clearScreen)),
			want: slog.String("error", "bad␛[2J"),
		},
		{
			name: "error_that_quotes_an_escape_sequence",
			attr: slog.Any("error", fmt.Errorf("bad value %q", "x"+clearScreen)),
			want: slog.String("error", `bad value "x\x1B[2J"`),
		},
		{name: "plain_struct", attr: slog.Any("k", wrapper{S: "x"}), want: slog.Any("k", wrapper{S: "x"})},
		{
			name: "struct_with_escape_sequence",
			attr: slog.Any("k", wrapper{S: "x" + clearScreen}),
			want: slog.String("k", "{S:x␛[2J}"),
		},

		{name: "plain_text_marshaler", attr: slog.Any("k", plainText), want: slog.Any("k", plainText)},
		{
			name: "text_marshaler_with_escape_sequence",
			attr: slog.Any("k", &textValue{text: []byte("a" + clearScreen)}),
			want: slog.String("k", "a␛[2J"),
		},
		{name: "text_marshaler_error", attr: slog.Any("k", failedText), want: slog.Any("k", failedText)},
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
			name:   "attribute_in_group_with_message_key",
			groups: []string{"group"},
			attr:   slog.String(slog.MessageKey, "a\rb"),
			want:   slog.String(slog.MessageKey, "a\rb"),
		},

		{name: "int", attr: slog.Int("k", 7), want: slog.Int("k", 7)},
		{name: "bool", attr: slog.Bool("k", true), want: slog.Bool("k", true)},
		{name: "duration", attr: slog.Duration("k", time.Second), want: slog.Duration("k", time.Second)},
		{name: "time", attr: slog.Time("k", time.Unix(1, 0)), want: slog.Time("k", time.Unix(1, 0))},
		{name: "level", attr: slog.Any(slog.LevelKey, slog.LevelWarn), want: slog.Any(slog.LevelKey, slog.LevelWarn)},
		{name: "source", attr: slog.Any(slog.SourceKey, source), want: slog.Any(slog.SourceKey, source)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := sanitizeAttr(tt.groups, tt.attr); !got.Equal(tt.want) {
				t.Errorf("sanitizeAttr() = %v (%s), want %v (%s)", got, got.Value.Kind(), tt.want, tt.want.Value.Kind())
			}
		})
	}
}

func TestSanitizeAttrInTextHandler(t *testing.T) {
	t.Parallel()

	logRecord := func(l *slog.Logger, s string) {
		l.Warn("message "+s,
			slog.String("unquoted", s), slog.String("quoted", "a "+s), // The handler quotes values with spaces.
			slog.Any("error", fmt.Errorf("bad value %q: %s", s, s)),
			slog.Group("group", slog.String("nested", "a "+s)),
			slog.Any("text", &textValue{text: []byte("a " + s)}), slog.Any("nil_text", (*textValue)(nil)),
			slog.Any("panic_text", &textValue{panicText: "bad value " + s}),
		)
	}

	tests := []struct {
		name string
		text string
	}{
		{name: "escape_sequence", text: clearScreen},
		{name: "quoted_escape_sequence", text: quotedClearScreen},
		{name: "escaped_backslash", text: `\\x1b[2J`},
		{name: "operating_system_command", text: esc + "]0;title" + esc + `\`},
	}
	for _, tt := range tests {
		for _, noColor := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/no_color=%t", tt.name, noColor), func(t *testing.T) {
				t.Parallel()

				var plain, got bytes.Buffer
				opts := &tint.Options{NoColor: noColor, ReplaceAttr: sanitizeAttr}
				logRecord(slog.New(tint.NewTextHandler(&plain, opts)), "text")
				logRecord(slog.New(tint.NewTextHandler(&got, opts)), tt.text)

				want := strings.Count(plain.String(), esc)
				if noColor && want != 0 {
					t.Fatalf("plain record without colors = %q, want no control characters", plain.String())
				}
				if n := strings.Count(got.String(), esc); n != want {
					t.Errorf("record = %q with %d ESC characters, want %d as in the plain record", got.String(), n, want)
				}
			})
		}
	}
}

func TestSanitizeAttrInTextHandlerMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		char string
	}{
		{name: "carriage_return", char: "\r"},
		{name: "line_feed", char: "\n"},
		{name: "backspace", char: "\b"},
		{name: "c1_control_sequence_introducer", char: "\u009b"},
		{name: "bidirectional_override", char: "\u202e"},
		{name: "invalid_utf8", char: "\x9b"},
	}
	for _, tt := range tests {
		for _, noColor := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/no_color=%t", tt.name, noColor), func(t *testing.T) {
				t.Parallel()

				var plain, got bytes.Buffer
				opts := &tint.Options{NoColor: noColor, ReplaceAttr: sanitizeAttr}
				slog.New(tint.NewTextHandler(&plain, opts)).Warn("first second")
				slog.New(tint.NewTextHandler(&got, opts)).Warn("first" + tt.char + "second")

				want := strings.Count(plain.String(), tt.char) // Not 0 for the line feed, which also ends the record.
				if n := strings.Count(got.String(), tt.char); n != want {
					t.Errorf("record = %q with %d %q characters, want %d as in the plain record", got.String(), n, tt.char, want)
				}
			})
		}
	}
}

func TestBuildAttrs(t *testing.T) {
	t.Parallel()

	info := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "-buildmode", Value: "exe"},
		{Key: "-tags", Value: "a,b"},
		{Key: "CGO_ENABLED", Value: "1"},
		{Key: "CGO_CFLAGS", Value: ""},
		{Key: "GOARCH", Value: "arm64"},
		{Key: "GOARM64", Value: ""},
		{Key: "vcs.revision", Value: "abc123"},
		{Key: "vcs.modified", Value: "true"},
		{Key: "vcs.time", Value: ""},
	}}
	want := []any{
		slog.String("tags", "a,b"),
		slog.String("cgo_enabled", "1"),
		slog.String("goarch", "arm64"),
		slog.String("vcs_revision", "abc123"),
		slog.String("vcs_modified", "true"),
	}

	got := buildAttrs(info)
	equal := slices.EqualFunc(got, want, func(a, b any) bool {
		x, ok1 := a.(slog.Attr)
		y, ok2 := b.(slog.Attr)
		return ok1 && ok2 && x.Equal(y)
	})
	if !equal {
		t.Errorf("buildAttrs() = %v, want %v", got, want)
	}

	if got := buildAttrs(new(debug.BuildInfo)); len(got) != 0 {
		t.Errorf("buildAttrs() without settings = %v, want none", got)
	}
}

func TestFatal(t *testing.T) {
	t.Parallel()

	if mode := os.Getenv(fatalEnv); mode != "" {
		var err error
		if mode == "with_error" {
			err = errors.New("fatal test error")
		}
		l := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{AddSource: true}))
		Fatal(WithContext(t.Context(), l), "fatal test message", err, slog.String("key", "value"))
		return // Not reached: the parent process fails if the child doesn't exit with status 1.
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"with_error", "without_error"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestFatal$")
			cmd.Env = append(os.Environ(), fatalEnv+"="+mode)
			cmd.Stderr = &stderr

			err := cmd.Run()
			if exitErr, ok := errors.AsType[*exec.ExitError](err); !ok || exitErr.ExitCode() != 1 {
				t.Fatalf("child process error = %v, want exit status 1 (STDERR: %q)", err, stderr.String())
			}

			// The record is the first line: a test binary may print more when it exits.
			line, _, _ := bytes.Cut(stderr.Bytes(), []byte("\n"))
			var record map[string]any
			if err := json.Unmarshal(line, &record); err != nil {
				t.Fatalf("failed to decode the log record %q: %v", line, err)
			}

			if record[slog.LevelKey] != slog.LevelError.String() || record[slog.MessageKey] != "fatal test message" {
				t.Errorf("log record = %s, want the level %s and the given message", line, slog.LevelError)
			}
			if record["key"] != "value" {
				t.Errorf("log record = %s, want the given attribute", line)
			}
			if _, got := record["error"]; got != (mode == "with_error") {
				t.Errorf("log record has an error attribute = %t, want %t", got, mode == "with_error")
			}
			source, _ := record[slog.SourceKey].(map[string]any)
			file, _ := source["file"].(string)
			if got, want := filepath.Base(file), "slog_test.go"; got != want {
				t.Errorf("log record source file = %q, want %q, where Fatal was called", got, want)
			}
		})
	}
}
