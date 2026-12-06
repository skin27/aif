package trace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// The tokens of the fake runtimes.
var testTokens = orchestrator.Tokens{Inspect: strings.Repeat("i", 43), Replay: strings.Repeat("r", 43)}

// fakeRuntime is a runtime's monitor listener as DIF's plan defines it, on
// httptest: its history is a log of transitions; a cursor is "c<index>".
type fakeRuntime struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	log      []difTransition
	oldest   int // the index of the oldest retained transition
	states   map[string]difState
	requests []string // method and path, with the query
	// What it does wrong.
	noHistory bool
	delay     time.Duration
	busy      int // answers 503 busy this many times more
	foreign   bool
	replay    func(req difReplayRequest) (int, any)
	replays   []difReplayRequest
}

func newFakeRuntime(t *testing.T) *fakeRuntime {
	t.Helper()
	f := &fakeRuntime{t: t, states: map[string]difState{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /history", f.history)
	mux.HandleFunc("GET /inspect/timeline", f.timeline)
	mux.HandleFunc("GET /inspect/states/{id}", f.state)
	mux.HandleFunc("POST /replay", f.replayRoute)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
		delay := f.delay
		busy := f.busy > 0 && strings.HasPrefix(r.URL.Path, "/inspect/")
		if busy {
			f.busy--
		}
		f.mu.Unlock()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		if busy {
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "busy", "detail": "more than 4 inspect requests at once"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// set changes the fake under its lock.
func (f *fakeRuntime) set(change func(f *fakeRuntime)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// sent returns the replay requests the fake took.
func (f *fakeRuntime) sent() []difReplayRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.replays)
}

// add appends transitions to the history.
func (f *fakeRuntime) add(ts ...difTransition) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, ts...)
}

// drop drops the history before index n.
func (f *fakeRuntime) drop(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.oldest = n
}

func (f *fakeRuntime) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeRuntime) matches(t difTransition, q map[string][]string) bool {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	if s := get("status"); s != "" && !slices.Contains(strings.Split(s, ","), t.Status) {
		return false
	}
	if s := get("flow"); s != "" && t.Flow != s {
		return false
	}
	if s := get("step"); s != "" && t.Step != s {
		return false
	}
	if s := get("message"); s != "" && t.MessageID != s {
		return false
	}
	if s := get("since"); s != "" {
		since, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			f.t.Errorf("since %q: %v", s, err)
		}
		if t.Time.Before(since) {
			return false
		}
	}
	return true
}

func (f *fakeRuntime) history(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	if f.noHistory {
		if q.Has("after") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no-history", "detail": "the service keeps no message history"})
			return
		}
		http.Error(w, "the service keeps no message history (channels.history)", http.StatusNotFound)
		return
	}
	if !q.Has("after") {
		last, _ := strconv.Atoi(q.Get("last"))
		var out []difTransition
		for _, t := range f.log[f.oldest:] {
			if f.matches(t, q) {
				out = append(out, t)
			}
		}
		if last > 0 && len(out) > last {
			out = out[len(out)-last:]
		}
		writeJSON(w, http.StatusOK, append([]difTransition{}, out...))
		return
	}
	var from int
	switch after := q.Get("after"); {
	case after == "start":
		from = f.oldest
	case after == "end":
		from = len(f.log)
	case f.foreign || !strings.HasPrefix(after, "c"):
		// foreign is a history that was replaced under the same name: it
		// knows no cursor of before, once.
		f.foreign = false
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown-cursor", "detail": "not a position of this history"})
		return
	default:
		n, err := strconv.Atoi(after[1:])
		if err != nil || n > len(f.log) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown-cursor", "detail": "not a position of this history"})
			return
		}
		from = n
	}
	if from < f.oldest {
		writeJSON(w, http.StatusGone, map[string]string{"error": "expired", "detail": "older than the history", "oldest": "c" + strconv.Itoa(f.oldest)})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	page := difPage{Transitions: []difTransition{}}
	i := from
	for ; i < len(f.log); i++ {
		if limit > 0 && len(page.Transitions) == limit {
			page.More = true
			break
		}
		if f.matches(f.log[i], q) {
			page.Transitions = append(page.Transitions, f.log[i])
		}
	}
	page.Next = "c" + strconv.Itoa(i)
	writeJSON(w, http.StatusOK, page)
}

// authorized checks the inspect or replay token.
func authorized(w http.ResponseWriter, r *http.Request, token string) bool {
	if r.Header.Get("Authorization") != "Bearer "+token {
		w.Header().Set("WWW-Authenticate", `Bearer realm="dif inspect"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (f *fakeRuntime) timeline(w http.ResponseWriter, r *http.Request) {
	if !authorized(w, r, testTokens.Inspect) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	var execs map[string]bool
	if exec := q.Get("exec"); exec != "" {
		execs = map[string]bool{exec: true}
	} else {
		execs = map[string]bool{}
		for _, t := range f.log[f.oldest:] {
			if t.MessageID == q.Get("message") {
				execs[t.Exec] = true
			}
		}
	}
	out := difTimeline{Transitions: []difTransition{}}
	for _, t := range f.log[f.oldest:] {
		if !execs[t.Exec] {
			continue
		}
		if limit > 0 && len(out.Transitions) == limit {
			out.Truncated = true
			break
		}
		out.Transitions = append(out.Transitions, t)
	}
	writeJSON(w, http.StatusOK, out)
}

func (f *fakeRuntime) state(w http.ResponseWriter, r *http.Request) {
	if !authorized(w, r, testTokens.Inspect) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.states[r.PathValue("id")]
	switch {
	case !ok:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not-found", "detail": "no such state"})
	case st.State == "expired":
		writeJSON(w, http.StatusGone, map[string]string{"error": "expired", "detail": "the state was dropped"})
	default:
		if r.URL.Query().Get("parent") != "true" {
			st.Parent = nil
		}
		writeJSON(w, http.StatusOK, st)
	}
}

func (f *fakeRuntime) replayRoute(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testTokens.Replay {
		http.Error(w, "a replay needs the replay token", http.StatusUnauthorized)
		return
	}
	var req difReplayRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the request is not a replay request in JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.replays = append(f.replays, req)
	fn := f.replay
	f.mu.Unlock()
	if fn == nil {
		http.Error(w, "no replay", http.StatusInternalServerError)
		return
	}
	status, body := fn(req)
	if s, ok := body.(string); ok {
		http.Error(w, s, status)
		return
	}
	writeJSON(w, status, body)
}

// fakeFleet is the fleet with the monitors a test sets.
type fakeFleet struct {
	mu       sync.Mutex
	monitors map[string][]fleet.Monitor
	profiles map[string]string
}

func newFakeFleet() *fakeFleet {
	return &fakeFleet{monitors: map[string][]fleet.Monitor{}, profiles: map[string]string{}}
}

func (f *fakeFleet) set(id string, monitors ...fleet.Monitor) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.monitors[id] = monitors
}

func (f *fakeFleet) Get(id string) (fleet.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.monitors[id]; !ok {
		return fleet.Detail{}, fmt.Errorf("integration %q: %w", id, fleet.ErrNotFound)
	}
	return fleet.Detail{Summary: fleet.Summary{ID: id}}, nil
}

func (f *fakeFleet) Monitors(id string) ([]fleet.Monitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.monitors[id]
	if !ok {
		return nil, fmt.Errorf("integration %q: %w", id, fleet.ErrNotFound)
	}
	return slices.Clone(m), nil
}

func (f *fakeFleet) TraceProfile(id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p, ok := f.profiles[id]; ok {
		return p, nil
	}
	return store.TraceAll, nil
}

type fixedTokens struct{}

func (fixedTokens) RuntimeTokens(context.Context, string) (orchestrator.Tokens, error) {
	return testTokens, nil
}

// auditLog records the audit lines.
type auditLog struct {
	mu      sync.Mutex
	entries []store.AuditEntry
}

func (a *auditLog) Audit(_ context.Context, e store.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}

func (a *auditLog) list() []store.AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.entries)
}

// clock is a time a test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// syncBuffer is a log the router writes to while a test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// env is a router on fakes.
type env struct {
	svc   *Service
	fleet *fakeFleet
	audit *auditLog
	clock *clock
	log   *syncBuffer
}

func newEnv(t *testing.T, cfg Config) *env {
	t.Helper()
	e := &env{fleet: newFakeFleet(), audit: &auditLog{}, clock: &clock{t: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}, log: &syncBuffer{}}
	cfg.Fleet, cfg.Tokens, cfg.Audit, cfg.Now = e.fleet, fixedTokens{}, e.audit, e.clock.Now
	cfg.Logger = slog.New(slog.NewTextHandler(e.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if cfg.FollowInterval == 0 {
		cfg.FollowInterval = 20 * time.Millisecond
	}
	if cfg.BusyWait == 0 {
		cfg.BusyWait = 5 * time.Millisecond
	}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	e.svc = svc
	return e
}

// t0 is when the test's history starts.
var t0 = time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

// execution makes the transitions of one execution of message msg in flow
// flow on an instance: received at in, a step that completes, and the end
// with status (completed, failed or handled; failed and handled fail at
// step charge with an error).
func execution(exec, msg, flow, status string, at time.Time) []difTransition {
	start := difTransition{ID: exec, Exec: exec, MessageID: msg, Flow: flow, Version: "1", Step: "in", Kind: "source", Scheme: "queue",
		Link: -1, Status: "received", Time: at}
	step := difTransition{ID: stateOf(exec, 1), Parent: exec, Exec: exec, MessageID: msg, Flow: flow, Step: "charge", Kind: "action",
		Scheme: "setheader", Link: -1, Status: "completed", Time: at.Add(time.Millisecond), DurationNanos: 300_000}
	end := difTransition{ID: stateOf(exec, 2), Parent: stateOf(exec, 1), Exec: exec, MessageID: msg, Flow: flow, Link: -1, Status: "exchange." + status,
		Time: at, DurationNanos: int64(5 * time.Millisecond)}
	if status != "completed" {
		step.Status, step.Error = "failed", "validation failed: amount is 0"
		end.Step, end.Error = "charge", "validation failed: amount is 0"
	}
	return []difTransition{start, step, end}
}

// stateOf is the state n of the execution exec ("1.10.0" begins it; its
// states are "1.10.1", "1.10.2"...), in the shape of DIF's state ids.
func stateOf(exec string, n int) string {
	return strings.TrimSuffix(exec, ".0") + "." + strconv.Itoa(n)
}
