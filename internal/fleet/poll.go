package fleet

import (
	"context"
	"sync"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// target is one instance to poll, as it was when the round started.
type target struct {
	integration string
	instance    string
	run         time.Time
	url         string
	turn        chan struct{} // the instance's; see instance.turn
	stopping    bool          // the instance drains
}

// pollLoop polls every instance every poll interval until ctx is done. A
// round that takes longer than the interval makes the next one late, never
// two at once. In between, instances that drain are asked more often: what
// a runtime completes while it drains is counted only if it is read before
// the runtime exits.
func (f *Fleet) pollLoop(ctx context.Context) {
	ticker := time.NewTicker(f.cfg.PollInterval)
	defer ticker.Stop()
	drain := time.NewTicker(max(min(f.cfg.PollInterval/4, 250*time.Millisecond), 50*time.Millisecond))
	defer drain.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.retryUnapplied(ctx)
			f.pollOnce(ctx)
			f.checkRollouts(ctx)
		case <-drain.C:
			f.poll(ctx, f.drainingTargets(), false)
		}
	}
}

// drainingTargets lists the instances that were told to stop and still
// answer.
func (f *Fleet) drainingTargets() []target {
	all := f.targets("")
	out := all[:0]
	for _, t := range all {
		if t.stopping {
			out = append(out, t)
		}
	}
	return out
}

// pollOnce asks every instance that has a monitor port for its status, and
// returns when every answer (or the lack of one) is taken in.
func (f *Fleet) pollOnce(ctx context.Context) {
	f.poll(ctx, f.targets(""), true)
}

// targets lists the instances to poll: those of one integration, or of all
// when id is empty.
func (f *Fleet) targets(id string) []target {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []target
	for _, e := range f.entries {
		if id != "" && e.in.ID != id {
			continue
		}
		for _, in := range e.instances {
			if !pollable(in.orch) {
				continue
			}
			out = append(out, target{
				integration: e.in.ID,
				instance:    in.orch.ID,
				run:         stamp(in.orch.StartedAt),
				url:         in.orch.MonitorURL,
				turn:        in.turn,
				stopping:    in.orch.Phase == orchestrator.PhaseStopping,
			})
		}
	}
	return out
}

// pollable reports whether an instance has a runtime to ask.
func pollable(in orchestrator.Instance) bool {
	return in.MonitorURL != "" && (in.Phase == orchestrator.PhaseRunning || in.Phase == orchestrator.PhaseStopping)
}

// poll reads the status of the targets, at most PollConcurrency at once and
// each within PollTimeout.
//
// An instance is asked by one poll at a time, and its answer is taken in
// before the next poll asks: answers of one instance are taken in in the
// order its runtime gave them. Out of order, an older count after a newer
// one would read as a runtime that counts from zero again, and be added a
// second time. A poll that finds the instance being asked waits for its
// turn within PollTimeout, or with wait false skips it.
func (f *Fleet) poll(ctx context.Context, targets []target, wait bool) {
	slots := make(chan struct{}, f.cfg.PollConcurrency)
	var round sync.WaitGroup
	for _, t := range targets {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			round.Wait()
			return
		}
		round.Go(func() {
			defer func() { <-slots }()
			callCtx, cancel := context.WithTimeout(ctx, f.cfg.PollTimeout)
			defer cancel()
			if !takeTurn(callCtx, t.turn, wait) {
				return
			}
			defer func() { <-t.turn }()
			status, err := f.cfg.Client.Status(callCtx, t.url)
			if err != nil && ctx.Err() != nil {
				return // the Factory is stopping; that says nothing about the runtime
			}
			f.observe(t, status, err)
		})
	}
	round.Wait()
}

// takeTurn takes the turn of an instance to be asked: waiting for it until
// ctx is done, or only when it is free at once.
func takeTurn(ctx context.Context, turn chan struct{}, wait bool) bool {
	if !wait {
		select {
		case turn <- struct{}{}:
			return true
		default:
			return false
		}
	}
	select {
	case turn <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// observe takes in the answer of one instance, or that there was none.
func (f *Fleet) observe(t target, status runtime.Status, err error) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[t.integration]
	if e == nil {
		return
	}
	in := e.instances[t.instance]
	if in == nil || !pollable(in.orch) || !stamp(in.orch.StartedAt).Equal(t.run) {
		return // the instance changed while it was asked: the answer is of a run that is gone
	}
	if err != nil {
		in.probe.failures++
		in.probe.lastError = orchestrator.OneLine(err.Error())
		if in.probe.failures >= f.cfg.UnreachableAfter {
			in.probe.ready, in.flows, in.history = false, nil, nil
		}
	} else {
		f.count(e, in, status, now)
	}
	f.refresh(e, now)
}

// count takes in a status: what the instance is, and what its flows
// processed since the fleet last looked.
func (f *Fleet) count(e *entry, in *instance, status runtime.Status, now time.Time) {
	in.probe.answered, in.probe.failures, in.probe.lastError = true, 0, ""
	in.probe.ready, in.probe.stopping = status.Ready, status.Stopping
	if status.Ready {
		in.probe.wasReady = true
		// The deployed version runs, or the version a rollout replaces
		// still serves; an old one that is about to stop says nothing of
		// the deployed version.
		if in.orch.Version == e.in.Version || e.replacing(in.orch.Version) {
			e.ran, e.failure = true, ""
		}
		if in.orch.Version == e.in.Version {
			e.readyVersion = in.orch.Version
		}
	}
	in.history = status.History
	in.flows = make(map[string]runtime.Flow, len(status.Flows))
	for _, fl := range status.Flows {
		if fl.ID == "" {
			continue
		}
		in.flows[fl.ID] = fl

		last, seen := in.last[fl.ID]
		if !seen {
			last = &counts{}
			in.last[fl.ID] = last
		}
		before := *last
		completed, failed := last.advance(fl.Completed, fl.Failed)

		key := flowKey{in.orch.Version, fl.ID}
		total, known := e.totals[key]
		if !known {
			total = &store.FlowTotal{IntegrationID: e.in.ID, Version: in.orch.Version, FlowID: fl.ID}
			e.totals[key] = total
			e.decide(key.version)
		}
		if completed > 0 {
			total.Processed += completed
			total.LastProcessedAt = later(total.LastProcessedAt, orElse(stamp(fl.LastCompleted), now))
		}
		if failed > 0 {
			total.Failed += failed
			total.LastFailedAt = later(total.LastFailedAt, orElse(stamp(fl.LastFailed), now))
		}
		if completed > 0 || failed > 0 {
			f.pending.count(e.in.ID, fl.ID, now, completed, failed)
			if e.counts(key) {
				f.pending.count(e.in.ID, "", now, completed, failed)
			}
		}
		if completed > 0 || failed > 0 || !known {
			f.pending.total(*total)
		}
		if !seen || *last != before {
			f.pending.checkpoint(store.Checkpoint{
				IntegrationID: e.in.ID, InstanceID: in.orch.ID, FlowID: fl.ID,
				RunStartedAt: stamp(in.orch.StartedAt), Completed: last.completed, Failed: last.failed,
			})
		}
	}
	inFlight := e.inFlight()
	if inFlight > 0 {
		f.pending.gauge(e.in.ID, now, inFlight)
	}
	// What the autoscaler and the sentinel look at.
	e.auto.observe(now, inFlight, e.readyCount(), f.cfg.AutoscaleWindow)
	for flow, inFlight := range e.inFlightByFlow() {
		if inFlight > 0 {
			f.pending.flowGauge(e.in.ID, flow, now, inFlight)
		}
	}
}

// orElse returns t, or fallback when t is the zero time.
func orElse(t, fallback time.Time) time.Time {
	if t.IsZero() {
		return fallback
	}
	return t
}
