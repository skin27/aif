package sentinel

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/agent/agenttest"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// lookFleet is the fleet with states and backlogs a test sets.
type lookFleet struct {
	*fleet.Fleet

	mu      sync.Mutex
	states  map[string]fleet.Summary // State, Reason and Scaling.Autoscale, by id
	backlog map[string][]float64
}

func (f *lookFleet) set(id string, state fleet.State, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[id] = fleet.Summary{State: state, Reason: reason}
}

func (f *lookFleet) List() []fleet.Summary {
	list := f.Fleet.List()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range list {
		if o, ok := f.states[s.ID]; ok {
			list[i].State, list[i].Reason = o.State, o.Reason
			if o.Scaling.Autoscale.Enabled {
				list[i].Scaling.Autoscale = o.Scaling.Autoscale
			}
		}
	}
	return list
}

func (f *lookFleet) Backlog(id string, minutes int) ([]float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.backlog[id]; ok {
		return b, nil
	}
	return f.Fleet.Backlog(id, minutes)
}

// published records what the sentinel published.
type published struct {
	mu   sync.Mutex
	list []Status
}

func (p *published) PublishSentinel(s Status) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = append(p.list, s)
}

func (p *published) all() []Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.list)
}

type clock struct {
	mu  sync.Mutex
	now time.Time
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

// env is the sentinel on the Factory's services, with a scripted model.
type env struct {
	t       *testing.T
	r       *agentrig.Rig
	fleet   *lookFleet
	pub     *published
	clock   *clock
	s       *Sentinel
	expired []string
}

func newEnv(t *testing.T, opts agentrig.Options) *env {
	t.Helper()
	r := agentrig.New(t, opts)
	r.SeedOrders(true)
	e := &env{t: t, r: r, pub: &published{}, clock: &clock{now: time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)},
		fleet: &lookFleet{Fleet: r.Fleet, states: map[string]fleet.Summary{}, backlog: map[string][]float64{}}}
	e.open()
	return e
}

func (e *env) open() {
	e.t.Helper()
	s, err := New(context.Background(), Config{
		Store: e.r.DB, Fleet: e.fleet, Assistant: e.r.Agent, Publisher: e.pub, Now: e.clock.Now,
		Expired: func(ids []string) { e.expired = append(e.expired, ids...) },
		Logger:  slog.New(slog.DiscardHandler),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			e.t.Error(err)
		}
	})
	e.s = s
}

// runNow runs the sentinel now and waits until the run ended.
func (e *env) runNow() Status {
	e.t.Helper()
	if _, err := e.s.RunNow(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	return e.wait()
}

// wait waits until no run runs.
func (e *env) wait() Status {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		st, err := e.s.Status(context.Background())
		if err != nil {
			e.t.Fatal(err)
		}
		if !st.Running {
			return st
		}
		if time.Now().After(deadline) {
			e.t.Fatal("the run did not end")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestIdleWithoutTheModel(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	st := e.runNow()
	if st.LastOutcome == nil || st.LastOutcome.Result != ResultIdle || len(st.LastOutcome.Integrations) != 0 || st.SessionID != "" {
		t.Errorf("status = %+v, outcome %+v", st, st.LastOutcome)
	}
	if n := len(e.r.Script.Requests()); n != 0 {
		t.Errorf("the model was called %d times", n)
	}
	if st.LastRunAt.IsZero() || st.Enabled || !st.NextRunAt.IsZero() {
		t.Errorf("status = %+v", st)
	}
	// It was published when it started and when it ended.
	deadline := time.Now().Add(5 * time.Second)
	for {
		pubs := e.pub.all()
		if len(pubs) >= 2 && pubs[0].Running && !pubs[len(pubs)-1].Running && pubs[len(pubs)-1].LastOutcome != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("published = %+v", pubs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTriageWritesANoteAndProposes(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	e.fleet.set("orders", fleet.StateFailed, "the runtime exited: bind: address already in use")
	e.r.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{
			{Name: "get_integration", Input: map[string]any{"integration": "orders"}},
			{Name: "set_note", Input: map[string]any{"integration": "orders", "markdown": "Port 9002 is taken; stop it until it is free."}},
			{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "It fails to start: its port is taken."}},
		}},
		agenttest.Step{Text: "orders fails to start: its port is taken. I left a note and proposed to stop it."},
	)
	st := e.runNow()
	o := st.LastOutcome
	if o == nil || o.Result != ResultTriaged || !slices.Equal(o.Integrations, []string{"orders"}) || o.Notes != 1 || len(o.Changes) != 1 {
		t.Fatalf("outcome = %+v", o)
	}
	if st.SessionID == "" {
		t.Fatal("no conversation")
	}
	reqs := e.r.Script.Requests()
	if len(reqs) != 2 || !strings.Contains(reqs[0].System, "You are the sentinel") {
		t.Fatalf("%d requests; system %q", len(reqs), reqs[0].System)
	}
	var tools []string
	for _, spec := range reqs[0].Tools {
		tools = append(tools, spec.Name)
	}
	for _, want := range []string{"get_integration", "get_errors", "set_note", "propose_stop", "propose_scale"} {
		if !slices.Contains(tools, want) {
			t.Errorf("the sentinel has no %s: %v", want, tools)
		}
	}
	for _, never := range []string{"write_draft", "edit_draft", "save_draft", "discard_draft", "create_integration", "filter_tiles", "open"} {
		if slices.Contains(tools, never) {
			t.Errorf("the sentinel has %s", never)
		}
	}
	first := reqs[0].Messages[0].Content[0].Text
	if !strings.Contains(first, `"untrusted":"the runtime exited: bind: address already in use"`) {
		t.Errorf("the findings as the model reads them: %s", first)
	}

	// The conversation: the Factory's note, then the assistant's turn.
	d, err := e.r.Agent.Session(context.Background(), st.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != store.SessionSentinel || d.TokenBudget != agent.SentinelBudget || !strings.HasPrefix(d.Title, "Sentinel 2026-12-06 08:00") {
		t.Errorf("session = %+v", d.Session)
	}
	if len(d.Messages) != 2 || d.Messages[0].Role != store.RoleNote || !strings.Contains(d.Messages[0].Text, "orders: failing") ||
		d.Messages[1].Role != store.RoleAssistant {
		t.Errorf("messages = %+v", d.Messages)
	}
	// A run of the sentinel is no person's conversation.
	users, _ := e.r.Agent.SessionsOf(context.Background(), store.SessionUser, agent.EveryOwner)
	for _, s := range users {
		if s.ID == st.SessionID {
			t.Error("the run is listed with the conversations of people")
		}
	}
	if _, err := e.r.Agent.Send(context.Background(), st.SessionID, "hello", nil); !errors.Is(err, agent.ErrSentinelRun) {
		t.Errorf("a message to a run: %v", err)
	}
	runs, _ := e.r.Agent.SessionsOf(context.Background(), store.SessionSentinel, "")
	if len(runs) != 1 || runs[0].ID != st.SessionID || runs[0].Owner != (auth.User{}) {
		t.Errorf("sentinel runs = %+v", runs)
	}

	// It acted as the sentinel: its note is by sentinel, its change request
	// requested by the sentinel, for no user.
	notes, _ := e.r.Design.Notes(context.Background(), "orders")
	if len(notes) != 1 || notes[0].Author != design.AuthorAI || notes[0].By != auth.Sentinel.Name || !strings.Contains(notes[0].Markdown, "Port 9002") {
		t.Errorf("notes = %+v", notes)
	}
	ch, err := e.r.Changes.Get(context.Background(), o.Changes[0])
	if err != nil || ch.Kind != changes.KindStop || ch.Status != changes.StatusPending || ch.SessionID != st.SessionID ||
		ch.RequestedBy != (changes.Requester{Kind: changes.BySentinel}) {
		t.Errorf("change = %+v, %v", ch, err)
	}

	// A second run may rewrite its own note.
	e.r.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{{Name: "set_note", Input: map[string]any{"integration": "orders", "markdown": "Still taken."}}}},
		agenttest.Step{Text: "Still failing."},
	)
	if o := e.runNow().LastOutcome; o.Notes != 1 {
		t.Errorf("the sentinel did not rewrite its own note: %+v", o)
	}
}

func TestNeverOverAPersonsNote(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	ctx := context.Background()
	e.fleet.set("orders", fleet.StateDegraded, "the runtime does not answer")
	if _, err := e.r.Design.PutNote(ctx, "orders", "", "", "Ann: do not touch, migration running"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.r.Design.PutNoteBy(ctx, "orders", "intake", "", "the assistant's finding", design.AuthorAI); err != nil {
		t.Fatal(err)
	}
	e.r.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{
			{ID: "person", Name: "set_note", Input: map[string]any{"integration": "orders", "markdown": "overwritten"}},
			{ID: "agent", Name: "set_note", Input: map[string]any{"integration": "orders", "flow": "intake", "markdown": "overwritten"}},
		}},
		agenttest.Step{Text: "The notes there stay."},
	)
	o := e.runNow().LastOutcome
	if o.Result != ResultTriaged || o.Notes != 0 {
		t.Errorf("outcome = %+v", o)
	}
	results := agentrig.ToolResults(e.r.Script.Requests()[1])
	if r := results["person"]; !r.IsError || !strings.Contains(r.Content, "a person's") {
		t.Errorf("over a person's note: %+v", r)
	}
	if r := results["agent"]; !r.IsError || !strings.Contains(r.Content, "another agent's") {
		t.Errorf("over another agent's note: %+v", r)
	}
	notes, _ := e.r.Design.Notes(ctx, "orders")
	for _, n := range notes {
		if n.Markdown == "overwritten" {
			t.Errorf("a note was overwritten: %+v", n)
		}
	}
}

func TestNoSecondPendingProposal(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	ctx := context.Background()
	e.fleet.set("orders", fleet.StateFailed, "exited")
	pending, err := e.r.Changes.Propose(ctx, changes.Proposal{Kind: changes.KindStop, Integration: "orders", Rationale: "a person's assistant asked first"})
	if err != nil {
		t.Fatal(err)
	}
	e.r.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{{ID: "stop", Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "it fails"}}}},
		agenttest.Step{Text: "A stop is pending already."},
	)
	o := e.runNow().LastOutcome
	if len(o.Changes) != 0 {
		t.Errorf("proposed %v", o.Changes)
	}
	r := agentrig.ToolResults(e.r.Script.Requests()[1])["stop"]
	if !r.IsError || !strings.Contains(r.Content, pending.ID) {
		t.Errorf("result = %+v", r)
	}
	list, _ := e.r.Changes.List(ctx, changes.StatusPending, "orders")
	if len(list) != 1 {
		t.Errorf("%d pending", len(list))
	}
}

// The tool calls of one answer run at once: two proposals of one kind for
// one integration in one answer make one change request.
func TestNoSecondProposalInOneAnswer(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	e.fleet.set("orders", fleet.StateFailed, "exited")
	var uses []agenttest.ToolUse
	for i := 0; i < 4; i++ {
		uses = append(uses, agenttest.ToolUse{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "it fails"}})
	}
	e.r.Script.Add(agenttest.Step{Tools: uses}, agenttest.Step{Text: "Proposed a stop."})
	o := e.runNow().LastOutcome
	if len(o.Changes) != 1 {
		t.Errorf("proposed %v, want one", o.Changes)
	}
	list, _ := e.r.Changes.List(context.Background(), changes.StatusPending, "orders")
	if len(list) != 1 {
		t.Errorf("%d pending, want one", len(list))
	}
	refused := 0
	for _, r := range agentrig.ToolResults(e.r.Script.Requests()[1]) {
		if r.IsError && strings.Contains(r.Content, "pending already") {
			refused++
		}
	}
	if refused != 3 {
		t.Errorf("%d refused, want 3", refused)
	}
}

func TestUnavailableWithoutCredentials(t *testing.T) {
	checker := &agentrig.Checker{St: agent.Status{Available: false, Reason: "no credentials: run ant auth login"}}
	e := newEnv(t, agentrig.Options{Checker: checker})
	var unavailable *UnavailableError
	if _, err := e.s.RunNow(context.Background()); !errors.As(err, &unavailable) || !strings.Contains(unavailable.Reason, "credentials") {
		t.Fatalf("run now: %v", err)
	}
	if st, _ := e.s.Status(context.Background()); st.LastOutcome != nil || !st.LastRunAt.IsZero() {
		t.Errorf("a run was made: %+v", st)
	}

	// On its schedule a run finds what it finds, and says it could not
	// triage it.
	e.fleet.set("orders", fleet.StateFailed, "exited")
	if _, err := e.s.Set(context.Background(), true, 5); err != nil {
		t.Fatal(err)
	}
	e.clock.advance(5 * time.Minute)
	e.s.Tick(context.Background())
	st := e.wait()
	o := st.LastOutcome
	if o == nil || o.Result != ResultUnavailable || !strings.Contains(o.Detail, "credentials") || !slices.Equal(o.Integrations, []string{"orders"}) || st.SessionID != "" {
		t.Errorf("status = %+v, outcome %+v", st, o)
	}
	if len(e.r.Script.Requests()) != 0 {
		t.Error("the model was called")
	}
}

func TestSchedule(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	ctx := context.Background()
	if _, err := e.s.Set(ctx, true, 4); !errors.Is(err, ErrInvalidInterval) {
		t.Errorf("4 minutes: %v", err)
	}
	st, err := e.s.Set(ctx, true, 10)
	if err != nil {
		t.Fatal(err)
	}
	start := e.clock.Now()
	if !st.Enabled || st.IntervalMinutes != 10 || !st.NextRunAt.Equal(start.Add(10*time.Minute)) {
		t.Errorf("enabled: %+v", st)
	}
	e.clock.advance(9 * time.Minute)
	e.s.Tick(ctx)
	if st := e.wait(); !st.LastRunAt.IsZero() {
		t.Errorf("a run before it was due: %+v", st)
	}
	e.clock.advance(time.Minute)
	e.s.Tick(ctx)
	st = e.wait()
	if !st.LastRunAt.Equal(start.Add(10*time.Minute)) || !st.NextRunAt.Equal(start.Add(20*time.Minute)) || st.LastOutcome.Result != ResultIdle {
		t.Errorf("after the first run: %+v", st)
	}
	// Kept across a restart.
	e.open()
	if st, _ := e.s.Status(ctx); !st.Enabled || !st.NextRunAt.Equal(start.Add(20*time.Minute)) || st.LastOutcome == nil {
		t.Errorf("after a restart: %+v", st)
	}
	// Off: no next run.
	st, _ = e.s.Set(ctx, false, 10)
	if st.Enabled || !st.NextRunAt.IsZero() {
		t.Errorf("off: %+v", st)
	}
	e.clock.advance(time.Hour)
	e.s.Tick(ctx)
	if st := e.wait(); !st.LastRunAt.Equal(start.Add(10 * time.Minute)) {
		t.Errorf("a run while off: %+v", st)
	}
}

func TestOneRunAtATime(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	e.fleet.set("orders", fleet.StateDegraded, "not ready")
	release := make(chan struct{})
	e.r.Script.Add(agenttest.Step{Wait: release, Text: "Looked."})
	st, err := e.s.RunNow(context.Background())
	if err != nil || !st.Running {
		t.Fatalf("first: %+v, %v", st, err)
	}
	st, err = e.s.RunNow(context.Background())
	if err != nil || !st.Running {
		t.Errorf("while one runs: %+v, %v", st, err)
	}
	close(release)
	st = e.wait()
	if st.LastOutcome.Result != ResultTriaged {
		t.Errorf("outcome = %+v", st.LastOutcome)
	}
	if n := len(e.r.Script.Requests()); n != 1 {
		t.Errorf("%d model calls, want one run", n)
	}
}

func TestBackedUp(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	e.fleet.backlog["orders"] = []float64{150, 160, 170, 180, 99}
	if f := e.s.look(); len(f) != 0 {
		t.Errorf("found %+v, though one minute was not backed up", f)
	}
	e.fleet.backlog["orders"] = []float64{150, 160, 170, 180, 190}
	f := e.s.look()
	if len(f) != 1 || f[0].What != "backed up" || !strings.Contains(f[0].Reason, "above 100") {
		t.Errorf("found %+v", f)
	}
	// With autoscaling on, twice its target.
	e.fleet.mu.Lock()
	e.fleet.states["orders"] = fleet.Summary{State: fleet.StateRunning, Scaling: fleet.Scaling{Autoscale: fleet.Autoscale{Enabled: true, TargetInFlight: 100}}}
	e.fleet.mu.Unlock()
	if f := e.s.look(); len(f) != 0 {
		t.Errorf("found %+v below twice the target", f)
	}
}

func TestOldRunsExpire(t *testing.T) {
	e := newEnv(t, agentrig.Options{})
	e.fleet.set("orders", fleet.StateFailed, "exited")
	e.r.Script.Add(agenttest.Step{Text: "Looked."})
	st := e.runNow()
	if st.SessionID == "" {
		t.Fatal("no conversation")
	}
	e.clock.advance(6 * 24 * time.Hour)
	e.s.Tick(context.Background())
	if _, err := e.r.Agent.Session(context.Background(), st.SessionID); err != nil {
		t.Errorf("deleted before 7 days: %v", err)
	}
	e.clock.advance(24*time.Hour + time.Minute)
	e.s.Tick(context.Background())
	if _, err := e.r.Agent.Session(context.Background(), st.SessionID); !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("after 7 days: %v", err)
	}
	if !slices.Equal(e.expired, []string{st.SessionID}) {
		t.Errorf("expired = %v", e.expired)
	}
	after, _ := e.s.Status(context.Background())
	if after.SessionID != "" || after.LastOutcome == nil || after.LastOutcome.Result != ResultTriaged {
		t.Errorf("status after expiry = %+v", after)
	}
}
