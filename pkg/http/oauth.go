package http

import (
	"net/http"
)

func (s *server) serveOAuth(w http.ResponseWriter, _ *http.Request) { //nolint:unused // Required by [http.HandlerFunc].
	w.WriteHeader(http.StatusNotImplemented)
}
