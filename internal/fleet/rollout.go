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
		version != e.in.Version && e.scalingOf(e.in.Version).Class == ClassScalable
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

// restartKey names an instance running a version: the process orchestrator
// keeps the id of an instance across versions.
func restartKey(id string, version int) string { return fmt.Sprintf("%s\x00%d", id, version) }

// updated reports whether an instance runs what the rollout rolls out: its
// version, and, when the rollout replaces instances of that version, it is
// not one that ran when the rollout started.
func (e *entry) updated(v Instance) bool {
	if v.Version != e.rollout.To {
		return false
	}
	if e.replaceAll {
		_, before := e.restartBase[restartKey(v.ID, v.Version)]
		return !before
	}
	return true
}

// startRollout makes r the rollout of an integration, its clock running from
// r.StartedAt. What the instances of its version restarted before that does
// not count against it: an instance that restarted in its life and runs
// fine is no reason to give the rollout up. The caller holds f.mu.
func (e *entry) startRollout(r Rollout) {
	e.rollout = r
	e.resumed, e.replaceAll = false, false
	e.restartBase = make(map[string]int)
	for _, in := range e.instances {
		if in.orch.Version == r.To {
			e.restartBase[restartKey(in.orch.ID, in.orch.Version)] = in.orch.Restarts
		}
	}
}

// fromVersion is the version a rollout that starts now goes back to when it
// is given up: always one that was ready. A deploy made while a rollout
// progresses keeps the version that rollout would go back to. 0 is none.
func (e *entry) fromVersion() int {
	switch {
	case e.rollout.Phase == RolloutProgressing:
		return e.rollout.From
	case e.readyVersion != 0:
		return e.readyVersion
	case e.rollout.Phase == RolloutComplete:
		return e.rollout.To
	case e.rollout.Phase == RolloutReverted:
		return e.rollout.From
	case e.rollout.Phase == RolloutFailed:
		return 0
	}
	version, _ := e.lastRan()
	return version
}

// lastRan is the version that ran last: of the versions a runtime answered
// for, the one whose flows completed or failed a message last (the highest
// number when none did). ok is false when no version ran yet.
func (e *entry) lastRan() (version int, ok bool) {
	var at time.Time
	for k, t := range e.totals {
		seen := later(t.LastProcessedAt, t.LastFailedAt)
		if !ok || seen.After(at) || (seen.Equal(at) && k.version > version) {
			version, at, ok = k.version, seen, true
		}
	}
	return version, ok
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
// given up when an instance of the new version that is not ready restarted
// RolloutRestarts times since the rollout started, or when the deadline
// passed. The caller holds f.mu.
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
		if !e.updated(v) {
			others++
			continue
		}
		if v.State == InstanceReady {
			ready++
			continue
		}
		if restarts := v.Restarts - e.restartBase[restartKey(v.ID, v.Version)]; restarts >= f.cfg.RolloutRestarts {
			return giveUp, orchestrator.OneLine(fmt.Sprintf("version %d kept failing (%d restarts): %s", r.To, restarts, why(v)))
		}
		if notReady == "" {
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

// checkRollouts decides every rollout that progresses: a complete one ends,
// one that is given up is reverted, the same way as a deploy, or failed when
// there is nothing to go back to. A rollout that the Factory found
// progressing when it started is not judged before it looked at the
// instances once: its clock starts again then.
func (f *Fleet) checkRollouts(ctx context.Context) {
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
		if e.resumed {
			r := e.rollout
			r.StartedAt = now
			e.startRollout(r)
			continue
		}
		if v, reason := f.judge(e, now); v != wait {
			decisions = append(decisions, decision{id, v, reason})
		}
	}
	f.mu.Unlock()
	sort.Slice(decisions, func(i, j int) bool { return decisions[i].id < decisions[j].id })
	for _, d := range decisions {
		f.commands.Lock()
		f.decide(ctx, d.id, d.verdict, d.reason)
		f.commands.Unlock()
	}
}

// decide carries out a verdict on a rollout, unless it changed since it was
// judged. The caller holds f.commands.
func (f *Fleet) decide(ctx context.Context, id string, v verdict, reason string) {
	now := f.now()
	f.mu.Lock()
	e := f.entries[id]
	if e == nil || e.rollout.Phase != RolloutProgressing || e.in.Desired != store.DesiredRunning || e.in.Version != e.rollout.To {
		f.mu.Unlock()
		return
	}
	// Judged again under the lock of commands: what was judged may have
	// changed meanwhile.
	if again, why := f.judge(e, now); again != v {
		f.mu.Unlock()
		return
	} else if v == giveUp {
		reason = why
	}
	r := e.rollout
	f.mu.Unlock()
	if v == complete {
		r.Phase, r.EndedAt = RolloutComplete, now
		f.endRollout(ctx, id, r)
		f.log.Info("rollout complete", "integration", id, "version", r.To)
		return
	}
	r.Reason, r.EndedAt = reason, now
	if r.From == 0 || r.From == r.To {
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
	e.rollout = r
	f.refresh(e, now)
	f.mu.Unlock()
	if err := f.cfg.Store.SetRollout(ctx, id, r.stored()); err != nil {
		f.log.Error("rollout not stored", "integration", id, "error", err)
	}
}

// beginRollout starts a rollout of the deployed version of an integration
// and stores it. The caller holds f.commands.
func (f *Fleet) beginRollout(ctx context.Context, id string, r Rollout) {
	now := f.now()
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return
	}
	e.startRollout(r)
	f.refresh(e, now)
	f.mu.Unlock()
	if err := f.cfg.Store.SetRollout(ctx, id, r.stored()); err != nil {
		f.log.Error("rollout not stored", "integration", id, "error", err)
	}
}

// deploy makes a version the deployed one and hands it to the orchestrator:
// the path of every deploy, and of a revert. rollout is what the integration
// shows after it: a new one that progresses, the end of one that was
// reverted, or, while it is stopped, the one it showed. The caller holds
// f.commands and has checked that the version is not the deployed one.
func (f *Fleet) deploy(ctx context.Context, e *entry, id string, version int, rollout Rollout) error {
	f.mu.Lock()
	running := e.in.Desired == store.DesiredRunning
	f.mu.Unlock()

	now := f.now()
	if err := f.cfg.Store.DeployRollout(ctx, id, version, now, rollout.stored()); err != nil {
		return err
	}
	// Stored: the rest happens whether or not the caller still waits.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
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
	if rollout.Phase == RolloutProgressing {
		e.startRollout(rollout)
	} else {
		e.rollout = rollout
	}
	// The new version has not been ready yet.
	e.ran, e.failure = false, ""
	f.refresh(e, now)
	single := e.scaling[version].singleton
	f.mu.Unlock()
	f.log.Info("version deployed", "integration", id, "version", version)
	if single {
		// A singleton does not autoscale.
		if err := f.turnOffAutoscale(ctx, e, store.AutoscaleOffSingleton, Actor{}, now); err != nil {
			f.log.Error("autoscaling of a singleton not turned off", "integration", id, "error", err)
		}
	}

	f.apply(ctx, id)
	return nil
}
