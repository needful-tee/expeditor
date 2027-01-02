package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"needful-t.ee/expeditor/pkg/logger"
)

// Flags holds the values of the command-line flags.
type Flags struct {
	Version      bool
	JSONLog      bool
	MinLevel     slog.Level // From --quiet or --verbose: [slog.LevelInfo] if neither is set.
	TOMLPath     string
	ExplicitPath bool // The user specified TOMLPath, even if it's the default one, so that file must exist.
}

// ParseFlags parses the given command-line arguments, without the program's name. Its error is [flag.ErrHelp] when
// they ask for help. It doesn't print anything and doesn't exit: its caller does that for [Flags.Version] and for an
// error, with the text of [Usage] unless it prints the version.
func ParseFlags(args []string) (Flags, error) {
	var parsed Flags
	var quiet, verbose slog.Level
	flags, _ := defineFlags(&parsed, &quiet, &verbose)

	if err := flags.Parse(args); err != nil {
		return Flags{}, err
	}
	switch {
	case flags.NArg() > 0:
		return Flags{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	case quiet != 0 && verbose != 0:
		return Flags{}, errors.New("the flags --quiet and --verbose are mutually exclusive")
	case quiet > slog.LevelError:
		return Flags{}, errors.New("the flag --quiet can't be specified more than twice")
	case verbose < logger.LevelTrace:
		return Flags{}, errors.New("the flag --verbose can't be specified more than twice")
	}

	// A missing config file is an error only if the user specified its path, even if it's the default one.
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "config" || f.Name == "c" {
			parsed.ExplicitPath = true
		}
	})

	parsed.MinLevel = slog.LevelInfo + quiet + verbose // At most one of the two sums isn't 0.
	return parsed, nil
}

// Usage returns the command-line usage text of the program with the given name. It's nicer than the default text of
// the [flag] package.
func Usage(program string) string {
	_, opts := defineFlags(new(Flags), new(slog.Level), new(slog.Level))
	return fmt.Sprintf("\nExpeditor\n\nUSAGE:\n   %s [OPTIONS]\n\nOPTIONS:\n%s", program, opts)
}

// defineFlags returns a new [flag.FlagSet] that stores the values of its flags in the given variables, and the lines
// that describe them in the usage text. That text is custom, so each flag needs three things here: its long form, its
// short form, and its line in the text. The --quiet and --verbose flags store the sums of the levels that they add to
// [slog.LevelInfo], which is 0.
func defineFlags(parsed *Flags, quiet, verbose *slog.Level) (*flag.FlagSet, string) {
	var opts strings.Builder
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // Parsing returns its errors, so it doesn't need to print them too.

	// Flag not defined on purpose: parsing then stops at either form and returns [flag.ErrHelp].
	usage := "Print command-line usage information and exit"
	fmt.Fprintf(&opts, "   --help, -h     %s\n", usage)

	usage = "Print app version information and exit"
	fmt.Fprintf(&opts, "   --version, -V  %s\n\n", usage)
	fs.BoolVar(&parsed.Version, "version", false, usage)
	fs.BoolVar(&parsed.Version, "V", false, usage)

	usage = "Output logs to stderr in JSON format (default: stdout with ANSI colors)"
	fmt.Fprintf(&opts, "   --json, -j     %s\n", usage)
	fs.BoolVar(&parsed.JSONLog, "json", false, usage)
	fs.BoolVar(&parsed.JSONLog, "j", false, usage)

	// Each of these flags adds a level, and may be repeated once: twice the warning level
	// is the error level, and twice the debug level is the trace level. The [flag] package
	// can't repeat a flag in one argument, so "-qq" and "-vv" are flags of their own.
	usage = "Log warning-level messages and above, or only errors with -qq (default: info level)"
	fmt.Fprintf(&opts, "   --quiet, -q    %s\n", usage)
	fs.BoolFunc("quiet", usage, adjustLevel(quiet, slog.LevelWarn))
	fs.BoolFunc("q", usage, adjustLevel(quiet, slog.LevelWarn))
	fs.BoolFunc("qq", usage, adjustLevel(quiet, slog.LevelError))

	usage = "Log debug-level messages and above, or trace-level and above with -vv"
	fmt.Fprintf(&opts, "   --verbose, -v  %s\n\n", usage)
	fs.BoolFunc("verbose", usage, adjustLevel(verbose, slog.LevelDebug))
	fs.BoolFunc("v", usage, adjustLevel(verbose, slog.LevelDebug))
	fs.BoolFunc("vv", usage, adjustLevel(verbose, logger.LevelTrace))

	usage = fmt.Sprintf(`Relative/absolute path to a TOML file (default: %q, if it exists)`, DefaultFilePath)
	fmt.Fprintf(&opts, "   --config, -c   %s\n", usage)
	fs.StringVar(&parsed.TOMLPath, "config", DefaultFilePath, usage)
	fs.StringVar(&parsed.TOMLPath, "c", DefaultFilePath, usage)

	return fs, opts.String()
}

// adjustLevel returns a function for a boolean flag that may be repeated: each occurrence adds the given level to the
// given sum, which moves the logging level away from the default. A value other than "true" is an error.
func adjustLevel(sum *slog.Level, l slog.Level) func(string) error {
	return func(value string) error {
		// The [flag] package passes "true" for a flag without a value, so "-v=true" passes for "-v".
		if value != "true" {
			return errors.New("this flag doesn't take a value")
		}
		*sum += l
		return nil
	}
}
