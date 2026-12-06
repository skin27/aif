package api

import (
	"net/http"
	"time"
)

// streamEvents serves /api/events: the snapshot, then deltas as the hub
// sends them, and a ping event every ping interval, whatever else was sent,
// so that a client can tell a dead stream from a quiet fleet. It ends when
// the client goes, when the client is too slow for the hub, and when the
// hub shuts down. The stream is its user's: it ends when the session or the
// token it was opened with ends.
func (s *server) streamEvents(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	c, ok := s.cfg.Hub.subscribeAs(id)
	if !ok {
		s.problem(w, http.StatusServiceUnavailable, "the Factory is shutting down")
		return
	}
	defer s.cfg.Hub.unsubscribe(c)
	ended, stopWatching := s.cfg.Auth.Watch(id)
	defer stopWatching()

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

	ticker := time.NewTicker(s.cfg.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ended:
			return
		case frame, open := <-c.events:
			if !open || !send(frame) {
				return
			}
		case <-ticker.C:
			frame, err := eventFrame("ping", ping{At: utc(s.cfg.Hub.cfg.Now())})
			if err != nil {
				s.log.Error("ping not encoded", "error", err)
				return
			}
			if !send(frame) {
				return
			}
		}
	}
}
