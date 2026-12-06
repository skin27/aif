package api

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// cet is a zone that is not UTC, so that a test sees times converted.
var cet = time.FixedZone("CET", 3600)

// discard is a logger that writes nothing.
var discard = slog.New(slog.DiscardHandler)

type statsCall struct {
	id      string
	flow    string
	minutes int
}

// fakeFleet is an in-memory Fleet that records what it is asked.
type fakeFleet struct {
	mu      sync.Mutex
	details map[string]fleet.Detail
	err     error // when set, every call that can fail returns it
	buckets []store.Bucket

	created []fleet.NewIntegration
	played  []string
	stopped []string
	stats   []statsCall
}

func newFakeFleet(details ...fleet.Detail) *fakeFleet {
	f := &fakeFleet{details: make(map[string]fleet.Detail)}
	for _, d := range details {
		f.details[d.ID] = d
	}
	return f
}

func (f *fakeFleet) List() []fleet.Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fleet.Summary, 0, len(f.details))
	for _, d := range f.details {
		out = append(out, d.Summary)
	}
	fleet.SortSummaries(out)
	return out
}

func (f *fakeFleet) Get(id string) (fleet.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return fleet.Detail{}, f.err
	}
	d, ok := f.details[id]
	if !ok {
		return fleet.Detail{}, fmt.Errorf("integration %q: %w", id, fleet.ErrNotFound)
	}
	return d, nil
}

func (f *fakeFleet) Create(_ context.Context, n fleet.NewIntegration) (fleet.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, n)
	if f.err != nil {
		return fleet.Detail{}, f.err
	}
	if _, ok := f.details[n.ID]; ok {
		return fleet.Detail{}, fmt.Errorf("integration %q: %w", n.ID, fleet.ErrExists)
	}
	at := time.Date(2026, 12, 5, 21, 0, 0, 0, cet)
	d := fleet.Detail{
		Summary: fleet.Summary{
			ID: n.ID, Name: n.Name, Desired: n.Desired, State: fleet.StateStopped,
			Version: 1, UpdatedAt: at,
		},
		CreatedAt: at,
	}
	f.details[n.ID] = d
	return d, nil
}

func (f *fakeFleet) setDesired(id string, desired store.DesiredState, calls *[]string) (fleet.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*calls = append(*calls, id)
	if f.err != nil {
		return fleet.Summary{}, f.err
	}
	d, ok := f.details[id]
	if !ok {
		return fleet.Summary{}, fmt.Errorf("integration %q: %w", id, fleet.ErrNotFound)
	}
	d.Desired = desired
	if desired == store.DesiredRunning {
		d.State = fleet.StateStarting
	} else {
		d.State = fleet.StateStopping
	}
	f.details[id] = d
	return d.Summary, nil
}

func (f *fakeFleet) Play(_ context.Context, id string) (fleet.Summary, error) {
	return f.setDesired(id, store.DesiredRunning, &f.played)
}

func (f *fakeFleet) Stop(_ context.Context, id string) (fleet.Summary, error) {
	return f.setDesired(id, store.DesiredStopped, &f.stopped)
}

func (f *fakeFleet) Stats(_ context.Context, id, flow string, minutes int) ([]store.Bucket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stats = append(f.stats, statsCall{id, flow, minutes})
	if f.err != nil {
		return nil, f.err
	}
	if _, ok := f.details[id]; !ok {
		return nil, fmt.Errorf("integration %q: %w", id, fleet.ErrNotFound)
	}
	return f.buckets, nil
}

// ordersDetail is an integration that ran: it has a reason, times, a flow
// with durations, one without, and instances with and without a start.
func ordersDetail() fleet.Detail {
	at := time.Date(2026, 12, 5, 21, 10, 4, 114000000, cet)
	return fleet.Detail{
		Summary: fleet.Summary{
			ID: "orders", Name: "Orders", Desired: store.DesiredRunning, State: fleet.StateDegraded,
			Reason: "the runtime does not answer", Version: 3, ReplicasDesired: 1, ReplicasReady: 0,
			Counters:        fleet.Counters{Processed: 42, Failed: 2, InFlight: 1},
			LastProcessedAt: at, LastFailedAt: at, UpdatedAt: at,
		},
		Flows: []fleet.Flow{
			{
				ID: "intake", State: "started", Source: "ready",
				Counters:        fleet.Counters{Processed: 40, Failed: 2, InFlight: 1},
				LastProcessedAt: at, LastFailedAt: at,
				HasDurations: true, MeanDurationMs: 0.5, MaxDurationMs: 2, LastDurationMs: 0.25,
			},
			{ID: "quiet", State: "unknown"},
		},
		Instances: []fleet.Instance{
			{ID: "orders-0", State: fleet.InstanceUnreachable, StartedAt: at, Restarts: 2, Reason: "no answer"},
			{ID: "orders-1", State: fleet.InstanceStarting},
		},
		CreatedAt: at,
	}
}

// billingDetail is an integration that never ran.
func billingDetail() fleet.Detail {
	at := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)
	return fleet.Detail{
		Summary: fleet.Summary{
			ID: "billing", Name: "Billing", Desired: store.DesiredStopped, State: fleet.StateStopped,
			Version: 1, UpdatedAt: at,
		},
		CreatedAt: at,
	}
}
