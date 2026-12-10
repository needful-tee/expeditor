// Package temporal initializes a Temporal worker.
package temporal

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"needful-t.ee/expeditor/internal/logger"
	"needful-t.ee/expeditor/pkg/config"
)

// workerStopTimeout is how long a worker waits for its in-flight tasks to finish during a graceful shutdown,
// before it cancels them (the Temporal SDK's default is not to wait at all). It should be shorter than the
// time that the runtime environment allows before it kills the process (e.g., 30 seconds in Kubernetes).
const workerStopTimeout = 10 * time.Second

// RunWorker connects to the Temporal server in the given configuration, starts a worker on its task queue, and
// blocks to keep it running until the given context is done, which triggers a graceful shutdown of the worker.
//
// A non-empty version enables Worker Versioning: the worker reports it as its build ID in the "expeditor" Worker
// Deployment, and receives tasks only after that version is set as the deployment's current (or ramping) one.
// An empty version runs an unversioned worker, which receives tasks right away (e.g., for local development).
func RunWorker(ctx context.Context, cfg *config.Details, version string) error {
	l := logger.FromContext(ctx)
	l.Info("Temporal server address: " + cfg.Temporal.Address) // Aesthetic choice: don't use attributes here.

	dialOpts := client.Options{
		HostPort:  cfg.Temporal.Address,
		Namespace: cfg.Temporal.Namespace,
		Logger:    log.NewStructuredLogger(l),
	}
	cli, err := client.DialContext(ctx, dialOpts)
	if err != nil {
		if ctx.Err() == nil {
			return fmt.Errorf("failed to dial Temporal: %w", err)
		}
		// A shutdown request at any startup phase is a graceful shutdown, not a failure.
		l.Warn("shutdown requested before connecting to Temporal", slog.Any("cause", context.Cause(ctx)))
		return nil
	}
	defer cli.Close()

	opts := worker.Options{WorkerStopTimeout: workerStopTimeout}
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
	w := worker.New(cli, cfg.Temporal.TaskQueue, opts)

	interrupt := make(chan any, 1)
	stop := context.AfterFunc(ctx, func() { interrupt <- context.Cause(ctx) })
	defer stop()

	if err := w.Run(interrupt); err != nil {
		return fmt.Errorf("failed to run Temporal worker: %w", err)
	}
	return nil
}
