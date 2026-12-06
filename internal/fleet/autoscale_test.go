package fleet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skin27/aif/internal/store"
)

// defaultAutoscale is the autoscaling of an integration nobody set.
var defaultAutoscale = Autoscale{TargetInFlight: store.DefaultTargetInFlight, CooldownSeconds: store.DefaultCooldownSeconds}

// persisted makes the fleet of a rig keep autoscaling in its store.
func persisted(c *Config) { c.Runtime = c.Store.(*countingStore).Store.(store.Runtime) }

// autoscaled is a rig with a scalable integration api that runs one ready
// instance on a fake runtime, its rollout complete, autoscaling on with a
// target of 10 and a cooldown of 60 s.
func autoscaled(t *testing.T) (*rig, *fakeRuntime) {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), configure: persisted}
	r.open()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	rt := newFakeRuntime(t)
	r.event("api", running("api", rt.srv.URL, r.clock.Now(), 0))
	r.poll()
	r.f.checkRollouts(context.Background())
	if s := r.summary("api"); s.State != StateRunning || s.Rollout.Phase != RolloutComplete {
		t.Fatalf("api = %s, rollout %s", s.State, s.Rollout.Phase)
	}
	if _, err := r.f.ConfigureScaling(context.Background(), "api", 1, 5, &AutoscaleSettings{Enabled: true, TargetInFlight: 10, CooldownSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	// The polls so far fall out of the window of the mean.
	r.clock.advance(61 * time.Second)
	return r, rt
}

// look polls the runtime with inFlight messages in flight and lets the
// autoscaler look.
func (r *rig) look(rt *fakeRuntime, inFlight int64) Summary {
	r.t.Helper()
	rt.set(func(f *fakeRuntime) { f.inFlight = inFlight })
	r.poll()
	r.f.Autoscale(context.Background())
	return r.summary(r.onlyID())
}

func (r *rig) onlyID() string {
	r.t.Helper()
	list := r.f.List()
	if len(list) != 1 {
		r.t.Fatalf("%d integrations", len(list))
	}
	return list[0].ID
}

func TestAutoscaleUpAtOnceDownAfterCooldown(t *testing.T) {
	r, rt := autoscaled(t)

	// 35 in flight over one instance, target 10: 4 at once.
	s := r.look(rt, 35)
	if s.Replicas != 4 || r.lastSpecOf("api").Replicas != 4 {
		t.Fatalf("after 35 in flight: wanted %d, applied %d", s.Replicas, r.lastSpecOf("api").Replicas)
	}
	last := s.Scaling.Autoscale.Last
	if !last.At.Equal(r.clock.Now()) || last.From != 1 || last.To != 4 || last.Reason != "in flight 35 over 1 ready instance, target 10" {
		t.Errorf("lastAutoscale = %+v", last)
	}

	// More within the cooldown: no step yet.
	r.clock.advance(15 * time.Second)
	if s := r.look(rt, 60); s.Replicas != 4 {
		t.Errorf("a second step within the cooldown: %d", s.Replicas)
	}
	// After it, up at once; never above the bounds.
	r.clock.advance(46 * time.Second)
	if s := r.look(rt, 200); s.Replicas != 5 {
		t.Errorf("after the cooldown, 200 in flight: %d, want the maximum 5", s.Replicas)
	}

	// Fewer would do: down only after a whole cooldown of fewer.
	r.clock.advance(61 * time.Second)
	if s := r.look(rt, 5); s.Replicas != 5 {
		t.Errorf("down at once: %d", s.Replicas)
	}
	r.clock.advance(30 * time.Second)
	if s := r.look(rt, 5); s.Replicas != 5 {
		t.Errorf("down within the cooldown: %d", s.Replicas)
	}
	r.clock.advance(31 * time.Second)
	s = r.look(rt, 5)
	if s.Replicas != 1 || s.Scaling.Autoscale.Last.From != 5 || s.Scaling.Autoscale.Last.To != 1 {
		t.Errorf("after a whole cooldown of 5 in flight: %d, last %+v", s.Replicas, s.Scaling.Autoscale.Last)
	}

	// Never below the bounds.
	if _, err := r.f.ConfigureScaling(context.Background(), "api", 2, 5, &AutoscaleSettings{Enabled: true, TargetInFlight: 10, CooldownSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	r.clock.advance(5 * time.Minute)
	if s := r.look(rt, 0); s.Replicas != 2 {
		t.Errorf("within bounds 2..5, nothing in flight: %d", s.Replicas)
	}

	// The step and the settings survive a restart.
	r.reopen()
	a := r.summary("api").Scaling.Autoscale
	if !a.Enabled || a.TargetInFlight != 10 || a.Last.To != 1 || a.Last.Reason == "" {
		t.Errorf("autoscaling after a restart = %+v", a)
	}
}

func TestAutoscaleOnlyWhileRunning(t *testing.T) {
	r, rt := autoscaled(t)

	// Not while a rollout progresses.
	r.f.mu.Lock()
	r.f.entries["api"].rollout.Phase = RolloutProgressing
	r.f.mu.Unlock()
	if s := r.look(rt, 50); s.Replicas != 1 {
		t.Errorf("a step during a rollout: %d", s.Replicas)
	}
	r.f.mu.Lock()
	r.f.entries["api"].rollout.Phase = RolloutComplete
	r.f.mu.Unlock()

	// Not while the runtime is not ready.
	rt.set(func(f *fakeRuntime) { f.ready = false })
	if s := r.look(rt, 50); s.State == StateRunning || s.Replicas != 1 {
		t.Errorf("a step while %s: %d", s.State, s.Replicas)
	}
	rt.set(func(f *fakeRuntime) { f.ready = true })

	// Not while stopped.
	if _, err := r.f.Stop(context.Background(), "api"); err != nil {
		t.Fatal(err)
	}
	r.f.Autoscale(context.Background())
	if s := r.summary("api"); s.Replicas != 1 {
		t.Errorf("a step while stopped: %d", s.Replicas)
	}

	// Not when it is off.
	if _, err := r.f.Play(context.Background(), "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.ConfigureScaling(context.Background(), "api", 1, 5, &AutoscaleSettings{TargetInFlight: 10, CooldownSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	r.poll()
	r.f.checkRollouts(context.Background())
	if s := r.look(rt, 50); s.Replicas != 1 || s.Scaling.Autoscale.Enabled {
		t.Errorf("a step while off: %+v", s.Scaling.Autoscale)
	}
}

// The cooldown counts from the last step across a restart of the Factory.
func TestCooldownAcrossARestart(t *testing.T) {
	r, rt := autoscaled(t)
	if s := r.look(rt, 35); s.Replicas != 4 {
		t.Fatalf("first step: %d", s.Replicas)
	}
	r.clock.advance(10 * time.Second)
	r.reopen()
	r.event("api", running("api", rt.srv.URL, r.clock.Now(), 0))
	r.poll()
	r.f.checkRollouts(context.Background())
	if s := r.look(rt, 60); s.State != StateRunning || s.Replicas != 4 {
		t.Errorf("a step within the cooldown after a restart: %s, %d", s.State, s.Replicas)
	}
	r.clock.advance(51 * time.Second)
	if s := r.look(rt, 60); s.Replicas != 5 {
		t.Errorf("after the cooldown: %d", s.Replicas)
	}
}

// A step decided before a deploy started a rollout is not taken after it.
func TestNoStepAfterARolloutStarted(t *testing.T) {
	r, _ := autoscaled(t)
	ctx := context.Background()
	if _, err := r.db.AddVersion(ctx, "api", 1, store.NewVersion{Source: "v2", Derived: &store.Derived{
		Parsed: true, Graph: "{}", FlowCount: 1, Scaling: store.ScalingScalable,
	}}); err != nil {
		t.Fatal(err)
	}
	r.f.SetScaling("api", 2, store.ScalingScalable, "")
	// Decided: 1 -> 4. Then the deploy.
	if s, err := r.f.Deploy(ctx, "api", 2); err != nil || s.Rollout.Phase != RolloutProgressing {
		t.Fatalf("deploy: %+v, %v", s.Rollout, err)
	}
	applied := len(r.orch.specs())
	if err := r.f.autoscaleStep(ctx, "api", 1, 4, "in flight 35 over 1 ready instance, target 10"); err != nil {
		t.Fatal(err)
	}
	if s := r.summary("api"); s.Replicas != 1 || !s.Scaling.Autoscale.Last.At.IsZero() || len(r.orch.specs()) != applied {
		t.Errorf("a step during the rollout: wanted %d, last %+v", s.Replicas, s.Scaling.Autoscale.Last)
	}
}

func TestAManualScaleTurnsAutoscalingOff(t *testing.T) {
	r, rt := autoscaled(t)
	r.look(rt, 35) // 1 -> 4
	ann := WithActor(context.Background(), Actor{ID: "u-ann", Name: "Ann"})
	s, err := r.f.Scale(ann, "api", 4) // the number it has
	if err != nil {
		t.Fatal(err)
	}
	a := s.Scaling.Autoscale
	if a.Enabled || a.DisabledCause != store.AutoscaleOffScale || a.DisabledBy != (Actor{ID: "u-ann", Name: "Ann"}) || !a.DisabledAt.Equal(r.clock.Now()) {
		t.Errorf("after a scale to the same number: %+v", a)
	}
	if a.Last.To != 4 {
		t.Errorf("lastAutoscale was not kept: %+v", a.Last)
	}
	r.clock.advance(5 * time.Minute)
	if s := r.look(rt, 1); s.Replicas != 4 {
		t.Errorf("the autoscaler stepped after it was turned off: %d", s.Replicas)
	}

	// Enabling it again clears why it was turned off.
	s, err = r.f.ConfigureScaling(context.Background(), "api", 1, 5, &AutoscaleSettings{Enabled: true, TargetInFlight: 10, CooldownSeconds: 60})
	if err != nil || !s.Scaling.Autoscale.Enabled || s.Scaling.Autoscale.DisabledCause != "" || !s.Scaling.Autoscale.DisabledAt.IsZero() {
		t.Errorf("enabled again: %+v, %v", s.Scaling.Autoscale, err)
	}

	// A scale approved in a change request turns it off too.
	s, err = r.f.ScaleIf(ann, "api", 2, Expect{Desired: store.DesiredRunning, Replicas: 4})
	if err != nil || s.Replicas != 2 || s.Scaling.Autoscale.Enabled || s.Scaling.Autoscale.DisabledCause != store.AutoscaleOffScale {
		t.Errorf("after an approved scale: %d, %+v, %v", s.Replicas, s.Scaling.Autoscale, err)
	}
	r.reopen()
	if a := r.summary("api").Scaling.Autoscale; a.Enabled || a.DisabledBy.Name != "Ann" {
		t.Errorf("after a restart: %+v", a)
	}
}

func TestASingletonDoesNotAutoscale(t *testing.T) {
	r, _ := autoscaled(t)
	ctx := context.Background()
	if _, err := r.db.AddVersion(ctx, "api", 1, store.NewVersion{Source: "v2", Derived: &store.Derived{
		Parsed: true, Graph: "{}", FlowCount: 1, Scaling: store.ScalingSingleton, ScalingReason: "flow tick, source t (timer)",
	}}); err != nil {
		t.Fatal(err)
	}
	r.f.SetScaling("api", 2, store.ScalingSingleton, "flow tick, source t (timer)")
	s, err := r.f.Deploy(ctx, "api", 2)
	if err != nil {
		t.Fatal(err)
	}
	if a := s.Scaling.Autoscale; a.Enabled || a.DisabledCause != store.AutoscaleOffSingleton || a.DisabledBy != (Actor{}) {
		t.Errorf("after a singleton deploy: %+v", a)
	}
	var single *SingletonError
	if _, err := r.f.ConfigureScaling(ctx, "api", 1, 1, &AutoscaleSettings{Enabled: true, TargetInFlight: 10, CooldownSeconds: 60}); !errors.As(err, &single) {
		t.Errorf("enabling autoscaling of a singleton: %v", err)
	}
	// Settings that do not enable it are kept.
	if s, err := r.f.ConfigureScaling(ctx, "api", 1, 1, &AutoscaleSettings{TargetInFlight: 30, CooldownSeconds: 120}); err != nil || s.Scaling.Autoscale.TargetInFlight != 30 {
		t.Errorf("settings of a singleton: %+v, %v", s.Scaling.Autoscale, err)
	}
	if _, err := r.f.ConfigureScaling(ctx, "api", 1, 1, &AutoscaleSettings{TargetInFlight: 0, CooldownSeconds: 120}); !errors.Is(err, ErrInvalidAutoscale) {
		t.Errorf("a target of 0: %v", err)
	}
}

func TestBacklog(t *testing.T) {
	r, rt := autoscaled(t)
	for i := 0; i < 6; i++ {
		r.look(rt, int64(150+i))
		r.clock.advance(time.Minute)
	}
	got, err := r.f.Backlog("api", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[0] < 150 || got[4] < 150 {
		t.Errorf("backlog = %v", got)
	}
	r.clock.advance(time.Minute)
	if got, _ := r.f.Backlog("api", 5); got[4] != 0 || got[3] < 150 {
		t.Errorf("a minute without polls = %v", got)
	}
}
