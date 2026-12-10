// Expeditor ("expo") unifies Source Code Management (SCM), instant messaging,
// and AI platforms to accelerate code reviews and shorten time-to-merge.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"needful-t.ee/expeditor/internal/logger"
	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/temporal"
)

func main() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		fmt.Fprintln(os.Stderr, "Error: failed to read build info")
		os.Exit(1)
	}

	exit, debugLog, structured, path, mustExist := flags(info)
	if exit {
		os.Exit(0)
	}
	cfg, err := config.ParseFile(path, mustExist)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}

	logger.InitSlogDefault(debugLog, structured, info)
	ctx := waitForInterrupt(context.Background())
	version := info.Main.Version
	if cfg.Temporal.NoVersion {
		version = ""
	}
	if err := temporal.RunWorker(ctx, cfg, version); err != nil {
		logger.FatalContext(ctx, "fatal error", err)
	}
}

// waitForInterrupt intercepts SIGINT and SIGTERM signals from the OS, and returns a derived [context.Context]
// which gets canceled when that happens, with the signal as its cause. This enables a graceful shutdown
// in [temporal.RunWorker]. A second signal during that shutdown terminates the process immediately.
func waitForInterrupt(ctx context.Context) context.Context {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	ctx, cancel := context.WithCancelCause(ctx)

	go func() {
		select {
		case <-ctx.Done():
			signal.Stop(ch) // Restore the default behavior for subsequent signals.
		case sig := <-ch:
			signal.Stop(ch) // Restore the default behavior for subsequent signals.
			defer cancel(errors.New(sig.String()))
		}
	}()

	return ctx
}
