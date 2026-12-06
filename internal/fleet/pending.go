package fleet

import (
	"time"

	"github.com/skin27/aif/internal/store"
)

type totalKey struct {
	integration string
	version     int
	flow        string
}

type minuteKey struct {
	integration string
	flow        string
	minute      int64
}

type gaugeKey struct {
	integration string
	minute      int64
}

type flowGaugeKey struct {
	integration string
	flow        string
	minute      int64
}

type checkpointKey struct {
	instance store.InstanceKey
	flow     string
}

// pending collects what the fleet observed and has not written yet. It is
// keyed, so however many polls go by between two writes, a write holds one
// row per thing that changed. It is guarded by the fleet's lock.
type pending struct {
	totals      map[totalKey]store.FlowTotal
	counts      map[minuteKey]store.MinuteCount
	gauges      map[gaugeKey]store.MinuteGauge
	flowGauges  map[flowGaugeKey]store.FlowGauge
	drops       map[store.InstanceKey]struct{}
	checkpoints map[checkpointKey]store.Checkpoint
	touches     map[string]time.Time
}

func newPending() *pending {
	return &pending{
		totals:      make(map[totalKey]store.FlowTotal),
		counts:      make(map[minuteKey]store.MinuteCount),
		gauges:      make(map[gaugeKey]store.MinuteGauge),
		flowGauges:  make(map[flowGaugeKey]store.FlowGauge),
		drops:       make(map[store.InstanceKey]struct{}),
		checkpoints: make(map[checkpointKey]store.Checkpoint),
		touches:     make(map[string]time.Time),
	}
}

// total records the present totals of a flow.
func (p *pending) total(t store.FlowTotal) {
	p.totals[totalKey{t.IntegrationID, t.Version, t.FlowID}] = t
}

// count adds to what a flow processed in the minute of at; flow "" is the
// integration as a whole.
func (p *pending) count(integration, flow string, at time.Time, processed, failed int64) {
	minute := minuteStart(at)
	k := minuteKey{integration, flow, minute.Unix()}
	c := p.counts[k]
	c.IntegrationID, c.FlowID, c.Minute = integration, flow, minute
	c.Processed += processed
	c.Failed += failed
	p.counts[k] = c
}

// gauge records how many messages an integration had in flight at a moment.
func (p *pending) gauge(integration string, at time.Time, inFlight int64) {
	minute := minuteStart(at)
	k := gaugeKey{integration, minute.Unix()}
	g := p.gauges[k]
	g.IntegrationID, g.Minute = integration, minute
	g.InFlightMax = max(g.InFlightMax, inFlight)
	p.gauges[k] = g
}

// flowGauge records how many messages a flow had in flight at a moment.
func (p *pending) flowGauge(integration, flow string, at time.Time, inFlight int64) {
	minute := minuteStart(at)
	k := flowGaugeKey{integration, flow, minute.Unix()}
	g := p.flowGauges[k]
	g.IntegrationID, g.FlowID, g.Minute = integration, flow, minute
	g.InFlightMax = max(g.InFlightMax, inFlight)
	p.flowGauges[k] = g
}

// checkpoint records the last counts seen of a flow of an instance.
func (p *pending) checkpoint(c store.Checkpoint) {
	p.checkpoints[checkpointKey{store.InstanceKey{IntegrationID: c.IntegrationID, InstanceID: c.InstanceID}, c.FlowID}] = c
}

// drop forgets the checkpoints of an instance: the stored ones, and those
// still waiting here.
func (p *pending) drop(instance store.InstanceKey) {
	p.drops[instance] = struct{}{}
	for k := range p.checkpoints {
		if k.instance == instance {
			delete(p.checkpoints, k)
		}
	}
}

func (p *pending) touch(integration string, at time.Time) { p.touches[integration] = at }

// batch renders what is pending for the store.
func (p *pending) batch() store.Batch {
	var b store.Batch
	for _, t := range p.totals {
		b.Totals = append(b.Totals, t)
	}
	for _, c := range p.counts {
		switch {
		case c.Processed == 0 && c.Failed == 0:
		case c.FlowID == "":
			b.IntegrationCounts = append(b.IntegrationCounts, c)
		default:
			b.Counts = append(b.Counts, c)
		}
	}
	for _, g := range p.gauges {
		b.Gauges = append(b.Gauges, g)
	}
	for _, g := range p.flowGauges {
		b.FlowGauges = append(b.FlowGauges, g)
	}
	for k := range p.drops {
		b.DropInstances = append(b.DropInstances, k)
	}
	for _, c := range p.checkpoints {
		b.Checkpoints = append(b.Checkpoints, c)
	}
	for id, at := range p.touches {
		b.Touches = append(b.Touches, store.Touch{IntegrationID: id, UpdatedAt: at})
	}
	return b
}

// restore puts back what a failed write took, under what was observed since:
// newer absolute values win, counts add up.
func (p *pending) restore(old *pending) {
	for k, t := range old.totals {
		if _, newer := p.totals[k]; !newer {
			p.totals[k] = t
		}
	}
	for _, c := range old.counts {
		p.count(c.IntegrationID, c.FlowID, c.Minute, c.Processed, c.Failed)
	}
	for _, g := range old.gauges {
		p.gauge(g.IntegrationID, g.Minute, g.InFlightMax)
	}
	for _, g := range old.flowGauges {
		p.flowGauge(g.IntegrationID, g.FlowID, g.Minute, g.InFlightMax)
	}
	for k, c := range old.checkpoints {
		_, newer := p.checkpoints[k]
		_, dropped := p.drops[k.instance]
		if !newer && !dropped {
			p.checkpoints[k] = c
		}
	}
	for k := range old.drops {
		p.drops[k] = struct{}{}
	}
	for id, at := range old.touches {
		if _, newer := p.touches[id]; !newer {
			p.touches[id] = at
		}
	}
}
