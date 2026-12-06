// Package tracetest stands in for what a runtime serves of its message
// history, for tests of the packages that use the trace router: /history in
// both modes, /inspect/timeline, /inspect/states/{id} and /replay, as DIF's
// plan "messages over HTTP and a cursor on /history" defines them, behind
// the tokens of Tokens.
package tracetest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
)

// Tokens are the tokens every fake runtime takes, and a TokenSource that
// gives them.
var Tokens = orchestrator.Tokens{Inspect: strings.Repeat("I", 43), Replay: strings.Repeat("R", 43)}

// TokenSource gives Tokens for every integration.
type TokenSource struct{}

// RuntimeTokens implements orchestrator.TokenSource.
func (TokenSource) RuntimeTokens(context.Context, string) (orchestrator.Tokens, error) {
	return Tokens, nil
}

// Transition is a transition as DIF's history answers it.
type Transition struct {
	ID            string    `json:"id"`
	Parent        string    `json:"parent,omitempty"`
	Exec          string    `json:"exec"`
	MessageID     string    `json:"messageId,omitempty"`
	Flow          string    `json:"flow,omitempty"`
	Version       string    `json:"version,omitempty"`
	Step          string    `json:"step,omitempty"`
	Kind          string    `json:"kind,omitempty"`
	Scheme        string    `json:"scheme,omitempty"`
	Link          int       `json:"link"`
	Status        string    `json:"status"`
	Time          time.Time `json:"time"`
	DurationNanos int64     `json:"durationNanos"`
	Error         string    `json:"error,omitempty"`
}

// Execution is one execution of message msg in flow: received at in, step
// charge, and its end with status (completed, failed or handled; failed and
// handled fail at charge). exec is a state id of DIF's shape ending in
// ".0", such as "1.10.0"; the states are exec, StateOf(exec, 1) and
// StateOf(exec, 2).
func Execution(exec, msg, flow, status string, at time.Time) []Transition {
	start := Transition{ID: exec, Exec: exec, MessageID: msg, Flow: flow, Version: "1", Step: "in", Kind: "source", Scheme: "queue",
		Link: -1, Status: "received", Time: at}
	step := Transition{ID: StateOf(exec, 1), Parent: exec, Exec: exec, MessageID: msg, Flow: flow, Step: "charge", Kind: "action",
		Scheme: "setheader", Link: -1, Status: "completed", Time: at.Add(time.Millisecond), DurationNanos: 300_000}
	end := Transition{ID: StateOf(exec, 2), Parent: StateOf(exec, 1), Exec: exec, MessageID: msg, Flow: flow, Link: -1, Status: "exchange." + status,
		Time: at, DurationNanos: int64(5 * time.Millisecond)}
	if status != "completed" {
		step.Status, step.Error = "failed", "amount must not be 0"
		end.Step, end.Error = "charge", "amount must not be 0"
	}
	return []Transition{start, step, end}
}

// Runtime is a fake monitor listener with a message history. A cursor is
// "c<index>" of its log.
type Runtime struct {
	URL string

	mu       sync.Mutex
	log      []Transition
	states   map[string]json.RawMessage
	requests []string
	replay   func(req map[string]any) (int, any)
}

// New starts a fake runtime, stopped with the test.
func New(t testing.TB) *Runtime {
	t.Helper()
	r := &Runtime{states: map[string]json.RawMessage{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /history", r.history)
	mux.HandleFunc("GET /inspect/timeline", r.timeline)
	mux.HandleFunc("GET /inspect/states/{id}", r.state)
	mux.HandleFunc("POST /replay", r.replayRoute)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.requests = append(r.requests, req.Method+" "+req.URL.RequestURI())
		r.mu.Unlock()
		mux.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.URL = srv.URL
	return r
}

// Add appends transitions to the history.
func (r *Runtime) Add(ts ...Transition) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, ts...)
}

// SetState makes /inspect/states/{id} answer v, as JSON.
func (r *Runtime) SetState(id string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states[id] = raw
}

// OnReplay sets what POST /replay answers: a status and a JSON body, or a
// text body for a string.
func (r *Runtime) OnReplay(f func(req map[string]any) (int, any)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.replay = f
}

// Requests returns what the runtime was asked, as method and URI.
func (r *Runtime) Requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (r *Runtime) matches(t Transition, q map[string][]string) bool {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	switch {
	case get("status") != "" && !slices.Contains(strings.Split(get("status"), ","), t.Status):
	case get("flow") != "" && t.Flow != get("flow"):
	case get("step") != "" && t.Step != get("step"):
	case get("message") != "" && t.MessageID != get("message"):
	default:
		return true
	}
	return false
}

func (r *Runtime) history(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q := req.URL.Query()
	if !q.Has("after") {
		last, _ := strconv.Atoi(q.Get("last"))
		out := []Transition{}
		for _, t := range r.log {
			if r.matches(t, q) {
				out = append(out, t)
			}
		}
		if last > 0 && len(out) > last {
			out = out[len(out)-last:]
		}
		reply(w, http.StatusOK, out)
		return
	}
	from := 0
	switch after := q.Get("after"); {
	case after == "start":
	case after == "end":
		from = len(r.log)
	default:
		n, err := strconv.Atoi(strings.TrimPrefix(after, "c"))
		if err != nil || n > len(r.log) {
			reply(w, http.StatusBadRequest, map[string]string{"error": "unknown-cursor", "detail": "not a position of this history"})
			return
		}
		from = n
	}
	page := struct {
		Transitions []Transition `json:"transitions"`
		Next        string       `json:"next"`
		More        bool         `json:"more"`
	}{Transitions: []Transition{}}
	for _, t := range r.log[from:] {
		if r.matches(t, q) {
			page.Transitions = append(page.Transitions, t)
		}
	}
	page.Next = "c" + strconv.Itoa(len(r.log))
	reply(w, http.StatusOK, page)
}

func authorized(w http.ResponseWriter, req *http.Request, token string) bool {
	if req.Header.Get("Authorization") != "Bearer "+token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (r *Runtime) timeline(w http.ResponseWriter, req *http.Request) {
	if !authorized(w, req, Tokens.Inspect) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	q := req.URL.Query()
	execs := map[string]bool{}
	for _, t := range r.log {
		if t.Exec == q.Get("exec") || (q.Get("message") != "" && t.MessageID == q.Get("message")) {
			execs[t.Exec] = true
		}
	}
	out := struct {
		Transitions []Transition `json:"transitions"`
		Truncated   bool         `json:"truncated"`
	}{Transitions: []Transition{}}
	for _, t := range r.log {
		if execs[t.Exec] {
			out.Transitions = append(out.Transitions, t)
		}
	}
	reply(w, http.StatusOK, out)
}

func (r *Runtime) state(w http.ResponseWriter, req *http.Request) {
	if !authorized(w, req, Tokens.Inspect) {
		return
	}
	r.mu.Lock()
	raw, ok := r.states[req.PathValue("id")]
	r.mu.Unlock()
	if !ok {
		reply(w, http.StatusNotFound, map[string]string{"error": "not-found", "detail": "no such state"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func (r *Runtime) replayRoute(w http.ResponseWriter, req *http.Request) {
	if !authorized(w, req, Tokens.Replay) {
		return
	}
	var body map[string]any
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, "the request is not a replay request in JSON", http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	f := r.replay
	r.mu.Unlock()
	if f == nil {
		http.Error(w, "no replay here", http.StatusInternalServerError)
		return
	}
	status, out := f(body)
	if s, ok := out.(string); ok {
		http.Error(w, s, status)
		return
	}
	reply(w, status, out)
}

// FailedState is the message at the failed step of an execution of
// Execution, with a masked credential, and its input at the parent state:
// what /inspect/states/{exec}-s?parent=true answers.
func FailedState(exec, msg, flow string, at time.Time) map[string]any {
	ts := Execution(exec, msg, flow, "failed", at)
	return map[string]any{
		"state": ts[1].ID, "transition": ts[1],
		"message": map[string]any{
			"headers": map[string]any{"Authorization": "***", "orderId": "order-3", "amount": 0}, "body": `{"id":3,"amount":0}`,
			"bodyType": "string", "masked": []string{"Authorization"}, "incomplete": []string{}, "truncated": []any{},
		},
		"parent": map[string]any{
			"state": ts[0].ID, "transition": ts[0],
			"message": map[string]any{"headers": map[string]any{"orderId": "order-3"}, "body": `{"id":3}`, "bodyType": "string",
				"masked": []string{}, "incomplete": []string{}, "truncated": []any{}},
		},
	}
}

// StateOf is the state n of the execution exec: "1.10.0" begins it, and its
// states are "1.10.1", "1.10.2"..., in the shape of DIF's state ids.
func StateOf(exec string, n int) string {
	return strings.TrimSuffix(exec, ".0") + "." + strconv.Itoa(n)
}
