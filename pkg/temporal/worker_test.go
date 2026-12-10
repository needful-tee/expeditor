package temporal_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"testing"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/internal/logger"
	"needful-t.ee/expeditor/internal/loggertest"
	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/temporal"
)

func TestRunWorker(t *testing.T) {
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

			ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), loggertest.New(t)), testCaseTimeout)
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
			done := make(chan error, 1)
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				done <- temporal.RunWorker(ctx, cfg, tt.version)
			}()

			// Never let the worker outlive the test, even if the test fails:
			// its logger panics when it writes to a test that has completed.
			t.Cleanup(func() {
				cancel()
				select {
				case <-stopped:
				case <-time.After(testCaseTimeout):
					t.Error("RunWorker() is still running at the end of the test")
				}
			})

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
				case err := <-done:
					t.Fatalf("RunWorker() returned before the worker started polling: error = %v", err)
				case <-ctx.Done():
					t.Fatalf("worker didn't start polling task queue: last error = %v", err)
				case <-ticker.C:
					// Continue polling.
				}
			}

			// Stop the worker, and wait for its graceful shutdown.
			// Because we cancel the context, we can't use it as a timeout.
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("RunWorker() error = %v, want graceful shutdown", err)
				}
			case <-time.After(testCaseTimeout):
				t.Fatal("RunWorker() didn't return after its context was canceled")
			}
		})
	}
}

func TestRunWorkerDialError(t *testing.T) {
	t.Parallel()

	ctx := logger.WithContext(t.Context(), loggertest.New(t))
	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   unusedAddr(t),
			Namespace: client.DefaultNamespace,
			TaskQueue: t.Name(),
		},
	}

	if err := temporal.RunWorker(ctx, cfg, "test"); err == nil {
		t.Errorf("RunWorker() error = nil, want %q", "failed to dial Temporal")
	}
}

func TestRunWorkerCanceledDuringDial(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(logger.WithContext(t.Context(), loggertest.New(t)))
	cancel()

	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   unusedAddr(t),
			Namespace: client.DefaultNamespace,
			TaskQueue: t.Name(),
		},
	}

	if err := temporal.RunWorker(ctx, cfg, "test"); err != nil {
		t.Errorf("RunWorker() error = %v, want graceful shutdown", err)
	}
}

func TestRunWorkerStartError(t *testing.T) {
	t.Parallel()
	srv := sharedDevServer(t)

	ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), loggertest.New(t)), testCaseTimeout)
	t.Cleanup(cancel)

	// The worker can connect to the server, but can't start in a namespace that doesn't exist.
	cfg := &config.Details{
		Temporal: config.Temporal{
			Address:   srv.FrontendHostPort(),
			Namespace: "no-such-namespace",
			TaskQueue: t.Name(),
		},
	}

	if err := temporal.RunWorker(ctx, cfg, "test"); err == nil {
		t.Errorf("RunWorker() error = nil, want %q", "failed to run Temporal worker")
	}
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
