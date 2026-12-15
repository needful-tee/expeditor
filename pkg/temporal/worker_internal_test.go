package temporal

import (
	"errors"
	"testing"
	"time"
)

// TestShutdownBudget checks that the worst case of stopping a worker fits the time that Kubernetes allows
// by default between SIGTERM and SIGKILL. See the "Timeouts" section of docs/startup-and-shutdown.md.
func TestShutdownBudget(t *testing.T) {
	t.Parallel()

	const limit = 30 * time.Second

	// The SDK notifies the server, and then stops its workflow, local activity, and activity workers in turn.
	if worst := RPCTimeout + 3*StopTimeout; worst >= limit {
		t.Errorf("stopping a worker may take %s, want no more than %s", worst, limit)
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
