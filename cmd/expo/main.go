// Expeditor ("expo") unifies Source Code Management (SCM), instant messaging,
// and AI platforms to accelerate code reviews and shorten time-to-merge.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/http"
	"needful-t.ee/expeditor/pkg/logger"
	"needful-t.ee/expeditor/pkg/temporal"
)

func main() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		fmt.Fprintln(os.Stderr, "Error: failed to read build info")
		os.Exit(1)
	}

	opts, err := config.ParseFlags(os.Args[1:])
	usage := config.Usage(filepath.Base(os.Args[0]))
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Println(usage)
		os.Exit(0)
	case err != nil:
		fmt.Fprintln(os.Stderr, "Error:", err)
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2) // Same as the exit status of the [flag] package for invalid flags.
	case opts.Version:
		fmt.Printf("Expeditor version: %s\n", info.Main.Version)
		os.Exit(0)
	}

	cfg, err := config.ParseFile(opts.TOMLPath, opts.ExplicitPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if err := http.CheckConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if err := temporal.CheckConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}

	logger.InitSlogDefault(opts.MinLevel, opts.JSONLog, info)
	ctx, stop := context.WithCancelCause(logger.WithContext(context.Background(), slog.Default()))
	waitForInterrupt(ctx, stop)
	version := info.Main.Version
	if cfg.Temporal.NoVersion {
		version = ""
	}

	// Connect to Temporal before accepting HTTP requests. If the worker
	// stops by itself later, on a fatal error, it stops the HTTP webhook too.
	worker, temporalErr := temporal.StartWorker(ctx, cfg, version, stop)
	if temporalErr != nil {
		logger.Fatal(ctx, "fatal error", temporalErr)
	}

	// Blocks until a shutdown is requested or the HTTP webhook fails. The worker stops handling tasks as soon
	// as a shutdown is requested, but its connection to Temporal closes only after the HTTP webhook has stopped,
	// i.e. after in-flight requests are passed to the Temporal task queue, to prevent event loss.
	httpErr := http.RunWebhook(ctx, cfg, worker.Client)
	stop(httpErr) // No effect unless the HTTP webhook failed, which starts an unsolicited shutdown.

	if err := errors.Join(httpErr, worker.Stop()); err != nil {
		logger.Fatal(ctx, "fatal error", err)
	}
}

// waitForInterrupt intercepts SIGINT and SIGTERM signals from the OS: the first one cancels the given
// [context.Context], with the signal as its cause, which starts a graceful shutdown. Once that context
// is done, for this or any other reason (a fatal error in the Temporal worker, a failure of the HTTP webhook),
// both signals get their default behavior back: a signal during a shutdown terminates the process immediately.
func waitForInterrupt(ctx context.Context, cancel context.CancelCauseFunc) {
	trap := make(chan os.Signal, 1)
	signal.Notify(trap, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		select {
		case sig := <-trap:
			signal.Stop(trap) // Restore the default behavior for subsequent signals.
			cancel(errors.New(sig.String() + " signal"))
		case <-ctx.Done():
			signal.Stop(trap)
		}
	}()
}
