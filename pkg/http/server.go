package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/internal/logger"
	"needful-t.ee/expeditor/pkg/config"
)

// Based on the information and recommendations in the following resources:
//   - https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks#respond-within-10-seconds
//   - https://docs.github.com/en/webhooks/webhook-events-and-payloads#payload-cap
//   - https://docs.slack.dev/apis/events-api/#responding
const (
	ReadHeaderTimeout = 1 * time.Second
	ReadTimeout       = 2 * time.Second
	WriteTimeout      = 3 * time.Second
	IdleTimeout       = 60 * time.Second

	ShutdownTimeout = 5 * time.Second
)

// webhook represents an HTTP server configured to receive and dispatch asynchronous third-party event notifications.
type webhook struct {
	http.Server

	temporal client.Client
}

// RunWebhook starts a new [http.Server] to receive and dispatch asynchronous third-party event notifications. It
// blocks until the given context is done, which triggers a graceful shutdown: the server stops accepting connections,
// and waits for in-flight requests to finish, up to [ShutdownTimeout], at which point remaining requests are aborted.
// A server that stops by itself is a failure: this function shuts it down in the same way, and returns the error.
func RunWebhook(ctx context.Context, cfg *config.Details, temporal client.Client) error {
	l := logger.FromContext(ctx)
	w, err := newWebhook(cfg, temporal, l)

	var ln net.Listener
	if err == nil {
		ln, err = listen(ctx, cfg.Webhook.Address)
	}

	if err != nil {
		if ctx.Err() == nil {
			return fmt.Errorf("HTTP webhook error: %w", err)
		}
		// A shutdown request at any startup phase is a graceful shutdown, not a failure:
		// it takes precedence over anything else that went wrong (e.g., unusable TLS files).
		l.Info("shutdown requested before starting the HTTP webhook", slog.Any("cause", context.Cause(ctx)))
		return nil
	}
	return w.run(ctx, ln)
}

func newWebhook(cfg *config.Details, temporal client.Client, l *slog.Logger) (*webhook, error) {
	tlsCfg, err := serverTLSConfig(cfg)
	if err != nil {
		return nil, err
	}

	return &webhook{
		Addr:      cfg.Webhook.Address,
		TLSConfig: tlsCfg,
		Protocols: protocols(cfg),

		ReadHeaderTimeout:   ReadHeaderTimeout,
		ReadTimeout:         ReadTimeout,
		WriteTimeout:        WriteTimeout,
		IdleTimeout:         IdleTimeout,
		MaxHeaderBytes:      http.DefaultMaxHeaderBytes,      // 1 MB.
		MaxHeaderValueCount: http.DefaultMaxHeaderValueCount, // 500.

		ErrorLog: slog.NewLogLogger(l.Handler(), slog.LevelDebug),
		temporal: temporal,
	}, nil
}

// listen announces on the given local TCP address. The server doesn't accept connections yet.
// The given context is used only while starting the server, not to control its entire lifecycle.
func listen(ctx context.Context, addr string) (net.Listener, error) {
	// Listening on an address that needs no name resolution succeeds even when the context is already done.
	if ctx.Err() != nil {
		return nil, fmt.Errorf("shutdown requested before listening on TCP address %q: %w", addr, context.Cause(ctx))
	}

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on TCP address %q: %w", addr, err)
	}
	return ln, nil
}

// run serves incoming HTTP requests on the given listener (HTTP/1.1, and also HTTP/2 when
// TLS or h2c is configured), until the given context is done or the server stops by itself.
// In both cases it shuts down the server, with a grace period for in-flight requests, and
// waits. It returns the error that stopped the server, or nil after a requested shutdown.
func (w *webhook) run(ctx context.Context, ln net.Listener) error {
	logger.FromContext(ctx).Info("HTTP webhook is ready to receive events", slog.String("tcp_addr", ln.Addr().String()))

	// Requests must outlive the given context, to support a grace period for in-flight requests during shutdown.
	reqCtx, abort := context.WithCancelCause(context.WithoutCancel(ctx))
	defer abort(nil)

	w.BaseContext = func(net.Listener) context.Context { return reqCtx }
	h := http.NewServeMux()
	h.Handle("GET /webhook/{source}", w)
	w.Handler = h

	stopped := make(chan error, 1)
	go func() {
		defer close(stopped)
		stopped <- w.serveTCP(ln)
	}()

	return w.waitAndShutdown(ctx, reqCtx, stopped, abort)
}

// serveTCP blocks until the server stops. It works with or without TLS, depending on the server's TLS configuration.
// It returns nil after a shutdown, or the error that stopped the server (e.g., the listener or the TLS certificate).
func (w *webhook) serveTCP(ln net.Listener) error {
	defer ln.Close()

	var err error
	if w.TLSConfig == nil {
		err = w.Serve(ln)
	} else {
		err = w.ServeTLS(ln, "", "")
	}

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("HTTP webhook error: %w", err)
}

func (w *webhook) waitAndShutdown(ctx, reqCtx context.Context, stopped <-chan error, abort context.CancelCauseFunc) error {
	l := logger.FromContext(ctx)

	// Wait for an OS signal from the user, a fatal error in the Temporal worker, or a failure of the server itself.
	var serveErr error
	select {
	case serveErr = <-stopped:
		// The caller logs the error. The server no longer accepts connections,
		// but in-flight requests still get a grace period.
	case <-ctx.Done():
		l.Info("shutting down the HTTP webhook gracefully", slog.Any("cause", context.Cause(ctx)))
	}

	// The grace period for in-flight requests, which also limits the server shutdown time.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()

	if err := w.Shutdown(shutdownCtx); err != nil {
		abort(fmt.Errorf("grace period of %s has elapsed", ShutdownTimeout))
		l.Warn("aborting in-flight HTTP event notifications", slog.Any("cause", context.Cause(reqCtx)))
		_ = w.Close()
	}

	// Wait for the server's goroutine: it may report a failure that coincided with the shutdown request.
	if err := <-stopped; serveErr == nil {
		serveErr = err
	}
	return serveErr
}
