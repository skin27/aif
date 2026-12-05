package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// writeJSON answers with a JSON body. A value that cannot be encoded is a
// bug of the Factory: the client gets a 500 and the log the reason.
func (s *server) writeJSON(w http.ResponseWriter, status int, contentType string, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		s.log.Error("answer not encoded", "error", err)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"title":"Internal Server Error","status":500}`)) // nothing more to do for a client that is gone
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		s.log.Debug("answer not written", "error", err)
	}
}

func (s *server) ok(w http.ResponseWriter, status int, v any) {
	s.writeJSON(w, status, "application/json", v)
}

// problem answers with a Problem of the contract.
func (s *server) problem(w http.ResponseWriter, status int, detail string) {
	s.writeJSON(w, status, "application/problem+json", problem{
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
	})
}

// internal answers 500 without saying more to the client than that, and
// logs why.
func (s *server) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.log.LogAttrs(r.Context(), slog.LevelError, "request failed",
		slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", err))
	s.problem(w, http.StatusInternalServerError, "the Factory could not serve the request; its log says why")
}
