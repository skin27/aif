package fleet

import (
	"context"
	"testing"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// An integration created stopped (as the assistant creates them) gets the
// rollout of its first version at Play: failed when that never starts. A
// stop and a play of a version that rolled out start no rollout.
func TestPlayStartsTheRolloutOfAVersionThatNeverRan(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("new", store.ScalingSingleton, "x", store.DesiredStopped)
	if ro := r.summary("new").Rollout; ro.Active() {
		t.Fatalf("a rollout while stopped: %+v", ro)
	}
	if _, err := r.f.Play(ctx, "new"); err != nil {
		t.Fatal(err)
	}
	if ro := r.summary("new").Rollout; ro.Phase != RolloutProgressing || ro.From != 0 || ro.To != 1 {
		t.Fatalf("the rollout at Play = %+v", ro)
	}
	r.event("new", instanceAt("new", "a", 1, orchestrator.PhaseExited, r.clock.Now(), 3, "boom"))
	r.check()
	if s := r.summary("new"); s.Rollout.Phase != RolloutFailed || s.Version != 1 || s.State != StateFailed {
		t.Errorf("a first version that fails after Play: %+v", s)
	}

	r.createScaled("ok", store.ScalingScalable, "", store.DesiredRunning)
	r.event("ok", instanceAt("ok", "b", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://b", true)
	r.poll()
	r.check()
	before := r.summary("ok").Rollout
	if _, err := r.f.Stop(ctx, "ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.Play(ctx, "ok"); err != nil {
		t.Fatal(err)
	}
	if after := r.summary("ok").Rollout; !after.equal(before) || after.Phase != RolloutComplete {
		t.Errorf("the rollout after a stop and a play: %+v, before %+v", after, before)
	}
}
