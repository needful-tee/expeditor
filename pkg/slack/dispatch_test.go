package slack

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"needful-t.ee/expeditor/pkg/logger"
)

// Slack's own example of a signed request, in
// https://docs.slack.dev/authentication/verifying-requests-from-slack/#validating-a-request.
const (
	docSecret    = "8f742231b10e8888abcd99yyyzzz85a5"
	docTimestamp = "1531420618"
	docPayload   = "token=xyzz0WbapA4vBCDEFasx0q6G&team_id=T1DC2JH3J&team_domain=testteamnow" +
		"&channel_id=G8PSS9T3V&channel_name=foobar&user_id=U2CERLKJA&user_name=roadrunner" +
		"&command=%2Fwebhook-collect&text=&response_url=https%3A%2F%2Fhooks.slack.com%2Fcommands" +
		"%2FT1DC2JH3J%2F397700885554%2F96rGlfmibIGlgcZRskXaIFfN" +
		"&trigger_id=398738663015.47445629121.803a0bc887a14d10d2c447fce8b6703c"
	docSignature = "v0=a2114d57b48eac39b9ad189dd8316235a7b4a8d21a10bd27519666489c69b503"
)

// docTime is the time at which Slack sent its example request.
var docTime = time.Unix(1531420618, 0)

// TestMain replaces the signing secret, which the package reads from its environment when it's initialized, so the
// tests don't depend on the environment that they run in.
func TestMain(m *testing.M) {
	secret = []byte(docSecret)
	m.Run()
}

func sign(key, timestamp, payload string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("v0:" + timestamp + ":" + payload))
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

func TestDispatchWebhookEvent(t *testing.T) {
	t.Parallel()

	const later = "1531420619" // One second after the example's timestamp.
	tests := []struct {
		name      string
		delay     time.Duration // The current time when the request arrives, relative to the example's timestamp.
		timestamp string
		signature string
		payload   string
		want      int
	}{
		{
			name:      "documented_example",
			timestamp: docTimestamp,
			signature: docSignature,
			payload:   docPayload,
			want:      http.StatusNotImplemented,
		},

		// The timestamp: [FuzzCheckTimestamp] checks which values and ages are acceptable,
		// for any limit, and the last two cases here check the limit itself. The signatures are valid.
		{
			name:      "missing_timestamp",
			signature: docSignature,
			payload:   docPayload,
			want:      http.StatusBadRequest,
		},
		{
			name:      "timestamp_not_a_number",
			timestamp: "now",
			signature: sign(docSecret, "now", docPayload),
			payload:   docPayload,
			want:      http.StatusBadRequest,
		},
		{
			name:      "oldest_timestamp",
			delay:     5 * time.Minute,
			timestamp: docTimestamp,
			signature: docSignature,
			payload:   docPayload,
			want:      http.StatusNotImplemented,
		},
		{
			name:      "timestamp_too_old",
			delay:     5*time.Minute + time.Nanosecond,
			timestamp: docTimestamp,
			signature: docSignature,
			payload:   docPayload,
			want:      http.StatusBadRequest,
		},

		// The signature.
		{name: "missing_signature", timestamp: docTimestamp, payload: docPayload, want: http.StatusUnauthorized},
		{
			name:      "signature_of_another_payload",
			timestamp: docTimestamp,
			signature: docSignature,
			payload:   docPayload + "\n",
			want:      http.StatusForbidden,
		},
		{
			// A replay attack: an old request with a new timestamp, to make it look recent.
			name:      "signature_of_another_timestamp",
			timestamp: later,
			signature: docSignature,
			payload:   docPayload,
			want:      http.StatusForbidden,
		},
		{
			name:      "signature_with_another_prefix",
			timestamp: docTimestamp,
			signature: "v1=" + strings.TrimPrefix(docSignature, "v0="),
			payload:   docPayload,
			want:      http.StatusForbidden,
		},
		{
			name:      "truncated_signature",
			timestamp: docTimestamp,
			signature: docSignature[:len(docSignature)-1],
			payload:   docPayload,
			want:      http.StatusForbidden,
		},
		{
			name:      "extended_signature",
			timestamp: docTimestamp,
			signature: docSignature + "0",
			payload:   docPayload,
			want:      http.StatusForbidden,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				// The clock of a bubble starts in the year 2000: advance it to the time when the request arrives.
				time.Sleep(time.Until(docTime.Add(tt.delay)))

				h := http.Header{}
				if tt.timestamp != "" {
					h.Set("X-Slack-Request-Timestamp", tt.timestamp)
				}
				if tt.signature != "" {
					h.Set("X-Slack-Signature", tt.signature)
				}

				ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
				if got := DispatchWebhookEvent(ctx, h, []byte(tt.payload)); got != tt.want {
					t.Errorf("DispatchWebhookEvent() = %d, want %d", got, tt.want)
				}
			})
		})
	}
}

// TestDispatchWebhookEventWithoutSecret checks that the function rejects a request when the secret isn't set, even
// though its signature is valid: an empty secret is a key that anyone can sign a request with.
//
// It replaces the package's secret, so it isn't parallel: it restores the secret before the parallel tests continue,
// so they never see the change.
func TestDispatchWebhookEventWithoutSecret(t *testing.T) { //nolint:paralleltest // Replaces package-level variable.
	configured := secret
	t.Cleanup(func() { secret = configured })
	secret = []byte{} // What the package reads from an environment without the variable.

	// The timestamp is recent, so that it isn't the reason for the rejection.
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	h := http.Header{}
	h.Set("X-Slack-Request-Timestamp", timestamp)
	h.Set("X-Slack-Signature", sign("", timestamp, docPayload))

	ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
	if got, want := DispatchWebhookEvent(ctx, h, []byte(docPayload)), http.StatusServiceUnavailable; got != want {
		t.Errorf("DispatchWebhookEvent() = %d without a secret, want %d", got, want)
	}
}

// TestDispatchWebhookEventLogSize checks that the size of the logs doesn't depend on the size of the headers,
// which the sender of a request controls.
func TestDispatchWebhookEventLogSize(t *testing.T) {
	t.Parallel()

	const maxLogSize = 1024 // More than enough for a record with truncated values.
	for _, header := range []string{"X-Slack-Request-Timestamp", "X-Slack-Signature"} {
		t.Run(header, func(t *testing.T) {
			t.Parallel()

			// The timestamp is recent, so that the function gets to verify the signature.
			h := http.Header{}
			h.Set("X-Slack-Request-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
			h.Set(header, strings.Repeat("a", 1<<20)) // The limit of all the headers of an HTTP request.

			var logs bytes.Buffer
			ctx := logger.WithContext(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
			DispatchWebhookEvent(ctx, h, []byte(docPayload))

			if got := logs.Len(); got == 0 || got > maxLogSize {
				t.Errorf("DispatchWebhookEvent() logged %d bytes, want at least 1 and at most %d", got, maxLogSize)
			}
		})
	}
}
