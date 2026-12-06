package dil

import (
	"bytes"
	"slices"
	"sort"
)

// Changes is what differs between two graphs, by identity: a flow is the
// same flow when it has the same id, a step when it has the same id in the
// same flow.
type Changes struct {
	FlowsAdded   []string     `json:"flowsAdded"`
	FlowsRemoved []string     `json:"flowsRemoved"`
	FlowsChanged []string     `json:"flowsChanged"`
	Steps        []StepChange `json:"steps"`
}

// StepChange is how a step differs from the step with its id in the same
// flow of the other graph.
type StepChange struct {
	Flow   string `json:"flow"`
	Step   string `json:"step"`
	Change string `json:"change"` // added, removed or changed
	// Options names, for a changed step, the options that were set, changed
	// or removed, sorted.
	Options []string `json:"options,omitempty"`
	// Other is, for a changed step, whether something other than its
	// options changed: its URI, kind, links or the step it catches for.
	Other bool `json:"other,omitempty"`
}

// The kinds of a StepChange.
const (
	ChangeAdded   = "added"
	ChangeRemoved = "removed"
	ChangeChanged = "changed"
)

// Compare returns what changed from a to b. Flows are listed in the order
// of the graph they are in (b for added and changed ones); the steps of a
// flow in both are listed added and changed first, in b's order, then
// removed, in a's. The steps of an added or removed flow are not listed.
func Compare(a, b *Graph) Changes {
	c := Changes{FlowsAdded: []string{}, FlowsRemoved: []string{}, FlowsChanged: []string{}, Steps: []StepChange{}}
	for _, fa := range a.Flows {
		if b.Flow(fa.ID) == nil {
			c.FlowsRemoved = append(c.FlowsRemoved, fa.ID)
		}
	}
	for _, fb := range b.Flows {
		fa := a.Flow(fb.ID)
		if fa == nil {
			c.FlowsAdded = append(c.FlowsAdded, fb.ID)
			continue
		}
		steps := compareSteps(fa, &fb)
		changed := len(steps) > 0 || fa.Name != fb.Name || !sameOptions(optionsOrNil(fa.Options), optionsOrNil(fb.Options)) ||
			!slices.Equal(stepIDs(fa), stepIDs(&fb))
		if changed {
			c.FlowsChanged = append(c.FlowsChanged, fb.ID)
		}
		c.Steps = append(c.Steps, steps...)
	}
	return c
}

func compareSteps(a, b *Flow) []StepChange {
	var out []StepChange
	for _, sb := range b.Steps {
		sa := a.Step(sb.ID)
		if sa == nil {
			out = append(out, StepChange{Flow: b.ID, Step: sb.ID, Change: ChangeAdded})
			continue
		}
		options := changedOptions(sa.Options, sb.Options)
		other := sa.URI != sb.URI || sa.Kind != sb.Kind || sa.ErrorStep != sb.ErrorStep || !slices.Equal(sa.Links, sb.Links)
		if len(options) > 0 || other {
			out = append(out, StepChange{Flow: b.ID, Step: sb.ID, Change: ChangeChanged, Options: options, Other: other})
		}
	}
	for _, sa := range a.Steps {
		if b.Step(sa.ID) == nil {
			out = append(out, StepChange{Flow: b.ID, Step: sa.ID, Change: ChangeRemoved})
		}
	}
	return out
}

// changedOptions names the options that are set in one and not the other,
// or set to another value, sorted. The order options are written in is not
// a change.
func changedOptions(a, b Options) []string {
	var out []string
	for _, oa := range a {
		vb := b.Get(oa.Name)
		if vb == nil || !bytes.Equal(oa.Value, vb) {
			out = append(out, oa.Name)
		}
	}
	for _, ob := range b {
		if a.Get(ob.Name) == nil {
			out = append(out, ob.Name)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

func sameOptions(a, b Options) bool { return len(changedOptions(a, b)) == 0 }

func optionsOrNil(o *Options) Options {
	if o == nil {
		return nil
	}
	return *o
}

func stepIDs(f *Flow) []string {
	out := make([]string, len(f.Steps))
	for i, s := range f.Steps {
		out[i] = s.ID
	}
	return out
}
