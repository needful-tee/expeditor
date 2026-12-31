package logger

import (
	"bytes"
	"encoding/json"
	"errors"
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
)

// Tells the child process of [TestFatal] what to do.
const fatalEnv = "EXPO_TEST_FATAL"

func TestInitSlogDefault(t *testing.T) {
	info := &debug.BuildInfo{
		GoVersion: "go0.test",
		Main:      debug.Module{Version: "v0.0.0-test"},
		Settings:  []debug.BuildSetting{{Key: "vcs.revision", Value: "test-revision"}},
	}

	tests := []struct {
		name       string
		level      slog.Level
		structured bool
		noColor    string
	}{
		{name: "text_error", level: slog.LevelError},
		{name: "text_warn", level: slog.LevelWarn},
		{name: "text_info", level: slog.LevelInfo},
		{name: "text_debug", level: slog.LevelDebug},
		{name: "text_trace", level: LevelTrace},
		{name: "text_no_color", level: slog.LevelInfo, noColor: "1"},
		{name: "json_error", level: slog.LevelError, structured: true},
		{name: "json_warn", level: slog.LevelWarn, structured: true},
		{name: "json_info", level: slog.LevelInfo, structured: true},
		{name: "json_debug", level: slog.LevelDebug, structured: true},
		{name: "json_trace", level: LevelTrace, structured: true},
		{name: "json_no_color", level: slog.LevelInfo, structured: true, noColor: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tt.noColor)
			stdout, stderr := redirectOutput(t)

			InitSlogDefault(tt.level, tt.structured, info)
			slog.Warn("test record "+clearScreen, slog.String("untrusted", "clear "+clearScreen))

			// Text goes to STDOUT, and JSON goes to STDERR: never both.
			logs, other := stdout(), stderr()
			if tt.structured {
				logs, other = other, logs
			}
			if other != "" {
				t.Errorf("output on the other stream = %q, want none", other)
			}

			// The record of this test is a warning, the build's versions
			// are an info record, and its settings are a debug record.
			if got, want := strings.Contains(logs, "test record"), tt.level <= slog.LevelWarn; got != want {
				t.Errorf("test record is logged = %t, want %t", got, want)
			}
			for _, version := range []string{info.GoVersion, info.Main.Version} {
				if got, want := strings.Contains(logs, version), tt.level <= slog.LevelInfo; got != want {
					t.Errorf("build version %q is logged = %t, want %t", version, got, want)
				}
			}
			if got, want := strings.Contains(logs, info.Settings[0].Value), tt.level <= slog.LevelDebug; got != want {
				t.Errorf("build settings are logged = %t, want %t", got, want)
			}

			// The given level is the least severe one that the logger lets through.
			for _, l := range []slog.Level{LevelTrace, slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
				if got, want := slog.Default().Enabled(t.Context(), l), l >= tt.level; got != want {
					t.Errorf("level %v is enabled = %t, want %t", l, got, want)
				}
			}

			// Text has colors only on a terminal, which the redirected STDOUT isn't, with or without NO_COLOR. JSON
			// never has them. So no mode writes the ESC character here, and no logged text can control the terminal:
			// not in the message, which [tint] writes as it is, and not in a value.
			if strings.Contains(logs, esc) {
				t.Errorf("logs = %q, want them not to contain the ESC character", logs)
			}

			// Every line of JSON is a record with its source.
			if tt.structured {
				for line := range strings.Lines(logs) {
					var record map[string]any
					if err := json.Unmarshal([]byte(line), &record); err != nil || record[slog.SourceKey] == nil {
						t.Errorf("log line %q: decoding error = %v, source = %v, want a JSON record with a source",
							line, err, record[slog.SourceKey])
					}
				}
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

func TestErrAttr(t *testing.T) {
	t.Parallel()

	// Handlers other than the text handler see a plain attribute, after resolving its value.
	got := ErrAttr("failure")
	if want := slog.String("err", "failure"); got.Key != want.Key || !got.Value.Resolve().Equal(want.Value) {
		t.Errorf("ErrAttr() = %v, want %v", got, want)
	}

	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("message", got)
	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil || record["err"] != "failure" {
		t.Errorf("JSON record = %q (decoding error = %v), want the attribute err=failure", buf.String(), err)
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
			if _, got := record["err"]; got != (mode == "with_error") { // The key of [tint.Err].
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
