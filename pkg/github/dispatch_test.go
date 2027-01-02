package github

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

// GitHub's own example of a signed delivery, in
// https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries#testing-the-webhook-payload-validation.
const (
	docSecret    = "It's a Secret to Everybody"
	docPayload   = "Hello, World!"
	docSignature = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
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

func TestDispatchWebhookEvent(t *testing.T) {
	t.Parallel()

	const (
		formType = "application/x-www-form-urlencoded"
		form     = "payload=%7B%22zen%22%3A%22Keep+it+logically+awesome.%22%7D"
		payload  = `{"zen":"Keep it logically awesome."}` // The payload in the form above.
		badForm  = "payload=%7B%22zen%22%3A%2"            // The last escape sequence is incomplete.
	)
	tests := []struct {
		name        string
		contentType string
		header      string
		signature   string
		payload     string
		want        int
	}{
		{name: "documented_example", signature: docSignature, payload: docPayload, want: http.StatusNotImplemented},
		{name: "missing_signature", payload: docPayload, want: http.StatusUnauthorized},
		{
			// GitHub also sends this header, with an HMAC-SHA1 signature, but only for legacy purposes.
			// Bitbucket sends its HMAC-SHA256 signature in it: neither is a reason to accept it.
			name:      "signature_in_legacy_header",
			header:    "X-Hub-Signature",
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

		// Web forms: GitHub signs the form as it sends it, and the event's payload is one of its parameters.
		{name: "form", contentType: formType, signature: sign(docSecret, form), payload: form, want: http.StatusNotImplemented},
		{
			name:        "form_with_signature_of_its_payload",
			contentType: formType,
			signature:   sign(docSecret, payload),
			payload:     form,
			want:        http.StatusForbidden,
		},
		{
			// The content type is in another letter case and has a parameter: the function parses the header.
			name:        "malformed_form",
			contentType: "Application/X-WWW-Form-Urlencoded; charset=utf-8",
			signature:   sign(docSecret, badForm),
			payload:     badForm,
			want:        http.StatusBadRequest,
		},
		{
			// The signature is verified first: the function doesn't parse what GitHub didn't send.
			name:        "malformed_form_with_another_signature",
			contentType: formType,
			signature:   docSignature,
			payload:     badForm,
			want:        http.StatusForbidden,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := http.Header{}
			h.Set("Content-Type", cmp.Or(tt.contentType, "application/json"))
			if tt.signature != "" {
				h.Set(cmp.Or(tt.header, "X-Hub-Signature-256"), tt.signature)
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
	h.Set("X-Hub-Signature-256", sign("", docPayload))

	ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
	if got, want := DispatchWebhookEvent(ctx, h, []byte(docPayload)), http.StatusServiceUnavailable; got != want {
		t.Errorf("DispatchWebhookEvent() = %d without a secret, want %d", got, want)
	}
}

// TestVerifySignature checks the signature's format too, which Bitbucket's signatures share.
func TestVerifySignature(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		key       string
		payload   string
		signature string
		want      bool
	}{
		{name: "documented_example", key: docSecret, payload: docPayload, signature: docSignature, want: true},
		{name: "another_key", key: "It's Another Secret", payload: docPayload, signature: docSignature},
		{name: "another_payload", key: docSecret, payload: docPayload + "\n", signature: docSignature},
		{
			name:      "another_prefix",
			key:       docSecret,
			payload:   docPayload,
			signature: "sha1=" + strings.TrimPrefix(docSignature, "sha256="),
		},
		{name: "truncated", key: docSecret, payload: docPayload, signature: docSignature[:len(docSignature)-1]},
		{name: "extended", key: docSecret, payload: docPayload, signature: docSignature + "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := VerifySignature([]byte(tt.key), []byte(tt.payload), []byte(tt.signature))
			if got != tt.want {
				t.Errorf("VerifySignature() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestExtractJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{
			// A form encodes a space as a plus sign, and a plus sign as an escape sequence.
			name: "payload",
			body: "payload=%7B%22zen%22%3A%22Keep+it+logically+awesome.%22%2C%22sum%22%3A%221%2B1%22%7D",
			want: `{"zen":"Keep it logically awesome.","sum":"1+1"}`,
		},
		{name: "empty_payload", body: "payload=", wantErr: true},
		{name: "incomplete_escape_sequence", body: "payload=%7B%7", wantErr: true},
		{name: "invalid_escape_sequence_in_another_parameter", body: "payload=%7B%7D&after=%ZZ", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := extractJSON([]byte(tt.body))
			if (err != nil) != tt.wantErr {
				t.Fatalf("extractJSON() error = %v, want error: %t", err, tt.wantErr)
			}
			if !bytes.Equal(got, []byte(tt.want)) {
				t.Errorf("extractJSON() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDispatchWebhookEventLogSize checks that the size of the logs doesn't depend on the size of the headers.
// The signature doesn't cover them, so their sender controls them even in a delivery with a valid signature.
func TestDispatchWebhookEventLogSize(t *testing.T) {
	t.Parallel()

	const maxLogSize = 1024 // More than enough for a record with truncated values.
	for _, header := range []string{"X-Hub-Signature-256", "X-Github-Event", "X-Github-Delivery"} {
		t.Run(header, func(t *testing.T) {
			t.Parallel()

			h := http.Header{}
			h.Set("X-Hub-Signature-256", docSignature)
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
