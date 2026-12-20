package http

import (
	"net/http"
	"strconv"
	"time"
)

// serveLivez responds to basic liveness probes checking the webhook server. Once any API call to the
// Temporal server has succeeded, it returns a 200 OK status with a text body containing the number of
// milliseconds since the last successful call. Until then, it returns 503 Service Unavailable with an
// empty body. This endpoint is intended to be lightweight and internal, for basic health checks.
func (s *server) serveLivez(w http.ResponseWriter, _ *http.Request) { //nolint:unused // Required by [http.HandlerFunc].
	lastCall := s.lastCall.Load()
	if lastCall == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	_, _ = w.Write(strconv.AppendInt(nil, time.Since(*lastCall).Milliseconds(), 10)) // Implicit 200 OK status.
}

// serveReadyz responds to readiness probes checking the connection to a single third-party dependency,
// which the "component" path element names. It returns a 404 Not Found status for any other component.
// For the time being, all component checks return a 501 Not Implemented status code.
func (s *server) serveReadyz(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("component") {
	case "bitbucket":
		w.WriteHeader(http.StatusNotImplemented)
	case "slack":
		w.WriteHeader(http.StatusNotImplemented)
	case "github":
		w.WriteHeader(http.StatusNotImplemented)
	case "temporal":
		w.WriteHeader(http.StatusNotImplemented)
	default:
		http.NotFound(w, r)
	}
}
