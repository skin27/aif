package fleet

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// replacing reports whether instances of a version are being replaced one at
// a time by a rollout that progresses: they still serve until it completes.
// The instance of a singleton stops before its successor starts, so it
// serves no more once its version is replaced.
func (e *entry) replacing(version int) bool {
	return e.rollout.Phase == RolloutProgressing && e.rollout.From == version && e.rollout.To == e.in.Version &&
		e.scalingOf(e.in.Version).Class == ClassScalable
}

// GetRollout returns the last rollout of an integration (To is 0 when there
// is none to show), or ErrNotFound.
func (f *Fleet) GetRollout(id string) (Rollout, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return Rollout{}, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	return e.rollout, nil
}

// verdict is what a rollout that progresses should do now.
type verdict int

const (
	wait verdict = iota
	complete
	giveUp // revert to From, or fail when there is none
)

// judge decides a rollout that progresses. It is complete when every
// instance runs the new version and as many are ready as should run. It is
// given up when an instance of the new version kept failing (restarted
// RolloutRestarts times), or when the deadline passed. The caller holds
// f.mu.
func (f *Fleet) judge(e *entry, now time.Time) (verdict, string) {
	r := e.rollout
	want := min(e.replicas(), f.maxInstances())
	ready, others := 0, 0
	notReady := ""
	// Why an instance is not ready: what it says, or else why the last one
	// exited (a runtime started again says nothing yet).
	why := func(v Instance) string {
		switch {
		case v.State == InstanceExited && v.Reason != "":
			return v.Reason
		case e.failure != "":
			return e.failure
		case v.Reason != "":
			return v.Reason
		}
		return "the runtime is " + string(v.State)
	}
	for _, v := range f.instanceViews(e, now) {
		if v.Version != r.To {
			others++
			continue
		}
		if v.Restarts >= f.cfg.RolloutRestarts {
			return giveUp, orchestrator.OneLine(fmt.Sprintf("version %d kept failing (%d restarts): %s", r.To, v.Restarts, why(v)))
		}
		if v.State == InstanceReady {
			ready++
		} else if notReady == "" {
			notReady = why(v)
		}
	}
	if others == 0 && want > 0 && ready >= want {
		return complete, ""
	}
	if now.Sub(r.StartedAt) >= f.cfg.RolloutDeadline {
		reason := fmt.Sprintf("version %d was not ready within %v", r.To, f.cfg.RolloutDeadline)
		switch {
		case notReady != "":
			reason += ": " + notReady
		case ready == 0:
			reason += ": no instance of it runs"
		}
		return giveUp, orchestrator.OneLine(reason)
	}
	return wait, ""
}

// checkRollouts decides every rollout that progresses: a complete one is
// forgotten, one that is given up is reverted, the same way as a deploy, or
// failed when there is nothing to go back to.
func (f *Fleet) checkRollouts(ctx context.Context) {
	f.commands.Lock()
	defer f.commands.Unlock()
	now := f.now()
	type decision struct {
		id      string
		verdict verdict
		reason  string
	}
	var decisions []decision
	f.mu.Lock()
	if f.draining {
		f.mu.Unlock()
		return
	}
	for id, e := range f.entries {
		if e.rollout.Phase != RolloutProgressing || e.in.Desired != store.DesiredRunning || e.in.Version != e.rollout.To {
			continue
		}
		if v, reason := f.judge(e, now); v != wait {
			decisions = append(decisions, decision{id, v, reason})
		}
	}
	f.mu.Unlock()
	sort.Slice(decisions, func(i, j int) bool { return decisions[i].id < decisions[j].id })
	for _, d := range decisions {
		if d.verdict == complete {
			f.mu.Lock()
			r := f.entries[d.id].rollout
			f.mu.Unlock()
			r.Phase, r.EndedAt = RolloutComplete, now
			f.endRollout(ctx, d.id, r)
			continue
		}
		f.giveUp(ctx, d.id, d.reason)
	}
}

// endRollout replaces the rollout of an integration and stores it. The
// caller holds f.commands.
func (f *Fleet) endRollout(ctx context.Context, id string, r Rollout) {
	now := f.now()
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return
	}
	previous := e.rollout
	e.rollout = r
	f.refresh(e, now)
	f.mu.Unlock()
	if r.Active() || previous.Active() {
		if err := f.cfg.Store.SetRollout(ctx, id, r.stored()); err != nil {
			f.log.Error("rollout not stored", "integration", id, "error", err)
		}
	}
	if r.Phase == RolloutComplete && previous.Phase == RolloutProgressing {
		f.log.Info("rollout complete", "integration", id, "version", r.To)
	}
}

// giveUp ends a rollout that did not complete: the version it replaced is
// deployed again, as a deploy does, or, for a first version, the rollout is
// failed. The caller holds f.commands.
func (f *Fleet) giveUp(ctx context.Context, id, reason string) {
	now := f.now()
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return
	}
	r := e.rollout
	f.mu.Unlock()
	r.Reason, r.EndedAt = reason, now
	if r.From == 0 {
		r.Phase = RolloutFailed
		f.log.Warn("rollout failed, there is no version to go back to", "integration", id, "version", r.To, "reason", reason)
		f.endRollout(ctx, id, r)
		return
	}
	r.Phase = RolloutReverted
	f.log.Warn("rollout reverted", "integration", id, "from", r.To, "to", r.From, "reason", reason)
	if err := f.deploy(ctx, e, id, r.From, r); err != nil {
		f.log.Error("rollout not reverted", "integration", id, "error", err)
	}
}

// deploy makes a version the deployed one and hands it to the orchestrator:
// the path of every deploy, and of a revert. rollout is what the integration
// shows after it: a new one that progresses, or the end of one that was
// reverted. The caller holds f.commands and has checked that the version is
// not the deployed one.
func (f *Fleet) deploy(ctx context.Context, e *entry, id string, version int, rollout Rollout) error {
	f.mu.Lock()
	running := e.in.Desired == store.DesiredRunning
	f.mu.Unlock()

	now := f.now()
	if err := f.cfg.Store.Deploy(ctx, id, version, now); err != nil {
		return err
	}
	// Stored: the rest happens whether or not the caller still waits.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	if err := f.cfg.Store.SetRollout(ctx, id, rollout.stored()); err != nil {
		f.log.Error("rollout not stored", "integration", id, "error", err)
	}
	if running {
		// One more look at the old runtime before it goes, so that what it
		// completed since the last poll is counted for its version.
		pollCtx, cancelPoll := context.WithTimeout(ctx, f.cfg.PollTimeout)
		f.poll(pollCtx, f.targets(id), true)
		cancelPoll()
	}
	f.mu.Lock()
	e.in.Version = version
	e.in.UpdatedAt = now
	e.rollout = rollout
	// The new version has not been ready yet.
	e.ran, e.failure = false, ""
	f.refresh(e, now)
	f.mu.Unlock()
	f.log.Info("version deployed", "integration", id, "version", version)

	f.apply(ctx, id)
	return nil
}
