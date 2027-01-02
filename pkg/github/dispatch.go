package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"

	"github.com/lmittmann/tint"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
)

const (
	contentTypeHeader = "Content-Type"
	formContentType   = "application/x-www-form-urlencoded"

	signatureHeader = "X-Hub-Signature-256"
	eventHeader     = "X-Github-Event"
	deliveryHeader  = "X-Github-Delivery"
)

var secret = []byte(os.Getenv("EXPO_GITHUB_WEBHOOK_SECRET"))

// DispatchWebhookEvent starts Temporal workflows to handle incoming events, after verifying their
// signature header. The content type header has already been validated prior to calling this function.
//
// This function returns as soon as the workflow has been scheduled, it does not wait for it to complete. It returns
// to the third-party caller an HTTP status code that indicates the results of the verification and dispatching.
// Dispatching is idempotent, since our Temporal workflow ID is based on the GitHub event's delivery ID.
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
	if !VerifySignature(secret, payload, []byte(sig)) {
		l.Warn("discarding request: signature verification failed", slog.String("signature", config.Sanitize(sig)))
		return http.StatusForbidden
	}

	// If the payload is a URL-encoded web form, extract the JSON payload from it (after signature verification).
	if mimeType, _, _ := mime.ParseMediaType(h.Get(contentTypeHeader)); mimeType == formContentType {
		var err error
		if payload, err = extractJSON(payload); err != nil {
			l.Warn("discarding request: invalid URL-encoded web form", tint.Err(err))
			return http.StatusBadRequest
		}
	}

	// The signature covers only the payload, so the headers are untrusted even when it's valid.
	eventType, eventID := config.Sanitize(h.Get(eventHeader)), config.Sanitize(h.Get(deliveryHeader))

	// This log is temporary, just until we use these values for real.
	// Self reminder: check eventType against an allow-list, and validate eventID as a workflow ID.
	l.Info("dispatching event", slog.String("type", eventType), slog.String("id", eventID), slog.Int("len", len(payload)))
	return http.StatusNotImplemented // Actual Temporal logic not implemented yet.
}

// VerifySignature implements https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries
// and https://support.atlassian.com/bitbucket-cloud/docs/manage-webhooks/#Validating-webhook-deliveries.
// Note that writing to the hash can never fail, based on the behavior of https://pkg.go.dev/hash#Hash.
func VerifySignature(key, payload, got []byte) bool {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)

	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), got)
}

// extractJSON returns the JSON payload of an event that GitHub sent as a URL-encoded web form.
// See https://docs.github.com/en/webhooks/using-webhooks/creating-webhooks#creating-a-repository-webhook.
func extractJSON(body []byte) ([]byte, error) {
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, fmt.Errorf("payload parsing error: %w", err)
	}

	payload := form.Get("payload")
	if payload == "" {
		return nil, errors.New("web form without JSON")
	}
	return []byte(payload), nil
}
