package fleet

import (
	"time"

	"github.com/skin27/aif/internal/orchestrator"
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
	// Replicas is how many instances run while the integration runs, kept
	// across Stop and Play: what was asked, brought within Scaling.
	Replicas int
	Scaling  Scaling
	// Rollout is the last deploy as it reached the instances; its To is 0
	// when there is none to show.
	Rollout         Rollout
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
	Version   int    // the version it runs
	Node      string // where it runs, when the orchestrator knows
	State     InstanceState
	StartedAt time.Time
	Restarts  int
	Reason    string
	// removing: the instance stops, as it is no longer wanted.
	removing bool
}

// The scaling classes; see Scaling.
const (
	ClassSingleton = "singleton"
	ClassScalable  = "scalable"
)

// Scaling is how an integration may be scaled: its class, from its deployed
// version, and the bounds of its replicas. Its values and their meaning are
// those of Scaling in api/openapi.yaml.
type Scaling struct {
	Class  string
	Reason string // for a singleton, the flow and step that make it one
	Min    int
	Max    int
	// Autoscale is the autoscaling of the integration.
	Autoscale Autoscale
}

// Autoscale is the autoscaling of an integration; see Autoscale and
// lastAutoscale in api/openapi.yaml. It is comparable. A zero DisabledAt
// says the Factory did not turn it off, a zero Last.At that the autoscaler
// never took a step.
type Autoscale struct {
	Enabled         bool
	TargetInFlight  int
	CooldownSeconds int
	DisabledAt      time.Time
	DisabledCause   string // store.AutoscaleOffScale or store.AutoscaleOffSingleton
	DisabledBy      Actor  // for AutoscaleOffScale
	Last            AutoscaleStep
}

// AutoscaleStep is a step of the autoscaler.
type AutoscaleStep struct {
	At       time.Time
	From, To int
	Reason   string
}

// The phases of a Rollout.
const (
	RolloutProgressing = "progressing"
	RolloutComplete    = "complete"
	RolloutReverted    = "reverted"
	RolloutFailed      = "failed"
)

// Rollout is a deploy as it reaches the instances; see Rollout in
// api/openapi.yaml. A zero time means never.
type Rollout struct {
	From      int // 0 for a first version
	To        int
	Phase     string
	Reason    string
	StartedAt time.Time
	EndedAt   time.Time // zero while it progresses
	// Updated are the instances that run To now, and Ready those of them
	// that are ready; the fleet counts them when it shows the rollout.
	Updated int
	Ready   int
}

// Active reports whether there is a rollout to show.
func (r Rollout) Active() bool { return r.To != 0 }

func (r Rollout) equal(o Rollout) bool {
	return r.From == o.From && r.To == o.To && r.Phase == o.Phase && r.Reason == o.Reason &&
		r.StartedAt.Equal(o.StartedAt) && r.EndedAt.Equal(o.EndedAt) && r.Updated == o.Updated && r.Ready == o.Ready
}

func rolloutOf(r *store.Rollout) Rollout {
	if r == nil {
		return Rollout{}
	}
	return Rollout{From: r.From, To: r.To, Phase: r.Phase, Reason: r.Reason, StartedAt: r.StartedAt, EndedAt: r.EndedAt}
}

func (r Rollout) stored() *store.Rollout {
	if !r.Active() {
		return nil
	}
	return &store.Rollout{From: r.From, To: r.To, Phase: r.Phase, Reason: r.Reason, StartedAt: r.StartedAt, EndedAt: r.EndedAt}
}

// Detail is an integration with its flows and instances.
type Detail struct {
	Summary
	Flows     []Flow     // sorted by id
	Instances []Instance // sorted by id
	CreatedAt time.Time
	// Grants are what the deployed version's runtimes are granted in DIF's
	// sandbox, sorted by kind, then target; empty when they touch nothing
	// outside their process, or the version's manifest is not known yet.
	Grants []orchestrator.Grant
	// Tracing is what the runtimes record in their message history.
	Tracing Tracing
}

// Tracing is the trace profile of an integration and the message history of
// each of its instances that answered; see Tracing in api/openapi.yaml.
type Tracing struct {
	Profile   string
	Instances []TracingInstance // by instance id
}

// TracingInstance is the message history of one instance, as its last
// answer said. Oldest is zero when it does not say.
type TracingInstance struct {
	Instance string
	Oldest   time.Time
	Bytes    int64
	Failed   bool
}

// Sink receives every change of a summary, in the order the changes happen.
// Publish is called with the fleet's lock held: it must return at once and
// must not call the fleet.
type Sink interface {
	Publish(s Summary)
}
