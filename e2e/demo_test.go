//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDemo is the demo of slice 1: a ticker integration seeded from a file
// runs and counts; Stop freezes it and Play resumes it; a killed runtime is
// noticed and comes back; a restart of the Factory keeps the totals; a
// document dif cannot run reads failed.
func TestDemo(t *testing.T) {
	data := t.TempDir()
	seed, err := filepath.Abs(filepath.Join("testdata", "ticker.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := startFactory(t, data, "--seed", "ticker="+seed)
	ev := f.events()

	// Running within 15 s, and counting.
	s := ev.await("ticker", "running", 15*time.Second, func(s summary) bool { return s.State == "running" })
	if s.DesiredState != "running" || s.Replicas.Desired != 1 || s.Replicas.Ready != 1 || s.Reason != "" || s.Version != 1 {
		t.Errorf("running summary: %+v", s)
	}
	first := s.Counters.Processed
	ev.await("ticker", "processed to rise", 10*time.Second, func(s summary) bool { return s.Counters.Processed >= first+3 })

	// Stop: stopped, nothing in flight, totals kept, no runtime process.
	var stopping summary
	f.do(http.MethodPost, "/api/integrations/ticker/stop", nil, http.StatusAccepted, &stopping)
	if stopping.DesiredState != "stopped" {
		t.Errorf("stop answered %+v", stopping)
	}
	stopped := ev.await("ticker", "stopped", 20*time.Second, func(s summary) bool { return s.State == "stopped" })
	if stopped.Counters.InFlight != 0 || stopped.Replicas.Desired != 0 || stopped.Replicas.Ready != 0 || stopped.Reason != "" {
		t.Errorf("stopped summary: %+v", stopped)
	}
	if stopped.Counters.Processed < stopping.Counters.Processed || stopped.Counters.Processed < first+3 {
		t.Errorf("totals not kept on stop: %d", stopped.Counters.Processed)
	}
	if pids := f.runtimes(); len(pids) != 0 {
		t.Errorf("runtime processes after stop: %v", pids)
	}
	// After a graceful stop nearly everything the runtime did is counted,
	// and never more.
	if processed, logged := notOverCounted(t, f, data, "ticker"); processed < logged-1 {
		t.Errorf("under-counted after a graceful stop: processed %d, the runtime logged %d", processed, logged)
	}
	time.Sleep(1500 * time.Millisecond)
	if got := f.get("ticker"); got.Counters.Processed != stopped.Counters.Processed || got.UpdatedAt != stopped.UpdatedAt {
		t.Errorf("a stopped integration changed: %+v, then %+v", stopped, got)
	}

	// Play: running again, counting on from the old total.
	var playing summary
	f.do(http.MethodPost, "/api/integrations/ticker/play", nil, http.StatusAccepted, &playing)
	if playing.DesiredState != "running" || playing.Counters.Processed != stopped.Counters.Processed {
		t.Errorf("play answered %+v", playing)
	}
	ev.await("ticker", "running after play", 15*time.Second, func(s summary) bool { return s.State == "running" })
	resumed := ev.await("ticker", "processed above the stopped total", 10*time.Second, func(s summary) bool {
		return s.Counters.Processed > stopped.Counters.Processed+1
	})

	// Kill the runtime: noticed within 5 s, with a reason, and back.
	pids := f.runtimes()
	if len(pids) != 1 {
		t.Fatalf("runtime processes: %v, want one", pids)
	}
	proc, err := os.FindProcess(pids[0])
	if err != nil {
		t.Fatal(err)
	}
	killed := time.Now()
	if err := proc.Kill(); err != nil {
		t.Fatal(err)
	}
	down := ev.await("ticker", "the summary to leave running", 5*time.Second, func(s summary) bool { return s.State != "running" })
	t.Logf("a killed runtime was noticed after %v: %s (%s)", time.Since(killed).Round(time.Millisecond), down.State, down.Reason)
	if down.Reason == "" {
		t.Errorf("no reason after a kill: %+v", down)
	}
	back := ev.await("ticker", "running after the kill", 20*time.Second, func(s summary) bool { return s.State == "running" })
	if back.Counters.Processed < resumed.Counters.Processed {
		t.Errorf("processed went down across a kill: %d, then %d", resumed.Counters.Processed, back.Counters.Processed)
	}
	beforeRestart := ev.await("ticker", "processed to rise after the kill", 10*time.Second, func(s summary) bool {
		return s.Counters.Processed > back.Counters.Processed
	})
	notOverCounted(t, f, data, "ticker")
	ev.check()

	// Stop the Factory and start it again on the same data: the totals stay.
	f.stop()
	if !ev.ended(5 * time.Second) {
		t.Error("the event stream did not end when the Factory stopped")
	}
	loggedBeforeRestart := ticks(t, data, "ticker")
	f = startFactory(t, data, "--seed", "ticker="+seed)
	after := f.get("ticker")
	if after.Counters.Processed < beforeRestart.Counters.Processed {
		t.Errorf("processed after a restart of the Factory = %d, below %d", after.Counters.Processed, beforeRestart.Counters.Processed)
	}
	ev = f.events()
	ev.await("ticker", "running after a restart of the Factory", 15*time.Second, func(s summary) bool { return s.State == "running" })
	ev.await("ticker", "processed to rise after a restart", 10*time.Second, func(s summary) bool {
		return s.Counters.Processed > after.Counters.Processed
	})
	processed, logged := notOverCounted(t, f, data, "ticker")
	t.Logf("counted %d of the %d messages the runtimes logged; %d were logged when the Factory stopped", processed, logged, loggedBeforeRestart)
	var list struct {
		Integrations []summary `json:"integrations"`
	}
	f.do(http.MethodGet, "/api/integrations", nil, http.StatusOK, &list)
	if len(list.Integrations) != 1 {
		t.Errorf("the seed made %d integrations on a second start, want 1", len(list.Integrations))
	}

	// A document dif cannot run: failed, with a reason.
	var created summary
	f.do(http.MethodPost, "/api/integrations", map[string]string{
		"name":   "Broken",
		"source": `{"dil": {"integrations": {}}}`,
	}, http.StatusCreated, &created)
	if created.ID != "broken" || created.State != "stopped" || created.DesiredState != "stopped" {
		t.Errorf("created: %+v", created)
	}
	f.do(http.MethodPost, "/api/integrations/broken/play", nil, http.StatusAccepted, nil)
	failed := ev.await("broken", "failed", 15*time.Second, func(s summary) bool { return s.State == "failed" })
	t.Logf("a document dif cannot run: %s", failed.Reason)
	if failed.Reason == "" {
		t.Error("failed without a reason")
	}
	ev.check()
	f.stop()
}
