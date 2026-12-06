package fleet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// createScaled creates an integration whose version 1 has the scaling class
// given ("" is not known) and one entry flow, intake.
func (r *rig) createScaled(id, scaling, reason string, desired store.DesiredState) {
	r.t.Helper()
	v := store.NewVersion{Source: "source of " + id, Derived: &store.Derived{
		Parsed: true, Graph: "{}", FlowCount: 1, EntryFlows: []string{"intake"}, Scaling: scaling, ScalingReason: reason,
	}}
	if _, err := r.f.Create(context.Background(), NewIntegration{ID: id, Name: id, Desired: desired, Version: v}); err != nil {
		r.t.Fatal(err)
	}
}

func TestScalingClassFromTheVersion(t *testing.T) {
	r := newRig(t)
	r.createScaled("tick", store.ScalingSingleton, "flow intake, source tick (timer)", store.DesiredRunning)
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	r.createScaled("old", "", "", store.DesiredStopped)

	if s := r.summary("tick").Scaling; s != (Scaling{Class: ClassSingleton, Reason: "flow intake, source tick (timer)", Min: 1, Max: 1, Autoscale: defaultAutoscale}) {
		t.Errorf("timer = %+v", s)
	}
	if !r.lastSpecOf("tick").Singleton {
		t.Error("a singleton was applied as scalable")
	}
	if s := r.summary("api").Scaling; s != (Scaling{Class: ClassScalable, Min: 1, Max: 5, Autoscale: defaultAutoscale}) {
		t.Errorf("listener = %+v", s)
	}
	if r.lastSpecOf("api").Singleton {
		t.Error("a scalable integration was applied as a singleton")
	}
	// A version whose structure is not known counts as a singleton until
	// it is.
	if s := r.summary("old").Scaling; s.Class != ClassSingleton || s.Reason != "the structure of version 1 is not known yet" {
		t.Errorf("unknown = %+v", s)
	}
	r.f.SetScaling("old", 1, store.ScalingScalable, "")
	if s := r.summary("old").Scaling; s.Class != ClassScalable || s.Max != 5 {
		t.Errorf("after it is known = %+v", s)
	}

	// The class follows the deployed version, and survives a restart.
	ctx := context.Background()
	if _, err := r.db.AddVersion(ctx, "api", 1, store.NewVersion{Source: "v2", Derived: &store.Derived{
		Parsed: true, Graph: "{}", Scaling: store.ScalingSingleton, ScalingReason: "flow poll, source in (sftp)",
	}}); err != nil {
		t.Fatal(err)
	}
	r.f.SetScaling("api", 2, store.ScalingSingleton, "flow poll, source in (sftp)")
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	if s := r.summary("api").Scaling; s.Class != ClassSingleton || s.Reason != "flow poll, source in (sftp)" {
		t.Errorf("after deploying a singleton = %+v", s)
	}
	r.reopen()
	if s := r.summary("api").Scaling; s.Class != ClassSingleton || s.Reason != "flow poll, source in (sftp)" {
		t.Errorf("after a restart = %+v", s)
	}
	if s := r.summary("tick").Scaling; s.Class != ClassSingleton {
		t.Errorf("timer after a restart = %+v", s)
	}
}

func (r *rig) lastSpecOf(id string) orchestrator.Spec {
	r.t.Helper()
	specs := r.orch.specs()
	for i := len(specs) - 1; i >= 0; i-- {
		if specs[i].IntegrationID == id {
			return specs[i]
		}
	}
	r.t.Fatalf("nothing applied for %s", id)
	return orchestrator.Spec{}
}

func TestScaleAndBounds(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createScaled("tick", store.ScalingSingleton, "flow intake, source tick (timer)", store.DesiredRunning)
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)

	var single *SingletonError
	if _, err := r.f.Scale(ctx, "tick", 2); !errors.As(err, &single) || single.Reason != "flow intake, source tick (timer)" {
		t.Errorf("a second instance of a timer: %v", err)
	}
	if _, err := r.f.SetBounds(ctx, "tick", 1, 3); !errors.As(err, &single) {
		t.Errorf("bounds above 1 for a timer: %v", err)
	}
	if s, err := r.f.SetBounds(ctx, "tick", 1, 1); err != nil || s.Scaling.Max != 1 {
		t.Errorf("bounds of 1 for a timer: %+v, %v", s.Scaling, err)
	}
	if s, err := r.f.Scale(ctx, "tick", 1); err != nil || s.Replicas != 1 {
		t.Errorf("one instance of a timer: %+v, %v", s, err)
	}

	var bounds *BoundsError
	for _, n := range []int{0, 6, 100} {
		if _, err := r.f.Scale(ctx, "api", n); !errors.As(err, &bounds) || bounds.Min != 1 || bounds.Max != 5 || bounds.Replicas != n {
			t.Errorf("scale to %d: %v", n, err)
		}
	}
	if err := r.f.CheckScale("api", 6); !errors.As(err, &bounds) {
		t.Errorf("check 6: %v", err)
	}
	if err := r.f.CheckScale("api", 3); err != nil {
		t.Errorf("check 3: %v", err)
	}

	applied := len(r.orch.specs())
	s, err := r.f.Scale(ctx, "api", 3)
	if err != nil || s.Replicas != 3 || s.ReplicasDesired != 3 {
		t.Fatalf("scale to 3: %+v, %v", s, err)
	}
	if spec := r.lastSpecOf("api"); spec.Replicas != 3 || len(r.orch.specs()) != applied+1 {
		t.Errorf("applied %+v", spec)
	}
	// The same number changes nothing.
	if _, err := r.f.Scale(ctx, "api", 3); err != nil || len(r.orch.specs()) != applied+1 {
		t.Errorf("scale to the same number: %v, %d applies", err, len(r.orch.specs())-applied)
	}

	// New bounds bring the replicas within them.
	s, err = r.f.SetBounds(ctx, "api", 1, 2)
	if err != nil || s.Replicas != 2 || s.Scaling != (Scaling{Class: ClassScalable, Min: 1, Max: 2, Autoscale: defaultAutoscale}) || r.lastSpecOf("api").Replicas != 2 {
		t.Errorf("bounds 1..2: %+v, %v", s, err)
	}
	s, err = r.f.SetBounds(ctx, "api", 4, 10)
	if err != nil || s.Replicas != 4 || r.lastSpecOf("api").Replicas != 4 {
		t.Errorf("bounds 4..10: %+v, %v", s, err)
	}
	for _, b := range [][2]int{{0, 3}, {3, 2}, {-1, -1}} {
		if _, err := r.f.SetBounds(ctx, "api", b[0], b[1]); !errors.Is(err, ErrInvalidBounds) {
			t.Errorf("bounds %v: %v", b, err)
		}
	}
	if _, err := r.f.Scale(ctx, "nope", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("scale an unknown integration: %v", err)
	}
	if _, err := r.f.SetBounds(ctx, "nope", 1, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("bounds of an unknown integration: %v", err)
	}

	// All of it survives a restart.
	r.reopen()
	s = r.summary("api")
	if s.Replicas != 4 || s.Scaling.Min != 4 || s.Scaling.Max != 10 {
		t.Errorf("after a restart: %+v", s)
	}
}

func TestScaleIfExpects(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	var moved *MovedError
	if _, err := r.f.ScaleIf(ctx, "api", 3, Expect{Desired: store.DesiredRunning, Replicas: 2}); !errors.As(err, &moved) {
		t.Errorf("scale expecting 2 replicas while it runs 1: %v", err)
	}
	if _, err := r.f.ScaleIf(ctx, "api", 3, Expect{Desired: store.DesiredStopped, Replicas: 1}); !errors.As(err, &moved) {
		t.Errorf("scale expecting it stopped: %v", err)
	}
	if s, err := r.f.ScaleIf(ctx, "api", 3, Expect{Desired: store.DesiredRunning, Replicas: 1}); err != nil || s.Replicas != 3 {
		t.Errorf("scale as expected: %+v, %v", s, err)
	}
}

func TestReplicasAcrossStopAndPlay(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	if _, err := r.f.Scale(ctx, "api", 3); err != nil {
		t.Fatal(err)
	}
	s, err := r.f.Stop(ctx, "api")
	if err != nil || s.ReplicasDesired != 0 || s.Replicas != 3 || r.lastSpecOf("api").Replicas != 0 {
		t.Errorf("stopped: %+v (applied %+v), %v", s, r.lastSpecOf("api"), err)
	}
	// Scaling while stopped is kept for the next Play.
	if s, err = r.f.Scale(ctx, "api", 4); err != nil || s.ReplicasDesired != 0 || s.Replicas != 4 || r.lastSpecOf("api").Replicas != 0 {
		t.Errorf("scaled while stopped: %+v, %v", s, err)
	}
	r.reopen()
	s, err = r.f.Play(ctx, "api")
	if err != nil || s.ReplicasDesired != 4 || r.lastSpecOf("api").Replicas != 4 {
		t.Errorf("played: %+v (applied %+v), %v", s, r.lastSpecOf("api"), err)
	}
	// The source goes along with a stop, so that a kept Deployment stays
	// whole.
	if _, err := r.f.Stop(ctx, "api"); err != nil {
		t.Fatal(err)
	}
	if spec := r.lastSpecOf("api"); spec.Source == "" || spec.Replicas != 0 {
		t.Errorf("stop applied %+v", spec)
	}
}

// pods are instances of one integration as an orchestrator of pods reports
// them.
func pods(id string, version int, started time.Time, names ...string) []orchestrator.Instance {
	var out []orchestrator.Instance
	for _, n := range names {
		out = append(out, orchestrator.Instance{
			ID: n, IntegrationID: id, Version: version, Node: "node-" + n, Phase: orchestrator.PhaseRunning,
			StartedAt: started, MonitorURL: "http://" + n,
		})
	}
	return out
}

func TestCountsSummedOverPods(t *testing.T) {
	client := newFlowsClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	if _, err := r.f.Scale(ctx, "api", 3); err != nil {
		t.Fatal(err)
	}
	t0 := r.clock.Now()
	r.event("api", pods("api", 1, t0, "a", "b", "c")...)
	client.set("http://a", "intake", 10, 1)
	client.set("http://b", "intake", 20, 2)
	client.set("http://c", "intake", 30, 0)
	r.poll()
	s := r.summary("api")
	if s.Counters.Processed != 60 || s.Counters.InFlight != 3 || s.ReplicasReady != 3 || s.State != StateRunning {
		t.Fatalf("summed: %+v", s)
	}
	d := r.detail("api")
	if len(d.Instances) != 3 || d.Instances[0].Version != 1 || d.Instances[0].Node != "node-a" {
		t.Errorf("instances = %+v", d.Instances)
	}

	// Pod b is deleted, and replaced by pod d, which counts from zero; c
	// restarts and counts from zero too. No count goes backwards.
	client.set("http://b", "intake", 25, 0) // what b completed before it went
	stopping := pods("api", 1, t0, "b")[0]
	stopping.Phase = orchestrator.PhaseStopping
	r.event("api", append(pods("api", 1, t0, "a", "c"), stopping)...)
	r.f.poll(ctx, r.f.drainingTargets(), true)
	if s := r.summary("api"); s.Counters.Processed != 65 {
		t.Errorf("after b drained: %d, want 65", s.Counters.Processed)
	}
	restarted := pods("api", 1, t0.Add(time.Minute), "c")[0]
	restarted.Restarts = 1
	r.event("api", append(pods("api", 1, t0, "a"), restarted, pods("api", 1, t0.Add(time.Minute), "d")[0])...)
	client.set("http://c", "intake", 2, 0)
	client.set("http://d", "intake", 1, 0)
	before := r.summary("api").Counters.Processed
	r.poll()
	s = r.summary("api")
	if s.Counters.Processed < before || s.Counters.Processed != 65+2+1 {
		t.Errorf("after a replacement and a restart: %d (before %d), want 68", s.Counters.Processed, before)
	}
	r.reopen()
	if got := r.summary("api").Counters.Processed; got != 68 {
		t.Errorf("after a restart of the Factory: %d", got)
	}
}
