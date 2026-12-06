package fleet

import (
	"context"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// TestTracingProfile: every integration records all by default; a profile
// that is set is applied to the orchestrator (which replaces the runtimes
// for it), kept across a restart, and setting the same again applies
// nothing; the history of each instance comes from its status.
func TestTracingProfile(t *testing.T) {
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), configure: persisted}
	r.open()
	rt := newFakeRuntime(t)
	rt.set(func(r *fakeRuntime) {
		r.base["history"] = map[string]any{"segments": 2, "bytes": 1048576, "records": 10, "dropped": 0, "failed": false,
			"oldest": "2026-12-06T08:00:00Z"}
	})
	r.create("orders", store.DesiredRunning)
	if specs := r.orch.specs(); len(specs) != 1 || specs[0].Tracing != store.TraceAll {
		t.Fatalf("specs = %+v", specs)
	}
	r.event("orders", running("orders", rt.srv.URL, r.clock.Now(), 0))
	r.poll()
	d := r.detail("orders")
	if d.Tracing.Profile != "all" || len(d.Tracing.Instances) != 1 || d.Tracing.Instances[0].Bytes != 1048576 ||
		!d.Tracing.Instances[0].Oldest.Equal(time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)) || d.Tracing.Instances[0].Instance != "orders-0" {
		t.Errorf("tracing = %+v", d.Tracing)
	}

	got, err := r.f.SetTracing(context.Background(), "orders", store.TraceMarked)
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile != "marked" {
		t.Errorf("set = %+v", got)
	}
	specs := r.orch.specs()
	if last := specs[len(specs)-1]; last.Tracing != orchestrator.TraceMarked || last.Replicas != 1 {
		t.Errorf("applied = %+v", last)
	}
	applied := len(specs)
	if _, err := r.f.SetTracing(context.Background(), "orders", store.TraceMarked); err != nil {
		t.Fatal(err)
	}
	if len(r.orch.specs()) != applied {
		t.Error("the same profile was applied again")
	}
	if _, err := r.f.SetTracing(context.Background(), "orders", "sometimes"); err == nil {
		t.Error("a profile that is none")
	}
	if _, err := r.f.SetTracing(context.Background(), "nope", "off"); err == nil {
		t.Error("the profile of an integration that does not exist")
	}

	r.reopen()
	if p, err := r.f.TraceProfile("orders"); err != nil || p != "marked" {
		t.Errorf("after a restart: %q, %v", p, err)
	}
	r.f.applyAll(context.Background())
	if specs := r.orch.specs(); specs[len(specs)-1].Tracing != "marked" {
		t.Errorf("applied after a restart = %+v", specs[len(specs)-1])
	}
}
