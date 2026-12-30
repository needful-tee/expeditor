package temporal_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
	"needful-t.ee/expeditor/pkg/temporal"
)

func TestStartWorker(t *testing.T) {
	t.Parallel()
	srv := sharedDevServer(t)

	tests := []struct {
		name     string
		version  string
		wantMode enumspb.WorkerVersioningMode
	}{
		{
			name:     "versioned",
			version:  "test",
			wantMode: enumspb.WORKER_VERSIONING_MODE_VERSIONED,
		},
		{
			name:     "unversioned",
			version:  "",
			wantMode: enumspb.WORKER_VERSIONING_MODE_UNSPECIFIED,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
			ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), l), testCaseTimeout)
			t.Cleanup(cancel)

			cfg := &config.Details{
				Temporal: config.Temporal{
					Address:   srv.FrontendHostPort(),
					Namespace: client.DefaultNamespace,
					// Must be unique per run: the shared server still lists the pollers of
					// previous runs (e.g., "go test -count=2") for a while after they stop.
					TaskQueue: fmt.Sprintf("%s_%s", t.Name(), rand.Text()),
				},
			}

			// Start Temporal worker & connect it to the server.
			w, err := temporal.StartWorker(ctx, cfg, tt.version, nil)
			if err != nil {
				t.Fatalf("StartWorker() error = %v", err)
			}

			// Never let the worker outlive the test, even if the test fails.
			t.Cleanup(func() { _ = w.Stop() })

			// Wait for the worker to start polling the server's task queue.
			ticker := time.NewTicker(10 * time.Millisecond)
			t.Cleanup(ticker.Stop)

			cli := srv.Client()
			for {
				resp, err := cli.DescribeTaskQueue(ctx, cfg.Temporal.TaskQueue, enumspb.TASK_QUEUE_TYPE_WORKFLOW)
				if err == nil && len(resp.GetPollers()) > 0 {
					if got := resp.GetPollers()[0].GetDeploymentOptions().GetWorkerVersioningMode(); got != tt.wantMode {
						t.Errorf("worker versioning mode = %v, want %v", got, tt.wantMode)
					}
					break
				}
				select {
				case <-ticker.C:
					// Continue polling.
				case <-ctx.Done():
					t.Fatalf("worker didn't start polling task queue: last error = %v", err)
				}
			}

			// Stop the worker, and wait for its graceful shutdown. Concurrent calls must be safe,
			// and so must the one in the cleanup function above, after the worker has stopped.
			errs := make(chan error, 2)
			var wg sync.WaitGroup
			for range cap(errs) {
				wg.Go(func() { errs <- w.Stop() })
			}
			wg.Wait()
			close(errs)

			for err := range errs {
				if err != nil {
					t.Errorf("Worker.Stop() error = %v, want graceful shutdown", err)
				}
			}
		})
	}
}

// TestStartWorkerStopsWithContext checks that the worker stops by itself as soon as its context is done,
// without a call to Stop, and that its connection to Temporal stays open until that call, which then closes it.
func TestStartWorkerStopsWithContext(t *testing.T) {
	t.Parallel()
	srv := sharedDevServer(t)

	// The only sign that a worker has stopped is this log message of the Temporal SDK.
	stopped := make(chan struct{})
	l := logger.NewTextHandler(t.Output(), slog.LevelDebug)
	h := logWatcher{Handler: l, msg: "Stopped Worker", seen: stopped, once: new(sync.Once)}
	ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), slog.New(h)))
	t.Cleanup(func() { cancel(nil) })

	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   srv.FrontendHostPort(),
			Namespace: client.DefaultNamespace,
			TaskQueue: fmt.Sprintf("%s_%s", t.Name(), rand.Text()),
		},
	}

	w, err := temporal.StartWorker(ctx, cfg, "", nil)
	if err != nil {
		t.Fatalf("StartWorker() error = %v", err)
	}

	// Never let the worker outlive the test, even if the test fails.
	t.Cleanup(func() { _ = w.Stop() })

	cancel(errors.New("test shutdown"))
	select {
	case <-stopped:
	case <-time.After(testCaseTimeout):
		t.Fatal("worker didn't stop after its context was canceled")
	}

	// Others may still need the connection, e.g. in-flight HTTP requests.
	healthCtx, cancelHealth := context.WithTimeout(t.Context(), testCaseTimeout)
	t.Cleanup(cancelHealth)
	if _, err := w.Client.CheckHealth(healthCtx, &client.CheckHealthRequest{}); err != nil {
		t.Errorf("Client.CheckHealth() error = %v, want an open connection after the worker stopped", err)
	}

	if err := w.Stop(); err != nil {
		t.Errorf("Worker.Stop() error = %v, want graceful shutdown", err)
	}

	// Stopping the worker closes the connection too.
	if _, err := w.Client.CheckHealth(healthCtx, &client.CheckHealthRequest{}); err == nil {
		t.Error("Client.CheckHealth() error = nil, want a closed connection after Worker.Stop()")
	}
}

func TestStartWorkerDialError(t *testing.T) {
	t.Parallel()

	ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   unusedAddr(t),
			Namespace: client.DefaultNamespace,
			TaskQueue: t.Name(),
		},
	}

	w, err := temporal.StartWorker(ctx, cfg, "test", nil)
	if err == nil {
		_ = w.Stop()
		t.Errorf("StartWorker() error = nil, want %q", "failed to connect to Temporal")
	}
}

func TestStartWorkerCanceledDuringDial(t *testing.T) {
	t.Parallel()

	l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
	ctx, cancel := context.WithCancel(logger.WithContext(t.Context(), l))
	cancel()

	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   unusedAddr(t),
			Namespace: client.DefaultNamespace,
			TaskQueue: t.Name(),
		},
	}

	w, err := temporal.StartWorker(ctx, cfg, "test", nil)
	if err != nil {
		t.Fatalf("StartWorker() error = %v, want graceful shutdown", err)
	}
	if err := w.Stop(); err != nil {
		t.Errorf("Worker.Stop() error = %v, want nil for a worker that never started", err)
	}
}

func TestStartWorkerStartError(t *testing.T) {
	t.Parallel()
	srv := sharedDevServer(t)

	l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
	ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), l), testCaseTimeout)
	t.Cleanup(cancel)

	// The worker can connect to the server, but can't start in a namespace that doesn't exist.
	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   srv.FrontendHostPort(),
			Namespace: "no-such-namespace",
			TaskQueue: t.Name(),
		},
	}

	w, err := temporal.StartWorker(ctx, cfg, "test", nil)
	if err == nil {
		_ = w.Stop()
		t.Errorf("StartWorker() error = nil, want %q", "failed to start Temporal worker")
	}
}

// logWatcher is a [slog.Handler] that closes a channel the first time it handles a record with
// a specific message. Other than that, it passes everything on to the handler that it wraps.
type logWatcher struct {
	slog.Handler

	msg  string
	seen chan struct{}
	once *sync.Once
}

//nolint:gocritic // The interface takes the record by value.
func (h logWatcher) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.once.Do(func() { close(h.seen) })
	}
	return h.Handler.Handle(ctx, r) //nolint:wrapcheck // Pass-through.
}

func (h logWatcher) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.Handler = h.Handler.WithAttrs(attrs)
	return h
}

func (h logWatcher) WithGroup(name string) slog.Handler {
	h.Handler = h.Handler.WithGroup(name)
	return h
}

func unusedAddr(t *testing.T) string {
	t.Helper()

	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	return addr
}
