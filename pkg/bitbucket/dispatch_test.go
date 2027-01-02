package bitbucket

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"needful-t.ee/expeditor/pkg/logger"
)

// Bitbucket's own example of a signed delivery, in
// https://support.atlassian.com/bitbucket-cloud/docs/manage-webhooks/#Validating-webhook-deliveries.
const (
	docSecret    = "It's a Secret to Everybody"
	docPayload   = "Hello World!"
	docSignature = "sha256=a4771c39fbe90f317c7824e83ddef3caae9cb3d976c214ace1f2937e133263c9"
)

// TestMain replaces the webhook secret, which the package reads from its environment when it's initialized, so the
// tests don't depend on the environment that they run in.
func TestMain(m *testing.M) {
	secret = []byte(docSecret)
	m.Run()
}

func sign(key, payload string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(payload))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// TestDispatchWebhookEvent doesn't check the signature's format: it's the same as GitHub's, and the tests of
// [github.VerifySignature] cover it.
func TestDispatchWebhookEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		header    string // The name of the header that carries the signature. The default is Bitbucket's.
		signature string // The value of that header, or "" to send the delivery without it.
		payload   string
		want      int
	}{
		{name: "documented_example", signature: docSignature, payload: docPayload, want: http.StatusNotImplemented},
		{name: "missing_signature", payload: docPayload, want: http.StatusUnauthorized},
		{
			// GitHub sends its signature in this header, and Bitbucket doesn't send it.
			name:      "signature_in_github_header",
			header:    "X-Hub-Signature-256",
			signature: docSignature,
			payload:   docPayload,
			want:      http.StatusUnauthorized,
		},
		{
			name:      "signature_of_another_payload",
			signature: docSignature,
			payload:   docPayload + "\n",
			want:      http.StatusForbidden,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := http.Header{}
			if tt.signature != "" {
				h.Set(cmp.Or(tt.header, "X-Hub-Signature"), tt.signature)
			}

			ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
			if got := DispatchWebhookEvent(ctx, h, []byte(tt.payload)); got != tt.want {
				t.Errorf("DispatchWebhookEvent() = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestDispatchWebhookEventWithoutSecret checks that the function rejects a delivery when the secret isn't set, even
// though its signature is valid: an empty secret is a key that anyone can sign a delivery with.
//
// It replaces the package's secret, so it isn't parallel: it restores the secret before the parallel tests continue,
// so they never see the change.
func TestDispatchWebhookEventWithoutSecret(t *testing.T) { //nolint:paralleltest // Replaces package-level variable.
	configured := secret
	t.Cleanup(func() { secret = configured })
	secret = []byte{} // What the package reads from an environment without the variable.

	h := http.Header{}
	h.Set("X-Hub-Signature", sign("", docPayload))

	ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
	if got, want := DispatchWebhookEvent(ctx, h, []byte(docPayload)), http.StatusServiceUnavailable; got != want {
		t.Errorf("DispatchWebhookEvent() = %d without a secret, want %d", got, want)
	}
}

// TestDispatchWebhookEventLogSize checks that the size of the logs doesn't depend on the size of the headers.
// The signature doesn't cover them, so their sender controls them even in a delivery with a valid signature.
func TestDispatchWebhookEventLogSize(t *testing.T) {
	t.Parallel()

	const maxLogSize = 1024 // More than enough for a record with truncated values.
	for _, header := range []string{"X-Hub-Signature", "X-Event-Key", "X-Request-Uuid"} {
		t.Run(header, func(t *testing.T) {
			t.Parallel()

			h := http.Header{}
			h.Set("X-Hub-Signature", docSignature)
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
