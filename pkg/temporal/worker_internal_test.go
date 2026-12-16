package temporal

import (
	"errors"
	"testing"
	"time"
)

// TestShutdownBudget checks that the expected worst case of stopping a worker fits the time that
// Kubernetes allows by default between SIGTERM and SIGKILL. This is a guideline, not a guarantee:
// the "Timeouts" section in docs/startup-and-shutdown.md explains what the expected worst case counts.
func TestShutdownBudget(t *testing.T) {
	t.Parallel()

	const limit = 30 * time.Second

	// The SDK notifies the server up to twice. In between, it stops its internal workers in turn. When the server
	// doesn't answer, the workflow and activity workers wait their whole timeout for their polls, even when idle.
	if expected := 2*RPCTimeout + 2*StopTimeout; expected >= limit {
		t.Errorf("stopping a worker is expected to take up to %s, want less than %s", expected, limit)
	}
}

// The Temporal SDK reports a fatal worker error only after two minutes of failed polls, which is too
// slow for a test with a real server. So this test calls the function that the SDK would call instead.
func TestWorkerFatalError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		notify bool
	}{
		{
			name:   "with_notification",
			notify: true,
		},
		{
			name: "without_notification",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			errFatal := errors.New("kaboom")
			w := new(Worker)

			var notified []error
			var onFatalError func(error)
			if tt.notify {
				onFatalError = func(err error) {
					notified = append(notified, err)
					if w.fatal.Load() == nil {
						t.Error("fatal error wasn't recorded before the notification, so Worker.Stop() may miss it")
					}
				}
			}

			w.options("test", onFatalError).OnFatalError(errFatal)

			if tt.notify && (len(notified) != 1 || !errors.Is(notified[0], errFatal)) {
				t.Errorf("notified errors = %v, want only %q", notified, errFatal)
			}
			for range 2 {
				if err := w.Stop(); !errors.Is(err, errFatal) {
					t.Errorf("Worker.Stop() error = %v, want %q", err, errFatal)
				}
			}
		})
	}
}
