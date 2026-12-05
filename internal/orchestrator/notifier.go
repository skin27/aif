package orchestrator

import (
	"context"
	"sort"
	"sync"
)

// Notifier turns "the instances of integration X changed" into the Events of
// an Orchestrator, with the merging Events promises. An implementation marks
// an integration with Changed whenever anything about its instances changed;
// the Notifier asks for the instances only when it can deliver them, so an
// event always holds the present state and memory is bounded by the number
// of integrations.
type Notifier struct {
	snapshot func(integrationID string) []Instance
	events   chan Event
	wake     chan struct{}

	mu    sync.Mutex
	dirty map[string]struct{}
}

// NewNotifier returns a Notifier that reads instances with snapshot, which
// must be safe to call from the goroutine of Run.
func NewNotifier(snapshot func(integrationID string) []Instance) *Notifier {
	return &Notifier{
		snapshot: snapshot,
		events:   make(chan Event),
		wake:     make(chan struct{}, 1),
		dirty:    make(map[string]struct{}),
	}
}

// Events is the channel for Orchestrator.Events. Run closes it.
func (n *Notifier) Events() <-chan Event { return n.events }

// Changed marks the instances of an integration as changed. It never blocks.
func (n *Notifier) Changed(integrationID string) {
	n.mu.Lock()
	n.dirty[integrationID] = struct{}{}
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// Run delivers events until ctx is done, then closes the channel. The owner
// starts it in a goroutine and waits for it.
func (n *Notifier) Run(ctx context.Context) {
	defer close(n.events)
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.wake:
		}
		for _, id := range n.take() {
			select {
			case <-ctx.Done():
				return
			case n.events <- Event{IntegrationID: id, Instances: n.snapshot(id)}:
			}
		}
	}
}

func (n *Notifier) take() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	ids := make([]string, 0, len(n.dirty))
	for id := range n.dirty {
		ids = append(ids, id)
	}
	clear(n.dirty)
	sort.Strings(ids)
	return ids
}
