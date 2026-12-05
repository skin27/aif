package fleet

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/testutil"
)

func wantSummary(t *testing.T, got Summary, state State, processed int64) {
	t.Helper()
	if got.State != state || got.Counters.Processed != processed {
		t.Fatalf("summary: state %s processed %d (reason %q), want %s %d", got.State, got.Counters.Processed, got.Reason, state, processed)
	}
}

// TestPollerFollowsARuntime polls a fake runtime that serves the recorded
// fixture, then counts on, stops answering, comes back, counts from zero in
// the same run and in a new run, and exits.
func TestPollerFollowsARuntime(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	if got := r.summary("ticker"); got.State != StateStarting {
		t.Fatalf("state before an instance = %s, want starting", got.State)
	}

	t0 := r.clock.Now()
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	wantSummary(t, r.summary("ticker"), StateStarting, 0)

	r.poll() // the fixture: one completed
	got := r.summary("ticker")
	wantSummary(t, got, StateRunning, 1)
	if got.ReplicasDesired != 1 || got.ReplicasReady != 1 || got.Reason != "" {
		t.Errorf("summary: %+v", got)
	}
	if want := time.Date(2026, 12, 5, 20, 10, 4, 114000000, time.UTC); !got.LastProcessedAt.Equal(want) {
		t.Errorf("lastProcessedAt = %v, want the fixture's %v in UTC", got.LastProcessedAt, want)
	}
	if !got.LastFailedAt.IsZero() {
		t.Errorf("lastFailedAt = %v, want never", got.LastFailedAt)
	}

	rt.set(func(rt *fakeRuntime) { rt.completed, rt.failed, rt.inFlight = 5, 1, 3 })
	r.poll()
	got = r.summary("ticker")
	wantSummary(t, got, StateRunning, 5)
	if got.Counters.Failed != 1 || got.Counters.InFlight != 3 {
		t.Errorf("counters = %+v", got.Counters)
	}

	// It stops answering: one silent poll is tolerated, two are not.
	rt.set(func(rt *fakeRuntime) { rt.silent = true })
	r.poll()
	wantSummary(t, r.summary("ticker"), StateRunning, 5)
	r.poll()
	got = r.summary("ticker")
	wantSummary(t, got, StateDegraded, 5)
	if !strings.Contains(got.Reason, "does not answer") || got.Counters.InFlight != 0 || got.ReplicasReady != 0 {
		t.Errorf("unreachable: %+v", got)
	}
	if d := r.detail("ticker"); d.Instances[0].State != InstanceUnreachable || d.Flows[0].State != FlowUnknown || d.Flows[0].Source != "" {
		t.Errorf("detail while unreachable: %+v", d)
	}

	// It comes back, having counted on.
	rt.set(func(rt *fakeRuntime) { rt.silent, rt.completed, rt.inFlight = false, 7, 0 })
	r.poll()
	wantSummary(t, r.summary("ticker"), StateRunning, 7)

	// A count below the last one: the runtime started counting again.
	rt.set(func(rt *fakeRuntime) { rt.completed = 2 })
	r.poll()
	wantSummary(t, r.summary("ticker"), StateRunning, 9)

	// The process exits: noticed from the event, without a poll.
	r.event("ticker", exited("ticker", t0, 0, "the runtime exited: exit status 1"))
	got = r.summary("ticker")
	wantSummary(t, got, StateFailed, 9)
	if got.Reason != "the runtime exited: exit status 1" || got.Counters.InFlight != 0 {
		t.Errorf("exited: %+v", got)
	}

	// A new run counts from zero, and the state stays failed until it is
	// ready.
	t1 := t0.Add(5 * time.Second)
	rt.set(func(rt *fakeRuntime) { rt.completed, rt.ready = 3, false })
	r.event("ticker", running("ticker", rt.srv.URL, t1, 1))
	wantSummary(t, r.summary("ticker"), StateFailed, 9)
	r.poll()
	wantSummary(t, r.summary("ticker"), StateFailed, 12)
	rt.set(func(rt *fakeRuntime) { rt.ready = true })
	r.poll()
	got = r.summary("ticker")
	wantSummary(t, got, StateRunning, 12)
	if d := r.detail("ticker"); d.Instances[0].Restarts != 1 || !d.Instances[0].StartedAt.Equal(t1) {
		t.Errorf("instance: %+v", d.Instances[0])
	}

	// A flow's source fails.
	rt.set(func(rt *fakeRuntime) { rt.source = "failed" })
	r.poll()
	got = r.summary("ticker")
	if got.State != StateDegraded || got.Reason != "the source of flow timer failed" {
		t.Errorf("failed source: %s %q", got.State, got.Reason)
	}
}

func TestDetail(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	r.event("ticker", running("ticker", rt.srv.URL, r.clock.Now(), 0))
	r.poll()
	d := r.detail("ticker")
	if len(d.Flows) != 1 || len(d.Instances) != 1 {
		t.Fatalf("detail: %+v", d)
	}
	fl := d.Flows[0]
	if fl.ID != "timer" || fl.State != "started" || fl.Source != "ready" || fl.Counters.Processed != 1 || !fl.HasDurations {
		t.Errorf("flow: %+v", fl)
	}
	if fl.MeanDurationMs != 0.5498 || fl.MaxDurationMs != 0.5498 || fl.LastDurationMs != 0.5498 {
		t.Errorf("durations: %v %v %v", fl.MeanDurationMs, fl.MaxDurationMs, fl.LastDurationMs)
	}
	in := d.Instances[0]
	if in.ID != "ticker-0" || in.State != InstanceReady || in.Reason != "" {
		t.Errorf("instance: %+v", in)
	}
	if !d.CreatedAt.Equal(r.clock.Now()) {
		t.Errorf("createdAt = %v", d.CreatedAt)
	}

	// Without a runtime the flow is still listed, with its totals.
	r.event("ticker")
	d = r.detail("ticker")
	if len(d.Flows) != 1 || d.Flows[0].State != FlowUnknown || d.Flows[0].Counters.Processed != 1 || d.Flows[0].HasDurations {
		t.Errorf("flow without a runtime: %+v", d.Flows)
	}
	if len(d.Instances) != 0 {
		t.Errorf("instances: %+v", d.Instances)
	}
}

func TestUpdatedAtMovesOnlyOnChange(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	r.event("ticker", running("ticker", rt.srv.URL, r.clock.Now(), 0))
	r.clock.advance(time.Second)
	r.poll()
	first := r.summary("ticker")
	if !first.UpdatedAt.Equal(r.clock.Now()) {
		t.Fatalf("updatedAt = %v, want %v", first.UpdatedAt, r.clock.Now())
	}
	published := r.sink.count()

	r.clock.advance(time.Second)
	r.poll() // the same answer
	if got := r.summary("ticker"); !got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Errorf("updatedAt moved without a change: %v, then %v", first.UpdatedAt, got.UpdatedAt)
	}
	if r.sink.count() != published {
		t.Error("a summary that did not change was published")
	}

	r.clock.advance(time.Second)
	rt.set(func(rt *fakeRuntime) { rt.completed = 2 })
	r.poll()
	if got := r.summary("ticker"); !got.UpdatedAt.Equal(r.clock.Now()) {
		t.Errorf("updatedAt = %v after a change, want %v", got.UpdatedAt, r.clock.Now())
	}
	if r.sink.count() != published+1 {
		t.Errorf("%d publishes after a change, want 1", r.sink.count()-published)
	}
}

func TestPlayAndStop(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredStopped)
	if specs := r.orch.specs(); len(specs) != 0 {
		t.Fatalf("a stopped integration was applied: %+v", specs)
	}
	wantSummary(t, r.summary("ticker"), StateStopped, 0)

	s, err := r.f.Play(context.Background(), "ticker")
	if err != nil {
		t.Fatal(err)
	}
	if s.State != StateStarting || s.Desired != store.DesiredRunning || s.ReplicasDesired != 1 {
		t.Errorf("play answered %+v", s)
	}
	specs := r.orch.specs()
	if len(specs) != 1 || specs[0].Replicas != 1 || specs[0].Version != 1 || specs[0].Source != `{"dil":{}}` {
		t.Fatalf("applied: %+v", specs)
	}
	if _, err := r.f.Play(context.Background(), "ticker"); err != nil || len(r.orch.specs()) != 1 {
		t.Errorf("a second play changed something: %v, %+v", err, r.orch.specs())
	}

	t0 := r.clock.Now()
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	r.poll()
	wantSummary(t, r.summary("ticker"), StateRunning, 1)

	// What the runtime completed since the last poll is counted on stop.
	rt.set(func(rt *fakeRuntime) { rt.completed = 4 })
	s, err = r.f.Stop(context.Background(), "ticker")
	if err != nil {
		t.Fatal(err)
	}
	if s.Desired != store.DesiredStopped || s.State != StateStopping || s.Counters.Processed != 4 || s.ReplicasDesired != 0 {
		t.Errorf("stop answered %+v", s)
	}
	specs = r.orch.specs()
	if last := specs[len(specs)-1]; last.Replicas != 0 {
		t.Errorf("stop applied %+v", last)
	}
	r.event("ticker", orchestrator.Instance{ID: "ticker-0", IntegrationID: "ticker", Version: 1, Phase: orchestrator.PhaseStopping, StartedAt: t0, MonitorURL: rt.srv.URL})
	if got := r.summary("ticker"); got.State != StateStopping {
		t.Errorf("draining: %s", got.State)
	}
	r.event("ticker")
	got := r.summary("ticker")
	wantSummary(t, got, StateStopped, 4)
	if got.Counters.InFlight != 0 || got.Reason != "" {
		t.Errorf("stopped: %+v", got)
	}
	if _, err := r.f.Stop(context.Background(), "ticker"); err != nil || len(r.orch.specs()) != len(specs) {
		t.Errorf("a second stop changed something: %v", err)
	}

	// Play again: the totals go on from where they were.
	if _, err := r.f.Play(context.Background(), "ticker"); err != nil {
		t.Fatal(err)
	}
	rt.set(func(rt *fakeRuntime) { rt.completed = 2 })
	r.event("ticker", running("ticker", rt.srv.URL, t0.Add(time.Minute), 0))
	r.poll()
	wantSummary(t, r.summary("ticker"), StateRunning, 6)

	for _, call := range []func(context.Context, string) (Summary, error){r.f.Play, r.f.Stop} {
		if _, err := call(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
			t.Errorf("unknown id: %v", err)
		}
	}
}

func TestApplyFailureIsAFailedState(t *testing.T) {
	r := newRig(t)
	r.orch.err = errors.New("no room")
	r.create("ticker", store.DesiredRunning)
	got := r.summary("ticker")
	if got.State != StateFailed || !strings.Contains(got.Reason, "no room") {
		t.Fatalf("summary: %+v", got)
	}
	r.orch.mu.Lock()
	r.orch.err = nil
	r.orch.mu.Unlock()
	r.f.retryUnapplied(context.Background())
	if specs := r.orch.specs(); len(specs) != 1 {
		t.Errorf("not tried again: %+v", specs)
	}
}

func TestCreateRefusesAnExistingID(t *testing.T) {
	r := newRig(t)
	r.create("ticker", store.DesiredStopped)
	_, err := r.f.Create(context.Background(), NewIntegration{ID: "ticker", Name: "again", Version: store.NewVersion{Source: "x"}, Desired: store.DesiredStopped})
	if !errors.Is(err, ErrExists) {
		t.Errorf("err = %v, want ErrExists", err)
	}
}

func TestListIsSortedByName(t *testing.T) {
	r := newRig(t)
	for _, n := range []NewIntegration{
		{ID: "c", Name: "beta"}, {ID: "a", Name: "gamma"}, {ID: "b", Name: "alpha"}, {ID: "d", Name: "beta"},
	} {
		n.Version, n.Desired = store.NewVersion{Source: "x"}, store.DesiredStopped
		if _, err := r.f.Create(context.Background(), n); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, s := range r.f.List() {
		ids = append(ids, s.ID)
	}
	if got := strings.Join(ids, ","); got != "b,c,d,a" {
		t.Errorf("order = %s, want b,c,d,a", got)
	}
}

func TestTotalsSurviveARestartOfTheFactory(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	r.create("idle", store.DesiredStopped)
	t0 := r.clock.Now()
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	rt.set(func(rt *fakeRuntime) { rt.completed, rt.failed = 10, 2 })
	r.poll()
	before := r.summary("ticker")
	idleBefore := r.summary("idle")

	r.clock.advance(time.Minute)
	r.reopen()
	got := r.summary("ticker")
	if got.Counters.Processed != 10 || got.Counters.Failed != 2 || !got.LastProcessedAt.Equal(before.LastProcessedAt) {
		t.Fatalf("after a restart: %+v, before %+v", got, before)
	}
	if got.State != StateStarting || got.Counters.InFlight != 0 {
		t.Errorf("an integration that should run is starting again: %+v", got)
	}
	if idle := r.summary("idle"); idle != idleBefore {
		t.Errorf("a stopped integration changed across a restart: %+v, before %+v", idle, idleBefore)
	}
	if d := r.detail("ticker"); len(d.Flows) != 1 || d.Flows[0].Counters.Processed != 10 {
		t.Errorf("flows after a restart: %+v", d.Flows)
	}

	// Run starts what should run.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.f.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for len(r.orch.specs()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run did not apply the integration that should run")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	specs := r.orch.specs()
	if len(specs) != 2 || specs[1].IntegrationID != "ticker" || specs[1].Replicas != 1 || specs[0].IntegrationID != "idle" || specs[0].Replicas != 0 {
		t.Errorf("applied at start: %+v", specs)
	}

	// A new run after the restart counts from zero, onto the old totals.
	r.event("ticker", running("ticker", rt.srv.URL, r.clock.Now(), 0))
	rt.set(func(rt *fakeRuntime) { rt.completed, rt.failed = 3, 0 })
	r.poll()
	if got := r.summary("ticker"); got.Counters.Processed != 13 || got.Counters.Failed != 2 {
		t.Errorf("after a new run: %+v", got.Counters)
	}
}

func TestWritesAreBatched(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	r.event("ticker", running("ticker", rt.srv.URL, r.clock.Now(), 0))
	writes := r.db.writes()
	for i := range 5 {
		rt.set(func(rt *fakeRuntime) { rt.completed = int64(i + 1) })
		r.poll()
	}
	if r.db.writes() != writes {
		t.Fatalf("polls wrote to the store: %d writes", r.db.writes()-writes)
	}
	if err := r.f.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.db.writes() - writes; got != 1 {
		t.Errorf("one flush made %d writes, want 1", got)
	}
	if err := r.f.flush(context.Background()); err != nil || r.db.writes()-writes != 1 {
		t.Errorf("a flush with nothing pending wrote: %v", err)
	}
}

func TestStats(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	r.clock.advance(30 * time.Second) // 10:00:30
	r.event("ticker", running("ticker", rt.srv.URL, r.clock.Now(), 0))
	rt.set(func(rt *fakeRuntime) { rt.completed, rt.inFlight = 4, 2 })
	r.poll()
	r.clock.advance(2 * time.Minute) // 10:02:30
	rt.set(func(rt *fakeRuntime) { rt.completed, rt.failed, rt.inFlight = 10, 1, 0 })
	r.poll()

	buckets, err := r.f.Stats(context.Background(), "ticker", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 5 {
		t.Fatalf("%d buckets, want 5", len(buckets))
	}
	first := time.Date(2026, 12, 5, 9, 58, 0, 0, time.UTC)
	want := []struct{ processed, failed, inFlight int64 }{{0, 0, 0}, {0, 0, 0}, {4, 0, 2}, {0, 0, 0}, {6, 1, 0}}
	for i, b := range buckets {
		if !b.Start.Equal(first.Add(time.Duration(i)*time.Minute)) || b.Processed != want[i].processed || b.Failed != want[i].failed || b.InFlightMax != want[i].inFlight {
			t.Errorf("bucket %d = %+v, want start %v and %+v", i, b, first.Add(time.Duration(i)*time.Minute), want[i])
		}
	}
	if _, err := r.f.Stats(context.Background(), "nope", "", 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}

func TestRunStopsAndLeavesNothing(t *testing.T) {
	testutil.CheckGoroutines(t)
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.f.Run(ctx) }()

	r.orch.events <- orchestrator.Event{IntegrationID: "ticker", Instances: []orchestrator.Instance{running("ticker", rt.srv.URL, r.clock.Now(), 0)}}
	deadline := time.Now().Add(5 * time.Second)
	for r.summary("ticker").State != StateRunning {
		if time.Now().After(deadline) {
			t.Fatalf("the poll loop did not see the runtime: %+v", r.summary("ticker"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	rt.set(func(rt *fakeRuntime) { rt.completed = 42 })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// The last look and the last write happened on the way out.
	r.reopen()
	if got := r.summary("ticker"); got.Counters.Processed != 42 {
		t.Errorf("after Run returned: processed %d, want 42", got.Counters.Processed)
	}
}
