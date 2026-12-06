package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/trace"
)

// Traces is what the routes of trace mode need of the trace router.
type Traces interface {
	List(ctx context.Context, integration string, f trace.Filter) (trace.List, error)
	Get(ctx context.Context, integration, traceID string, related bool) (trace.Trace, error)
	State(ctx context.Context, integration, traceID, stateID string, parent bool, purpose string) (trace.State, error)
	Replay(ctx context.Context, integration, traceID string, r trace.ReplayRequest) (trace.ReplayReport, error)
	Subscribe(integration string, f trace.Filter) (*trace.Subscription, error)
	Sandbox(ctx context.Context, integration string, r trace.SandboxRequest) (trace.SandboxRun, error)
}

// replayWriteMargin is what the answer of a replay may take beyond its
// timeoutMs: the runtime's own answer (DIF waits up to timeoutMs, then
// answers pending) and the search of the new trace.
const replayWriteMargin = 2 * time.Minute

// TracingFleet is the fleet that sets trace profiles.
type TracingFleet interface {
	SetTracing(ctx context.Context, id, profile string) (fleet.Tracing, error)
}

// traceRoutes registers the routes of trace mode. Without a trace router
// they answer 503 after their role check, so that every route of the
// contract is there.
func (s *server) traceRoutes(api *http.ServeMux) {
	viewer := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireFunc(auth.Viewer, h) }
	operator := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireFunc(auth.Operator, h) }
	// The operations with x-aif-payloads: true.
	payloadViewer := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequirePayloadsFunc(auth.Viewer, h) }

	api.Handle("/api/integrations/{id}/tracing", s.methods(map[string]http.HandlerFunc{http.MethodPut: operator(s.setTracing)}))
	api.Handle("/api/integrations/{id}/traces", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.withTraces(s.listTraces))}))
	api.Handle("/api/integrations/{id}/traces/{traceId}", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.withTraces(s.getTrace))}))
	api.Handle("/api/integrations/{id}/traces/{traceId}/states/{stateId}", s.methods(map[string]http.HandlerFunc{
		http.MethodGet: payloadViewer(s.withTraces(s.getTraceState)),
	}))
	api.Handle("/api/integrations/{id}/traces/{traceId}/replay", s.methods(map[string]http.HandlerFunc{
		http.MethodPost: operator(s.withTraces(s.slow(s.replayTrace))),
	}))
	api.Handle("/api/integrations/{id}/trace-events", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.withTraces(s.streamTraceEvents))}))
	api.Handle("/api/integrations/{id}/sandbox-runs", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.withTraces(s.slow(s.runInSandbox)))}))
}

// withTraces answers 503 when the Factory runs without a trace router.
func (s *server) withTraces(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Traces == nil {
			s.problem(w, http.StatusServiceUnavailable, "the Factory runs without trace mode")
			return
		}
		h(w, r)
	}
}

// traceError answers for an error of trace mode: its status and code, a
// 404 for an integration that does not exist, and the Design mode's answers
// for a sandbox run.
func (s *server) traceError(w http.ResponseWriter, r *http.Request, err error) {
	var te *trace.Error
	switch {
	case errors.As(err, &te):
		p := problem{Title: http.StatusText(te.Status), Status: te.Status, Detail: te.Detail, Code: te.Code, Field: te.Field}
		if te.Code == trace.CodeNotHermetic {
			p.Title = "The flow reaches outside its process"
			p.Capabilities = capabilityViews(te.Capabilities)
		}
		s.writeJSON(w, te.Status, "application/problem+json", p)
	case errors.Is(err, trace.ErrNoDesign):
		s.problemWith(w, http.StatusServiceUnavailable, "", err.Error(), codeWorkbenchUnavailable, nil)
	case errors.Is(err, fleet.ErrNotFound):
		s.problem(w, http.StatusNotFound, "there is no integration "+strconv.Quote(r.PathValue("id")))
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		// The client went: nobody reads the answer.
	default:
		s.designError(w, r, err)
	}
}

func (s *server) setTracing(w http.ResponseWriter, r *http.Request) {
	tf, ok := s.cfg.Fleet.(TracingFleet)
	if !ok {
		s.problem(w, http.StatusServiceUnavailable, "the Factory runs without trace mode")
		return
	}
	var req struct {
		Profile *string `json:"profile"`
	}
	if status, detail := decodeBody(w, r, &req, "profile"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	if req.Profile == nil || !store.ValidTraceProfile(*req.Profile) {
		s.problemAbout(w, http.StatusBadRequest, "", "profile must be off, marked or all", "profile", "")
		return
	}
	t, err := tf.SetTracing(r.Context(), r.PathValue("id"), *req.Profile)
	if err != nil {
		s.fleetError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, tracingView(t))
}

// traceFilter reads the filters of a list or a stream from the query.
// list says whether message, since and limit are taken.
func traceFilter(q url.Values, list bool) (trace.Filter, *trace.Error) {
	bad := func(field, detail string) (trace.Filter, *trace.Error) {
		return trace.Filter{}, &trace.Error{Status: http.StatusBadRequest, Field: field, Detail: detail}
	}
	f := trace.Filter{Flow: q.Get("flow"), Step: q.Get("step"), Status: q.Get("status")}
	switch {
	case utf8.RuneCountInString(f.Flow) > 200:
		return bad("flow", "flow is longer than 200 characters")
	case utf8.RuneCountInString(f.Step) > 200:
		return bad("step", "step is longer than 200 characters")
	case f.Status != "" && !validTraceStatus(f.Status):
		return bad("status", "status must be completed, handled, failed, rolled_back or rollback_failed")
	}
	if !list {
		return f, nil
	}
	f.Message = q.Get("message")
	if utf8.RuneCountInString(f.Message) > 200 {
		return bad("message", "message is longer than 200 characters")
	}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return bad("since", "since must be an RFC 3339 time")
		}
		f.Since = t
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > trace.MaxLimit {
			return bad("limit", "limit must be a number from 1 to 200")
		}
		f.Limit = n
	}
	return f, nil
}

func validTraceStatus(s string) bool {
	switch s {
	case "completed", "handled", "failed", "rolled_back", "rollback_failed":
		return true
	}
	return false
}

// boolQuery reads a boolean query parameter: absent is false.
func boolQuery(q url.Values, name string) (bool, *trace.Error) {
	switch q.Get(name) {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	}
	return false, &trace.Error{Status: http.StatusBadRequest, Field: name, Detail: name + " must be true or false"}
}

func (s *server) listTraces(w http.ResponseWriter, r *http.Request) {
	f, bad := traceFilter(r.URL.Query(), true)
	if bad != nil {
		s.traceError(w, r, bad)
		return
	}
	list, err := s.cfg.Traces.List(r.Context(), r.PathValue("id"), f)
	if err != nil {
		s.traceError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, list)
}

func (s *server) getTrace(w http.ResponseWriter, r *http.Request) {
	related, bad := boolQuery(r.URL.Query(), "related")
	if bad != nil {
		s.traceError(w, r, bad)
		return
	}
	t, err := s.cfg.Traces.Get(r.Context(), r.PathValue("id"), r.PathValue("traceId"), related)
	if err != nil {
		s.traceError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, t)
}

func (s *server) getTraceState(w http.ResponseWriter, r *http.Request) {
	parent, bad := boolQuery(r.URL.Query(), "parent")
	if bad != nil {
		s.traceError(w, r, bad)
		return
	}
	st, err := s.cfg.Traces.State(r.Context(), r.PathValue("id"), r.PathValue("traceId"), r.PathValue("stateId"), parent, trace.PurposeRead)
	if err != nil {
		s.traceError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, st)
}

func (s *server) replayTrace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		State      *string           `json:"state"`
		From       string            `json:"from"`
		After      bool              `json:"after"`
		Set        map[string]string `json:"set"`
		Unset      []string          `json:"unset"`
		Body       *string           `json:"body"`
		DryRun     *bool             `json:"dryRun"`
		DryRunHash string            `json:"dryRunHash"`
		TimeoutMs  int               `json:"timeoutMs"`
	}
	if status, detail := decodeBody(w, r, &req, "state", "from", "after", "set", "unset", "body", "dryRun", "dryRunHash", "timeoutMs"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.State == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "state is required", "state", "")
		return
	case req.DryRun == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "dryRun is required", "dryRun", "")
		return
	}
	rr := trace.ReplayRequest{State: *req.State, From: req.From, After: req.After, Set: req.Set, Unset: req.Unset, Body: req.Body,
		DryRun: *req.DryRun, DryRunHash: req.DryRunHash, TimeoutMs: req.TimeoutMs}
	// Corrections are made by someone who read the message.
	if rr.Corrects() && !caller(r).HasPayloads() {
		auth.ForbidPayloads(w)
		return
	}
	// The answer waits for the outcome, up to timeoutMs: its write deadline
	// covers that, with room for the runtime's answer and the Factory's.
	timeout := time.Duration(rr.TimeoutMs) * time.Millisecond
	if rr.TimeoutMs == 0 {
		timeout = trace.DefaultReplayMs * time.Millisecond
	}
	if deadline := timeout + replayWriteMargin; deadline > s.cfg.SlowWriteTimeout {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(deadline)); err != nil {
			s.log.Debug("no write deadline", "error", err)
		}
	}
	report, err := s.cfg.Traces.Replay(r.Context(), r.PathValue("id"), r.PathValue("traceId"), rr)
	if err != nil {
		s.traceError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, report)
}

func (s *server) runInSandbox(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version *int              `json:"version"`
		Flow    *string           `json:"flow"`
		Headers map[string]string `json:"headers"`
		Body    *string           `json:"body"`
	}
	if status, detail := decodeBody(w, r, &req, "version", "flow", "headers", "body"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	if req.Flow == nil {
		s.problemAbout(w, http.StatusBadRequest, "", "flow is required", "flow", "")
		return
	}
	sr := trace.SandboxRequest{Flow: *req.Flow, Headers: req.Headers, Body: req.Body}
	if req.Version != nil {
		if *req.Version < 1 {
			s.problemAbout(w, http.StatusBadRequest, "", "version must be a version number, from 1", "version", "")
			return
		}
		sr.Version = *req.Version
	}
	run, err := s.cfg.Traces.Sandbox(r.Context(), r.PathValue("id"), sr)
	if err != nil {
		s.traceError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, run)
}

// streamTraceEvents serves /trace-events: the executions of an integration
// as they end, gaps, and a ping every PingInterval, until the client goes,
// its session or token ends, or the Factory stops.
func (s *server) streamTraceEvents(w http.ResponseWriter, r *http.Request) {
	f, bad := traceFilter(r.URL.Query(), false)
	if bad != nil {
		s.traceError(w, r, bad)
		return
	}
	sub, err := s.cfg.Traces.Subscribe(r.PathValue("id"), f)
	if err != nil {
		s.traceError(w, r, err)
		return
	}
	defer sub.Close()
	ended, stopWatching := s.cfg.Auth.Watch(caller(r))
	defer stopWatching()

	control := http.NewResponseController(w)
	send := func(event string, data any) bool {
		frame, err := eventFrame(event, data)
		if err != nil {
			s.log.Error("trace event not encoded", "error", err)
			return false
		}
		if err := control.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout)); err != nil {
			s.log.Debug("trace stream: no write deadline", "error", err)
		}
		if _, err := w.Write(frame); err != nil {
			return false
		}
		return control.Flush() == nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := control.Flush(); err != nil {
		return
	}
	ticker := time.NewTicker(s.cfg.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ended:
			return
		case ev, open := <-sub.Events():
			if !open {
				return
			}
			var ok bool
			switch ev.Kind {
			case trace.EventAppended:
				ok = send(ev.Kind, ev.Summary)
			case trace.EventGap:
				ok = send(ev.Kind, ev.Gap)
			default:
				ok = true
			}
			if !ok {
				return
			}
		case <-ticker.C:
			if !send("ping", ping{At: utc(s.cfg.Hub.cfg.Now())}) {
				return
			}
		}
	}
}

// The texts that name what a share holds.
const (
	shareInput  = "input"
	shareOutput = "output"
)

// sharePayload shares the message at a state of a trace with the
// assistant, in a conversation of the caller's own: owner only, as writing
// to a conversation is, with access to payloads, not while a turn runs.
func (s *server) sharePayload(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Traces == nil {
		s.problem(w, http.StatusServiceUnavailable, "the Factory runs without trace mode")
		return
	}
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
		Integration *string `json:"integration"`
		TraceID     *string `json:"traceId"`
		State       *string `json:"state"`
		Side        *string `json:"side"`
	}
	if status, detail := decodeBody(w, r, &req, "integration", "traceId", "state", "side"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Integration == nil || !ValidID(*req.Integration):
		s.problemAbout(w, http.StatusBadRequest, "", "integration must be the id of an integration", "integration", "")
		return
	case req.TraceID == nil || *req.TraceID == "" || len(*req.TraceID) > trace.MaxIDLength:
		s.problemAbout(w, http.StatusBadRequest, "", "traceId must be a trace's id", "traceId", "")
		return
	case req.State == nil || !trace.ValidState(*req.State):
		s.problemAbout(w, http.StatusBadRequest, "", "state must be a state id of the trace", "state", "")
		return
	case req.Side != nil && *req.Side != "state" && *req.Side != "parent":
		s.problemAbout(w, http.StatusBadRequest, "", "side must be state or parent", "side", "")
		return
	}
	parent := req.Side != nil && *req.Side == "parent"
	msg, err := s.cfg.Assistant.Share(r.Context(), r.PathValue("sessionId"), func(ctx context.Context) (agent.PayloadShare, string, error) {
		st, err := s.cfg.Traces.State(ctx, *req.Integration, *req.TraceID, *req.State, parent, trace.PurposeShare)
		if err != nil {
			return agent.PayloadShare{}, "", err
		}
		msg := st.Message
		share := agent.PayloadShare{Integration: *req.Integration, TraceID: *req.TraceID, State: st.State, Side: agent.SideState,
			Flow: st.Transition.Flow, Step: st.Transition.Step, Message: &msg}
		what := shareOutput
		if parent {
			what = shareInput
			switch {
			case st.Parent == nil:
				return agent.PayloadShare{}, "", &trace.Error{Status: http.StatusNotFound, Detail: "the state has no parent: its message came over a wire"}
			case st.Parent.Message == nil:
				return agent.PayloadShare{}, "", &trace.Error{Status: http.StatusGone, Code: trace.CodeExpired, Detail: "the parent state cannot be read: " + st.Parent.Error}
			}
			share.State, share.Side, share.Message = st.Parent.State, agent.SideParent, st.Parent.Message
		}
		target := strings.Join(nonEmpty(*req.Integration, st.Transition.Flow, st.Transition.Step), "/")
		return share, "Shared the " + what + " of " + target, nil
	})
	if err != nil {
		var te *trace.Error
		if errors.As(err, &te) {
			s.traceError(w, r, err)
			return
		}
		s.sessionError(w, r, err)
		return
	}
	s.ok(w, http.StatusCreated, messageView(msg, caller(r).HasPayloads()))
}

// nonEmpty returns the parts that are not empty.
func nonEmpty(parts ...string) []string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
