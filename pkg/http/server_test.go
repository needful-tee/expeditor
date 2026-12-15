package http

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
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

	"needful-t.ee/expeditor/internal/logger"
	"needful-t.ee/expeditor/internal/loggertest"
	"needful-t.ee/expeditor/pkg/config"
)

const (
	testTimeout = 10 * time.Second

	// A path that the server routes to its handler.
	testPath = "/webhook/test"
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
			url := fmt.Sprintf("%s://%s%s", tt.scheme, cfg.Webhook.Address, testPath)

			ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), loggertest.New(t)))
			done := runInBackground(t, cancel, func() error { return RunWebhook(ctx, cfg, fakeTemporal{}) })

			// Wait for the server to start serving requests.
			ticker := time.NewTicker(10 * time.Millisecond)
			t.Cleanup(ticker.Stop)
			deadline := time.After(testTimeout)

			for {
				got, err := get(t, url, roots, tt.cfg.H2C)
				if err == nil {
					if got.status != http.StatusOK {
						t.Errorf("GET %s status = %d, want %d", url, got.status, http.StatusOK)
					}
					if got.proto != tt.wantProto {
						t.Errorf("GET %s used HTTP/%d, want HTTP/%d", url, got.proto, tt.wantProto)
					}
					break
				}
				select {
				case err := <-done:
					t.Fatalf("RunWebhook() returned before the server started serving requests: error = %v", err)
				case <-deadline:
					t.Fatalf("server didn't start serving requests: last error = %v", err)
				case <-ticker.C:
					// Continue polling.
				}
			}

			// A server with h2c still serves HTTP/1.1 clients, on the same address.
			if tt.cfg.H2C {
				got, err := get(t, url, roots, false)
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
			ctx2, cancel2 := context.WithTimeout(logger.WithContext(t.Context(), loggertest.New(t)), testTimeout)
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

			if _, err := get(t, url, roots, tt.cfg.H2C); err == nil {
				t.Error("server still serves requests after its graceful shutdown")
			}
		})
	}
}

// TestRunWebhookUnusableTLSFiles checks that a TLS configuration that can't be loaded is a failure:
// the server must not start without TLS instead. The timeout only keeps the test from hanging if it does.
func TestRunWebhookUnusableTLSFiles(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), loggertest.New(t)), testTimeout)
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

			ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), loggertest.New(t)))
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

// TestNewWebhookTimeouts checks that the server that [RunWebhook] runs, i.e. the one from [newWebhook], closes
// the connections of clients that go silent. It uses a fake clock and an in-memory network, so it doesn't wait
// in real time.
func TestNewWebhookTimeouts(t *testing.T) {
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
			request: fmt.Sprintf("GET %s HTTP/1.1\r\nHost: webhook\r\n", testPath),
			want:    ReadHeaderTimeout,
		},
		{
			name:     "idle_after_response",
			request:  fmt.Sprintf("GET %s HTTP/1.1\r\nHost: webhook\r\n\r\n", testPath),
			wantResp: "HTTP/1.1 200 ",
			want:     IdleTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				l := loggertest.New(t)
				w, err := newWebhook(&config.Details{}, fakeTemporal{}, l)
				if err != nil {
					t.Fatal(err)
				}

				// The bubble waits for the server's goroutine, so stop the server even if the test fails.
				ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), l))
				defer cancel(nil)

				ln := newPipeListener()
				done := make(chan error, 1)
				go func() { done <- w.run(ctx, ln) }()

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
					t.Errorf("webhook.run() error = %v, want graceful shutdown", err)
				}
			})
		})
	}
}

// TestWebhookRun checks both ways for the server to stop, with and without TLS: a shutdown
// request is not an error, but a server that stops by itself (here: a broken listener) is.
func TestWebhookRun(t *testing.T) {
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

			ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), loggertest.New(t)))

			w := &webhook{temporal: fakeTemporal{}}
			w.Protocols = protocols(&config.Details{Webhook: config.Webhook{H2C: tt.h2c}})
			scheme, wantProto := "http", 1
			if tt.tls {
				w.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
				scheme = "https"
			}
			if tt.tls || tt.h2c {
				wantProto = 2
			}
			ln := newListener(t)
			root := fmt.Sprintf("%s://%s", scheme, ln.Addr().String())
			url := root + testPath

			done := runInBackground(t, cancel, func() error { return w.run(ctx, ln) })

			// No need to poll: the listener queues this connection until the server accepts it.
			got, err := get(t, url, roots, tt.h2c)
			if err != nil {
				t.Fatalf("GET %s error = %v", url, err)
			}
			if got.status != http.StatusOK {
				t.Errorf("GET %s status = %d, want %d", url, got.status, http.StatusOK)
			}
			if got.proto != wantProto {
				t.Errorf("GET %s used HTTP/%d, want HTTP/%d", url, got.proto, wantProto)
			}

			// Other paths don't reach the handler, so they can't make it call Temporal.
			for _, other := range []string{root + "/", root + "/webhook", root + testPath + "/extra"} {
				got, err := get(t, other, roots, tt.h2c)
				if err != nil {
					t.Fatalf("GET %s error = %v", other, err)
				}
				if got.status != http.StatusNotFound {
					t.Errorf("GET %s status = %d, want %d", other, got.status, http.StatusNotFound)
				}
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
					t.Errorf("webhook.run() error = %v, want %v", err, net.ErrClosed)
				case !tt.fail && err != nil:
					t.Errorf("webhook.run() error = %v, want graceful shutdown", err)
				}
			case <-time.After(testTimeout):
				t.Fatal("webhook.run() didn't return after the server stopped")
			}

			if _, err := get(t, url, roots, tt.h2c); err == nil {
				t.Error("server still serves requests after it stopped")
			}
		})
	}
}

// TestWebhookRunWithoutCertificate checks a failure that is specific to TLS: it stops the server right after it starts.
func TestWebhookRunWithoutCertificate(t *testing.T) {
	t.Parallel()

	// The timeout only keeps the test from hanging if the server doesn't report its failure.
	ctx, cancel := context.WithTimeout(logger.WithContext(t.Context(), loggertest.New(t)), testTimeout)
	t.Cleanup(cancel)

	ln := newListener(t)
	w := &webhook{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}, temporal: fakeTemporal{}}
	if err := w.run(ctx, ln); err == nil {
		t.Error("webhook.run() error = nil, want an error for a TLS configuration without a certificate")
	}

	// The failed server must not keep the address in use: closing its listener again is an error.
	if err := ln.Close(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("listener is still open after webhook.run() returned: Close() error = %v, want %v", err, net.ErrClosed)
	}
}

// TestWebhookRunInFlightRequests checks what a shutdown request does to in-flight requests: it doesn't cancel
// them, so they can finish within the grace period, and the server closes the connections of those that don't.
// It uses a fake clock and an in-memory network, so it doesn't wait in real time.
func TestWebhookRunInFlightRequests(t *testing.T) {
	t.Parallel()

	t.Run("finishes_within_grace_period", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			canceled := make(chan error, 1)
			done, resp, cancel := runWithInFlightRequest(t, stuckTemporal{canceled: canceled})
			start := time.Now()
			cancel(errors.New("test shutdown"))

			// The handler's own timeout ends the health check, not the shutdown request.
			if cause := <-canceled; !errors.Is(cause, context.DeadlineExceeded) {
				t.Errorf("in-flight request cancellation cause = %v, want %v", cause, context.DeadlineExceeded)
			}
			if err := <-done; err != nil {
				t.Errorf("webhook.run() error = %v, want graceful shutdown", err)
			}
			if got := time.Since(start); got >= ShutdownTimeout {
				t.Errorf("webhook.run() returned %s after the shutdown request, want less than %s", got, ShutdownTimeout)
			}
			if got, want := <-resp, "HTTP/1.1 504 "; !strings.HasPrefix(got, want) {
				t.Errorf("in-flight request got the response %q, want the prefix %q", got, want)
			}
		})
	})

	t.Run("outlives_grace_period", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			done, resp, cancel := runWithInFlightRequest(t, deafTemporal{release: release})
			start := time.Now()
			cancel(errors.New("test shutdown"))

			if err := <-done; err != nil {
				t.Errorf("webhook.run() error = %v, want graceful shutdown", err)
			}
			if got := time.Since(start); got != ShutdownTimeout {
				t.Errorf("webhook.run() returned %s after the shutdown request, want %s", got, ShutdownTimeout)
			}
			if got := <-resp; got != "" {
				t.Errorf("aborted request got the response %q, want a closed connection", got)
			}

			close(release) // The bubble waits for the handler's goroutine.
		})
	})
}

// runWithInFlightRequest runs a webhook on an in-memory network, and returns once a request is in flight,
// i.e. once its handler waits for the given Temporal client. It must run in a [synctest] bubble. The returned channels
// receive the result of [webhook.run], and everything that the server sent to the client before it closed the connection.
func runWithInFlightRequest(t *testing.T, temporal client.Client) (<-chan error, <-chan string, context.CancelCauseFunc) {
	t.Helper()

	w := &webhook{temporal: temporal}
	ln := newPipeListener()

	ctx, cancel := context.WithCancelCause(logger.WithContext(t.Context(), loggertest.New(t)))
	done := make(chan error, 1)
	go func() { done <- w.run(ctx, ln) }()

	resp := make(chan string, 1)
	go func() {
		defer close(resp)

		conn, err := ln.dial()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()

		if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: webhook\r\n\r\n", testPath); err != nil {
			t.Error(err)
			return
		}
		b, _ := io.ReadAll(conn)
		resp <- string(b)
	}()

	synctest.Wait()
	return done, resp, cancel
}

// runInBackground calls the given function in a new goroutine, and sends its result to the returned channel.
// It never lets that goroutine outlive the test, even if the test fails: it cancels the function's context,
// and waits for it.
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

// testCertificate returns a self-signed certificate for 127.0.0.1, and a pool of root CAs for clients to trust it.
// It borrows them from a [httptest.Server], which is simpler than generating a certificate.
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

// get sends a GET request to the given URL over a new connection. HTTPS requests trust the given root CAs
// (or the system's if they are nil), and prefer HTTP/2. Requests without TLS use HTTP/1.1, or HTTP/2
// with prior knowledge when h2c is set, i.e. they fail if the server doesn't accept it.
func get(t *testing.T, url string, roots *x509.CertPool, h2c bool) (reply, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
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
