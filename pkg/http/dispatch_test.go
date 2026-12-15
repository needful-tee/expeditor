package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/internal/logger"
	"needful-t.ee/expeditor/internal/loggertest"
)

func TestWebhookServeHTTP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error // Reported by Temporal right away.
		stuck    bool  // Temporal doesn't respond until the request's context is done.
		succeed  bool  // A stuck Temporal responds successfully in the end, instead of returning an error.
		canceled bool  // The request's context is done before the handler runs.
		want     int
	}{
		{
			name: "healthy",
			want: http.StatusOK,
		},
		{
			name: "unhealthy",
			err:  errors.New("unhealthy"),
			want: http.StatusServiceUnavailable,
		},
		{
			name:  "timeout",
			stuck: true,
			want:  http.StatusGatewayTimeout,
		},
		{
			// E.g., the client disconnected, or the shutdown grace period has elapsed: not a timeout.
			name:     "canceled_request",
			stuck:    true,
			canceled: true,
			want:     http.StatusServiceUnavailable,
		},
		{
			// The result decides the status, not the context: a response
			// that arrives together with the timeout is still a success.
			name:    "success_at_timeout",
			stuck:   true,
			succeed: true,
			want:    http.StatusOK,
		},
		{
			name:     "success_for_canceled_request",
			canceled: true,
			want:     http.StatusOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The fake clock of the bubble spares the test from waiting for the handler's timeout.
			synctest.Test(t, func(t *testing.T) {
				var temporal client.Client = fakeTemporal{err: tt.err}
				if tt.stuck {
					temporal = stuckTemporal{canceled: make(chan error, 1), succeed: tt.succeed}
				}
				w := &webhook{temporal: temporal}

				ctx, cancel := context.WithCancel(logger.WithContext(t.Context(), loggertest.New(t)))
				defer cancel()
				if tt.canceled {
					cancel()
				}

				rec := httptest.NewRecorder()
				w.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", http.NoBody))
				if rec.Code != tt.want {
					t.Errorf("ServeHTTP() status = %d, want %d", rec.Code, tt.want)
				}
			})
		})
	}
}
