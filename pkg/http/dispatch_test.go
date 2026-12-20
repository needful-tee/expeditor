package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"needful-t.ee/expeditor/internal/loggertest"
	"needful-t.ee/expeditor/pkg/logger"
)

const (
	jsonType = "application/json"
	formType = "application/x-www-form-urlencoded"
)

// zeros is an endless stream of zero bytes, to build large request bodies without holding them in memory.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// TestServerServeDispatcher checks which event notifications the handler accepts. Dispatching
// isn't implemented yet, so the status of an accepted notification is 501 Not Implemented.
func TestServerServeDispatcher(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		provider    string
		contentType string
		body        io.Reader
		length      int64 // The request's Content-Length header, or -1 to send the body without one.
		want        int
	}{
		{
			name:        "bitbucket",
			provider:    "bitbucket",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusNotImplemented,
		},
		{
			name:        "github",
			provider:    "github",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusNotImplemented,
		},
		{
			name:        "slack",
			provider:    "slack",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusNotImplemented,
		},
		{
			name:        "unknown_provider",
			provider:    "unknown",
			contentType: jsonType,
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusNotFound,
		},
		{
			name:        "unknown_provider_with_unsupported_content_type",
			provider:    "unknown",
			contentType: "text/plain",
			body:        strings.NewReader("{}"),
			length:      2,
			want:        http.StatusNotFound,
		},
		{
			name:        "slack_form",
			provider:    "slack",
			contentType: formType,
			body:        strings.NewReader("payload=%7B%7D"),
			length:      14,
			want:        http.StatusNotImplemented,
		},
		{
			// A GitHub webhook can be configured to use web forms, but we accept only JSON.
			name:        "github_form",
			provider:    "github",
			contentType: formType,
			body:        strings.NewReader("payload=%7B%7D"),
			length:      14,
			want:        http.StatusUnsupportedMediaType,
		},
		{
			name:        "bitbucket_form",
			provider:    "bitbucket",
			contentType: formType,
			body:        strings.NewReader("payload=%7B%7D"),
			length:      14,
			want:        http.StatusUnsupportedMediaType,
		},
		{
			name:        "content_type_with_parameter",
			provider:    "github",
			contentType: jsonType + "; charset=utf-8",
			body:        strings.NewReader("{}"),
			length:      2,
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
		{
			name:        "largest_body",
			provider:    "github",
			contentType: jsonType,
			body:        io.LimitReader(zeros{}, maxPayloadSize),
			length:      -1,
			want:        http.StatusNotImplemented,
		},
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

			ctx := logger.WithContext(t.Context(), loggertest.New(t))
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook/"+tt.provider, tt.body)
			r.SetPathValue("provider", tt.provider)
			r.ContentLength = tt.length
			if tt.contentType != "" {
				r.Header.Set("Content-Type", tt.contentType)
			}

			rec := httptest.NewRecorder()
			new(server).serveDispatcher(rec, r)
			if rec.Code != tt.want {
				t.Errorf("server.serveDispatcher() status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

// TestServerServeDispatcherLogs checks what the handler logs about a request that it rejects: a client controls
// the size of the request's headers and path, so the log record includes only the start of the content type and
// the path. It also checks that the path is logged without decoding it, so it can't contain control characters.
func TestServerServeDispatcherLogs(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", 100*maxLoggedSize)
	tests := []struct {
		name        string
		path        string
		contentType string
		key         string // The attribute of the log record to check.
		want        string
	}{
		{
			name:        "invalid_content_type",
			path:        "/webhook/github",
			contentType: long + "/", // No subtype after the slash.
			key:         "content_type",
			want:        long[:maxLoggedSize],
		},
		{
			name:        "unsupported_content_type",
			path:        "/webhook/github",
			contentType: "text/" + long,
			key:         "content_type",
			want:        ("text/" + long)[:maxLoggedSize],
		},
		{
			name:        "unknown_provider_content_type",
			path:        "/webhook/unknown",
			contentType: "text/" + long,
			key:         "content_type",
			want:        ("text/" + long)[:maxLoggedSize],
		},
		{
			name:        "unknown_provider_path",
			path:        "/webhook/%1B%5B2J",
			contentType: jsonType,
			key:         "url_path",
			want:        "/webhook/%1B%5B2J",
		},
		{
			name:        "unknown_provider_long_path",
			path:        "/webhook/" + long,
			contentType: jsonType,
			key:         "url_path",
			want:        ("/webhook/" + long)[:maxLoggedSize],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			ctx := logger.WithContext(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, tt.path, strings.NewReader("{}"))
			r.SetPathValue("provider", strings.TrimPrefix(r.URL.Path, "/webhook/"))
			r.Header.Set("Content-Type", tt.contentType)

			new(server).serveDispatcher(httptest.NewRecorder(), r)

			// The handler logs one record per rejected request: more than one would fail to decode.
			var record map[string]any
			if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
				t.Fatalf("failed to decode the log record %q: %v", logs.String(), err)
			}
			if got := record[tt.key]; got != tt.want {
				t.Errorf("log record attribute %q = %q, want %q", tt.key, got, tt.want)
			}
			if got, limit := logs.Len(), 10*maxLoggedSize; got > limit {
				t.Errorf("log record size = %d bytes, want at most %d", got, limit)
			}
		})
	}
}
