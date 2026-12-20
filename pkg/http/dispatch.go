package http

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"slices"

	"needful-t.ee/expeditor/pkg/logger"
)

const (
	// Based on https://docs.temporal.io/troubleshooting/blob-size-limit-error,
	// despite https://docs.github.com/en/webhooks/webhook-events-and-payloads#payload-cap.
	maxPayloadSize = 2_000_000 // 2 MB (2 MiB - 94.9 KiB).

	// The longest part of an untrusted value (e.g., an HTTP header) that a log record includes, in bytes.
	maxLoggedSize = 128

	providerSlack     = "slack"
	providerGitHub    = "github"
	providerBitbucket = "bitbucket"
)

var supportedProviders = []string{providerBitbucket, providerGitHub, providerSlack}

// serveDispatcher isn't implemented yet: it doesn't dispatch to Temporal. Additional feature ideas to consider:
//   - Replace [WriteTimeout] with a round-trip timeout per provider (10s for GitHub, 3s for Slack).
//   - Implement idempotency / protection against replay attacks, using the X-GitHub-Delivery header
//     and https://hookdeck.com/webhooks/slack/guide-duplicates-ordering-retries-timeouts#duplicates.
//
// Once implemented, all event signatures will be verified cryptographically,
// to reject fake requests, so using a hostless default address is safe.
func (s *server) serveDispatcher(w http.ResponseWriter, r *http.Request) {
	l := logger.FromContext(r.Context())
	provider := r.PathValue("provider")
	contentType := r.Header.Get("Content-Type")
	mimeType, _, err := mime.ParseMediaType(contentType)

	// Sanity checks.
	switch {
	case !slices.Contains(supportedProviders, provider):
		l.Warn("unknown provider in webhook URL path",
			slog.Int64("content_length", r.ContentLength), slog.String("content_type", truncate(contentType)),
			slog.String("remote_addr", r.RemoteAddr), slog.String("url_path", r.URL.EscapedPath()),
		)
		http.NotFound(w, r)
		return
	case err != nil:
		l.Warn("ignoring incoming HTTP request: invalid content type", slog.Any("error", err),
			slog.Int64("content_length", r.ContentLength), slog.String("content_type", truncate(contentType)),
			slog.String("remote_addr", r.RemoteAddr), slog.String("url_path", r.URL.EscapedPath()),
		)
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	case mimeType != "application/json" && (mimeType != "application/x-www-form-urlencoded" || provider != providerSlack):
		l.Warn("ignoring incoming HTTP request: unsupported content type",
			slog.Int64("content_length", r.ContentLength), slog.String("content_type", truncate(contentType)),
			slog.String("remote_addr", r.RemoteAddr), slog.String("url_path", r.URL.EscapedPath()),
		)
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	case r.ContentLength > maxPayloadSize:
		l.Warn("ignoring incoming HTTP request: too big", slog.Int64("content_length", r.ContentLength),
			slog.String("remote_addr", r.RemoteAddr), slog.String("url_path", r.URL.EscapedPath()),
		)
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}

	// Parse request body.
	_, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxPayloadSize))
	if err != nil {
		l.Warn("failed to read incoming HTTP request body", slog.Any("error", err),
			slog.String("remote_addr", r.RemoteAddr), slog.String("url_path", r.URL.EscapedPath()),
		)
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if errors.Is(err, os.ErrDeadlineExceeded) { // [ReadTimeout] elapsed before the client sent the whole body.
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	w.WriteHeader(http.StatusNotImplemented)
}

// truncate returns the part of an untrusted value that is safe to log: a client
// controls the value's size, up to the limit of all the request's headers (1 MB).
func truncate(s string) string {
	return s[:min(len(s), maxLoggedSize)]
}
