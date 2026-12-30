package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/lmittmann/tint"
	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
	"needful-t.ee/expeditor/pkg/temporal"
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

// server represents an HTTP server configured to receive asynchronous third-party event notifications,
// and dispatch them to a configured Temporal worker that implements workflows and activities for the business
// logic. It also handles interactive OAuth 2 "Authorization Code" flows, and responds to health-check probes.
type server struct {
	http.Server

	temporal client.Client

	// The time of the last successful API call to the Temporal server, or nil before the first one. It comes
	// from [time.Now], so that the time since then is measured with the monotonic clock, which changes to the
	// system's clock don't affect. For now, only the health check in [server.run] sets it. In the future,
	// every successful dispatch of an event to Temporal will update it too. See [server.serveLivez].
	lastCall atomic.Pointer[time.Time]
}

// RunWebhook starts a new [http.Server] to receive and dispatch asynchronous third-party event notifications. It
// blocks until the given context is done, which triggers a graceful shutdown: the server stops accepting connections,
// and waits for in-flight requests to finish, up to [ShutdownTimeout], at which point remaining requests are aborted.
// A server that stops by itself is a failure: this function shuts it down in the same way, and returns the error.
func RunWebhook(ctx context.Context, cfg *config.Details, tc client.Client) error {
	l := logger.FromContext(ctx)
	s, err := newServer(cfg, tc, l)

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
	return s.run(ctx, ln)
}

func newServer(cfg *config.Details, tc client.Client, l *slog.Logger) (*server, error) {
	tlsCfg, err := serverTLSConfig(cfg)
	if err != nil {
		return nil, err
	}

	return &server{
		Addr:      cfg.Webhook.Address,
		TLSConfig: tlsCfg,
		Protocols: protocols(cfg),

		ReadHeaderTimeout:   ReadHeaderTimeout,
		ReadTimeout:         ReadTimeout,
		WriteTimeout:        WriteTimeout,
		IdleTimeout:         IdleTimeout,
		MaxHeaderBytes:      http.DefaultMaxHeaderBytes,      // 1 MB.
		MaxHeaderValueCount: http.DefaultMaxHeaderValueCount, // 500.

		ErrorLog: slog.NewLogLogger(l.Handler(), slog.LevelWarn),
		temporal: tc,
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
func (s *server) run(ctx context.Context, ln net.Listener) error {
	l := logger.FromContext(ctx)
	l.Info("HTTP webhook is ready to receive events", slog.String("tcp_addr", ln.Addr().String()))

	// Requests must outlive the given context, to support a grace period for in-flight requests during shutdown.
	reqCtx, abort := context.WithCancelCause(context.WithoutCancel(ctx))
	defer abort(nil)

	s.BaseContext = func(net.Listener) context.Context { return reqCtx }
	h := http.NewServeMux()
	h.HandleFunc("GET /livez", s.serveLivez)
	h.HandleFunc("GET /readyz/{component}", s.serveReadyz)
	h.HandleFunc("GET /oauth/{provider}", s.serveOAuth)
	h.HandleFunc("POST /webhook/{provider}", s.serveDispatcher)
	s.Handler = h

	stopped := make(chan error, 1)
	go func() {
		defer close(stopped)
		stopped <- s.serveTCP(ln)
	}()

	// The server can receive requests now, but isn't considered "alive" (see [server.serveLivez])
	// until any Temporal client call succeeds (i.e. this health check, or any event dispatch later).
	// This check blocks, but for no longer than any other call to the Temporal server: the Temporal SDK
	// doesn't apply its RPC timeout to health checks. Until the check returns, a failure of the server
	// itself goes unnoticed, which is acceptable for that long. A shutdown request interrupts the check.
	checkCtx, cancel := context.WithTimeout(ctx, temporal.RPCTimeout)
	_, err := s.temporal.CheckHealth(checkCtx, &client.CheckHealthRequest{})
	cancel()

	switch {
	case err == nil:
		s.lastCall.Store(new(time.Now()))
	case ctx.Err() == nil:
		l.Warn("Temporal health check failed", tint.Err(err))
	default:
		// A shutdown request that interrupts the health check is not a failure.
	}

	return s.waitAndShutdown(ctx, reqCtx, stopped, abort)
}

// serveTCP blocks until the server stops. It works with or without TLS, depending on the server's TLS configuration.
// It returns nil after a shutdown, or the error that stopped the server (e.g., the listener or the TLS certificate).
func (s *server) serveTCP(ln net.Listener) error {
	defer ln.Close()

	var err error
	if s.TLSConfig == nil {
		err = s.Serve(ln)
	} else {
		err = s.ServeTLS(ln, "", "")
	}

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("HTTP webhook error: %w", err)
}

func (s *server) waitAndShutdown(ctx, reqCtx context.Context, stopped <-chan error, abort context.CancelCauseFunc) error {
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

	if err := s.Shutdown(shutdownCtx); err != nil {
		abort(fmt.Errorf("grace period of %s has elapsed", ShutdownTimeout))
		l.Warn("aborting in-flight HTTP event notifications", slog.Any("cause", context.Cause(reqCtx)))
		_ = s.Close()
	}

	// Wait for the server's goroutine: it may report a failure that coincided with the shutdown request.
	if err := <-stopped; serveErr == nil {
		serveErr = err
	}
	return serveErr
}
