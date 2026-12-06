package fleet

import (
	"context"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// A Factory restarted (with the process orchestrator its runtimes restart
// too) after the deadline of a rollout that progressed when it went down.
func TestReviewRestartMidRollout(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()
	r.addVersion("api", 2, store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	// The Factory goes down 10s into the rollout and comes back 5 minutes later.
	r.clock.advance(10 * time.Second)
	r.reopen()
	r.clock.advance(5 * time.Minute)
	// Its runtime of version 2 starts again and is not ready yet.
	r.event("api", instanceAt("api", "b", 2, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	r.poll()
	r.check()
	s := r.summary("api")
	t.Logf("after restart: version=%d rollout=%+v", s.Version, s.Rollout)
	if s.Rollout.Phase == RolloutReverted {
		t.Errorf("a version that never had its deadline after the restart was reverted: %q", s.Rollout.Reason)
	}
}

// A deploy while a rollout progresses: what does the next revert go back to?
func TestReviewDeployDuringRollout(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()
	r.addVersion("api", 2, store.ScalingScalable)
	r.addVersion("api", 3, store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	// Version 2 crashes; a human deploys version 3 before the Factory judges.
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""),
		instanceAt("api", "b", 2, orchestrator.PhaseExited, r.clock.Now(), 2, "boom"))
	if _, err := r.f.Deploy(ctx, "api", 3); err != nil {
		t.Fatal(err)
	}
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""),
		instanceAt("api", "c", 3, orchestrator.PhaseExited, r.clock.Now(), 3, "bang"))
	r.check()
	s := r.summary("api")
	t.Logf("after v3 fails: version=%d rollout=%+v", s.Version, s.Rollout)
	if s.Version != 1 {
		t.Errorf("reverted to version %d, which never was ready; version 1 is the one that ran", s.Version)
	}
}

// A human rolls back by hand while the rollout of version 2 progresses: the
// pods of version 1 still serve and restarted three times in their life.
func TestReviewManualRollbackDuringRollout(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	old := instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 3, "")
	r.event("api", old)
	client.set("http://a", true)
	r.poll()
	r.check()
	r.addVersion("api", 2, store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	r.event("api", old, instanceAt("api", "b", 2, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	r.poll()
	if _, err := r.f.Deploy(ctx, "api", 1); err != nil {
		t.Fatal(err)
	}
	r.poll()
	r.check()
	s := r.summary("api")
	t.Logf("after the roll back by hand: version=%d rollout=%+v", s.Version, s.Rollout)
	if s.Version != 1 {
		t.Errorf("the Factory deployed version %d again over the human's roll back: %q", s.Version, s.Rollout.Reason)
	}
}

// Deployed while stopped, then played: is the new version judged?
func TestReviewDeployWhileStoppedThenPlay(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	r.event("api", instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://a", true)
	r.poll()
	r.check()
	r.addVersion("api", 2, store.ScalingScalable)
	if _, err := r.f.Stop(ctx, "api"); err != nil {
		t.Fatal(err)
	}
	r.event("api")
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.Play(ctx, "api"); err != nil {
		t.Fatal(err)
	}
	r.event("api", instanceAt("api", "b", 2, orchestrator.PhaseExited, r.clock.Now(), 3, "boom"))
	r.clock.advance(5 * time.Minute)
	r.check()
	s := r.summary("api")
	t.Logf("after play: version=%d state=%s rollout=%+v", s.Version, s.State, s.Rollout)
	if s.Version != 2 || s.Rollout.Active() {
		return
	}
	t.Errorf("version 2 keeps failing after a Play and is neither reverted nor shown as a failed rollout")
}

// A singleton is replaced: the old instance is polled once more after the
// deploy, then stops, and for a moment nothing runs before the new pod.
func TestReviewSingletonRolloutGap(t *testing.T) {
	client := newReadyClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createScaled("tick", store.ScalingSingleton, "x", store.DesiredRunning)
	old := instanceAt("tick", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, "")
	r.event("tick", old)
	client.set("http://a", true)
	r.poll()
	r.check()
	r.addVersion("tick", 2, store.ScalingSingleton)
	if _, err := r.f.Deploy(ctx, "tick", 2); err != nil {
		t.Fatal(err)
	}
	r.poll() // the old one still runs and answers ready
	stopping := old
	stopping.Phase = orchestrator.PhaseStopping
	r.event("tick", stopping)
	r.event("tick") // gone; the new pod is not created yet
	s := r.summary("tick")
	t.Logf("between the pods: state=%s reason=%q", s.State, s.Reason)
	if s.State == StateDegraded {
		t.Errorf("an ordinary singleton rollout reads degraded: %q", s.Reason)
	}
}
