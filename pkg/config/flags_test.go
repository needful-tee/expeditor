package config_test

import (
	"errors"
	"flag"
	"log/slog"
	"strings"
	"testing"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
)

func TestParseFlags(t *testing.T) {
	t.Parallel()

	defaults := config.Flags{MinLevel: slog.LevelInfo, TOMLPath: config.DefaultFilePath}
	minLevel := func(l slog.Level) config.Flags {
		return config.Flags{MinLevel: l, TOMLPath: config.DefaultFilePath}
	}

	// Asking for help is an error too, but one with a value of its own.
	help := func(err error) bool { return errors.Is(err, flag.ErrHelp) }
	invalid := func(err error) bool { return err != nil && !errors.Is(err, flag.ErrHelp) }

	tests := []struct {
		name    string
		args    string // Separated by spaces.
		want    config.Flags
		wantErr func(error) bool
	}{
		{name: "no_arguments", want: defaults},

		{name: "help_long", args: "--help", wantErr: help},
		{name: "help_short", args: "-h", wantErr: help},
		{name: "help_with_a_value", args: "--help=false", wantErr: help},
		{name: "version_long", args: "--version", want: config.Flags{Version: true, TOMLPath: config.DefaultFilePath}},
		{name: "version_short", args: "-V", want: config.Flags{Version: true, TOMLPath: config.DefaultFilePath}},
		{name: "json_long", args: "--json", want: config.Flags{JSONLog: true, TOMLPath: config.DefaultFilePath}},
		{name: "json_short", args: "-j", want: config.Flags{JSONLog: true, TOMLPath: config.DefaultFilePath}},

		// A path that the user specified is explicit, even if it's the default one.
		{name: "config_long", args: "--config a.toml", want: config.Flags{TOMLPath: "a.toml", ExplicitPath: true}},
		{name: "config_short", args: "-c a.toml", want: config.Flags{TOMLPath: "a.toml", ExplicitPath: true}},
		{name: "config_equals_sign", args: "-c=a.toml", want: config.Flags{TOMLPath: "a.toml", ExplicitPath: true}},
		{
			name: "config_default_path",
			args: "--config " + config.DefaultFilePath,
			want: config.Flags{TOMLPath: config.DefaultFilePath, ExplicitPath: true},
		},
		{name: "config_without_a_path", args: "--config", wantErr: invalid},

		// Each flag lowers or raises the level by one step, up to two steps, in any of its forms.
		{name: "quiet_long", args: "--quiet", want: minLevel(slog.LevelWarn)},
		{name: "quiet_short", args: "-q", want: minLevel(slog.LevelWarn)},
		{name: "quiet_long_twice", args: "--quiet --quiet", want: minLevel(slog.LevelError)},
		{name: "quiet_short_twice", args: "-q -q", want: minLevel(slog.LevelError)},
		{name: "quiet_double", args: "-qq", want: minLevel(slog.LevelError)},
		{name: "quiet_three_times", args: "-q -q -q", wantErr: invalid},
		{name: "quiet_double_and_single", args: "-qq --quiet", wantErr: invalid},
		{name: "quiet_triple", args: "-qqq", wantErr: invalid},
		{name: "verbose_long", args: "--verbose", want: minLevel(slog.LevelDebug)},
		{name: "verbose_short", args: "-v", want: minLevel(slog.LevelDebug)},
		{name: "verbose_long_twice", args: "--verbose --verbose", want: minLevel(logger.LevelTrace)},
		{name: "verbose_short_twice", args: "-v -v", want: minLevel(logger.LevelTrace)},
		{name: "verbose_double", args: "-vv", want: minLevel(logger.LevelTrace)},
		{name: "verbose_three_times", args: "-v -v -v", wantErr: invalid},
		{name: "verbose_double_and_single", args: "-vv --verbose", wantErr: invalid},
		{name: "verbose_triple", args: "-vvv", wantErr: invalid},

		{name: "quiet_and_verbose", args: "-q -v", wantErr: invalid},
		{name: "verbose_and_quiet", args: "--verbose --quiet", wantErr: invalid},
		{name: "quiet_double_and_verbose_double", args: "-qq -vv", wantErr: invalid},

		// The level flags take no value. "=true" is the exception: the [flag] package
		// passes the same value for a flag without one, so they can't tell the two apart.
		{name: "quiet_with_false", args: "-q=false", wantErr: invalid},
		{name: "quiet_double_with_number", args: "-qq=1", wantErr: invalid},
		{name: "verbose_with_false", args: "--verbose=false", wantErr: invalid},
		{name: "verbose_with_uppercase_true", args: "-v=TRUE", wantErr: invalid},
		{name: "verbose_with_nothing", args: "-vv=", wantErr: invalid},
		{name: "verbose_with_true", args: "-v=true", want: minLevel(slog.LevelDebug)},

		{
			name: "all_together",
			args: "-vv -j -c a.toml",
			want: config.Flags{JSONLog: true, MinLevel: logger.LevelTrace, TOMLPath: "a.toml", ExplicitPath: true},
		},

		{name: "stray_argument", args: "extra", wantErr: invalid},
		{name: "unknown_flag", args: "--nope", wantErr: invalid},
		{name: "removed_debug_long", args: "--debug", wantErr: invalid},
		{name: "removed_debug_short", args: "-d", wantErr: invalid},

		// Parsing stops at --help, so it wins over whatever follows it, and over the errors that only
		// the whole command line shows. It loses to an invalid argument before it. Errors win over --version.
		{name: "help_before_unknown_flag", args: "--help --nope", wantErr: help},
		{name: "help_before_stray_argument", args: "-q --help extra", wantErr: help},
		{name: "help_before_version", args: "--help --version", wantErr: help},
		{name: "help_after_version", args: "--version -h", wantErr: help},
		{name: "help_after_conflict", args: "-q -v --help", wantErr: help},
		{name: "help_after_repetition", args: "-q -q -q --help", wantErr: help},
		{name: "help_after_unknown_flag", args: "--nope --help", wantErr: invalid},
		{name: "help_after_flag_with_value", args: "-v=false --help", wantErr: invalid},
		{name: "help_after_stray_argument", args: "extra --help", wantErr: invalid},
		{name: "repetition_with_version", args: "-q -q -q --version", wantErr: invalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := config.ParseFlags(strings.Fields(tt.args))
			switch {
			case tt.wantErr == nil && err != nil:
				t.Fatalf("ParseFlags(%q) error = %v, want nil", tt.args, err)
			case tt.wantErr != nil && !tt.wantErr(err):
				t.Fatalf("ParseFlags(%q) error = %v, which isn't the expected error", tt.args, err)
			}
			if got != tt.want {
				t.Errorf("ParseFlags(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestUsage(t *testing.T) {
	t.Parallel()

	got := config.Usage("program-name")

	// The text is custom, so nothing but this test notices a flag that it leaves out.
	for _, want := range []string{
		"program-name [OPTIONS]",
		"--help, -h ", "--version, -V ", "--json, -j ", "--quiet, -q ", "-qq", "--verbose, -v ", "-vv", "--config, -c ",
		config.DefaultFilePath,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Usage() = %q, want it to contain %q", got, want)
		}
	}
}
