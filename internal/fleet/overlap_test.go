package fleet

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

func newRigWith(t *testing.T, status StatusClient) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), status: status}
	r.open()
	return r
}

// heldClient answers its first request only when released, with an older
// count than every later request gets: the answer of a slow request that
// arrives after a newer one.
type heldClient struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (c *heldClient) Status(ctx context.Context, _ string) (runtime.Status, error) {
	completed := int64(12)
	if c.calls.Add(1) == 1 {
		close(c.started)
		select {
		case <-c.release:
		case <-ctx.Done():
			return runtime.Status{}, ctx.Err()
		}
		completed = 10
	}
	return runtime.Status{Ready: true, Started: true, Flows: []runtime.Flow{
		{ID: "ticker", State: "started", Source: "ready", Completed: completed},
	}}, nil
}

// TestOverlappingPollsDoNotOverCount polls an instance from the poll loop
// and from Stop at the same time, with the older answer arriving last. A
// count below the last one reads as a runtime that started again, so taking
// the late answer in after the newer one would add its whole count again.
func TestOverlappingPollsDoNotOverCount(t *testing.T) {
	client := &heldClient{started: make(chan struct{}), release: make(chan struct{})}
	r := newRigWith(t, client)
	r.create("ticker", store.DesiredRunning)
	r.event("ticker", running("ticker", "http://runtime.invalid", r.clock.Now(), 0))

	var wg sync.WaitGroup
	wg.Go(r.poll)
	<-client.started

	stopped := make(chan error, 1)
	go func() {
		_, err := r.f.Stop(context.Background(), "ticker")
		stopped <- err
	}()
	select {
	case err := <-stopped:
		stopped <- err // Stop did not wait for the poll in flight
	case <-time.After(100 * time.Millisecond):
	}
	close(client.release)
	wg.Wait()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if got := r.summary("ticker").Counters.Processed; got != 12 {
		t.Errorf("processed = %d, want 12: the runtime completed 12", got)
	}
}
