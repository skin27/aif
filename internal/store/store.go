// Package store keeps what the Factory must remember across restarts:
// integrations with their versions, drafts and notes, cumulative counts,
// per-minute rollups and the last counts seen per runtime instance.
//
// Store is the seam. The SQLite implementation is in this package; a Postgres
// implementation has to satisfy the same interface and the same tests.
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when an integration or version does not exist.
var ErrNotFound = errors.New("not found")

// ErrExists is returned when an integration with the same id exists.
var ErrExists = errors.New("already exists")

// DesiredState is what a user asked for.
type DesiredState string

// The desired states of an integration.
const (
	DesiredRunning DesiredState = "running"
	DesiredStopped DesiredState = "stopped"
)

// Integration is the stored head of an integration. Times are UTC, to the
// millisecond.
type Integration struct {
	ID        string
	Name      string
	Desired   DesiredState
	Replicas  int // the replicas wanted while Desired is running
	Version   int // the number of the deployed version
	CreatedAt time.Time
	UpdatedAt time.Time // when its summary last changed
	// Latest is the number of the newest version and HasDraft whether it
	// has a draft. Integrations reads them; CreateIntegration ignores them.
	Latest   int
	HasDraft bool
	// MinReplicas and MaxReplicas are the scaling bounds a person set; 0
	// when not set, which means the default of the integration's class.
	MinReplicas int
	MaxReplicas int
	// Rollout is the last rollout; nil when there is none to show.
	Rollout *Rollout
}

// The phases of a Rollout.
const (
	RolloutProgressing = "progressing"
	RolloutComplete    = "complete"
	RolloutReverted    = "reverted"
	RolloutFailed      = "failed"
)

// Rollout is a deploy as it reaches the instances of an integration.
type Rollout struct {
	From      int // 0 for a first version
	To        int
	Phase     string
	Reason    string
	StartedAt time.Time
	EndedAt   time.Time // zero while it progresses
}

// FlowTotal holds the cumulative counts of one flow of one version of an
// integration. A zero time means never.
type FlowTotal struct {
	IntegrationID   string
	Version         int
	FlowID          string
	Processed       int64
	Failed          int64
	LastProcessedAt time.Time
	LastFailedAt    time.Time
}

// Checkpoint is the last pair of counts seen from one flow of one run of a
// runtime instance. RunStartedAt names the run: counts of another run of the
// same instance start from zero.
type Checkpoint struct {
	IntegrationID string
	InstanceID    string
	FlowID        string
	RunStartedAt  time.Time
	Completed     int64
	Failed        int64
}

// InstanceKey names the checkpoints of one runtime instance.
type InstanceKey struct {
	IntegrationID string
	InstanceID    string
}

// MinuteCount is what one flow processed within one minute, to be added to
// what the store has for that minute.
type MinuteCount struct {
	IntegrationID string
	FlowID        string
	Minute        time.Time
	Processed     int64
	Failed        int64
}

// MinuteGauge is the most messages seen in flight at once in an integration
// within one minute. The store keeps the larger of this and what it has.
type MinuteGauge struct {
	IntegrationID string
	Minute        time.Time
	InFlightMax   int64
}

// Touch moves the time an integration's summary last changed.
type Touch struct {
	IntegrationID string
	UpdatedAt     time.Time
}

// Batch is everything the fleet observed since its last write. Apply stores
// it in one transaction, so totals and checkpoints never disagree.
type Batch struct {
	// Totals are absolute values. A total in the store never goes down.
	Totals []FlowTotal
	// Counts are deltas per minute.
	Counts []MinuteCount
	// IntegrationCounts are deltas per minute of the integration as a
	// whole, counted by the rule of its counters; FlowID is empty.
	IntegrationCounts []MinuteCount
	Gauges            []MinuteGauge
	FlowGauges        []FlowGauge
	// DropInstances removes the checkpoints of instances that are gone. It is
	// applied before Checkpoints.
	DropInstances []InstanceKey
	// Checkpoints replace what the store has for their instance and flow.
	Checkpoints []Checkpoint
	Touches     []Touch
}

// Empty reports whether the batch holds nothing to write.
func (b *Batch) Empty() bool {
	return len(b.Totals) == 0 && len(b.Counts) == 0 && len(b.IntegrationCounts) == 0 && len(b.Gauges) == 0 && len(b.FlowGauges) == 0 &&
		len(b.DropInstances) == 0 && len(b.Checkpoints) == 0 && len(b.Touches) == 0
}

// Bucket is one minute of an integration, summed over its flows, or of one
// flow.
type Bucket struct {
	Start       time.Time
	Processed   int64
	Failed      int64
	InFlightMax int64
}

// Store is the persistence of the Factory. Every method is safe for
// concurrent use.
type Store interface {
	// CreateIntegration stores the integration and v as its version
	// in.Version. It returns ErrExists when the id is taken.
	CreateIntegration(ctx context.Context, in Integration, v NewVersion) error
	// Integrations returns every integration, sorted by id.
	Integrations(ctx context.Context) ([]Integration, error)
	// SetDesired changes the desired state. It returns ErrNotFound for an
	// unknown id.
	SetDesired(ctx context.Context, id string, desired DesiredState, at time.Time) error
	// SetReplicas changes the replicas wanted while the integration runs. It
	// returns ErrNotFound for an unknown id.
	SetReplicas(ctx context.Context, id string, replicas int, at time.Time) error
	// SetBounds changes the scaling bounds and the replicas, in one
	// transaction. It returns ErrNotFound for an unknown id.
	SetBounds(ctx context.Context, id string, min, max, replicas int, at time.Time) error
	// SetRollout records the last rollout of an integration; nil forgets it.
	// It returns ErrNotFound for an unknown id.
	SetRollout(ctx context.Context, id string, r *Rollout) error
	// DeployRollout makes a version the deployed one and records the
	// rollout of the integration, in one transaction. It returns ErrNotFound
	// for an unknown integration or version.
	DeployRollout(ctx context.Context, id string, number int, at time.Time, r *Rollout) error
	// Source returns the DIL document of a version, or ErrNotFound.
	Source(ctx context.Context, id string, version int) (string, error)

	// Versions returns the versions of an integration, newest first, or
	// ErrNotFound for an unknown integration.
	Versions(ctx context.Context, id string) ([]VersionHead, error)
	// Version returns one version, or ErrNotFound.
	Version(ctx context.Context, id string, number int) (Version, error)
	// SetDerived records what the workbench made of a version. A version
	// is immutable: it is filled in once and later calls change nothing.
	SetDerived(ctx context.Context, id string, number int, d Derived) error
	// SetScaling records the scaling class of a version that was derived
	// before its class was kept. A class that is known is not changed.
	SetScaling(ctx context.Context, id string, number int, scaling, reason string) error
	// AddVersion stores v as the version after base and discards the draft,
	// in one transaction, and returns its number. It returns ErrStale when
	// base is not the latest version, ErrNotFound for an unknown id.
	AddVersion(ctx context.Context, id string, base int, v NewVersion) (int, error)
	// Deploy makes a version the deployed one. It returns ErrNotFound for
	// an unknown integration or version.
	Deploy(ctx context.Context, id string, number int, at time.Time) error
	// VersionEntries returns the entry flows of every version that was
	// derived and parses.
	VersionEntries(ctx context.Context) ([]VersionEntries, error)

	// Draft returns the draft of an integration, or ErrNotFound.
	Draft(ctx context.Context, id string) (Draft, error)
	// PutDraft stores the draft of its integration, replacing any.
	PutDraft(ctx context.Context, d Draft) error
	// DeleteDraft discards the draft of an integration and reports whether
	// there was one.
	DeleteDraft(ctx context.Context, id string) (bool, error)

	// Notes returns the notes of an integration, sorted by flow and step.
	Notes(ctx context.Context, id string) ([]Note, error)
	// PutNote stores the note of its target, replacing any.
	PutNote(ctx context.Context, n Note) error
	// PutAgentNote stores the note of its target, written by an agent,
	// unless the target has a note of a person, or, with onlyBy, a note that
	// is not by onlyBy: then it returns ErrNoteProtected and changes nothing.
	PutAgentNote(ctx context.Context, n Note, onlyBy string) error
	// DeleteNote deletes the note of a target, if there is one.
	DeleteNote(ctx context.Context, id, flow, step string) error

	// FlowTotals returns the cumulative counts of every flow.
	FlowTotals(ctx context.Context) ([]FlowTotal, error)
	// Checkpoints returns the last counts seen per instance and flow.
	Checkpoints(ctx context.Context) ([]Checkpoint, error)
	// Apply stores a batch in one transaction.
	Apply(ctx context.Context, b Batch) error
	// Stats returns the minutes of [from, to) of an integration in which
	// something was recorded, oldest first: its IntegrationCounts and its
	// in-flight gauge.
	Stats(ctx context.Context, id string, from, to time.Time) ([]Bucket, error)
	// FlowStats returns the minutes of [from, to) of one flow in which
	// something was recorded, oldest first.
	FlowStats(ctx context.Context, id, flow string, from, to time.Time) ([]Bucket, error)
	// PruneStats removes the minutes before the given time.
	PruneStats(ctx context.Context, before time.Time) error
	// Close releases the store. Nothing may be called after it.
	Close() error
}
