package fleet

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// readyClient answers ready for the URLs a test marks ready, not ready for
// the rest.
type readyClient struct {
	mu    sync.Mutex
	ready map[string]bool
}

func newReadyClient() *readyClient { return &readyClient{ready: make(map[string]bool)} }

func (c *readyClient) set(url string, ready bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ready[url] = ready
}

func (c *readyClient) Status(_ context.Context, url string) (runtime.Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return runtime.Status{Ready: c.ready[url], Started: true, Flows: []runtime.Flow{{ID: "intake", State: "started"}}}, nil
}

// addVersion saves version n of an integration, of a scaling class.
func (r *rig) addVersion(id string, n int, scaling string) {
	r.t.Helper()
	got, err := r.db.AddVersion(context.Background(), id, n-1, store.NewVersion{Source: "v" + strconv.Itoa(n), Derived: &store.Derived{
		Parsed: true, Graph: "{}", EntryFlows: []string{"intake"}, Scaling: scaling,
	}})
	if err != nil || got != n {
		r.t.Fatalf("add version %d: %d, %v", n, got, err)
	}
	r.f.VersionAdded(id, n, []string{"intake"})
	r.f.SetScaling(id, n, scaling, "")
}

func (r *rig) check() {
	r.f.checkRollouts(context.Background())
}

func instanceAt(id, name string, version int, phase orchestrator.Phase, started time.Time, restarts int, reason string) orchestrator.Instance {
	in := orchestrator.Instance{ID: name, IntegrationID: id, Version: version, Phase: phase, StartedAt: started, Restarts: restarts, Reason: reason}
	if phase == orchestrator.PhaseRunning || phase == orchestrator.PhaseStopping {
		in.MonitorURL = "http://" + name
	}
	return in
}

func TestRolloutCompletes(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	// A first version that runs is a rollout too.
	if ro := r.summary("api").Rollout; ro.To != 1 || ro.From != 0 || ro.Phase != RolloutProgressing {
		t.Fatalf("rollout of the first version = %+v", ro)
	}
	t0 := r.clock.Now()
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, t0, 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutComplete || ro.EndedAt.IsZero() || ro.Updated != 1 || ro.Ready != 1 {
		t.Errorf("the complete rollout = %+v", ro)
	}

	// Version 2, scalable, on two instances: rolled one at a time. While it
	// progresses, the instance of version 1 still serves.
	if _, err := r.f.Scale(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, t0, 0, ""), instanceAt("api", "b", 1, orchestrator.PhaseRunning, t0, 0, ""))
	client.set("http://b", true)
	r.poll()
	r.check()
	r.addVersion("api", 2, store.ScalingScalable)
	s, err := r.f.Deploy(ctx, "api", 2)
	if err != nil {
		t.Fatal(err)
	}
	// No instance of version 2 is ready yet; those of version 1 serve: it
	// runs.
	if s.Rollout.From != 1 || s.Rollout.To != 2 || s.Rollout.Phase != RolloutProgressing || s.State != StateRunning || s.Rollout.Updated != 0 {
		t.Errorf("after deploy: %+v", s)
	}
	r.clock.advance(10 * time.Second)
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, t0, 0, ""), instanceAt("api", "b", 1, orchestrator.PhaseStopping, t0, 0, ""),
		instanceAt("api", "c", 2, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://c", true)
	r.poll()
	r.check()
	// One instance of version 2 is ready, version 1 is being replaced: it
	// runs, with one of two updated.
	if s := r.summary("api"); s.Rollout.Phase != RolloutProgressing || s.Rollout.Updated != 1 || s.Rollout.Ready != 1 || s.State != StateRunning {
		t.Errorf("complete while version 1 still runs: %+v", s)
	}
	d := r.detail("api")
	if len(d.Instances) != 3 || d.Instances[2].Version != 2 {
		t.Errorf("instances during the rollout = %+v", d.Instances)
	}
	r.event("api", instanceAt("api", "c", 2, orchestrator.PhaseRunning, r.clock.Now(), 0, ""), instanceAt("api", "d", 2, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://d", true)
	r.poll()
	r.check()
	s = r.summary("api")
	if s.Rollout.Phase != RolloutComplete || s.Rollout.From != 1 || s.Rollout.To != 2 || s.Version != 2 || s.ReplicasReady != 2 || s.State != StateRunning {
		t.Errorf("after the rollout: %+v", s)
	}
	r.reopen()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutComplete || ro.To != 2 {
		t.Errorf("the complete rollout after a restart: %+v", ro)
	}
}

func TestRolloutRevertsOnTheDeadline(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("tick", store.ScalingSingleton, "flow intake, source t (timer)", store.DesiredRunning)
	t0 := r.clock.Now()
	r.event("tick", instanceAt("tick", "a", 1, orchestrator.PhaseRunning, t0, 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()

	r.addVersion("tick", 2, store.ScalingSingleton)
	if _, err := r.f.Deploy(ctx, "tick", 2); err != nil {
		t.Fatal(err)
	}
	if spec := r.lastSpecOf("tick"); spec.Version != 2 || !spec.Singleton {
		t.Errorf("applied %+v", spec)
	}
	r.event("tick", instanceAt("tick", "b", 2, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	r.poll()
	r.clock.advance(time.Minute)
	r.check()
	if s := r.summary("tick"); s.Version != 2 || s.Rollout.Phase != RolloutProgressing || s.State != StateStarting {
		t.Errorf("within the deadline: %+v", s)
	}
	r.clock.advance(time.Minute)
	r.check()
	s := r.summary("tick")
	if s.Version != 1 || s.Rollout.Phase != RolloutReverted || s.Rollout.From != 1 || s.Rollout.To != 2 ||
		s.Rollout.Reason != "version 2 was not ready within 2m0s: the runtime is starting" || s.Rollout.EndedAt.IsZero() {
		t.Errorf("after the deadline: %+v", s)
	}
	if spec := r.lastSpecOf("tick"); spec.Version != 1 || spec.Replicas != 1 || spec.Source != "source of tick" {
		t.Errorf("reverted with %+v", spec)
	}
	if !strings.Contains(r.logs.String(), "rollout reverted") {
		t.Error("the revert is not logged")
	}
	// The revert itself is not a rollout to follow: version 1 runs again,
	// and the reverted rollout stays until the next deploy, across a
	// restart.
	r.event("tick", instanceAt("tick", "c", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://c", true)
	r.poll()
	r.clock.advance(5 * time.Minute)
	r.check()
	r.reopen()
	if s := r.summary("tick"); s.Rollout.Phase != RolloutReverted || s.Version != 1 {
		t.Errorf("after a restart: %+v", s)
	}
	if _, err := r.f.Stop(ctx, "tick"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.Deploy(ctx, "tick", 2); err != nil {
		t.Fatal(err)
	}
	// A deploy while stopped changes the deployed version only; the
	// rollout of version 2 comes at Play, from version 1, which ran last.
	if s := r.summary("tick"); s.Rollout.Phase != RolloutReverted || s.Version != 2 {
		t.Errorf("a deploy while stopped: %+v", s)
	}
	if _, err := r.f.Play(ctx, "tick"); err != nil {
		t.Fatal(err)
	}
	if ro := r.summary("tick").Rollout; ro.Phase != RolloutProgressing || ro.From != 1 || ro.To != 2 || !ro.StartedAt.Equal(r.clock.Now()) {
		t.Errorf("the rollout at Play: %+v", ro)
	}
}

func TestRolloutRevertsOnRestarts(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	t0 := r.clock.Now()
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, t0, 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()
	r.addVersion("api", 2, store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	reason := "start flows: listen tcp :8443: bind: address already in use"
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, t0, 0, ""), instanceAt("api", "b", 2, orchestrator.PhaseExited, t0, 2, reason))
	r.check()
	if s := r.summary("api"); s.Rollout.Phase != RolloutProgressing || s.State != StateDegraded {
		t.Errorf("after two restarts: %+v", s)
	}
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, t0, 0, ""), instanceAt("api", "b", 2, orchestrator.PhaseExited, t0, 3, reason))
	r.check()
	s := r.summary("api")
	if s.Version != 1 || s.Rollout.Phase != RolloutReverted || s.Rollout.Reason != "version 2 kept failing (3 restarts): "+reason {
		t.Errorf("after three restarts: %+v", s)
	}
	if spec := r.lastSpecOf("api"); spec.Version != 1 {
		t.Errorf("reverted with %+v", spec)
	}
}

func TestFirstVersionThatFails(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("tick", store.ScalingSingleton, "x", store.DesiredRunning)
	reason := "flow tick: no such directory /in"
	r.event("tick", instanceAt("tick", "a", 1, orchestrator.PhaseExited, r.clock.Now(), 3, reason))
	applied := len(r.orch.specs())
	r.check()
	s := r.summary("tick")
	if s.Version != 1 || s.Rollout.Phase != RolloutFailed || s.Rollout.From != 0 || s.Rollout.Reason != "version 1 kept failing (3 restarts): "+reason || s.State != StateFailed {
		t.Errorf("a first version that fails: %+v", s)
	}
	if len(r.orch.specs()) != applied {
		t.Errorf("something was applied: %+v", r.orch.specs()[applied:])
	}

	// One that never answers fails on the deadline.
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	r.event("api", instanceAt("api", "b", 1, orchestrator.PhasePending, time.Time{}, 0, ""))
	r.clock.advance(3 * time.Minute)
	r.check()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutFailed || ro.Reason != "version 1 was not ready within 2m0s: the runtime is starting" {
		t.Errorf("a first version that never starts: %+v", ro)
	}

	// A rollout that progresses is not judged while the integration is
	// stopped, and starts its clock again with a Play.
	r.createScaled("other", store.ScalingScalable, "", store.DesiredRunning)
	if _, err := r.f.Stop(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	r.clock.advance(10 * time.Minute)
	r.check()
	if ro := r.summary("other").Rollout; ro.Phase != RolloutProgressing {
		t.Errorf("a rollout while stopped: %+v", ro)
	}
	if _, err := r.f.Play(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	r.check()
	if ro := r.summary("other").Rollout; ro.Phase != RolloutProgressing || !ro.StartedAt.Equal(r.clock.Now()) {
		t.Errorf("a rollout after play: %+v", ro)
	}
}

// An orchestrator that runs one instance of each integration (the process
// orchestrator) completes a rollout with one instance, whatever replicas
// are asked.
type limitedOrchestrator struct{ *fakeOrchestrator }

func (limitedOrchestrator) MaxInstances() int { return 1 }

func TestRolloutWithALimitedOrchestrator(t *testing.T) {
	client := newReadyClient()
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), status: client}
	r.orchestrator = limitedOrchestrator{newFakeOrchestrator()}
	r.open()
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	if _, err := r.f.Scale(ctx, "api", 3); err != nil {
		t.Fatal(err)
	}
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()
	if s := r.summary("api"); s.Rollout.Phase != RolloutComplete || s.ReplicasDesired != 3 || s.ReplicasReady != 1 {
		t.Errorf("summary = %+v", s)
	}
}
