package trace

import (
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
)

// next returns the next event of a stream, or fails after a while.
func next(t *testing.T, sub *Subscription) Event {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			t.Fatal("the stream ended")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

// quiet checks that no event comes for a while.
func quiet(t *testing.T, sub *Subscription, d time.Duration) {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if ok {
			t.Fatalf("an unexpected event: %+v %+v %+v", ev, ev.Summary, ev.Gap)
		}
	case <-time.After(d):
	}
}

// waitFor waits until cond holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestStreamAppends: from the moment a stream opens, every execution that
// ends on an instance is sent once, with its replayed flag; what ended
// before is not; the filters hold.
func TestStreamAppends(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	r.add(execution("old", "m0", "intake", "completed", t0)...)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", Version: 2, URL: r.srv.URL})

	all, err := e.svc.Subscribe("orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	failedOnly, err := e.svc.Subscribe("orders", Filter{Status: "failed"})
	if err != nil {
		t.Fatal(err)
	}
	// The follower has its cursor at the end once it asked.
	waitFor(t, "the first look", func() bool { return strings.Contains(strings.Join(r.asked(), " "), "after=end") })
	r.add(execution("x.1", "m1", "intake", "failed", t0.Add(time.Second))...)
	r.add(difTransition{ID: "x.2", Exec: "x.2", MessageID: "m1", Flow: "intake", Status: "replayed", Time: t0.Add(2 * time.Second)})
	r.add(execution("x.2", "m1", "intake", "completed", t0.Add(2*time.Second))[1:]...)

	first := next(t, all)
	if first.Kind != EventAppended || first.Summary.MessageID != "m1" || first.Summary.Status != "failed" || first.Summary.Version != 2 ||
		first.Summary.Replayed || first.Summary.FailedAt != "intake/charge" {
		t.Fatalf("first = %+v", first.Summary)
	}
	second := next(t, all)
	if second.Summary.Status != "completed" || !second.Summary.Replayed {
		t.Errorf("second = %+v", second.Summary)
	}
	if ev := next(t, failedOnly); ev.Summary.Status != "failed" {
		t.Errorf("the failed-only stream got %+v", ev.Summary)
	}
	quiet(t, failedOnly, 100*time.Millisecond)
	quiet(t, all, 100*time.Millisecond)

	// A stream by step reads every transition.
	byStep, err := e.svc.Subscribe("orders", Filter{Step: "charge"})
	if err != nil {
		t.Fatal(err)
	}
	// Once the follower reads every transition (a look without a status).
	waitFor(t, "a look at every transition", func() bool {
		for _, q := range r.asked() {
			if strings.Contains(q, "after=") && !strings.Contains(q, "status=") {
				return true
			}
		}
		return false
	})
	r.add(execution("x.3", "m3", "intake", "completed", t0.Add(3*time.Second))...)
	r.add(difTransition{ID: "y", Exec: "y", MessageID: "m4", Flow: "intake", Step: "other", Status: "completed", Time: t0},
		difTransition{ID: "y-e", Exec: "y", MessageID: "m4", Flow: "intake", Status: "exchange.completed", Time: t0})
	if ev := next(t, byStep); ev.Summary.MessageID != "m3" {
		t.Errorf("by step = %+v", ev.Summary)
	}
	quiet(t, byStep, 150*time.Millisecond)
}

// TestStreamGaps: a gap when the history dropped what was not read yet
// (DIF's 410 with oldest), and when an instance is replaced; a new
// instance is followed from its start.
func TestStreamGaps(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod-a", URL: r.srv.URL})
	sub, err := e.svc.Subscribe("orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first look", func() bool { return strings.Contains(strings.Join(r.asked(), " "), "after=end") })
	// The history drops more than was read: a gap, then on from the oldest.
	r.mu.Lock()
	r.log = append(r.log, execution("lost", "m1", "intake", "completed", t0)...)
	r.log = append(r.log, execution("kept", "m2", "intake", "completed", t0)...)
	r.oldest = 3
	r.mu.Unlock()
	if ev := next(t, sub); ev.Kind != EventGap || ev.Gap.Instance != "pod-a" || ev.Gap.Reason != GapExpired {
		t.Fatalf("gap = %+v %+v", ev, ev.Gap)
	}
	if ev := next(t, sub); ev.Kind != EventAppended || ev.Summary.MessageID != "m2" {
		t.Fatalf("after the gap = %+v", ev.Summary)
	}

	// The instance is replaced by another: a gap for the one that went; the
	// new one is read from its start.
	b := newFakeRuntime(t)
	b.add(execution("b.1", "m3", "intake", "completed", t0)...)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod-b", URL: b.srv.URL})
	if ev := next(t, sub); ev.Kind != EventGap || ev.Gap.Instance != "pod-a" || ev.Gap.Reason != GapReplaced {
		t.Fatalf("gap = %+v %+v", ev, ev.Gap)
	}
	if ev := next(t, sub); ev.Kind != EventAppended || ev.Summary.MessageID != "m3" || ev.Summary.Instance != "pod-b" {
		t.Fatalf("of the new instance = %+v", ev.Summary)
	}

	// A history replaced under the same name (a cursor it does not know):
	// a gap, and on from its end.
	b.mu.Lock()
	b.foreign = true
	b.mu.Unlock()
	if ev := next(t, sub); ev.Kind != EventGap || ev.Gap.Instance != "pod-b" || ev.Gap.Reason != GapReplaced {
		t.Fatalf("gap = %+v %+v", ev, ev.Gap)
	}
}

// TestStreamStopsFollowing: the router follows an integration while a
// stream of it is open, and asks its instances no more once the last one
// closed; a stream of an integration that does not exist is refused.
func TestStreamStopsFollowing(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: r.srv.URL})
	if e.svc.Following("orders") {
		t.Fatal("following before any stream")
	}
	one, err := e.svc.Subscribe("orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	two, err := e.svc.Subscribe("orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first look", func() bool { return len(r.asked()) > 0 })
	one.Close()
	one.Close() // twice is once
	if !e.svc.Following("orders") {
		t.Fatal("stopped following with a stream open")
	}
	two.Close()
	if e.svc.Following("orders") {
		t.Fatal("still following after the last stream closed")
	}
	time.Sleep(60 * time.Millisecond) // a look that had begun ends
	before := len(r.asked())
	time.Sleep(150 * time.Millisecond)
	if after := len(r.asked()); after != before {
		t.Errorf("the instance was asked %d times after the last stream closed", after-before)
	}
	if _, ok := <-two.Events(); ok {
		t.Error("a closed stream has events")
	}
	if _, err := e.svc.Subscribe("nope", Filter{}); err == nil {
		t.Error("a stream of an integration that does not exist")
	}

	// Close ends every stream.
	three, err := e.svc.Subscribe("orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Close()
	select {
	case _, ok := <-three.Events():
		if ok {
			t.Error("an event after Close")
		}
	case <-time.After(time.Second):
		t.Error("Close did not end the stream")
	}
	if _, err := e.svc.Subscribe("orders", Filter{}); err == nil {
		t.Error("a stream after Close")
	}
}
