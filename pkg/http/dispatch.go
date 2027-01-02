package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"

	"github.com/lmittmann/tint"

	"needful-t.ee/expeditor/pkg/bitbucket"
	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/github"
	"needful-t.ee/expeditor/pkg/logger"
	"needful-t.ee/expeditor/pkg/slack"
)

const (
	// Based on https://docs.temporal.io/troubleshooting/blob-size-limit-error,
	// despite https://docs.github.com/en/webhooks/webhook-events-and-payloads#payload-cap.
	maxPayloadSize = 2_000_000 // 2 MB (2 MiB - 94.9 KiB).

	providerSlack     = "slack"
	providerGitHub    = "github"
	providerBitbucket = "bitbucket"

	mimeTypeJSON    = "application/json"
	mimeTypeWebForm = "application/x-www-form-urlencoded"
)

var dispatchHandlers = map[string]func(context.Context, http.Header, []byte) int{
	providerBitbucket: bitbucket.DispatchWebhookEvent,
	providerGitHub:    github.DispatchWebhookEvent,
	providerSlack:     slack.DispatchWebhookEvent,
}

var webFormSupport = map[string]bool{providerGitHub: true, providerSlack: true}

func (s *server) serveDispatcher(w http.ResponseWriter, r *http.Request) {
	l := logger.FromContext(r.Context())
	provider := r.PathValue("provider")
	dispatch, found := dispatchHandlers[provider]
	contentType := r.Header.Get("Content-Type")
	mimeType, _, err := mime.ParseMediaType(contentType)

	// HTTP request sanity checks.
	switch {
	case !found:
		warnWithExtraAttrs(l, r, "ignoring incoming HTTP request: unknown provider in webhook URL path")
		http.NotFound(w, r)
		return
	case err != nil:
		warnWithExtraAttrs(l.With(tint.Err(err)), r, "ignoring incoming HTTP request: invalid content type")
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	case mimeType != mimeTypeJSON && (mimeType != mimeTypeWebForm || !webFormSupport[provider]):
		warnWithExtraAttrs(l, r, "ignoring incoming HTTP request: unsupported content type")
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	case r.ContentLength > maxPayloadSize:
		warnWithExtraAttrs(l, r, "ignoring incoming HTTP request: too big")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}

	// Read the event payload from the HTTP request body.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPayloadSize))
	if err != nil {
		warnWithExtraAttrs(l.With(tint.Err(err)), r, "failed to read incoming HTTP request body")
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

	// Dispatch the event (i.e. start a Temporal workflow), if it's valid, based on its provider and type.
	l = l.With(
		slog.String("connection", "webhook"),
		slog.String("provider", provider),
		slog.String("remote_addr", r.RemoteAddr),
	)
	// The event was received in whole, so a client that disconnects now must not stop its dispatching: this
	// context drops the request's cancellation. It also drops the server's shutdown signal and any deadline, so
	// the call to Temporal will need a timeout of its own, or it could hold a shutdown for its whole grace period.
	ctx := logger.WithContext(context.WithoutCancel(r.Context()), l)
	w.WriteHeader(dispatch(ctx, r.Header, body))
}

func warnWithExtraAttrs(l *slog.Logger, r *http.Request, msg string) {
	l.Warn(msg,
		slog.Int64("content_length", r.ContentLength),
		slog.String("content_type", config.Sanitize(r.Header.Get("Content-Type"))),
		slog.String("remote_addr", r.RemoteAddr),
		slog.String("url_path", config.Sanitize(r.URL.EscapedPath())),
	)
}
