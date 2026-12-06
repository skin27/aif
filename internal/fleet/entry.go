package fleet

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

type flowKey struct {
	version int
	flow    string
}

// entry is everything the fleet holds of one integration. It is guarded by
// the fleet's lock.
type entry struct {
	in        store.Integration
	totals    map[flowKey]*store.FlowTotal // every flow ever reported, of every version
	entries   map[int]counting             // how a version counts, once that is decided
	scaling   map[int]class                // the scaling class of a version, once it is known
	caps      map[int]manifest             // the manifest of a version, once it is known
	instances map[string]*instance         // by instance id
	rollout   Rollout                      // the last rollout; To is 0 when there is none
	// restartBase holds, by restartKey, the restarts an instance of the
	// version that rolls out had when the rollout started.
	restartBase map[string]int
	// replaceAll: the rollout replaces instances that run its version
	// already (a new runtime image); those that ran when it started do not
	// count as updated.
	replaceAll bool
	// resumed: the rollout progressed when the Factory started; its clock
	// starts again when the instances were looked at once.
	resumed bool
	// readyVersion is the version that was last seen ready; 0 when none was
	// since the Factory started.
	readyVersion int
	ran          bool    // see observation.Ran
	failure      string  // see observation.Failure
	unapplied    bool    // the orchestrator did not take the desired state; tried again
	applyError   string  // why the last apply failed, as logged; "" after a success
	summary      Summary // as last published
	// auto is the autoscaling of the integration and what the autoscaler
	// needs to decide (see autoscale.go).
	auto autoState
	// tracing is the integration's trace profile.
	tracing string
}

// instance is one run of a runtime instance: what the orchestrator says of
// it and what polling saw.
type instance struct {
	orch  orchestrator.Instance
	probe probe
	flows map[string]runtime.Flow // its last answer by flow id; nil while it does not answer
	last  map[string]*counts      // the last counts seen per flow, in this run
	// history is the state of its message history in its last answer; nil
	// when it keeps none or did not answer.
	history *runtime.HistoryStatus
	// turn is held by the one poll that asks the instance now; see poll.
	turn chan struct{}
}

func newEntry(in store.Integration) *entry {
	return &entry{
		in:        in,
		totals:    make(map[flowKey]*store.FlowTotal),
		entries:   make(map[int]counting),
		scaling:   make(map[int]class),
		caps:      make(map[int]manifest),
		instances: make(map[string]*instance),
		auto:      autoState{settings: store.DefaultAutoscale()},
		tracing:   store.DefaultTraceProfile,
		rollout:   rolloutOf(in.Rollout),
		// A rollout that progressed when the Factory stopped is judged anew.
		resumed:     in.Rollout != nil && in.Rollout.Phase == store.RolloutProgressing,
		restartBase: make(map[string]int),
	}
}

// sortedInstances returns the instances by id.
func (e *entry) sortedInstances() []*instance {
	out := make([]*instance, 0, len(e.instances))
	for _, in := range e.instances {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].orch.ID < out[j].orch.ID })
	return out
}

// inFlight is the sum of what the ready instances report now.
func (e *entry) inFlight() int64 {
	var sum int64
	for _, in := range e.instances {
		if !in.probe.ready {
			continue
		}
		for _, fl := range in.flows {
			sum += max(fl.InFlight, 0)
		}
	}
	return sum
}

// inFlightByFlow is, per flow, the sum of what the ready instances report
// now.
func (e *entry) inFlightByFlow() map[string]int64 {
	out := make(map[string]int64)
	for _, in := range e.instances {
		if !in.probe.ready {
			continue
		}
		for id, fl := range in.flows {
			out[id] += max(fl.InFlight, 0)
		}
	}
	return out
}

// failedSource names a flow whose source failed on a ready instance.
func (e *entry) failedSource() string {
	failed := ""
	for _, in := range e.instances {
		if !in.probe.ready {
			continue
		}
		for id, fl := range in.flows {
			if fl.Source == "failed" && (failed == "" || id < failed) {
				failed = id
			}
		}
	}
	return failed
}

func (f *Fleet) instanceViews(e *entry, now time.Time) []Instance {
	out := make([]Instance, 0, len(e.instances))
	for _, in := range e.sortedInstances() {
		state, reason := instanceState(in.orch, in.probe, now, f.cfg.UnreachableAfter, f.cfg.StartupGrace)
		if state == InstanceReady && in.orch.Version != e.in.Version && !e.replacing(in.orch.Version) {
			// Another version was deployed: this one is about to be replaced.
			state, reason = InstanceUnready, fmt.Sprintf("the runtime runs version %d, not the deployed version", in.orch.Version)
		}
		out = append(out, Instance{
			removing:  in.orch.Phase == orchestrator.PhaseStopping,
			ID:        in.orch.ID,
			Version:   in.orch.Version,
			Node:      in.orch.Node,
			State:     state,
			StartedAt: stamp(in.orch.StartedAt),
			Restarts:  in.orch.Restarts,
			Reason:    orchestrator.OneLine(reason),
		})
	}
	return out
}

// summarize derives the summary of an integration from what is known now.
// UpdatedAt is left zero; see refresh.
func (f *Fleet) summarize(e *entry, now time.Time) Summary {
	views := f.instanceViews(e, now)
	state, reason := deriveState(observation{
		Desired:      e.in.Desired,
		Deployed:     e.in.Version,
		Instances:    views,
		Ran:          e.ran,
		Failure:      e.failure,
		FailedSource: e.failedSource(),
	})
	s := Summary{
		ID:            e.in.ID,
		Name:          e.in.Name,
		Desired:       e.in.Desired,
		State:         state,
		Reason:        reason,
		Version:       e.in.Version,
		LatestVersion: e.in.Latest,
		HasDraft:      e.in.HasDraft,
	}
	s.Scaling = e.scalingOf(e.in.Version)
	s.Scaling.Autoscale = e.auto.view()
	s.Replicas = e.replicas()
	s.Rollout = e.rollout
	if s.Rollout.Active() {
		for _, v := range views {
			if e.updated(v) && !v.removing {
				s.Rollout.Updated++
				if v.State == InstanceReady {
					s.Rollout.Ready++
				}
			}
		}
	}
	if e.in.Desired == store.DesiredRunning {
		s.ReplicasDesired = s.Replicas
	}
	for _, v := range views {
		if v.State == InstanceReady {
			s.ReplicasReady++
		}
	}
	// The counts of an integration are the sums over its entry flows, so
	// that a message that crosses three flows counts once: per version, the
	// flows that are entry flows of that version, or all its flows when it
	// has none or its structure is not known. A version's totals only grow,
	// so the sum never goes down, also when a later version has other entry
	// flows.
	for k, t := range e.totals {
		if !e.counts(k) {
			continue
		}
		s.Counters.Processed += t.Processed
		s.Counters.Failed += t.Failed
		s.LastProcessedAt = later(s.LastProcessedAt, t.LastProcessedAt)
		s.LastFailedAt = later(s.LastFailedAt, t.LastFailedAt)
	}
	s.Counters.InFlight = e.inFlight()
	return s
}

// refresh derives the summary again and, when anything in it changed, moves
// UpdatedAt and publishes it.
func (f *Fleet) refresh(e *entry, now time.Time) {
	s := f.summarize(e, now)
	s.UpdatedAt = e.summary.UpdatedAt
	if sameSummary(s, e.summary) {
		return
	}
	s.UpdatedAt = now
	e.summary = s
	f.pending.touch(e.in.ID, now)
	f.cfg.Sink.Publish(s)
}

// counting is how the flows of one version count for the integration.
// It is decided once: when the version's structure becomes known, or when
// it first counts something, whichever comes first, and never changes
// after, so that what an integration counted never goes down.
type counting struct {
	// entry are the entry flows of the version, when known.
	entry []string
	// all: every flow counts, because the version counted before its entry
	// flows were known.
	all bool
}

// counts reports whether the totals of a flow of a version count for the
// integration: its entry flows; all its flows when it has none, or when it
// counted before they were known.
func (e *entry) counts(k flowKey) bool {
	c, decided := e.entries[k.version]
	return !decided || c.all || len(c.entry) == 0 || slices.Contains(c.entry, k.flow)
}

// decide fixes how a version counts, when it was not decided yet: by all
// its flows, as its entry flows are not known.
func (e *entry) decide(version int) {
	if _, decided := e.entries[version]; !decided {
		e.entries[version] = counting{all: true}
	}
}

// isEntry reports whether a flow is an entry flow of the deployed version.
func (e *entry) isEntry(flow string) bool {
	return slices.Contains(e.entries[e.in.Version].entry, flow)
}

func sameSummary(a, b Summary) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Desired == b.Desired && a.State == b.State &&
		a.Reason == b.Reason && a.Version == b.Version &&
		a.LatestVersion == b.LatestVersion && a.HasDraft == b.HasDraft &&
		a.ReplicasDesired == b.ReplicasDesired && a.ReplicasReady == b.ReplicasReady &&
		a.Replicas == b.Replicas && a.Scaling == b.Scaling && a.Rollout.equal(b.Rollout) &&
		a.Counters == b.Counters &&
		a.LastProcessedAt.Equal(b.LastProcessedAt) && a.LastFailedAt.Equal(b.LastFailedAt) &&
		a.UpdatedAt.Equal(b.UpdatedAt)
}

// detail renders an integration with the flows its deployed version
// reported and its instances. The counts of a flow are summed over every
// version that had it.
func (f *Fleet) detail(e *entry, now time.Time) Detail {
	d := Detail{
		Summary:   e.summary,
		Flows:     make([]Flow, 0, len(e.totals)),
		Instances: f.instanceViews(e, now),
		CreatedAt: e.in.CreatedAt,
		Grants:    []orchestrator.Grant{},
	}
	if m, ok := e.manifestOf(e.in.Version); ok {
		d.Grants = slices.Clone(m.grants)
	}
	d.Tracing = e.tracingView()
	instances := e.sortedInstances()
	for k := range e.totals {
		if k.version != e.in.Version {
			continue
		}
		var total store.FlowTotal
		for k2, t := range e.totals {
			if k2.flow != k.flow {
				continue
			}
			total.Processed += t.Processed
			total.Failed += t.Failed
			total.LastProcessedAt = later(total.LastProcessedAt, t.LastProcessedAt)
			total.LastFailedAt = later(total.LastFailedAt, t.LastFailedAt)
		}
		total.FlowID, total.Version = k.flow, k.version
		fl := flowView(&total, instances)
		fl.Entry = e.isEntry(k.flow)
		d.Flows = append(d.Flows, fl)
	}
	sort.Slice(d.Flows, func(i, j int) bool { return d.Flows[i].ID < d.Flows[j].ID })
	return d
}

// flowView joins the counts of a flow with what the instances of its
// version that answer say of it now.
func flowView(t *store.FlowTotal, instances []*instance) Flow {
	fl := Flow{
		ID:              t.FlowID,
		State:           FlowUnknown,
		Counters:        Counters{Processed: t.Processed, Failed: t.Failed},
		LastProcessedAt: t.LastProcessedAt,
		LastFailedAt:    t.LastFailedAt,
	}
	var nanos, completed int64
	var lastAt time.Time
	for _, in := range instances {
		if in.orch.Version != t.Version {
			continue
		}
		live, ok := in.flows[t.FlowID]
		if !ok {
			continue
		}
		if fl.State == FlowUnknown {
			fl.State, fl.Source = flowState(live.State), live.Source
		}
		if in.probe.ready {
			fl.Counters.InFlight += max(live.InFlight, 0)
		}
		if live.Completed <= 0 {
			continue
		}
		nanos += live.DurationNanos
		completed += live.Completed
		fl.MaxDurationMs = max(fl.MaxDurationMs, millis(live.MaxDurationNanos))
		if !fl.HasDurations || live.LastCompleted.After(lastAt) {
			fl.LastDurationMs, lastAt = millis(live.LastDurationNanos), live.LastCompleted
		}
		fl.HasDurations = true
	}
	if completed > 0 {
		fl.MeanDurationMs = millis(nanos) / float64(completed)
	}
	return fl
}

func millis(nanos int64) float64 { return float64(nanos) / 1e6 }

// flowState maps what a runtime calls the state of a flow to the states the
// contract knows.
func flowState(s string) string {
	switch s {
	case "started", "paused", "stopped":
		return s
	default:
		return FlowUnknown
	}
}

// applyEvent replaces what the fleet knows of the instances of an
// integration with what its orchestrator says now.
func (f *Fleet) applyEvent(ev orchestrator.Event) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[ev.IntegrationID]
	if e == nil {
		return
	}
	present := make(map[string]bool, len(ev.Instances))
	for _, oi := range ev.Instances {
		present[oi.ID] = true
		in := e.instances[oi.ID]
		if in == nil || !stamp(in.orch.StartedAt).Equal(stamp(oi.StartedAt)) {
			in = f.adopt(oi)
			e.instances[oi.ID] = in
		}
		in.orch = oi
		if oi.Phase != orchestrator.PhaseRunning && oi.Phase != orchestrator.PhaseStopping {
			in.probe.ready, in.flows = false, nil
		}
		// Only an instance of the deployed version says why it fails.
		if oi.Phase == orchestrator.PhaseExited && e.in.Desired == store.DesiredRunning && oi.Version == e.in.Version {
			e.failure = oi.Reason
			if e.failure == "" {
				e.failure = "the runtime exited"
			}
		}
	}
	for id := range e.instances {
		if !present[id] {
			delete(e.instances, id)
			f.pending.drop(store.InstanceKey{IntegrationID: e.in.ID, InstanceID: id})
		}
	}
	f.refresh(e, now)
}

// adopt makes the record of a run of an instance the fleet has not seen. A
// run counts from zero, unless the store has checkpoints of this very run:
// then the runtime outlived the Factory, and counting goes on from them.
func (f *Fleet) adopt(oi orchestrator.Instance) *instance {
	in := &instance{last: make(map[string]*counts), turn: make(chan struct{}, 1)}
	key := store.InstanceKey{IntegrationID: oi.IntegrationID, InstanceID: oi.ID}
	saved := f.saved[key]
	delete(f.saved, key)
	run := stamp(oi.StartedAt)
	resumed := len(saved) > 0 && !run.IsZero()
	for _, c := range saved {
		resumed = resumed && c.RunStartedAt.Equal(run)
	}
	if !resumed {
		f.pending.drop(key)
		return in
	}
	for _, c := range saved {
		in.last[c.FlowID] = &counts{completed: c.Completed, failed: c.Failed}
	}
	return in
}
