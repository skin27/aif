package fleet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

func TestARefusalIsLoggedOnceAndNotTriedAgain(t *testing.T) {
	r := newRig(t)
	r.orch.err = fmt.Errorf("id cannot name a directory: %w", orchestrator.ErrRefused)
	r.create("ticker", store.DesiredRunning)
	if got := r.summary("ticker"); got.State != StateFailed {
		t.Fatalf("state = %s, want failed", got.State)
	}
	for range 5 {
		r.f.retryUnapplied(context.Background())
	}
	if n := strings.Count(r.logs.String(), "desired state not applied"); n != 1 {
		t.Errorf("the refusal was logged %d times, want once:\n%s", n, r.logs.String())
	}
}

func TestATransientFailureIsLoggedOnceAndTriedAgain(t *testing.T) {
	r := newRig(t)
	r.orch.err = errors.New("busy")
	r.create("ticker", store.DesiredRunning)
	for range 5 {
		r.f.retryUnapplied(context.Background())
	}
	if n := strings.Count(r.logs.String(), "desired state not applied"); n != 1 {
		t.Errorf("the failure was logged %d times, want once:\n%s", n, r.logs.String())
	}
	r.orch.mu.Lock()
	r.orch.err = nil
	r.orch.mu.Unlock()
	r.f.retryUnapplied(context.Background())
	if len(r.orch.specs()) != 1 || !strings.Contains(r.logs.String(), "desired state applied") {
		t.Errorf("not applied after the failure went: %+v", r.orch.specs())
	}
}

// cancelingClient cancels the request of the caller of Stop while Stop
// polls, as a client that goes away does.
type cancelingClient struct{ cancel context.CancelFunc }

func (c cancelingClient) Status(context.Context, string) (runtime.Status, error) {
	c.cancel()
	return runtime.Status{Ready: true, Flows: []runtime.Flow{{ID: "ticker", State: "started", Completed: 1}}}, nil
}

func TestACommandIsCompletedWhenItsCallerGoes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := newRigWith(t, cancelingClient{cancel})
	r.create("ticker", store.DesiredRunning)
	r.event("ticker", running("ticker", "http://runtime.invalid", r.clock.Now(), 0))
	if _, err := r.f.Stop(ctx, "ticker"); err != nil {
		t.Fatal(err)
	}
	specs := r.orch.specs()
	if last := specs[len(specs)-1]; last.Replicas != 0 {
		t.Fatalf("the stop was not applied: %+v", specs)
	}
	r.event("ticker")

	// A Play whose caller is gone once the store took it.
	ctx2, cancel2 := context.WithCancel(context.Background())
	r.f.cfg.Store = cancelAfterWrite{Store: r.db, cancel: cancel2}
	if _, err := r.f.Play(ctx2, "ticker"); err != nil {
		t.Fatal(err)
	}
	specs = r.orch.specs()
	if last := specs[len(specs)-1]; last.Replicas != 1 {
		t.Fatalf("the play was not applied: %+v", specs)
	}
	if got := r.summary("ticker"); got.State != StateStarting {
		t.Errorf("after play: %s %q", got.State, got.Reason)
	}
}

// cancelAfterWrite cancels the caller's context as soon as a desired state
// is stored.
type cancelAfterWrite struct {
	store.Store
	cancel context.CancelFunc
}

func (s cancelAfterWrite) SetDesired(ctx context.Context, id string, desired store.DesiredState, at time.Time) error {
	err := s.Store.SetDesired(ctx, id, desired, at)
	s.cancel()
	return err
}

// TestCountingGoesOnFromACheckpoint restarts the fleet while the instance
// keeps its run, as a runtime that outlives the Factory does: counting goes
// on from the stored checkpoint, not from zero. Another run counts from
// zero.
func TestCountingGoesOnFromACheckpoint(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	t0 := r.clock.Now()
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	rt.set(func(rt *fakeRuntime) { rt.completed = 10 })
	r.poll()
	r.reopen()

	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	rt.set(func(rt *fakeRuntime) { rt.completed = 12 })
	r.poll()
	if got := r.summary("ticker").Counters.Processed; got != 12 {
		t.Fatalf("processed = %d after the same run went on, want 12", got)
	}

	r.event("ticker", running("ticker", rt.srv.URL, t0.Add(time.Minute), 1))
	rt.set(func(rt *fakeRuntime) { rt.completed = 3 })
	r.poll()
	if got := r.summary("ticker").Counters.Processed; got != 15 {
		t.Errorf("processed = %d after a new run counted 3, want 15", got)
	}
}

// TestAFailedWriteLosesNothing writes after a failed write: totals,
// minute counts and checkpoints of both rounds arrive.
func TestAFailedWriteLosesNothing(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	t0 := r.clock.Now()
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	rt.set(func(rt *fakeRuntime) { rt.completed = 4 })
	r.poll()
	r.db.failWrite()
	if err := r.f.flush(context.Background()); err == nil {
		t.Fatal("the failed write was not reported")
	}
	rt.set(func(rt *fakeRuntime) { rt.completed = 9 })
	r.poll()
	if err := r.f.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	if got := r.summary("ticker").Counters.Processed; got != 9 {
		t.Errorf("processed = %d after reopening, want 9", got)
	}
	buckets, err := r.f.Stats(context.Background(), "ticker", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, b := range buckets {
		sum += b.Processed
	}
	if sum != 9 {
		t.Errorf("the minute counts add up to %d, want 9", sum)
	}
	// The checkpoint arrived too: the same run goes on from 9.
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	r.poll()
	if got := r.summary("ticker").Counters.Processed; got != 9 {
		t.Errorf("processed = %d when the run went on from its checkpoint, want 9", got)
	}
}

// TestDrain stops every runtime at the end of the Factory, counts what they
// complete while they drain, and leaves the desired states alone.
func TestDrain(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	t0 := r.clock.Now()
	r.event("ticker", running("ticker", rt.srv.URL, t0, 0))
	r.poll()

	ctx, cancel := context.WithCancel(context.Background())
	run := make(chan error, 1)
	go func() { run <- r.f.Run(ctx) }()
	rt.set(func(rt *fakeRuntime) { rt.completed = 5 })
	drained := make(chan error, 1)
	go func() {
		dctx, dcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dcancel()
		drained <- r.f.Drain(dctx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		specs := r.orch.specs()
		if n := len(specs); n > 0 && specs[n-1].Replicas == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Drain did not stop the runtime: %+v", r.orch.specs())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := r.summary("ticker").Counters.Processed; got != 5 {
		t.Errorf("processed = %d before the stop, want the 5 completed until then", got)
	}
	// It drains, and completes three more before it exits.
	r.orch.events <- orchestrator.Event{IntegrationID: "ticker", Instances: []orchestrator.Instance{{
		ID: "ticker-0", IntegrationID: "ticker", Version: 1, Phase: orchestrator.PhaseStopping, StartedAt: t0, MonitorURL: rt.srv.URL,
	}}}
	rt.set(func(rt *fakeRuntime) { rt.completed = 8 })
	for r.summary("ticker").Counters.Processed != 8 {
		if time.Now().After(deadline) {
			t.Fatalf("what the runtime completed while draining was not counted: %+v", r.summary("ticker"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case err := <-drained:
		t.Fatalf("Drain returned while an instance was left: %v", err)
	default:
	}
	r.orch.events <- orchestrator.Event{IntegrationID: "ticker"}
	if err := <-drained; err != nil {
		t.Fatal(err)
	}
	r.f.retryUnapplied(context.Background())
	if specs := r.orch.specs(); specs[len(specs)-1].Replicas != 0 {
		t.Errorf("something was started after Drain: %+v", specs)
	}
	cancel()
	if err := <-run; err != nil {
		t.Fatal(err)
	}
	r.reopen()
	if got := r.summary("ticker"); got.Desired != store.DesiredRunning || got.Counters.Processed != 8 {
		t.Errorf("after the restart: %+v", got)
	}
}

func TestDrainGivesUpAtItsDeadline(t *testing.T) {
	r := newRig(t)
	rt := newFakeRuntime(t)
	r.create("ticker", store.DesiredRunning)
	r.event("ticker", running("ticker", rt.srv.URL, r.clock.Now(), 0))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := r.f.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
}
