package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/auth"
	changereq "github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/store"
)

// Assistant is what the routes need of the assistant.
type Assistant interface {
	Status(ctx context.Context) agent.Status
	// SessionsOf returns the conversations of a kind and, for conversations
	// of users, of an owner (agent.EveryOwner for everyone's).
	SessionsOf(ctx context.Context, kind, ownerID string) ([]agent.Session, error)
	// CreateSession starts a conversation of the user ctx acts for.
	CreateSession(ctx context.Context) (agent.Session, error)
	Session(ctx context.Context, id string) (agent.SessionDetail, error)
	SessionInfo(ctx context.Context, id string) (agent.Session, error)
	DeleteSession(ctx context.Context, id string) error
	Send(ctx context.Context, id, text string, page *agent.Context) (*agent.Turn, error)
	// Share adds a payload that read reads to a conversation, as a message
	// of role share.
	Share(ctx context.Context, id string, read func(ctx context.Context) (agent.PayloadShare, string, error)) (agent.ChatMessage, error)
}

// Changes is what the routes need of the change requests.
type Changes interface {
	Get(ctx context.Context, id string) (changereq.Change, error)
	List(ctx context.Context, status, integration string) ([]changereq.Change, error)
	Approve(ctx context.Context, id, hash string) (changereq.Change, error)
	Reject(ctx context.Context, id, reason string) (changereq.Change, error)
}

// The bounds of what a message of the user holds.
const (
	maxRouteRunes = 2000
	maxNameField  = 200
)

var integrationStates = []string{"stopped", "starting", "running", "degraded", "failed", "stopping"}

func (s *server) getAssistant(w http.ResponseWriter, r *http.Request) {
	s.ok(w, http.StatusOK, statusView(s.cfg.Assistant.Status(r.Context())))
}

func (s *server) listSessions(w http.ResponseWriter, r *http.Request) {
	kind := store.SessionUser
	if values, given := r.URL.Query()["kind"]; given {
		if len(values) != 1 || (values[0] != store.SessionUser && values[0] != store.SessionSentinel) {
			s.problem(w, http.StatusBadRequest, "kind must be user or sentinel")
			return
		}
		kind = values[0]
	}
	owner := ""
	if kind == store.SessionUser {
		var ok bool
		var all bool
		if owner, all, ok = s.whose(w, r, "the conversations"); !ok {
			return
		}
		if all {
			owner = agent.EveryOwner
		}
	}
	list, err := s.cfg.Assistant.SessionsOf(r.Context(), kind, owner)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := chatSessionList{Sessions: make([]chatSession, 0, len(list))}
	for _, sess := range list {
		out.Sessions = append(out.Sessions, sessionView(sess))
	}
	s.ok(w, http.StatusOK, out)
}

func (s *server) createSession(w http.ResponseWriter, r *http.Request) {
	sess, err := s.cfg.Assistant.CreateSession(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/chat/sessions/"+sess.ID)
	s.ok(w, http.StatusCreated, sessionView(sess))
}

func (s *server) getSession(w http.ResponseWriter, r *http.Request) {
	d, err := s.cfg.Assistant.Session(r.Context(), r.PathValue("sessionId"))
	if err == nil && !mayRead(caller(r), d.Session) {
		err = agent.ErrNotFound
	}
	if err != nil {
		s.sessionError(w, r, err)
		return
	}
	out := chatSessionDetail{chatSession: sessionView(d.Session), Messages: make([]chatMessage, 0, len(d.Messages))}
	for _, m := range d.Messages {
		out.Messages = append(out.Messages, messageView(m, caller(r).HasPayloads()))
	}
	s.ok(w, http.StatusOK, out)
}

func (s *server) deleteSession(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	sess, err := s.cfg.Assistant.SessionInfo(r.Context(), r.PathValue("sessionId"))
	switch {
	case err != nil:
		s.sessionError(w, r, err)
		return
	case sess.Kind == store.SessionSentinel && !id.Has(auth.Admin):
		auth.Forbidden(w, "only an admin deletes a run of the sentinel", "")
		return
	case sess.Kind != store.SessionSentinel && sess.Owner.ID != id.User.ID:
		if !id.Has(auth.Admin) {
			s.sessionError(w, r, agent.ErrNotFound)
			return
		}
		auth.Forbidden(w, "only its owner deletes a conversation", "")
		return
	}
	if err := s.cfg.Assistant.DeleteSession(r.Context(), r.PathValue("sessionId")); err != nil {
		s.sessionError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mayRead reports whether the caller may read a conversation: their own, a
// run of the sentinel, or for an admin anyone's.
func mayRead(id auth.Identity, sess agent.Session) bool {
	return sess.Kind == store.SessionSentinel || sess.Owner.ID == id.User.ID || id.Has(auth.Admin)
}

// mayWrite says whether the caller may write to a conversation: only its
// owner does. Another user's conversation is not there for anyone but an
// admin (found false); an admin, and anyone for a run of the sentinel, is
// refused with the rule.
func mayWrite(id auth.Identity, sess agent.Session) (found bool, refusal string) {
	switch {
	case sess.Kind == store.SessionSentinel:
		return true, "nobody writes to a run of the sentinel"
	case sess.Owner.ID == id.User.ID:
		return true, ""
	case id.Has(auth.Admin):
		return true, "only its owner writes to a conversation"
	}
	return false, ""
}

// sessionError answers for an error of the assistant.
func (s *server) sessionError(w http.ResponseWriter, r *http.Request, err error) {
	var unavailable *agent.UnavailableError
	switch {
	case errors.Is(err, agent.ErrNotFound):
		s.problem(w, http.StatusNotFound, "there is no conversation "+strconv.Quote(r.PathValue("sessionId")))
	case errors.Is(err, agent.ErrSentinelRun):
		auth.Forbidden(w, "a run of the sentinel is read-only: nobody writes to it", "")
	case errors.Is(err, agent.ErrBusy):
		s.problem(w, http.StatusConflict, "a turn of this conversation is still running; wait for its end")
	case errors.Is(err, agent.ErrBudget):
		s.problem(w, http.StatusTooManyRequests, "this conversation used its token budget; start a new one")
	case errors.As(err, &unavailable):
		s.problem(w, http.StatusServiceUnavailable, unavailable.Reason)
	case errors.Is(err, agent.ErrStopping):
		s.problem(w, http.StatusServiceUnavailable, "the Factory is shutting down")
	default:
		s.internal(w, r, err)
	}
}

// readContext checks the ChatContext of a message.
func readContext(raw json.RawMessage) (*agent.Context, string) {
	if raw == nil || string(raw) == "null" {
		return nil, ""
	}
	var c struct {
		Route       *string         `json:"route"`
		Integration *string         `json:"integration"`
		Flow        *string         `json:"flow"`
		Step        *string         `json:"step"`
		Filter      json.RawMessage `json:"filter"`
	}
	if _, detail := decodeExact(raw, "context", &c, "route", "integration", "flow", "step", "filter"); detail != "" {
		return nil, detail
	}
	out := &agent.Context{}
	for _, f := range []struct {
		name  string
		v     *string
		dst   *string
		limit int
	}{{"route", c.Route, &out.Route, maxRouteRunes}, {"flow", c.Flow, &out.Flow, maxNameField}, {"step", c.Step, &out.Step, maxNameField}} {
		if f.v == nil {
			continue
		}
		if utf8.RuneCountInString(*f.v) > f.limit {
			return nil, "context." + f.name + " is longer than " + strconv.Itoa(f.limit) + " characters"
		}
		*f.dst = *f.v
	}
	if c.Integration != nil {
		if !ValidID(*c.Integration) {
			return nil, "context.integration is not an integration id"
		}
		out.Integration = *c.Integration
	}
	if c.Filter != nil && string(c.Filter) != "null" {
		var f tileFilter
		if _, detail := decodeExact(c.Filter, "context.filter", &f, "query", "states"); detail != "" {
			return nil, detail
		}
		if utf8.RuneCountInString(f.Query) > maxNameField {
			return nil, "context.filter.query is longer than 200 characters"
		}
		for _, st := range f.States {
			if !slices.Contains(integrationStates, st) {
				return nil, "context.filter.states holds " + strconv.Quote(st) + ", which is not a state"
			}
		}
		out.Filter = &agent.TileFilter{Query: f.Query, States: f.States}
	}
	return out, ""
}

// sendMessage serves the turn of the assistant as a stream of events. The
// turn runs on the Factory: when the client goes, the stream ends and the
// turn goes on.
func (s *server) sendMessage(w http.ResponseWriter, r *http.Request) {
	sess, err := s.cfg.Assistant.SessionInfo(r.Context(), r.PathValue("sessionId"))
	if err != nil {
		s.sessionError(w, r, err)
		return
	}
	switch found, refusal := mayWrite(caller(r), sess); {
	case !found:
		s.sessionError(w, r, agent.ErrNotFound)
		return
	case refusal != "":
		auth.Forbidden(w, refusal, "")
		return
	}
	var req struct {
		Text    *string         `json:"text"`
		Context json.RawMessage `json:"context"`
	}
	if status, detail := decodeBody(w, r, &req, "text", "context"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Text == nil || *req.Text == "":
		s.problem(w, http.StatusBadRequest, "text is required")
		return
	case utf8.RuneCountInString(*req.Text) > agent.MaxTextRunes:
		s.problem(w, http.StatusBadRequest, "text is longer than 20000 characters")
		return
	}
	page, detail := readContext(req.Context)
	if detail != "" {
		s.problem(w, http.StatusBadRequest, detail)
		return
	}
	turn, err := s.cfg.Assistant.Send(r.Context(), r.PathValue("sessionId"), *req.Text, page)
	if err != nil {
		s.sessionError(w, r, err)
		return
	}

	control := http.NewResponseController(w)
	send := func(event string, data any) bool {
		frame, err := eventFrame(event, data)
		if err != nil {
			s.log.Error("chat event not encoded", "error", err)
			return false
		}
		if err := control.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout)); err != nil {
			s.log.Debug("chat stream: no write deadline", "error", err)
		}
		if _, err := w.Write(frame); err != nil {
			return false
		}
		return control.Flush() == nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	nextPing := time.Now().Add(s.cfg.PingInterval)
	for i := 0; ; {
		wait, cancel := context.WithDeadline(r.Context(), nextPing)
		ev, ok := turn.Next(wait, i)
		timedOut := wait.Err() != nil
		cancel()
		switch {
		case ok:
			i++
			if !send(ev.Kind, eventView(ev, caller(r).HasPayloads())) || ev.Kind == agent.EventTurnEnd {
				return
			}
		case r.Context().Err() != nil:
			return // the client went; the turn goes on
		case timedOut:
			nextPing = time.Now().Add(s.cfg.PingInterval)
			if !send("ping", chatEvent{At: utc(time.Now())}) {
				return
			}
		default:
			return // the turn ended
		}
	}
}
