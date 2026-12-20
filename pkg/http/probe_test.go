package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestServerServeLivez(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := new(server)

		rec := httptest.NewRecorder()
		s.serveLivez(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/livez", http.NoBody))
		if rec.Code != http.StatusServiceUnavailable || rec.Body.Len() != 0 {
			t.Errorf("server.serveLivez() before any Temporal call = status %d with the body %q, want %d with no body",
				rec.Code, rec.Body.String(), http.StatusServiceUnavailable)
		}

		now := time.Now()
		s.lastCall.Store(&now)
		time.Sleep(1500 * time.Millisecond)

		rec = httptest.NewRecorder()
		s.serveLivez(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/livez", http.NoBody))
		if want := "1500"; rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("server.serveLivez() after a Temporal call = status %d with the body %q, want %d with %q",
				rec.Code, rec.Body.String(), http.StatusOK, want)
		}
	})
}

// TestServerServeReadyz checks which components the handler knows. Their checks
// aren't implemented yet, so the status of a known component is 501 Not Implemented.
func TestServerServeReadyz(t *testing.T) {
	t.Parallel()

	tests := []struct {
		component string
		want      int
	}{
		{component: "bitbucket", want: http.StatusNotImplemented},
		{component: "github", want: http.StatusNotImplemented},
		{component: "slack", want: http.StatusNotImplemented},
		{component: "temporal", want: http.StatusNotImplemented},
		{component: "unknown", want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.component, func(t *testing.T) {
			t.Parallel()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz/"+tt.component, http.NoBody)
			r.SetPathValue("component", tt.component)

			rec := httptest.NewRecorder()
			new(server).serveReadyz(rec, r)
			if rec.Code != tt.want {
				t.Errorf("server.serveReadyz() status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}
