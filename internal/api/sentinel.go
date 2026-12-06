package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/sentinel"
)

// Sentinel is what the routes of /api/sentinel need of the sentinel.
type Sentinel interface {
	Status(ctx context.Context) (sentinel.Status, error)
	Set(ctx context.Context, enabled bool, intervalMinutes int) (sentinel.Status, error)
	RunNow(ctx context.Context) (sentinel.Status, error)
}

var _ sentinel.Publisher = (*Hub)(nil)

// PublishSentinel implements sentinel.Publisher: a sentinel.updated event
// goes to every open stream at once. It never blocks.
func (h *Hub) PublishSentinel(st sentinel.Status) {
	h.broadcast("sentinel.updated", sentinelView(st))
}

// sentinelRoutes adds the routes of the sentinel. Each handler is one
// operation of the contract, behind the least role its x-aif-role names:
// getSentinel viewer, setSentinel admin, runSentinel operator.
func (s *server) sentinelRoutes(mux *http.ServeMux) {
	if s.cfg.Sentinel == nil {
		unavailable := auth.RequireFunc(auth.Viewer, func(w http.ResponseWriter, _ *http.Request) {
			s.problem(w, http.StatusServiceUnavailable, "the Factory runs without the sentinel")
		})
		mux.HandleFunc("/api/sentinel", unavailable)
		mux.HandleFunc("/api/sentinel/", unavailable)
		return
	}
	mux.Handle("/api/sentinel", s.methods(map[string]http.HandlerFunc{
		http.MethodGet: auth.RequireFunc(auth.Viewer, s.getSentinel),
		http.MethodPut: auth.RequireFunc(auth.Admin, s.setSentinel),
	}))
	mux.Handle("/api/sentinel/run", s.methods(map[string]http.HandlerFunc{http.MethodPost: auth.RequireFunc(auth.Operator, s.runSentinel)}))
}

type sentinelOutcome struct {
	Result       string   `json:"result"`
	Detail       string   `json:"detail,omitempty"`
	Integrations []string `json:"integrations"`
	Notes        int      `json:"notes"`
	Changes      []string `json:"changes"`
}

type sentinelStatus struct {
	Enabled         bool             `json:"enabled"`
	IntervalMinutes int              `json:"intervalMinutes"`
	Running         bool             `json:"running"`
	LastRunAt       utc              `json:"lastRunAt,omitzero"`
	NextRunAt       utc              `json:"nextRunAt,omitzero"`
	LastOutcome     *sentinelOutcome `json:"lastOutcome,omitempty"`
	SessionID       string           `json:"sessionId,omitempty"`
}

func sentinelView(st sentinel.Status) sentinelStatus {
	out := sentinelStatus{
		Enabled: st.Enabled, IntervalMinutes: st.IntervalMinutes, Running: st.Running,
		LastRunAt: utc(st.LastRunAt), NextRunAt: utc(st.NextRunAt), SessionID: st.SessionID,
	}
	if o := st.LastOutcome; o != nil {
		out.LastOutcome = &sentinelOutcome{Result: o.Result, Detail: o.Detail, Integrations: o.Integrations, Notes: o.Notes, Changes: o.Changes}
		if out.LastOutcome.Integrations == nil {
			out.LastOutcome.Integrations = []string{}
		}
		if out.LastOutcome.Changes == nil {
			out.LastOutcome.Changes = []string{}
		}
	}
	return out
}

func (s *server) getSentinel(w http.ResponseWriter, r *http.Request) {
	st, err := s.cfg.Sentinel.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, sentinelView(st))
}

func (s *server) setSentinel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled         *bool `json:"enabled"`
		IntervalMinutes *int  `json:"intervalMinutes"`
	}
	if status, detail := decodeBody(w, r, &req, "enabled", "intervalMinutes"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Enabled == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "enabled is required", "enabled", "")
		return
	case req.IntervalMinutes == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "intervalMinutes is required", "intervalMinutes", "")
		return
	case *req.IntervalMinutes < sentinel.MinInterval || *req.IntervalMinutes > sentinel.MaxInterval:
		s.problemAbout(w, http.StatusBadRequest, "",
			fmt.Sprintf("intervalMinutes must be a whole number from %d to %d", sentinel.MinInterval, sentinel.MaxInterval), "intervalMinutes", "")
		return
	}
	st, err := s.cfg.Sentinel.Set(r.Context(), *req.Enabled, *req.IntervalMinutes)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, sentinelView(st))
}

func (s *server) runSentinel(w http.ResponseWriter, r *http.Request) {
	st, err := s.cfg.Sentinel.RunNow(r.Context())
	var unavailable *sentinel.UnavailableError
	switch {
	case errors.As(err, &unavailable):
		s.problemWith(w, http.StatusServiceUnavailable, "The assistant is not available", unavailable.Reason, "", nil)
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.ok(w, http.StatusAccepted, sentinelView(st))
}
