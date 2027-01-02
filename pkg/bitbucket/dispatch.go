package bitbucket

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/github"
	"needful-t.ee/expeditor/pkg/logger"
)

const (
	signatureHeader = "X-Hub-Signature"
	eventHeader     = "X-Event-Key"
	uuidHeader      = "X-Request-Uuid"
)

var secret = []byte(os.Getenv("EXPO_BITBUCKET_WEBHOOK_SECRET"))

// DispatchWebhookEvent starts Temporal workflows to handle incoming events, after verifying their
// signature header. The content type header has already been validated prior to calling this function.
//
// This function returns as soon as the workflow has been scheduled, it does not wait for it to complete. It returns
// to the third-party caller an HTTP status code that indicates the results of the verification and dispatching.
// Dispatching is idempotent, since our Temporal workflow ID is based on the Bitbucket event's request UUID.
func DispatchWebhookEvent(ctx context.Context, h http.Header, payload []byte) int {
	l := logger.FromContext(ctx)
	if len(secret) == 0 {
		l.Warn("discarding request: webhook secret not configured")
		return http.StatusServiceUnavailable
	}

	sig := h.Get(signatureHeader)
	if sig == "" {
		l.Warn("discarding request: missing header", slog.String("header", signatureHeader))
		return http.StatusUnauthorized
	}
	if !github.VerifySignature(secret, payload, []byte(sig)) {
		l.Warn("discarding request: signature verification failed", slog.String("signature", config.Sanitize(sig)))
		return http.StatusForbidden
	}

	// The signature covers only the payload, so the headers are untrusted even when it's valid.
	eventType, eventID := config.Sanitize(h.Get(eventHeader)), config.Sanitize(h.Get(uuidHeader))

	// This log is temporary, just until we use these values for real.
	// Self reminder: check eventType against an allow-list, and validate eventID as a workflow ID.
	l.Info("dispatching event", slog.String("event_type", eventType), slog.String("event_id", eventID))
	return http.StatusNotImplemented // Actual Temporal logic not implemented yet.
}
