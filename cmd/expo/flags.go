package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"needful-t.ee/expeditor/pkg/config"
)

type cmdLine struct {
	exit         bool // Help or version information was printed: there's nothing else to do.
	debugLog     bool
	structured   bool
	configPath   string
	explicitPath bool // The user specified configPath, so that file must exist.
}

func flags(info *debug.BuildInfo) cmdLine {
	var parsed cmdLine
	var help, version bool
	var opts strings.Builder

	usage := "Print command-line usage information and exit"
	fmt.Fprintf(&opts, "   --help, -h     %s\n", usage)
	flag.BoolVar(&help, "help", false, usage)
	flag.BoolVar(&help, "h", false, usage)

	usage = "Print app version information and exit"
	fmt.Fprintf(&opts, "   --version, -v  %s\n\n", usage)
	flag.BoolVar(&version, "version", false, usage)
	flag.BoolVar(&version, "v", false, usage)

	usage = "Log debug-level messages and above (default: info-level and above)"
	fmt.Fprintf(&opts, "   --debug, -d    %s\n", usage)
	flag.BoolVar(&parsed.debugLog, "debug", false, usage)
	flag.BoolVar(&parsed.debugLog, "d", false, usage)

	usage = "Output logs to stderr in JSON format (default: stdout with ANSI colors)"
	fmt.Fprintf(&opts, "   --json, -j     %s\n\n", usage)
	flag.BoolVar(&parsed.structured, "json", false, usage)
	flag.BoolVar(&parsed.structured, "j", false, usage)

	usage = fmt.Sprintf(`Relative/absolute path to a TOML file (default: %q, if it exists)`, config.DefaultFilePath)
	fmt.Fprintf(&opts, "   --config, -c   %s\n", usage)
	flag.StringVar(&parsed.configPath, "config", config.DefaultFilePath, usage)
	flag.StringVar(&parsed.configPath, "c", config.DefaultFilePath, usage)

	flag.Usage = func() { printHelp(os.Stderr, opts.String()) }
	flag.Parse()
	switch {
	case flag.NArg() > 0:
		fmt.Fprintln(os.Stderr, "unexpected arguments:", strings.Join(flag.Args(), " "))
		flag.Usage()
		os.Exit(2) // Same as the exit code for invalid flags in [flag.Parse].
	case help:
		printHelp(os.Stdout, opts.String())
	case version:
		fmt.Printf("Expeditor version: %s\n", info.Main.Version)
	}

	// A missing config file is an error only if the user specified its path, even if it's the default one.
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "config" || f.Name == "c" {
			parsed.explicitPath = true
		}
	})

	parsed.exit = help || version
	return parsed
}

// Nicer than the default text in [flag.Usage].
func printHelp(w io.Writer, opts string) {
	var help strings.Builder
	help.WriteString("\nExpeditor\n\n")
	fmt.Fprintf(&help, "USAGE:\n   %s [OPTIONS]\n\n", filepath.Base(os.Args[0]))
	fmt.Fprintf(&help, "OPTIONS:\n%s", opts)
	_, _ = fmt.Fprintln(w, help.String())
}
