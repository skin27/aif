// Package store keeps what the Factory must remember across restarts:
// integrations with their versions, cumulative counts, per-minute rollups and
// the last counts seen per runtime instance.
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
	Gauges []MinuteGauge
	// DropInstances removes the checkpoints of instances that are gone. It is
	// applied before Checkpoints.
	DropInstances []InstanceKey
	// Checkpoints replace what the store has for their instance and flow.
	Checkpoints []Checkpoint
	Touches     []Touch
}

// Empty reports whether the batch holds nothing to write.
func (b *Batch) Empty() bool {
	return len(b.Totals) == 0 && len(b.Counts) == 0 && len(b.Gauges) == 0 &&
		len(b.DropInstances) == 0 && len(b.Checkpoints) == 0 && len(b.Touches) == 0
}

// Bucket is one minute of an integration, summed over its flows.
type Bucket struct {
	Start       time.Time
	Processed   int64
	Failed      int64
	InFlightMax int64
}

// Store is the persistence of the Factory. Every method is safe for
// concurrent use.
type Store interface {
	// CreateIntegration stores the integration and source as its version
	// in.Version. It returns ErrExists when the id is taken.
	CreateIntegration(ctx context.Context, in Integration, source string) error
	// Integrations returns every integration, sorted by id.
	Integrations(ctx context.Context) ([]Integration, error)
	// SetDesired changes the desired state. It returns ErrNotFound for an
	// unknown id.
	SetDesired(ctx context.Context, id string, desired DesiredState, at time.Time) error
	// Source returns the DIL document of a version, or ErrNotFound.
	Source(ctx context.Context, id string, version int) (string, error)
	// FlowTotals returns the cumulative counts of every flow.
	FlowTotals(ctx context.Context) ([]FlowTotal, error)
	// Checkpoints returns the last counts seen per instance and flow.
	Checkpoints(ctx context.Context) ([]Checkpoint, error)
	// Apply stores a batch in one transaction.
	Apply(ctx context.Context, b Batch) error
	// Stats returns the minutes of [from, to) in which something was
	// recorded, oldest first.
	Stats(ctx context.Context, id string, from, to time.Time) ([]Bucket, error)
	// PruneStats removes the minutes before the given time.
	PruneStats(ctx context.Context, before time.Time) error
	// Close releases the store. Nothing may be called after it.
	Close() error
}
