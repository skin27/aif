package store

import (
	"context"
	"time"
)

// Capability is one thing a program may touch outside its process, as DIF's
// validation reports it: per flow and step, a kind (net.connect, net.listen,
// fs.read, fs.write, env) and a target. Dynamic says that the target is
// known only per message. Its JSON form is what the store keeps.
type Capability struct {
	Flow    string `json:"flow"`
	Step    string `json:"step"`
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Dynamic bool   `json:"dynamic,omitempty"`
	// Undeclared says that the step declares no capabilities, so that
	// nobody can tell what it touches: Kind and Target are then *.
	Undeclared bool `json:"undeclared,omitempty"`
}

// VersionCapabilities is the manifest of one version whose manifest is
// known.
type VersionCapabilities struct {
	IntegrationID string
	Version       int
	Capabilities  []Capability
}

// The causes of AutoscaleState.DisabledCause.
const (
	AutoscaleOffScale     = "scale"
	AutoscaleOffSingleton = "singleton"
)

// The defaults of autoscaling.
const (
	DefaultTargetInFlight  = 10
	DefaultCooldownSeconds = 60
)

// AutoscaleState is the autoscaling of an integration: its settings, why the
// Factory turned it off (DisabledCause "" when it did not) and the last step
// the autoscaler took (StepAt zero when none).
type AutoscaleState struct {
	Enabled         bool
	TargetInFlight  int
	CooldownSeconds int

	DisabledAt     time.Time
	DisabledCause  string
	DisabledByID   string
	DisabledByName string

	StepAt     time.Time
	StepFrom   int
	StepTo     int
	StepReason string
}

// DefaultAutoscale is the autoscaling of an integration nobody set.
func DefaultAutoscale() AutoscaleState {
	return AutoscaleState{TargetInFlight: DefaultTargetInFlight, CooldownSeconds: DefaultCooldownSeconds}
}

// SentinelSettings are the sentinel's schedule. NextRunAt is zero while it
// is off.
type SentinelSettings struct {
	Enabled         bool
	IntervalMinutes int
	NextRunAt       time.Time
}

// The defaults of the sentinel's schedule.
const DefaultSentinelInterval = 15

// SentinelRun is one run of the sentinel. EndedAt is zero while it runs;
// SessionID is "" when it made no conversation.
type SentinelRun struct {
	ID           string
	StartedAt    time.Time
	EndedAt      time.Time
	SessionID    string
	Result       string
	Detail       string
	Integrations []string
	Notes        int
	Changes      []string
}

// Runtime is what the Factory keeps of autoscaling, capabilities and the
// sentinel beyond Store. Every method is safe for concurrent use; the SQLite
// store implements it.
type Runtime interface {
	// SetCapabilities records the manifest of a version that was derived
	// before manifests were kept. A manifest that is known is not changed.
	SetCapabilities(ctx context.Context, id string, number int, caps []Capability) error
	// SetDraftCapabilities records the manifest of a draft kept before
	// manifests were, when it is still the draft last updated at that time
	// and has none known; otherwise it changes nothing.
	SetDraftCapabilities(ctx context.Context, id string, updatedAt time.Time, caps []Capability) error
	// VersionCapabilities returns the manifest of every version whose
	// manifest is known.
	VersionCapabilities(ctx context.Context) ([]VersionCapabilities, error)

	// Autoscales returns the autoscaling of every integration, by id.
	Autoscales(ctx context.Context) (map[string]AutoscaleState, error)
	// SetAutoscale replaces the autoscaling of an integration. It returns
	// ErrNotFound for an unknown id.
	SetAutoscale(ctx context.Context, id string, a AutoscaleState) error
	// AutoscaleStep sets the replicas of an integration and records the
	// step that set them, in one transaction. It returns ErrNotFound for an
	// unknown id.
	AutoscaleStep(ctx context.Context, id string, replicas int, a AutoscaleState, at time.Time) error

	// SentinelSettings returns the sentinel's schedule; the defaults when
	// it was never set.
	SentinelSettings(ctx context.Context) (SentinelSettings, error)
	// SetSentinelSettings replaces the sentinel's schedule.
	SetSentinelSettings(ctx context.Context, s SentinelSettings) error
	// PutSentinelRun stores a run of the sentinel, replacing it by id.
	PutSentinelRun(ctx context.Context, r SentinelRun) error
	// LastSentinelRun returns the run that started last, or ErrNotFound.
	LastSentinelRun(ctx context.Context) (SentinelRun, error)
	// LastSentinelSession returns the conversation of the latest run that
	// made one and still has it, or "".
	LastSentinelSession(ctx context.Context) (string, error)
	// ExpireSentinelRuns deletes the conversations of the runs that started
	// before a time, with their messages, and those runs but the last. It
	// returns the conversations it deleted.
	ExpireSentinelRuns(ctx context.Context, before time.Time) ([]string, error)
	// SentinelSessions returns the conversations of the sentinel's runs,
	// newest first, at most limit.
	SentinelSessions(ctx context.Context, limit int) ([]Session, error)

	// MarkSentinelNote records that the sentinel wrote the note of a target
	// at a time.
	MarkSentinelNote(ctx context.Context, id, flow, step string, at time.Time) error
	// SentinelWrote reports whether the sentinel wrote the note of a target
	// as it is now, updated at a time.
	SentinelWrote(ctx context.Context, id, flow, step string, at time.Time) (bool, error)
}
