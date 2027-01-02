package temporal

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
)

const (
	// RPCTimeout sets the value of [client.Options.RPCTimeout] (Temporal SDK default = 10 seconds). This affects
	// shutdowns too: a worker that stops notifies the server once or twice, and waits this long for each answer when
	// the server is slow or unreachable. See [StopTimeout] to understand how the two timeouts add up to the expected
	// worst case of a shutdown.
	RPCTimeout = 9 * time.Second

	// StopTimeout is how long a worker waits for its in-flight tasks to finish during a graceful shutdown, before it
	// cancels them (the Temporal SDK's default is not to wait at all).
	//
	// The expected worst case of stopping a worker is: 2*[RPCTimeout] + 2*[StopTimeout]. The SDK applies this timeout
	// to each of its internal workers in turn. When the server doesn't answer, the workflow and activity workers both
	// wait this long for their polls, even when they are idle. Local activities are rare and fast, so they don't
	// count.
	//
	// That worst case should be shorter than the time that the runtime environment allows before it kills the process
	// (e.g., 30 seconds by default in Kubernetes). This is a guideline, not a guarantee: see the "Timeouts" section in
	// docs/startup-and-shutdown.md.
	StopTimeout = 5 * time.Second
)

// Worker is a started Temporal worker, together with its connection to the Temporal server.
type Worker struct {
	Client client.Client
	worker worker.Worker

	fatal   atomic.Pointer[error]
	stop    sync.Once
	unwatch func() bool // Stops watching the context that [StartWorker] received.
}

// StartWorker connects to the Temporal server in the given configuration, starts a worker on its task queue,
// and returns without waiting for it to stop. The caller must call [Worker.Stop] to shut it down gracefully.
//
// The given context is used to request a shutdown. If it's done before the connection to Temporal is established, this
// function reports no error and returns a worker that never started but is safe to stop. When the context is done
// after startup, the worker stops polling for tasks and waits for in-flight tasks to complete ([StopTimeout]).
// Its connection stays open until [Worker.Stop], so that others can still use [Worker.Client] in the meantime.
//
// A non-empty version enables [Worker Versioning]: the worker reports it as its build ID in the "expeditor" Worker
// Deployment, and receives tasks only after that version is set as the deployment's current (or ramping) one. An empty
// version runs an unversioned worker, which receives tasks right away (usually for local development).
//
// A fatal error (e.g., the worker's namespace is deleted) makes the worker stop by itself. It then passes that error
// to the given function, unless it is nil, and [Worker.Stop] returns that error too.
//
// [Worker Versioning]: https://docs.temporal.io/develop/go/workflows/versioning
func StartWorker(ctx context.Context, cfg *config.Details, version string, onFatalError func(error)) (*Worker, error) {
	l := logger.FromContext(ctx)
	l.Info("Temporal server address: " + cfg.Temporal.Address) // Aesthetic choice: don't use attributes here.

	w := new(Worker)
	var err error
	w.Client, err = client.DialContext(ctx, client.Options{
		HostPort:   cfg.Temporal.Address,
		Namespace:  cfg.Temporal.Namespace,
		Logger:     log.NewStructuredLogger(l),
		RPCTimeout: RPCTimeout,
	})
	if err != nil {
		if ctx.Err() == nil {
			return nil, fmt.Errorf("failed to connect to Temporal: %w", err)
		}
		// A shutdown request that interrupts the connection attempt is a graceful shutdown, not a failure.
		l.Info("shutdown requested before connecting to Temporal", slog.Any("cause", context.Cause(ctx)))
		return w, nil
	}

	w.worker = worker.New(w.Client, cfg.Temporal.TaskQueue, w.options(version, onFatalError))
	if err := w.worker.Start(); err != nil {
		w.Client.Close()
		return nil, fmt.Errorf("failed to start Temporal worker: %w", err)
	}

	// Don't wait for the caller to get to [Worker.Stop]: it may be busy shutting down other things first.
	w.unwatch = context.AfterFunc(ctx, w.worker.Stop)
	return w, nil
}

// options returns the Temporal SDK options of the worker.
// [StartWorker] describes the effects of the given version and fatal error function.
func (w *Worker) options(version string, onFatalError func(error)) worker.Options {
	opts := worker.Options{
		WorkerStopTimeout: StopTimeout,
		OnFatalError: func(err error) {
			w.fatal.Store(&err) // First, so [Worker.Stop] returns it to whoever reacts to the notification below.
			if onFatalError != nil {
				onFatalError(err)
			}
		},
	}
	if version != "" {
		opts.DeploymentOptions = worker.DeploymentOptions{
			UseVersioning: true,
			Version: worker.WorkerDeploymentVersion{
				DeploymentName: "expeditor",
				BuildID:        version,
			},
			DefaultVersioningBehavior: workflow.VersioningBehaviorAutoUpgrade,
		}
	}
	return opts
}

// Stop shuts down the worker gracefully and closes its connection to the Temporal server. It blocks until both are
// done: the worker waits for its in-flight tasks to finish, and cancels those that take too long (see [StopTimeout]).
// If the worker is already shutting down because the context that [StartWorker] received is done, this waits for that
// shutdown. It returns the fatal error that made the worker stop by itself, if any. It is safe to call more than once,
// even concurrently: every call waits for the same shutdown, and returns the same result.
func (w *Worker) Stop() error {
	w.stop.Do(func() {
		if w.worker == nil {
			return // Shutdown requested before connecting to Temporal, so there's nothing to stop.
		}
		w.unwatch()
		w.worker.Stop() // Waits for a shutdown that is already in progress, instead of starting a second one.
		w.Client.Close()
	})

	if err := w.fatal.Load(); err != nil {
		return fmt.Errorf("fatal Temporal worker error: %w", *err)
	}
	return nil
}
