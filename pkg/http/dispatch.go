package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/internal/logger"
)

// DispatchTimeout is the maximum duration for the Temporal client to wait for a response before timing out.
const DispatchTimeout = time.Second

// ServeHTTP isn't implemented yet: it doesn't dispatch to Temporal. Additional feature ideas to consider:
//   - Replace [WriteTimeout] with a round-trip timeout per provider (10s for GitHub, 3s for Slack).
//   - Implement idempotency / protection against replay attacks, using the X-GitHub-Delivery header
//     and https://hookdeck.com/webhooks/slack/guide-duplicates-ordering-retries-timeouts#duplicates.
//
// Once implemented, all event signatures will be verified cryptographically,
// to reject fake requests, so using a hostless default address is safe.
func (w *webhook) ServeHTTP(wr http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), DispatchTimeout)
	defer cancel()

	_, err := w.temporal.CheckHealth(ctx, &client.CheckHealthRequest{})
	l := logger.FromContext(ctx)
	status := http.StatusOK
	switch {
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		l.Warn("Temporal health check timed out", slog.Duration("timeout", DispatchTimeout))
		status = http.StatusGatewayTimeout
	case err != nil:
		l.Warn("Temporal health check failed", slog.Any("error", err))
		status = http.StatusServiceUnavailable
	}

	wr.WriteHeader(status)
}
