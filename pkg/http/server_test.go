package http

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
	"needful-t.ee/expeditor/pkg/temporal"
)

const (
	testTimeout = 10 * time.Second
)

// TestRunWebhook checks the whole lifecycle of the server in each of its transport
// configurations: it serves requests with the expected HTTP version, it fails when
// its address is already in use, and it stops when a shutdown is requested.
func TestRunWebhook(t *testing.T) {
	t.Parallel()

	cert, roots := testCertificate(t)
	certFile, keyFile := writeKeyPair(t, &cert)
	tests := []struct {
		name      string
		cfg       config.Webhook
		scheme    string
		wantProto int
	}{
		{name: "http", scheme: "http", wantProto: 1},
		{name: "https", cfg: config.Webhook{TLSCertFile: certFile, TLSKeyFile: keyFile}, scheme: "https", wantProto: 2},
		{name: "h2c", cfg: config.Webhook{H2C: true}, scheme: "http", wantProto: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Details{Webhook: tt.cfg}
			cfg.Webhook.Address = unusedAddr(t)
			url := fmt.Sprintf("%s://%s/livez", tt.scheme, cfg.Webhook.Address)

			l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
			ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
			done := runInBackground(t, cancel, func() error { return RunWebhook(ctx, cfg, fakeTemporal{}) })

			got := getWhenLive(t, url, roots, tt.cfg.H2C, done)
			if got.status != http.StatusOK {
				t.Errorf("GET %s status = %d, want %d", url, got.status, http.StatusOK)
			}
			if got.proto != tt.wantProto {
				t.Errorf("GET %s used HTTP/%d, want HTTP/%d", url, got.proto, tt.wantProto)
			}

			// A server with h2c still serves HTTP/1.1 clients, on the same address.
			if tt.cfg.H2C {
				got, err := send(t, http.MethodGet, url, roots, false)
				if err != nil {
					t.Fatalf("GET %s over HTTP/1.1 error = %v", url, err)
				}
				if got.status != http.StatusOK || got.proto != 1 {
					t.Errorf("GET %s over HTTP/1.1 = status %d over HTTP/%d, want %d", url, got.status, got.proto, http.StatusOK)
				}
			}

			// A server with TLS accepts only TLS 1.3. The same client connects when it may use
			// TLS 1.3, so only the protocol version can fail its handshake when it may not.
			if tt.scheme == "https" {
				if err := handshake(t, cfg.Webhook.Address, roots, tls.VersionTLS13); err != nil {
					t.Errorf("TLS 1.3 handshake error = %v, want nil", err)
				}
				if err := handshake(t, cfg.Webhook.Address, roots, tls.VersionTLS12); err == nil {
					t.Error("TLS 1.2 handshake error = nil, want the server to reject it")
				}
			}

			// A second server can't listen on the same address. This is a failure, not a graceful
			// shutdown. The timeout only keeps the test from hanging if that server starts anyway.
			ctx2, cancel2 := context.WithTimeout(logger.WithContext(t.Context(), l), testTimeout)
			t.Cleanup(cancel2)
			if err := RunWebhook(ctx2, cfg, fakeTemporal{}); err == nil {
				t.Error("RunWebhook() error = nil, want an error for an address that is already in use")
			}

			// Stop the server, and wait for its graceful shutdown.
			cancel(errors.New("test shutdown"))
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("RunWebhook() error = %v, want graceful shutdown", err)
				}
			case <-time.After(testTimeout):
				t.Fatal("RunWebhook() didn't return after its context was canceled")
			}

			if _, err := send(t, http.MethodGet, url, roots, tt.cfg.H2C); err == nil {
				t.Error("server still serves requests after its graceful shutdown")
			}
		})
	}
}

// TestRunWebhookUnusableTLSFiles checks that a TLS configuration that can't be loaded is a failure:
// the server must not start without TLS instead. The timeout only keeps the test from hanging if it does.
func TestRunWebhookUnusableTLSFiles(t *testing.T) {
	t.Parallel()

	l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
	ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), l), testTimeout)
	t.Cleanup(cancel)

	missing := filepath.Join(t.TempDir(), "missing.pem")
	cfg := &config.Details{Webhook: config.Webhook{Address: unusedAddr(t), TLSCertFile: missing, TLSKeyFile: missing}}
	if err := RunWebhook(ctx, cfg, fakeTemporal{}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("RunWebhook() error = %v, want %v", err, os.ErrNotExist)
	}
}

// TestRunWebhookCanceledBeforeStart checks that a shutdown request before the server starts
// is not an error, even when something else would have kept the server from starting anyway.
func TestRunWebhookCanceledBeforeStart(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing.pem")
	tests := []struct {
		name string
		cfg  config.Webhook
	}{
		{name: "valid_config"},
		{name: "unusable_tls_files", cfg: config.Webhook{TLSCertFile: missing, TLSKeyFile: missing}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
			ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
			cancel(errors.New("test shutdown"))

			cfg := &config.Details{Webhook: tt.cfg}
			cfg.Webhook.Address = unusedAddr(t)
			done := runInBackground(t, cancel, func() error { return RunWebhook(ctx, cfg, nil) })

			select {
			case err := <-done:
				if err != nil {
					t.Errorf("RunWebhook() error = %v, want graceful shutdown", err)
				}
			case <-time.After(testTimeout):
				t.Fatal("RunWebhook() didn't return although its context was already canceled")
			}
		})
	}
}

// TestListenCanceled checks that a shutdown request keeps the server from listening at all. The
// check is explicit: without name resolution, listening succeeds even when the context is done.
func TestListenCanceled(t *testing.T) {
	t.Parallel()

	errShutdown := errors.New("test shutdown")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errShutdown)

	ln, err := listen(ctx, "127.0.0.1:0")
	if err == nil {
		_ = ln.Close()
	}
	if !errors.Is(err, errShutdown) {
		t.Errorf("listen() error = %v, want %v", err, errShutdown)
	}
}

// TestNewServerTimeouts checks that the server that [RunWebhook] runs, i.e. the one from [newServer], closes
// the connections of clients that go silent. It uses a fake clock and an in-memory network, so it doesn't wait
// in real time.
func TestNewServerTimeouts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		request  string        // What the client sends before it goes silent.
		wantResp string        // Prefix of the server's response, if it should send one.
		want     time.Duration // How long the server waits before it closes the connection.
	}{
		{
			name: "no_request",
			want: ReadHeaderTimeout,
		},
		{
			name:    "unfinished_headers",
			request: "GET /livez HTTP/1.1\r\nHost: webhook\r\n",
			want:    ReadHeaderTimeout,
		},
		{
			name:     "idle_after_response",
			request:  "GET /livez HTTP/1.1\r\nHost: webhook\r\n\r\n",
			wantResp: "HTTP/1.1 200 ",
			want:     IdleTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
				s, err := newServer(&config.Details{}, fakeTemporal{}, l)
				if err != nil {
					t.Fatal(err)
				}

				// The bubble waits for the server's goroutine, so stop the server even if the test fails.
				ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
				defer cancel(nil)

				ln := newPipeListener()
				done := make(chan error, 1)
				go func() { done <- s.run(ctx, ln) }()
				synctest.Wait() // The server has checked the health of its Temporal client.

				conn, err := ln.dial()
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()

				start := time.Now()
				if _, err := io.WriteString(conn, tt.request); err != nil {
					t.Fatal(err)
				}

				// This returns when the server closes the connection.
				resp, _ := io.ReadAll(conn)
				if got := time.Since(start); got != tt.want {
					t.Errorf("server closed the connection after %s, want %s", got, tt.want)
				}
				if got := string(resp); !strings.HasPrefix(got, tt.wantResp) || (tt.wantResp == "" && got != "") {
					t.Errorf("server sent the response %q, want the prefix %q", got, tt.wantResp)
				}

				cancel(errors.New("test shutdown"))
				if err := <-done; err != nil {
					t.Errorf("server.run() error = %v, want graceful shutdown", err)
				}
			})
		})
	}
}

// TestNewServerReadTimeout checks that a client that goes silent in the middle of a request's
// body gets a "408 Request Timeout" response when [ReadTimeout] elapses: [WriteTimeout] ends later,
// so the handler can still respond. Unlike [TestNewServerTimeouts], it doesn't check when the server
// closes the connection: [http.Server] delays that by an internal duration when a request's body wasn't
// read to its end. It uses a fake clock and an in-memory network, so it doesn't wait in real time.
func TestNewServerReadTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
		s, err := newServer(&config.Details{}, fakeTemporal{}, l)
		if err != nil {
			t.Fatal(err)
		}

		// The bubble waits for the server's goroutine, so stop the server even if the test fails.
		ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
		defer cancel(nil)

		ln := newPipeListener()
		done := make(chan error, 1)
		go func() { done <- s.run(ctx, ln) }()
		synctest.Wait() // The server has checked the health of its Temporal client.

		conn, err := ln.dial()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()

		// The request declares a body of 2 bytes, but the client sends only the first one.
		const request = "POST /webhook/github HTTP/1.1\r\nHost: webhook\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{"
		start := time.Now()
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatal(err)
		}

		// This returns when the server responds. The deadline only keeps the test from hanging if it never does.
		if err := conn.SetReadDeadline(start.Add(testTimeout)); err != nil {
			t.Fatal(err)
		}
		resp := bufio.NewReader(conn)
		status, err := resp.ReadString('\n')
		if err != nil {
			t.Fatalf("failed to read the server's response: %v", err)
		}
		if got := time.Since(start); got != ReadTimeout {
			t.Errorf("server responded after %s, want %s", got, ReadTimeout)
		}
		if want := "HTTP/1.1 408 "; !strings.HasPrefix(status, want) {
			t.Errorf("server sent the status line %q, want the prefix %q", status, want)
		}

		// Wait until the server closes the connection, so that its goroutine doesn't outlive the bubble's clock.
		_, _ = io.Copy(io.Discard, resp)

		cancel(errors.New("test shutdown"))
		if err := <-done; err != nil {
			t.Errorf("server.run() error = %v, want graceful shutdown", err)
		}
	})
}

// TestServerRun checks that the server serves requests with the expected HTTP version, and both
// ways for it to stop, with and without TLS: a shutdown request is not an error, but a server
// that stops by itself (here: a broken listener) is.
func TestServerRun(t *testing.T) {
	t.Parallel()

	cert, roots := testCertificate(t)
	tests := []struct {
		name string
		tls  bool
		h2c  bool
		fail bool
	}{
		{name: "http_shutdown_request"},
		{name: "http_listener_failure", fail: true},
		{name: "https_shutdown_request", tls: true},
		{name: "https_listener_failure", tls: true, fail: true},
		{name: "h2c_shutdown_request", h2c: true},
		{name: "h2c_listener_failure", h2c: true, fail: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
			ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))

			s := &server{temporal: fakeTemporal{}}
			s.Protocols = protocols(&config.Details{Webhook: config.Webhook{H2C: tt.h2c}})
			scheme, wantProto := "http", 1
			if tt.tls {
				s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
				scheme = "https"
			}
			if tt.tls || tt.h2c {
				wantProto = 2
			}
			ln := newListener(t)
			url := fmt.Sprintf("%s://%s/livez", scheme, ln.Addr().String())

			done := runInBackground(t, cancel, func() error { return s.run(ctx, ln) })

			got := getWhenLive(t, url, roots, tt.h2c, done)
			if got.status != http.StatusOK {
				t.Errorf("GET %s status = %d, want %d", url, got.status, http.StatusOK)
			}
			if got.proto != wantProto {
				t.Errorf("GET %s used HTTP/%d, want HTTP/%d", url, got.proto, wantProto)
			}

			if tt.fail {
				_ = ln.Close()
			} else {
				cancel(errors.New("test shutdown"))
			}

			select {
			case err := <-done:
				switch {
				case tt.fail && !errors.Is(err, net.ErrClosed):
					t.Errorf("server.run() error = %v, want %v", err, net.ErrClosed)
				case !tt.fail && err != nil:
					t.Errorf("server.run() error = %v, want graceful shutdown", err)
				}
			case <-time.After(testTimeout):
				t.Fatal("server.run() didn't return after the server stopped")
			}

			if _, err := send(t, http.MethodGet, url, roots, tt.h2c); err == nil {
				t.Error("server still serves requests after it stopped")
			}
		})
	}
}

// TestServerRunRoutes checks which requests reach which handler, through the server's own routing: the
// statuses tell the handlers apart, and tell whether a handler got the path element that it depends on.
func TestServerRunRoutes(t *testing.T) {
	t.Parallel()

	l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
	ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
	s := &server{temporal: fakeTemporal{}}
	ln := newListener(t)
	root := "http://" + ln.Addr().String()

	done := runInBackground(t, cancel, func() error { return s.run(ctx, ln) })
	getWhenLive(t, root+"/livez", nil, false, done)

	tests := []struct {
		method string
		path   string
		want   int
	}{
		{method: http.MethodGet, path: "/livez", want: http.StatusOK},
		{method: http.MethodPost, path: "/livez", want: http.StatusMethodNotAllowed},
		{method: http.MethodGet, path: "/livez/extra", want: http.StatusNotFound},

		{method: http.MethodGet, path: "/readyz/temporal", want: http.StatusNotImplemented},
		{method: http.MethodGet, path: "/readyz/unknown", want: http.StatusNotFound},
		{method: http.MethodPost, path: "/readyz/temporal", want: http.StatusMethodNotAllowed},
		{method: http.MethodGet, path: "/readyz", want: http.StatusNotFound},
		{method: http.MethodGet, path: "/readyz/temporal/extra", want: http.StatusNotFound},

		{method: http.MethodGet, path: "/oauth/github", want: http.StatusNotImplemented},
		{method: http.MethodPost, path: "/oauth/github", want: http.StatusMethodNotAllowed},
		{method: http.MethodGet, path: "/oauth", want: http.StatusNotFound},
		{method: http.MethodGet, path: "/oauth/github/extra", want: http.StatusNotFound},

		{method: http.MethodPost, path: "/webhook/github", want: http.StatusNotImplemented},
		{method: http.MethodPost, path: "/webhook/unknown", want: http.StatusNotFound},
		{method: http.MethodGet, path: "/webhook/github", want: http.StatusMethodNotAllowed},
		{method: http.MethodPost, path: "/webhook", want: http.StatusNotFound},
		{method: http.MethodPost, path: "/webhook/github/extra", want: http.StatusNotFound},

		{method: http.MethodGet, path: "/", want: http.StatusNotFound},
		{method: http.MethodPost, path: "/", want: http.StatusNotFound},
	}
	for _, tt := range tests {
		got, err := send(t, tt.method, root+tt.path, nil, false)
		if err != nil {
			t.Fatalf("%s %s error = %v", tt.method, tt.path, err)
		}
		if got.status != tt.want {
			t.Errorf("%s %s status = %d, want %d", tt.method, tt.path, got.status, tt.want)
		}
	}
}

// TestServerRunTemporalHealth checks that the server is live only when its Temporal client is healthy
// when the server starts, and that it then reports the time since that health check. It also checks that
// a shutdown request interrupts a health check that is still in progress, and that the server gives up
// on a health check after [temporal.RPCTimeout]. It uses a fake clock and an in-memory network in a
// [synctest] bubble, to tell when the server has finished its startup, and not to wait in real time.
func TestServerRunTemporalHealth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error // Reported by Temporal right away.
		stuck    bool  // Temporal doesn't respond until the context of the health check is done.
		timesOut bool  // The test waits until the server gives up on the health check.
		want     string
		wantBody string // The bubble's clock doesn't advance between the health check and the request: 0 milliseconds.
	}{
		{name: "healthy", want: "HTTP/1.1 200 ", wantBody: "0"},
		{name: "unhealthy", err: errors.New("unhealthy"), want: "HTTP/1.1 503 "},
		{name: "stuck", stuck: true, want: "HTTP/1.1 503 "},
		{name: "stuck_until_timeout", stuck: true, timesOut: true, want: "HTTP/1.1 503 "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				canceled := make(chan error, 1)
				var tc client.Client = fakeTemporal{err: tt.err}
				if tt.stuck {
					tc = stuckTemporal{canceled: canceled}
				}
				s := &server{temporal: tc}
				ln := newPipeListener()

				// The bubble waits for the server's goroutine, so stop the server even if the test fails.
				l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
				ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
				defer cancel(nil)

				start := time.Now()
				done := make(chan error, 1)
				go func() { done <- s.run(ctx, ln) }()
				synctest.Wait() // The server has checked the health of its Temporal client, or is stuck checking it.

				if tt.timesOut {
					// Nothing else happens in the bubble, so its clock jumps to the end of the health check's timeout.
					if cause := <-canceled; !errors.Is(cause, context.DeadlineExceeded) {
						t.Errorf("health check cancellation cause = %v, want %v", cause, context.DeadlineExceeded)
					}
					if got := time.Since(start); got != temporal.RPCTimeout {
						t.Errorf("server gave up on the health check after %s, want %s", got, temporal.RPCTimeout)
					}
					synctest.Wait() // The server keeps running, without being live.
				}

				conn, err := ln.dial()
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()

				if _, err := fmt.Fprintf(conn, "GET /livez HTTP/1.1\r\nHost: webhook\r\nConnection: close\r\n\r\n"); err != nil {
					t.Fatal(err)
				}
				resp, _ := io.ReadAll(conn)
				if got := string(resp); !strings.HasPrefix(got, tt.want) {
					t.Errorf("server sent the response %q, want the prefix %q", got, tt.want)
				}
				if got := string(resp); !strings.HasSuffix(got, "\r\n\r\n"+tt.wantBody) {
					t.Errorf("server sent the response %q, want the body %q", got, tt.wantBody)
				}

				errShutdown := errors.New("test shutdown")
				cancel(errShutdown)
				if tt.stuck && !tt.timesOut {
					if cause := <-canceled; !errors.Is(cause, errShutdown) {
						t.Errorf("health check cancellation cause = %v, want %v", cause, errShutdown)
					}
				}
				if err := <-done; err != nil {
					t.Errorf("server.run() error = %v, want graceful shutdown", err)
				}
			})
		})
	}
}

// TestServerRunWithoutCertificate checks a failure that is specific to TLS: it stops the server right after it starts.
func TestServerRunWithoutCertificate(t *testing.T) {
	t.Parallel()

	// The timeout only keeps the test from hanging if the server doesn't report its failure.
	l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
	ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), l), testTimeout)
	t.Cleanup(cancel)

	ln := newListener(t)
	s := &server{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}, temporal: fakeTemporal{}}
	if err := s.run(ctx, ln); err == nil {
		t.Error("server.run() error = nil, want an error for a TLS configuration without a certificate")
	}

	// The failed server must not keep the address in use: closing its listener again is an error.
	if err := ln.Close(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("listener is still open after server.run() returned: Close() error = %v, want %v", err, net.ErrClosed)
	}
}

// TestServerRunInFlightRequests checks what a shutdown request does to in-flight requests: it doesn't cancel
// them, so they can finish within the grace period, and the server closes the connections of those that don't.
// It uses a fake clock and an in-memory network, so it doesn't wait in real time.
func TestServerRunInFlightRequests(t *testing.T) {
	t.Parallel()

	t.Run("finishes_within_grace_period", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			s := &server{temporal: fakeTemporal{}}
			finish := make(chan struct{})
			done, resp, cancel := runWithInFlightRequest(t, s, finish)
			start := time.Now()
			cancel(errors.New("test shutdown"))

			// The shutdown request doesn't cancel the request, which finishes later, well within the grace period.
			const delay = ShutdownTimeout / 2
			time.Sleep(delay)
			if err := s.BaseContext(nil).Err(); err != nil {
				t.Errorf("in-flight request context error = %v during the grace period, want nil", err)
			}
			close(finish)

			if err := <-done; err != nil {
				t.Errorf("server.run() error = %v, want graceful shutdown", err)
			}
			if got := time.Since(start); got < delay || got >= ShutdownTimeout {
				t.Errorf("server.run() returned %s after the shutdown request, want at least %s and less than %s",
					got, delay, ShutdownTimeout)
			}
			// The handler responds once it has read the whole body, and passed it to the provider's stand-in.
			if got, want := <-resp, "HTTP/1.1 501 "; !strings.HasPrefix(got, want) {
				t.Errorf("in-flight request got the response %q, want the prefix %q", got, want)
			}
		})
	})

	t.Run("outlives_grace_period", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			s := &server{temporal: fakeTemporal{}}
			finish := make(chan struct{})
			done, resp, cancel := runWithInFlightRequest(t, s, finish)
			start := time.Now()
			cancel(errors.New("test shutdown"))

			if err := <-done; err != nil {
				t.Errorf("server.run() error = %v, want graceful shutdown", err)
			}
			if got := time.Since(start); got != ShutdownTimeout {
				t.Errorf("server.run() returned %s after the shutdown request, want %s", got, ShutdownTimeout)
			}

			// The server canceled the request's context because the grace period ended: handlers that wait for
			// something other than the connection depend on that. Returning cancels it too, but without a cause.
			if cause := context.Cause(s.BaseContext(nil)); cause == nil || errors.Is(cause, context.Canceled) {
				t.Errorf("in-flight request context cause = %v after the grace period, want the reason for aborting it", cause)
			}

			close(finish) // Too late: the server has closed the connection. The bubble waits for the client's goroutine.
			if got := <-resp; got != "" {
				t.Errorf("aborted request got the response %q, want a closed connection", got)
			}

			// The server's goroutine of this connection outlives the server for a moment: [http.Server] delays
			// the end of a connection whose request body wasn't read to its end. The bubble waits for that
			// goroutine, but its clock stops when the test returns, so let the delay elapse here.
			time.Sleep(time.Minute)
		})
	})
}

// runWithInFlightRequest runs the given server on an in-memory network, and returns once a request is in flight,
// i.e. once its handler waits for the rest of the request's body. The client sends the rest when the given
// channel is closed. It must run in a [synctest] bubble. The returned channels receive the result of
// [server.run], and everything that the server sent to the client before it closed the connection.
func runWithInFlightRequest(
	t *testing.T, s *server, finish <-chan struct{},
) (<-chan error, <-chan string, context.CancelCauseFunc) {
	t.Helper()

	ln := newPipeListener()
	l := slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))
	ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
	done := make(chan error, 1)
	go func() { done <- s.run(ctx, ln) }()

	resp := make(chan string, 1)
	go func() {
		defer close(resp)

		conn, err := ln.dial()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()

		const header = "POST /webhook/github HTTP/1.1\r\nHost: webhook\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n"
		if _, err := io.WriteString(conn, header+"{"); err != nil {
			t.Error(err)
			return
		}

		<-finish
		_, _ = io.WriteString(conn, "}") // Fails if the server has closed the connection.
		b, _ := io.ReadAll(conn)
		resp <- string(b)
	}()

	synctest.Wait()
	return done, resp, cancel
}

// getWhenLive sends GET requests to the given URL of the server's liveness endpoint until the server responds
// that it's live, and returns that response. Requests fail until the server accepts connections, and the server
// isn't live until it has checked the health of its Temporal client. This function fails the test if the server
// stops first, i.e. if the given channel receives the server's result, or if it isn't live in time.
func getWhenLive(t *testing.T, url string, roots *x509.CertPool, h2c bool, done <-chan error) reply {
	t.Helper()

	deadline := time.After(testTimeout)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		got, err := send(t, http.MethodGet, url, roots, h2c)
		if err == nil && got.status != http.StatusServiceUnavailable {
			return got
		}
		select {
		case err := <-done:
			t.Fatalf("server stopped before it was live: error = %v", err)
		case <-deadline:
			t.Fatalf("server isn't live: last status = %d, last error = %v", got.status, err)
		case <-ticker.C:
			// Continue polling.
		}
	}
}

// runInBackground calls the given function in a new goroutine, and sends its result to the returned channel. It never
// lets that goroutine outlive the test, even if the test fails: it cancels the function's context, and waits for it.
func runInBackground(t *testing.T, cancel context.CancelCauseFunc, f func() error) <-chan error {
	t.Helper()

	done := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		done <- f()
	}()

	t.Cleanup(func() {
		cancel(nil)
		select {
		case <-stopped:
		case <-time.After(testTimeout):
			t.Error("webhook still running at the end of the test")
		}
	})

	return done
}

// testCertificate returns a self-signed certificate for 127.0.0.1, and a pool of root CAs for clients to
// trust it. It borrows them from a [httptest.Server], which is simpler than generating a certificate.
func testCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()

	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return srv.TLS.Certificates[0], roots
}

// reply is the part of an HTTP response that the tests check.
type reply struct {
	status int
	proto  int // Major version of the HTTP protocol.
}

// send sends a request with the given method to the given URL over a new connection. A POST request has a small JSON
// body. HTTPS requests trust the given root CAs (or the system's if they are nil), and prefer HTTP/2. Requests without
// TLS use HTTP/1.1, or HTTP/2 with prior knowledge when h2c is set, i.e. they fail if the server doesn't accept it.
func send(t *testing.T, method, url string, roots *x509.CertPool, h2c bool) (reply, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()

	var body io.Reader = http.NoBody
	if method == http.MethodPost {
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", jsonType)
	}

	p := new(http.Protocols)
	if h2c {
		p.SetUnencryptedHTTP2(true)
	} else {
		p.SetHTTP1(true)
		p.SetHTTP2(true)
	}

	// No keep-alive: a reused connection wouldn't tell whether the server still accepts new ones.
	tlsCfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: tlsCfg, Protocols: p}
	defer tr.CloseIdleConnections()

	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return reply{}, fmt.Errorf("failed to send HTTP request: %w", err)
	}
	defer resp.Body.Close()

	return reply{status: resp.StatusCode, proto: resp.ProtoMajor}, nil
}

// handshake connects to the given address as a TLS client that supports TLS 1.2 and
// newer versions up to the given one, and returns the error of the TLS handshake, if any.
func handshake(t *testing.T, addr string, roots *x509.CertPool, maxVersion uint16) error {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()

	tlsCfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	tlsCfg.MaxVersion = maxVersion //gosec:disable G402 // To check that the server rejects TLS 1.2.

	conn, err := (&tls.Dialer{Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to connect with TLS: %w", err)
	}
	_ = conn.Close()
	return nil
}

// newListener listens on an unused local TCP port, and closes the listener at the end of the test.
func newListener(t *testing.T) net.Listener {
	t.Helper()

	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	return ln
}

// pipeListener is an in-memory [net.Listener]. Unlike a real network,
// its connections work with the fake clock of a [synctest] bubble.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (*pipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
}

// dial connects to the listener, and returns the client's side of the connection.
func (l *pipeListener) dial() (net.Conn, error) {
	clientSide, serverSide := net.Pipe()
	select {
	case l.conns <- serverSide:
		return clientSide, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func unusedAddr(t *testing.T) string {
	t.Helper()

	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	return addr
}
