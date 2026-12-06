package fleet

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// restartingOrchestrator replaces the instances of the integrations it is
// told to, as the Kubernetes orchestrator does when the runtime image
// changed.
type restartingOrchestrator struct {
	*fakeOrchestrator
	mu    sync.Mutex
	rolls map[string]bool
}

func (o *restartingOrchestrator) Restarts(spec orchestrator.Spec) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.rolls[spec.IntegrationID] {
		delete(o.rolls, spec.IntegrationID) // once: the apply rolls them
		return "runtime image changed"
	}
	return ""
}

// When the orchestrator replaces the instances of a version, as for a new
// runtime image, the fleet follows it as a rollout of the version onto
// itself; the instances that ran before do not count as updated.
func TestRolloutOfANewRuntimeImage(t *testing.T) {
	client := newReadyClient()
	orch := &restartingOrchestrator{fakeOrchestrator: newFakeOrchestrator(), rolls: map[string]bool{}}
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), status: client, orchestrator: orch}
	r.open()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredRunning)
	old := instanceAt("api", "a", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, "")
	r.event("api", old)
	client.set("http://a", true)
	r.poll()
	r.check()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutComplete {
		t.Fatalf("first rollout = %+v", ro)
	}

	// The Factory starts again with another runtime image.
	orch.mu.Lock()
	orch.rolls["api"] = true
	orch.mu.Unlock()
	r.f.applyAll(context.Background())
	s := r.summary("api")
	if ro := s.Rollout; ro.Phase != RolloutProgressing || ro.From != 1 || ro.To != 1 || ro.Reason != "runtime image changed" {
		t.Fatalf("rollout of the new image = %+v", ro)
	}
	r.poll()
	r.check()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutProgressing || ro.Updated != 0 {
		t.Errorf("complete while only the old instance runs: %+v", ro)
	}
	r.clock.advance(10 * time.Second)
	r.event("api", instanceAt("api", "b", 1, orchestrator.PhaseRunning, r.clock.Now(), 0, ""))
	client.set("http://b", true)
	r.poll()
	r.check()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutComplete || ro.Updated != 1 || ro.Ready != 1 {
		t.Errorf("after the new instance is ready: %+v", ro)
	}
	// One that never gets ready fails: there is no other version to go to.
	orch.mu.Lock()
	orch.rolls["api"] = true
	orch.mu.Unlock()
	r.f.applyAll(context.Background())
	r.event("api", instanceAt("api", "c", 1, orchestrator.PhaseExited, r.clock.Now(), 3, "image dif:new not found"))
	r.check()
	if ro := r.summary("api").Rollout; ro.Phase != RolloutFailed || ro.Reason != "version 1 kept failing (3 restarts): image dif:new not found" {
		t.Errorf("a new image that fails: %+v", ro)
	}
}
