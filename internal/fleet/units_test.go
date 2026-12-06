package fleet

import (
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

func TestDelta(t *testing.T) {
	tests := []struct {
		name          string
		last, current int64
		want          int64
	}{
		{"nothing new", 5, 5, 0},
		{"more", 5, 8, 3},
		{"from zero", 0, 4, 4},
		{"the runtime started again and counts from zero", 9, 2, 2},
		{"started again and has counted nothing yet", 9, 0, 0},
		{"started again and passed the old count", 3, 3, 0}, // indistinguishable from no change: counted as none
		{"a negative count is zero", 4, -1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := delta(tt.last, tt.current); got != tt.want {
				t.Errorf("delta(%d, %d) = %d, want %d", tt.last, tt.current, got, tt.want)
			}
		})
	}
}

// TestAccumulation follows the counts of one flow through a sequence of
// polls and checks the total after each: totals never go down.
func TestAccumulation(t *testing.T) {
	type poll struct{ completed, failed, wantProcessed, wantFailed int64 }
	tests := []struct {
		name  string
		polls []poll
	}{
		{"steady", []poll{{1, 0, 1, 0}, {3, 0, 3, 0}, {3, 1, 3, 1}, {10, 2, 10, 2}}},
		{"a reset in the middle", []poll{{5, 1, 5, 1}, {7, 1, 7, 1}, {2, 0, 9, 1}, {4, 3, 11, 4}}},
		{"two resets in a row", []poll{{6, 0, 6, 0}, {1, 0, 7, 0}, {0, 0, 7, 0}, {2, 0, 9, 0}}},
		{"failed resets alone", []poll{{4, 4, 4, 4}, {5, 1, 5, 5}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c counts
			var processed, failed int64
			for i, p := range tt.polls {
				dc, df := c.advance(p.completed, p.failed)
				processed += dc
				failed += df
				if processed != p.wantProcessed || failed != p.wantFailed {
					t.Fatalf("after poll %d: totals %d/%d, want %d/%d", i, processed, failed, p.wantProcessed, p.wantFailed)
				}
			}
		})
	}
}

func TestDeriveState(t *testing.T) {
	ready := Instance{ID: "a-0", State: InstanceReady}
	starting := Instance{ID: "a-0", State: InstanceStarting}
	unreachable := Instance{ID: "a-0", State: InstanceUnreachable, Reason: "the runtime does not answer on its monitor port"}
	unready := Instance{ID: "a-0", State: InstanceUnready, Reason: "the runtime reports that it is not ready"}
	exited := Instance{ID: "a-0", State: InstanceExited, Reason: "boom"}
	tests := []struct {
		name       string
		o          observation
		want       State
		wantReason string
	}{
		{"stopped, nothing runs", observation{Desired: store.DesiredStopped}, StateStopped, ""},
		{"stopped, a runtime drains", observation{Desired: store.DesiredStopped, Instances: []Instance{unready}}, StateStopping, ""},
		{"stopped, an exited instance is still listed", observation{Desired: store.DesiredStopped, Instances: []Instance{exited}}, StateStopping, ""},
		{"running wanted, nothing yet", observation{Desired: store.DesiredRunning}, StateStarting, ""},
		{"running wanted, starting", observation{Desired: store.DesiredRunning, Instances: []Instance{starting}}, StateStarting, ""},
		{"running", observation{Desired: store.DesiredRunning, Instances: []Instance{ready}, Ran: true}, StateRunning, ""},
		{"ready on the first look", observation{Desired: store.DesiredRunning, Instances: []Instance{ready}}, StateRunning, ""},
		{"ran, now unreachable", observation{Desired: store.DesiredRunning, Instances: []Instance{unreachable}, Ran: true}, StateDegraded, unreachable.Reason},
		{"ran, now not ready", observation{Desired: store.DesiredRunning, Instances: []Instance{unready}, Ran: true}, StateDegraded, unready.Reason},
		{"a source failed", observation{Desired: store.DesiredRunning, Instances: []Instance{ready}, Ran: true, FailedSource: "orders"}, StateDegraded, "the source of flow orders failed"},
		{"ran, then no instance", observation{Desired: store.DesiredRunning, Ran: true}, StateDegraded, "no runtime instance runs"},
		{"exited", observation{Desired: store.DesiredRunning, Instances: []Instance{exited}, Failure: "boom"}, StateFailed, "boom"},
		{"started again after an exit, not ready yet", observation{Desired: store.DesiredRunning, Instances: []Instance{starting}, Failure: "boom"}, StateFailed, "boom"},
		{"could not be started", observation{Desired: store.DesiredRunning, Failure: "no binary"}, StateFailed, "no binary"},
		{"one of two ready", observation{Desired: store.DesiredRunning, Ran: true, Instances: []Instance{
			{ID: "a-0", State: InstanceReady}, {ID: "a-1", State: InstanceUnreachable, Reason: "silent"},
		}}, StateDegraded, "instance a-1: silent"},
		{"scaling up: one ready, two starting", observation{Desired: store.DesiredRunning, Ran: true, Instances: []Instance{
			{ID: "a-0", State: InstanceReady}, {ID: "a-1", State: InstanceStarting}, {ID: "a-2", State: InstanceStarting},
		}}, StateRunning, ""},
		{"scaling down: the one removed does not answer", observation{Desired: store.DesiredRunning, Ran: true, Instances: []Instance{
			{ID: "a-0", State: InstanceReady}, {ID: "a-1", State: InstanceUnready, Reason: "the runtime is stopping", removing: true},
		}}, StateRunning, ""},
		{"rolling out: only the replaced version is ready, and serves", observation{Desired: store.DesiredRunning, Deployed: 2, Instances: []Instance{
			{ID: "a-0", Version: 1, State: InstanceReady}, {ID: "a-1", Version: 2, State: InstanceStarting},
		}}, StateRunning, ""},
		{"rolling out: the replaced one is removed", observation{Desired: store.DesiredRunning, Deployed: 2, Instances: []Instance{
			{ID: "a-0", Version: 1, State: InstanceReady, removing: true}, {ID: "a-1", Version: 2, State: InstanceStarting},
		}}, StateStarting, ""},
		{"a singleton rolling out: the old one is about to stop", observation{Desired: store.DesiredRunning, Deployed: 2, Instances: []Instance{
			{ID: "a-0", Version: 1, State: InstanceUnready, Reason: "the runtime runs version 1, not the deployed version"},
		}}, StateStarting, ""},
		{"rolling out: one of the new version ready", observation{Desired: store.DesiredRunning, Deployed: 2, Ran: true, Instances: []Instance{
			{ID: "a-0", Version: 1, State: InstanceReady}, {ID: "a-1", Version: 2, State: InstanceReady}, {ID: "a-2", Version: 2, State: InstanceStarting},
		}}, StateRunning, ""},
		{"rolling out: the old one exited", observation{Desired: store.DesiredRunning, Deployed: 2, Ran: true, Instances: []Instance{
			{ID: "a-0", Version: 1, State: InstanceExited, Reason: "gone"}, {ID: "a-1", Version: 2, State: InstanceReady},
		}}, StateRunning, ""},
		{"one was ready and is not", observation{Desired: store.DesiredRunning, Ran: true, Instances: []Instance{
			{ID: "a-0", State: InstanceReady}, {ID: "a-1", State: InstanceStarting}, {ID: "a-2", State: InstanceUnready, Reason: "not ready"},
		}}, StateDegraded, "instance a-2: not ready"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := deriveState(tt.o)
			if got != tt.want || reason != tt.wantReason {
				t.Errorf("deriveState = %s %q, want %s %q", got, reason, tt.want, tt.wantReason)
			}
		})
	}
}

func TestInstanceState(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	run := orchestrator.Instance{Phase: orchestrator.PhaseRunning, StartedAt: now.Add(-time.Second)}
	old := orchestrator.Instance{Phase: orchestrator.PhaseRunning, StartedAt: now.Add(-time.Hour)}
	tests := []struct {
		name       string
		in         orchestrator.Instance
		p          probe
		want       InstanceState
		wantReason string
	}{
		{"pending", orchestrator.Instance{Phase: orchestrator.PhasePending}, probe{}, InstanceStarting, ""},
		{"exited with a reason", orchestrator.Instance{Phase: orchestrator.PhaseExited, Reason: "exit status 1"}, probe{}, InstanceExited, "exit status 1"},
		{"exited without one", orchestrator.Instance{Phase: orchestrator.PhaseExited}, probe{}, InstanceExited, "the runtime exited"},
		{"stopping", orchestrator.Instance{Phase: orchestrator.PhaseStopping}, probe{ready: true}, InstanceUnready, "the runtime is stopping"},
		{"not asked yet", run, probe{}, InstanceStarting, ""},
		{"ready", run, probe{answered: true, ready: true, wasReady: true}, InstanceReady, ""},
		{"answers, not ready yet", run, probe{answered: true}, InstanceStarting, ""},
		{"was ready, is not", run, probe{answered: true, wasReady: true}, InstanceUnready, "the runtime reports that it is not ready"},
		{"drains", run, probe{answered: true, wasReady: true, stopping: true}, InstanceUnready, "the runtime is stopping"},
		{"one silence is not enough", run, probe{answered: true, ready: true, failures: 1}, InstanceReady, ""},
		{"silent after answering", run, probe{answered: true, failures: 2, lastError: "timeout"}, InstanceUnreachable, "the runtime does not answer on its monitor port: timeout"},
		{"silent at startup, within the grace", run, probe{failures: 5}, InstanceStarting, ""},
		{"silent past the grace", old, probe{failures: 5}, InstanceUnreachable, "the runtime does not answer on its monitor port"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := instanceState(tt.in, tt.p, now, 2, time.Minute)
			if got != tt.want || reason != tt.wantReason {
				t.Errorf("instanceState = %s %q, want %s %q", got, reason, tt.want, tt.wantReason)
			}
		})
	}
}

func TestFillBuckets(t *testing.T) {
	from := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	to := from.Add(4 * time.Minute)
	rows := []store.Bucket{
		{Start: from.Add(time.Minute), Processed: 3, Failed: 1, InFlightMax: 2},
		{Start: from.Add(3 * time.Minute), Processed: 5},
	}
	got := fillBuckets(rows, from, to)
	want := []int64{0, 3, 0, 5}
	if len(got) != len(want) {
		t.Fatalf("%d buckets, want %d", len(got), len(want))
	}
	for i, b := range got {
		if !b.Start.Equal(from.Add(time.Duration(i)*time.Minute)) || b.Processed != want[i] {
			t.Errorf("bucket %d = %+v, want start %v processed %d", i, b, from.Add(time.Duration(i)*time.Minute), want[i])
		}
	}
	if got[1].Failed != 1 || got[1].InFlightMax != 2 {
		t.Errorf("bucket 1 = %+v", got[1])
	}
	if n := len(fillBuckets(nil, from, from.Add(60*time.Minute))); n != 60 {
		t.Errorf("an empty hour has %d buckets, want 60", n)
	}
}

func TestStamp(t *testing.T) {
	local := time.FixedZone("CET", 3600)
	if got := stamp(time.Date(2026, 12, 5, 21, 10, 4, 114237400, local)); !got.Equal(time.Date(2026, 12, 5, 20, 10, 4, 114000000, time.UTC)) || got.Location() != time.UTC {
		t.Errorf("stamp = %v", got)
	}
	if got := stamp(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)); !got.IsZero() {
		t.Errorf("the zero time of a runtime = %v, want zero", got)
	}
}
