package agent

import (
	"context"
	"sync"
)

// Turn is a turn of the assistant that runs on the Factory, whoever reads
// it. Its events are kept until it ends, so that a reader that is slow, or
// starts late, misses none.
type Turn struct {
	// MessageID is the id of the assistant's message the turn makes.
	MessageID string
	// payloads says whether the owner who sent the turn's message has
	// access to payloads: a replay proposed in it may then set or remove
	// headers.
	payloads bool

	mu     sync.Mutex
	events []Event
	done   bool
	wake   chan struct{} // closed and replaced on every event and at the end
}

func newTurn(messageID string) *Turn {
	return &Turn{MessageID: messageID, wake: make(chan struct{})}
}

func (t *Turn) emit(e Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, e)
	close(t.wake)
	t.wake = make(chan struct{})
}

func (t *Turn) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done = true
	close(t.wake)
	t.wake = make(chan struct{})
}

// Next returns event i, waiting for it until ctx is done. It returns false
// when the turn ended before event i, or ctx is done.
func (t *Turn) Next(ctx context.Context, i int) (Event, bool) {
	for {
		t.mu.Lock()
		if i < len(t.events) {
			e := t.events[i]
			t.mu.Unlock()
			return e, true
		}
		if t.done {
			t.mu.Unlock()
			return Event{}, false
		}
		wake := t.wake
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return Event{}, false
		case <-wake:
		}
	}
}

// Wait waits until the turn ended or ctx is done, and reports whether it
// ended.
func (t *Turn) Wait(ctx context.Context) bool {
	for {
		t.mu.Lock()
		if t.done {
			t.mu.Unlock()
			return true
		}
		wake := t.wake
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-wake:
		}
	}
}

// Events returns the events so far.
func (t *Turn) Events() []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Event(nil), t.events...)
}
