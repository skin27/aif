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
}

// pollLoop polls every instance every poll interval until ctx is done. A
// round that takes longer than the interval makes the next one late, never
// two at once.
func (f *Fleet) pollLoop(ctx context.Context) {
	ticker := time.NewTicker(f.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.retryUnapplied(ctx)
			f.pollOnce(ctx)
		}
	}
}

// pollOnce asks every instance that has a monitor port for its status, and
// returns when every answer (or the lack of one) is taken in.
func (f *Fleet) pollOnce(ctx context.Context) {
	f.poll(ctx, f.targets(""))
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
func (f *Fleet) poll(ctx context.Context, targets []target) {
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
			status, err := f.cfg.Client.Status(callCtx, t.url)
			if err != nil && ctx.Err() != nil {
				return // the Factory is stopping; that says nothing about the runtime
			}
			f.observe(t, status, err)
		})
	}
	round.Wait()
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
			in.probe.ready, in.flows = false, nil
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
		e.ran, e.failure = true, ""
	}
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
	if inFlight := e.inFlight(); inFlight > 0 {
		f.pending.gauge(e.in.ID, now, inFlight)
	}
}

// orElse returns t, or fallback when t is the zero time.
func orElse(t, fallback time.Time) time.Time {
	if t.IsZero() {
		return fallback
	}
	return t
}
