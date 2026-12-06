package fleet

import (
	"time"

	"github.com/skin27/aif/internal/store"
)

// State is what is observed of an integration against what is desired. Its
// values and their meaning are those of IntegrationState in
// api/openapi.yaml.
type State string

// The states of an integration.
const (
	StateStopped  State = "stopped"
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateDegraded State = "degraded"
	StateFailed   State = "failed"
	StateStopping State = "stopping"
)

// InstanceState is the state of one runtime instance.
type InstanceState string

// The states of an instance.
const (
	InstanceStarting    InstanceState = "starting"
	InstanceReady       InstanceState = "ready"
	InstanceUnready     InstanceState = "unready"
	InstanceUnreachable InstanceState = "unreachable"
	InstanceExited      InstanceState = "exited"
)

// FlowUnknown is the state of a flow no runtime answers for.
const FlowUnknown = "unknown"

// Counters are the counts of an integration or a flow. Processed and Failed
// are cumulative and never go down; InFlight is what the ready instances
// report now.
type Counters struct {
	Processed int64
	Failed    int64
	InFlight  int64
}

// Summary is what a tile shows. It is comparable: two summaries are equal
// when nothing a client sees differs. A zero time means never.
type Summary struct {
	ID              string
	Name            string
	Desired         store.DesiredState
	State           State
	Reason          string // set only when State is degraded or failed
	Version         int    // the deployed version
	LatestVersion   int    // the newest version
	HasDraft        bool   // whether the integration has a draft
	ReplicasDesired int    // 0 when the desired state is stopped
	ReplicasReady   int
	Counters        Counters
	LastProcessedAt time.Time
	LastFailedAt    time.Time
	UpdatedAt       time.Time // when anything else in the summary last changed
}

// Flow is one flow of the deployed version of an integration. Its counts
// are cumulative over every version that had a flow with its id.
type Flow struct {
	ID string
	// Entry: the flow is an entry flow of the deployed version.
	Entry           bool
	State           string // started, paused, stopped or FlowUnknown
	Source          string // as the runtime reports it; "" when no runtime answers
	Counters        Counters
	LastProcessedAt time.Time
	LastFailedAt    time.Time
	// Durations are since the runtime instance started. HasDurations is
	// false before the first message of the instance.
	HasDurations   bool
	MeanDurationMs float64
	MaxDurationMs  float64
	LastDurationMs float64
}

// Instance is one runtime of an integration, as the fleet sees it.
type Instance struct {
	ID        string
	State     InstanceState
	StartedAt time.Time
	Restarts  int
	Reason    string
}

// Detail is an integration with its flows and instances.
type Detail struct {
	Summary
	Flows     []Flow     // sorted by id
	Instances []Instance // sorted by id
	CreatedAt time.Time
}

// Sink receives every change of a summary, in the order the changes happen.
// Publish is called with the fleet's lock held: it must return at once and
// must not call the fleet.
type Sink interface {
	Publish(s Summary)
}
