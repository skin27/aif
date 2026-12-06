package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// clock is a settable clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeOrchestrator records what it is asked and delivers the events a test
// sends.
type fakeOrchestrator struct {
	events chan orchestrator.Event

	mu      sync.Mutex
	applied []orchestrator.Spec
	err     error
	closed  bool
}

func newFakeOrchestrator() *fakeOrchestrator {
	return &fakeOrchestrator{events: make(chan orchestrator.Event, 16)}
}

func (o *fakeOrchestrator) Apply(ctx context.Context, spec orchestrator.Spec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return o.err
	}
	o.applied = append(o.applied, spec)
	return nil
}

func (o *fakeOrchestrator) Events() <-chan orchestrator.Event { return o.events }

func (o *fakeOrchestrator) Close(context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.closed {
		o.closed = true
		close(o.events)
	}
	return nil
}

func (o *fakeOrchestrator) specs() []orchestrator.Spec {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]orchestrator.Spec(nil), o.applied...)
}

// sink records every published summary.
type sink struct {
	mu        sync.Mutex
	published []Summary
}

func (s *sink) Publish(sum Summary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published = append(s.published, sum)
}

func (s *sink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.published)
}

// countingStore counts the writes of a store.
type countingStore struct {
	store.Store
	mu       sync.Mutex
	applies  int
	failNext bool
}

func (s *countingStore) Apply(ctx context.Context, b store.Batch) error {
	s.mu.Lock()
	s.applies++
	fail := s.failNext
	s.failNext = false
	s.mu.Unlock()
	if fail {
		return errors.New("disk full")
	}
	return s.Store.Apply(ctx, b)
}

// failWrite makes the next write fail.
func (s *countingStore) failWrite() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failNext = true
}

func (s *countingStore) writes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applies
}

// fakeRuntime is a monitor port on httptest that answers the recorded
// fixture with counts a test sets, or does not answer at all.
type fakeRuntime struct {
	srv *httptest.Server

	mu        sync.Mutex
	silent    bool
	ready     bool
	completed int64
	failed    int64
	inFlight  int64
	source    string
	base      map[string]any
}

func newFakeRuntime(t *testing.T) *fakeRuntime {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "api", "fixtures", "dif-status-timer.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeRuntime{ready: true, completed: 1, source: "ready"}
	if err := json.Unmarshal(raw, &r.base); err != nil {
		t.Fatal(err)
	}
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRuntime) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	silent := r.silent
	status := map[string]any{}
	for k, v := range r.base {
		status[k] = v
	}
	flow := map[string]any{}
	for k, v := range r.base["flows"].([]any)[0].(map[string]any) {
		flow[k] = v
	}
	flow["Completed"], flow["Failed"], flow["InFlight"], flow["Source"] = r.completed, r.failed, r.inFlight, r.source
	status["flows"] = []any{flow}
	status["ready"] = r.ready
	r.mu.Unlock()
	if silent {
		<-req.Context().Done() // a runtime that hangs
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(status)
}

func (r *fakeRuntime) set(f func(r *fakeRuntime)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(r)
}

// rig is a fleet under test on a real store in a temp directory.
type rig struct {
	t     *testing.T
	dir   string
	db    *countingStore
	orch  *fakeOrchestrator
	sink  *sink
	clock *clock
	f     *Fleet
	// status replaces the HTTP client when set.
	status StatusClient
	// orchestrator replaces the fake orchestrator when set; configure
	// changes the configuration of the fleet.
	orchestrator orchestrator.Orchestrator
	configure    func(*Config)
	logs         logBuffer
}

// logBuffer collects what the fleet logs.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), clock: newClock()}
	r.open()
	return r
}

// open opens the store and a new fleet on it, and loads it.
func (r *rig) open() {
	r.t.Helper()
	db, err := store.OpenSQLite(context.Background(), filepath.Join(r.dir, "aif.db"))
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = db.Close() }) // closing twice is harmless
	var client StatusClient = r.status
	if client == nil {
		c := runtime.NewClient(time.Second)
		r.t.Cleanup(c.Close)
		client = c
	}
	r.db = &countingStore{Store: db}
	r.orch = newFakeOrchestrator()
	r.sink = &sink{}
	cfg := Config{
		Store:        r.db,
		Orchestrator: r.orch,
		Client:       client,
		Sink:         r.sink,
		Logger:       slog.New(slog.NewTextHandler(&r.logs, nil)),
		Now:          r.clock.Now,
		PollInterval: time.Second,
		PollTimeout:  300 * time.Millisecond,
	}
	if r.orchestrator != nil {
		cfg.Orchestrator = r.orchestrator
	}
	if r.configure != nil {
		r.configure(&cfg)
	}
	f, err := New(cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := f.Load(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	r.f = f
}

// reopen flushes, closes the store and opens everything again, as a
// restart of the Factory does.
func (r *rig) reopen() {
	r.t.Helper()
	if err := r.f.flush(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	if err := r.db.Close(); err != nil {
		r.t.Fatal(err)
	}
	r.open()
}

func (r *rig) create(id string, desired store.DesiredState) {
	r.t.Helper()
	if _, err := r.f.Create(context.Background(), NewIntegration{ID: id, Name: id, Version: store.NewVersion{Source: `{"dil":{}}`}, Desired: desired}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) event(id string, instances ...orchestrator.Instance) {
	r.f.applyEvent(orchestrator.Event{IntegrationID: id, Instances: instances})
}

func (r *rig) poll() {
	r.f.pollOnce(context.Background())
}

func (r *rig) summary(id string) Summary {
	r.t.Helper()
	d, err := r.f.Get(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return d.Summary
}

func (r *rig) detail(id string) Detail {
	r.t.Helper()
	d, err := r.f.Get(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

func running(id, url string, started time.Time, restarts int) orchestrator.Instance {
	return orchestrator.Instance{
		ID: id + "-0", IntegrationID: id, Version: 1, Phase: orchestrator.PhaseRunning,
		StartedAt: started, Restarts: restarts, MonitorURL: url,
	}
}

func exited(id string, started time.Time, restarts int, reason string) orchestrator.Instance {
	return orchestrator.Instance{
		ID: id + "-0", IntegrationID: id, Version: 1, Phase: orchestrator.PhaseExited,
		StartedAt: started, Restarts: restarts, Reason: reason,
	}
}
