package api

import (
	"net/http"
	"time"
)

// streamEvents serves /api/events: the snapshot, then deltas as the hub
// sends them, and a comment line whenever the stream was silent for the
// ping interval. It ends when the client goes, when the client is too slow
// for the hub, and when the hub shuts down.
func (s *server) streamEvents(w http.ResponseWriter, r *http.Request) {
	c, ok := s.cfg.Hub.subscribe()
	if !ok {
		s.problem(w, http.StatusServiceUnavailable, "the Factory is shutting down")
		return
	}
	defer s.cfg.Hub.unsubscribe(c)

	control := http.NewResponseController(w)
	send := func(frame []byte) bool {
		// A client that does not read must not hold the stream forever.
		if err := control.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout)); err != nil {
			s.log.Debug("event stream: no write deadline", "error", err)
		}
		if _, err := w.Write(frame); err != nil {
			return false
		}
		return control.Flush() == nil
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no") // tells a proxy in front not to hold events back
	w.WriteHeader(http.StatusOK)

	ping := time.NewTimer(s.cfg.PingInterval)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame, open := <-c.events:
			if !open || !send(frame) {
				return
			}
		case <-ping.C:
			if !send([]byte(": ping\n\n")) {
				return
			}
		}
		ping.Reset(s.cfg.PingInterval)
	}
}
