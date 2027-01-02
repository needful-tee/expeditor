package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
)

const (
	timestampHeader = "X-Slack-Request-Timestamp"
	signatureHeader = "X-Slack-Signature"

	// The maximum difference that we allow between an incoming HTTP request's
	// self-reported timestamp and our current timestamp, as a defense against replay attacks.
	// See https://docs.slack.dev/authentication/verifying-requests-from-slack/#validating-a-request.
	maxDifference = 5 * time.Minute
)

var secret = []byte(os.Getenv("EXPO_SLACK_SIGNING_SECRET"))

// errStale is the error of [checkTimestamp] for a timestamp that is too far from the current time.
var errStale = errors.New("stale timestamp")

// DispatchWebhookEvent starts Temporal workflows to handle incoming events, after verifying their timestamp and
// signature headers. The content type header has already been validated prior to calling this function.
//
// This function returns as soon as the workflow has been scheduled, it does not wait for it to complete. It returns to
// the third-party caller an HTTP status code that indicates the verification and dispatching results. Dispatching is
// idempotent, since our Temporal workflow ID is based on the Slack event's unique ID across attempts.
func DispatchWebhookEvent(ctx context.Context, h http.Header, payload []byte) int {
	l := logger.FromContext(ctx)
	if len(secret) == 0 {
		l.Warn("discarding request: signing secret not configured")
		return http.StatusServiceUnavailable
	}

	ts := h.Get(timestampHeader)
	if ts == "" {
		l.Warn("discarding request: missing header", slog.String("header", timestampHeader))
		return http.StatusBadRequest
	}
	switch age, err := checkTimestamp(ts, time.Now()); {
	case errors.Is(err, errStale):
		l.Warn("discarding request: stale header value", slog.String("header", timestampHeader), slog.Duration("difference", age))
		return http.StatusBadRequest
	case err != nil:
		l.Warn("discarding request: invalid header value",
			slog.String("header", timestampHeader), slog.String("value", config.Sanitize(ts)),
		)
		return http.StatusBadRequest
	}

	sig := h.Get(signatureHeader)
	if sig == "" {
		l.Warn("discarding request: missing header", slog.String("header", signatureHeader))
		return http.StatusUnauthorized
	}
	if !verifySignature(ts, payload, []byte(sig)) {
		l.Warn("discarding request: signature verification failed", slog.String("signature", config.Sanitize(sig)))
		return http.StatusForbidden
	}

	return http.StatusNotImplemented // Actual Temporal logic not implemented yet.
}

// checkTimestamp checks the value of a request's timestamp header: the time when Slack sent the request, in seconds
// since the Unix epoch. It returns the request's age at the given time, which is negative when the sender's clock is
// ahead of ours, and [errStale] with it if the two clocks are more than [maxDifference] apart. An age that a
// [time.Duration] can't hold is its largest or smallest value instead, and is stale either way.
func checkTimestamp(ts string, now time.Time) (time.Duration, error) {
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid timestamp: %w", err)
	}

	age := now.Sub(time.Unix(secs, 0))
	if age.Abs() > maxDifference {
		return age, errStale
	}
	return age, nil
}

// verifySignature implements https://docs.slack.dev/authentication/verifying-requests-from-slack/. Note that writing
// to the hash can never fail, based on the behavior of https://pkg.go.dev/hash#Hash.
func verifySignature(timestamp string, payload, got []byte) bool {
	mac := hmac.New(sha256.New, secret)
	_, _ = fmt.Fprintf(mac, "v0:%s:", timestamp)
	_, _ = mac.Write(payload)

	want := "v0=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), got)
}
