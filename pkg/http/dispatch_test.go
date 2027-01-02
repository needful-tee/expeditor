package http

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/logger"
)

const (
	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json"
)

// realHandlers is a copy of [dispatchHandlers] as this package defines it, before [TestMain] replaces its entries.
var realHandlers = maps.Clone(dispatchHandlers)

// TestMain replaces the providers in [dispatchHandlers] with stand-ins. The real ones reject every request unless
// their secret was in the environment when the process started, which the tests of this package can't arrange.
// Their own packages test them, and [TestDispatchHandlers] checks their entries.
func TestMain(m *testing.M) {
	for provider := range dispatchHandlers {
		dispatchHandlers[provider] = standIn(provider)
	}
	m.Run()
}

// dispatched records what a stand-in provider received from the handler under test. A test that needs it attaches one
// to the context of its request, and may set the stand-in's response in it.
type dispatched struct {
	status int // The stand-in's response. The default is that of the real providers: 501 Not Implemented.

	calls    int
	provider string
	header   http.Header
	body     []byte
	ctxErr   error        // The error of the context that the stand-in received.
	logger   *slog.Logger // The logger in that context.
}

type dispatchedKey struct{}

// standIn returns a function to dispatch the events of the given provider, in place of the one in the provider's
// package. It accepts every request, and records it when the test asks.
func standIn(provider string) func(context.Context, http.Header, []byte) int {
	return func(ctx context.Context, h http.Header, body []byte) int {
		d, ok := ctx.Value(dispatchedKey{}).(*dispatched)
		if !ok {
			return http.StatusNotImplemented
		}

		d.calls++
		d.provider, d.header, d.body = provider, h, body
		d.ctxErr, d.logger = ctx.Err(), logger.FromContext(ctx)
		return cmp.Or(d.status, http.StatusNotImplemented)
	}
}

// zeros is an endless stream of zero bytes, to build large request bodies.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// TestDispatchHandlers checks the entries of [dispatchHandlers] that [TestMain] replaces: the function of each
// provider is the DispatchWebhookEvent function of the package that is named after the provider.
func TestDispatchHandlers(t *testing.T) {
	t.Parallel()

	for provider, f := range realHandlers {
		got := runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name()
		if want := fmt.Sprintf("needful-t.ee/expeditor/pkg/%s.DispatchWebhookEvent", provider); got != want {
			t.Errorf("dispatchHandlers[%q] = %s, want %s", provider, got, want)
		}
	}
}

// TestServerServeDispatcher checks which event notifications the handler passes to the function of their provider,
// that this function gets all the headers and the whole body (a provider verifies a signature of the body, and the
// headers carry it), and that the function's result is the status of the response.
func TestServerServeDispatcher(t *testing.T) {
	t.Parallel()

	largest := strings.Repeat("\x00", maxPayloadSize)
	tests := []struct {
		name        string
		provider    string
		contentType string
		body        io.Reader
		length      int64 // The request's Content-Length header, or -1 to send the body without one.
		status      int   // The response of the provider's function, or 0 for its default.
		dispatch    bool  // Whether the handler passes the request to the provider's function.
		wantBody    string
		want        int
	}{
		{
			name:        "bitbucket",
			provider:    "bitbucket",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			dispatch:    true,
			wantBody:    "{}",
			want:        http.StatusNotImplemented,
		},
		{
			name:        "github",
			provider:    "github",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			dispatch:    true,
			wantBody:    "{}",
			want:        http.StatusNotImplemented,
		},
		{
			name:        "slack",
			provider:    "slack",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			dispatch:    true,
			wantBody:    "{}",
			want:        http.StatusNotImplemented,
		},
		{
			name:        "unknown_provider_with_unsupported_content_type",
			provider:    "unknown",
			contentType: "text/plain",
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusNotFound,
		},

		// The response is up to the provider's function.
		{
			name:        "provider_status",
			provider:    "github",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			status:      http.StatusForbidden,
			dispatch:    true,
			wantBody:    "{}",
			want:        http.StatusForbidden,
		},

		// The content type.
		{
			name:        "slack_form",
			provider:    "slack",
			contentType: formType,
			body:        strings.NewReader("payload=%7B%7D"),
			length:      14,
			dispatch:    true,
			wantBody:    "payload=%7B%7D",
			want:        http.StatusNotImplemented,
		},
		{
			name:        "github_form",
			provider:    "github",
			contentType: formType,
			body:        strings.NewReader("payload=%7B%7D"),
			length:      14,
			dispatch:    true,
			wantBody:    "payload=%7B%7D",
			want:        http.StatusNotImplemented,
		},
		{
			// Bitbucket sends only JSON, unlike GitHub (when a webhook is configured to) and Slack.
			name:        "bitbucket_form",
			provider:    "bitbucket",
			contentType: formType,
			body:        strings.NewReader("payload=%7B%7D"),
			length:      14,
			want:        http.StatusUnsupportedMediaType,
		},
		{
			name:        "content_type_in_another_form",
			provider:    "github",
			contentType: "Application/JSON; charset=utf-8",
			body:        strings.NewReader("{}"),
			length:      2,
			dispatch:    true,
			wantBody:    "{}",
			want:        http.StatusNotImplemented,
		},
		{
			name:     "missing_content_type",
			provider: "github",
			body:     strings.NewReader("{}"),
			length:   2,
			want:     http.StatusUnsupportedMediaType,
		},
		{
			name:        "unsupported_content_type",
			provider:    "github",
			contentType: "text/plain",
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusUnsupportedMediaType,
		},

		// The body.
		{
			name:        "body_too_large",
			provider:    "github",
			contentType: jsonType,
			body:        io.LimitReader(zeros{}, maxPayloadSize+1),
			length:      -1,
			want:        http.StatusRequestEntityTooLarge,
		},
		{
			name:        "largest_declared_length",
			provider:    "github",
			contentType: jsonType,
			body:        io.LimitReader(zeros{}, maxPayloadSize),
			length:      maxPayloadSize,
			dispatch:    true,
			wantBody:    largest,
			want:        http.StatusNotImplemented,
		},
		{
			// The handler rejects the request without reading its body: reading this one would be a different error.
			name:        "declared_length_too_large",
			provider:    "github",
			contentType: jsonType,
			body:        iotest.ErrReader(errors.New("unexpected read of the request's body")),
			length:      maxPayloadSize + 1,
			want:        http.StatusRequestEntityTooLarge,
		},
		{
			name:        "unreadable_body",
			provider:    "github",
			contentType: jsonType,
			body:        iotest.ErrReader(errors.New("test read error")),
			length:      -1,
			want:        http.StatusBadRequest,
		},
		{
			name:        "body_read_timeout",
			provider:    "github",
			contentType: jsonType,
			body:        iotest.ErrReader(&net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}),
			length:      -1,
			want:        http.StatusRequestTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			d := &dispatched{status: tt.status}
			ctx := logger.WithContext(t.Context(), slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug)))
			ctx = context.WithValue(ctx, dispatchedKey{}, d)
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook/"+tt.provider, tt.body)
			r.SetPathValue("provider", tt.provider)
			r.ContentLength = tt.length
			if tt.contentType != "" {
				r.Header.Set("Content-Type", tt.contentType)
			}
			r.Header.Set("X-Test-Header", tt.name) // A header that the handler doesn't read.
			sent := r.Header.Clone()

			rec := httptest.NewRecorder()
			new(server).serveDispatcher(rec, r)
			if rec.Code != tt.want {
				t.Errorf("server.serveDispatcher() status = %d, want %d", rec.Code, tt.want)
			}

			if !tt.dispatch {
				if d.calls != 0 {
					t.Errorf("server.serveDispatcher() passed the request to the provider %q, want a rejection", d.provider)
				}
				return
			}
			if d.calls != 1 {
				t.Fatalf("server.serveDispatcher() passed the request to its provider %d times, want 1", d.calls)
			}
			if d.provider != tt.provider {
				t.Errorf("server.serveDispatcher() passed the request to the provider %q, want %q", d.provider, tt.provider)
			}
			if !reflect.DeepEqual(d.header, sent) {
				t.Errorf("server.serveDispatcher() passed the headers %v, want %v", d.header, sent)
			}
			if string(d.body) != tt.wantBody {
				t.Errorf("server.serveDispatcher() passed a body of %d bytes, want the request's %d bytes: got %.80q",
					len(d.body), len(tt.wantBody), d.body)
			}
		})
	}
}

// TestServerServeDispatcherContext checks the context that the handler passes to the function of a provider.
// A client that disconnects cancels the context of its request, which must not stop the dispatching of an event
// that the handler already received in whole. The logger in the context identifies the provider and the sender,
// because the records of the provider's package don't.
func TestServerServeDispatcherContext(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	d := new(dispatched)
	ctx := logger.WithContext(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
	ctx, cancel := context.WithCancel(context.WithValue(ctx, dispatchedKey{}, d))
	cancel()

	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook/github", strings.NewReader("{}"))
	r.SetPathValue("provider", "github")
	r.Header.Set("Content-Type", jsonType)

	new(server).serveDispatcher(httptest.NewRecorder(), r)
	if d.calls != 1 {
		t.Fatalf("server.serveDispatcher() passed the request to its provider %d times, want 1", d.calls)
	}
	if d.ctxErr != nil {
		t.Errorf("provider's context error = %v after the request was canceled, want nil", d.ctxErr)
	}

	// The handler logs nothing about a request that it accepts, so this is the only record.
	d.logger.Info("test record")
	var record map[string]any
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatalf("failed to decode the log record %q: %v", logs.String(), err)
	}
	// The remote address is the one that [httptest.NewRequestWithContext] gives every request.
	wantAttrs := map[string]string{"connection": "webhook", "provider": "github", "remote_addr": "192.0.2.1:1234"}
	for attr, want := range wantAttrs {
		if got := record[attr]; got != want {
			t.Errorf("log record attribute %q = %v, want %q", attr, got, want)
		}
	}
}

// TestServerServeDispatcherLogs checks what the handler logs about a request that it rejects, for each reason to
// reject one: a single record, with the error if there is one. A client controls the size of the request's headers and
// path, so the record includes only the start of the content type and the path ([config.Sanitize]). The path is logged
// without decoding, so it can't contain control characters.
func TestServerServeDispatcherLogs(t *testing.T) {
	t.Parallel()

	const maxRecordSize = 1024 // More than enough for a record with truncated values.
	long := strings.Repeat("a", 10*maxRecordSize)
	tests := []struct {
		name        string
		path        string
		contentType string
		body        io.Reader // The default is a readable body.
		length      int64     // The request's Content-Length header. The default is the body's size.
		attr        string
		want        string
		wantErr     bool // Whether the record has the error that made the handler reject the request.
	}{
		{
			name:        "invalid_content_type",
			path:        "/webhook/github",
			contentType: long + "/", // No subtype after the slash.
			attr:        "content_type",
			want:        config.Sanitize(long),
			wantErr:     true,
		},
		{
			name:        "unsupported_content_type",
			path:        "/webhook/github",
			contentType: "text/" + long,
			attr:        "content_type",
			want:        config.Sanitize("text/" + long),
		},
		{
			name:        "unknown_provider_path",
			path:        "/webhook/%1B%5B2J",
			contentType: jsonType,
			attr:        "url_path",
			want:        "/webhook/%1B%5B2J",
		},
		{
			name:        "unknown_provider_long_path",
			path:        "/webhook/" + long,
			contentType: jsonType,
			attr:        "url_path",
			want:        config.Sanitize("/webhook/" + long),
		},
		{
			name:        "declared_length_too_large",
			path:        "/webhook/github",
			contentType: jsonType,
			length:      maxPayloadSize + 1,
			attr:        "url_path",
			want:        "/webhook/github",
		},
		{
			name:        "unreadable_body",
			path:        "/webhook/github",
			contentType: jsonType,
			body:        iotest.ErrReader(errors.New("test read error")),
			attr:        "url_path",
			want:        "/webhook/github",
			wantErr:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			ctx := logger.WithContext(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
			body := cmp.Or(tt.body, io.Reader(strings.NewReader("{}")))
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, tt.path, body)
			r.SetPathValue("provider", strings.TrimPrefix(r.URL.Path, "/webhook/"))
			r.Header.Set("Content-Type", tt.contentType)
			if tt.length != 0 {
				r.ContentLength = tt.length
			}

			new(server).serveDispatcher(httptest.NewRecorder(), r)

			// The handler logs one record per rejected request: more than one would fail to decode.
			var record map[string]any
			if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
				t.Fatalf("failed to decode the log record %q: %v", logs.String(), err)
			}
			if got := record[tt.attr]; got != tt.want {
				t.Errorf("log record attribute %q = %q, want %q", tt.attr, got, tt.want)
			}
			if _, found := record["err"]; found != tt.wantErr {
				t.Errorf("log record has an error attribute: %t, want %t", found, tt.wantErr)
			}
			if got := logs.Len(); got > maxRecordSize {
				t.Errorf("log record size = %d bytes, want at most %d", got, maxRecordSize)
			}
		})
	}
}
