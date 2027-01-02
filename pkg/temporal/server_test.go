package temporal_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/testsuite"
)

const (
	testCaseTimeout  = 30 * time.Second
	devServerTimeout = 5 * time.Minute
)

var (
	devServer     *testsuite.DevServer
	devServerOnce sync.Once
	errDevServer  error
)

// TestMain closes the client of the shared Temporal dev server and stops the server after all the tests are done, in
// case any of them started it.
func TestMain(m *testing.M) {
	code := m.Run()

	if devServer != nil {
		devServer.Client().Close()
		if err := devServer.Stop(); err != nil {
			fmt.Fprintln(os.Stderr, "failed to stop Temporal dev server:", err)
			code = max(code, 1)
		}
	}

	os.Exit(code)
}

// sharedDevServer returns a local Temporal dev server which is shared by all the tests in this package.
//
// The first test that needs it starts it, and [TestMain] stops it. With "go test -short", the tests that need it are
// skipped. If the Temporal CLI is installed, it starts the server, otherwise the Temporal SDK downloads (and caches)
// it first. Tests should use task queue names that are unique per run (e.g., [testing.T.Name] with a random suffix) to
// stay isolated: the server keeps state between runs, e.g., with "go test -count=2".
func sharedDevServer(t *testing.T) *testsuite.DevServer {
	t.Helper()
	if testing.Short() {
		t.Skip("requires a Temporal dev server")
	}

	devServerOnce.Do(func() {
		// Not [testing.T.Context] or a logger of [testing.T.Output]: the server outlives the test that starts it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), devServerTimeout)
		defer cancel()

		l := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		opts := testsuite.DevServerOptions{
			ClientOptions: &client.Options{Logger: log.NewStructuredLogger(l)},
			Stdout:        io.Discard,
		}
		if path, err := exec.LookPath("temporal"); err == nil {
			opts.ExistingPath = path
		}

		devServer, errDevServer = testsuite.StartDevServer(ctx, opts)
	})

	if errDevServer != nil {
		t.Fatalf("failed to start Temporal dev server: %v", errDevServer)
	}
	return devServer
}
