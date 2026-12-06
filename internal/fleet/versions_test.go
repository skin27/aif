package fleet

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// flowsClient answers every instance with the counts a test sets, per URL
// and flow.
type flowsClient struct {
	mu     sync.Mutex
	counts map[string]map[string][2]int64 // url -> flow -> completed, in flight
}

func newFlowsClient() *flowsClient {
	return &flowsClient{counts: make(map[string]map[string][2]int64)}
}

func (c *flowsClient) set(url, flow string, completed, inFlight int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts[url] == nil {
		c.counts[url] = make(map[string][2]int64)
	}
	c.counts[url][flow] = [2]int64{completed, inFlight}
}

func (c *flowsClient) Status(_ context.Context, url string) (runtime.Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := runtime.Status{Ready: true, Started: true}
	for flow, n := range c.counts[url] {
		st.Flows = append(st.Flows, runtime.Flow{ID: flow, State: "started", Source: "ready", Completed: n[0], InFlight: n[1]})
	}
	return st, nil
}

// createOrders creates an integration whose version 1 has the entry flows
// given; nil is a version whose structure is not known.
func (r *rig) createOrders(entry []string) {
	r.t.Helper()
	v := store.NewVersion{Source: "flows"}
	if entry != nil {
		v.Derived = &store.Derived{Parsed: true, CanonicalText: "text", Graph: "{}", FlowCount: 3, EntryFlows: entry}
	}
	if _, err := r.f.Create(context.Background(), NewIntegration{ID: "orders", Name: "Orders", Desired: store.DesiredRunning, Version: v}); err != nil {
		r.t.Fatal(err)
	}
}

func instanceOf(version int, url string, started time.Time) orchestrator.Instance {
	return orchestrator.Instance{
		ID: "orders-0", IntegrationID: "orders", Version: version, Phase: orchestrator.PhaseRunning,
		StartedAt: started, MonitorURL: url,
	}
}

func TestCountsOverEntryFlows(t *testing.T) {
	client := newFlowsClient()
	r := newRigWith(t, client)
	r.createOrders([]string{"intake"})
	r.event("orders", instanceOf(1, "http://v1", r.clock.Now()))
	client.set("http://v1", "intake", 5, 1)
	client.set("http://v1", "review", 3, 2)
	client.set("http://v1", "fulfil", 7, 0)
	r.poll()

	s := r.summary("orders")
	if s.Counters.Processed != 5 || s.Counters.InFlight != 3 || s.Version != 1 || s.LatestVersion != 1 || s.HasDraft {
		t.Errorf("summary = %+v", s)
	}
	entry := map[string]bool{}
	for _, fl := range r.detail("orders").Flows {
		entry[fl.ID] = fl.Entry
	}
	if !reflect.DeepEqual(entry, map[string]bool{"intake": true, "review": false, "fulfil": false}) {
		t.Errorf("entry = %v", entry)
	}

	// Entry flows survive a restart of the Factory.
	r.reopen()
	if got := r.summary("orders").Counters.Processed; got != 5 {
		t.Errorf("processed after reopen = %d, want 5", got)
	}
}

func TestCountsOverAllFlowsWhenNoneIsKnown(t *testing.T) {
	for name, entry := range map[string][]string{"unknown": nil, "no entry flow": {}} {
		t.Run(name, func(t *testing.T) {
			client := newFlowsClient()
			r := newRigWith(t, client)
			r.createOrders(entry)
			r.event("orders", instanceOf(1, "http://v1", r.clock.Now()))
			client.set("http://v1", "review", 3, 0)
			client.set("http://v1", "fulfil", 7, 0)
			r.poll()
			if got := r.summary("orders").Counters.Processed; got != 10 {
				t.Errorf("processed = %d, want 10", got)
			}
		})
	}
}

// TestCountsNeverGoDownWhenAVersionIsDerivedLate: a version that counted
// before its entry flows were known goes on counting all its flows once
// they are, also after a restart, so that nothing it counted is taken back.
func TestCountsNeverGoDownWhenAVersionIsDerivedLate(t *testing.T) {
	client := newFlowsClient()
	r := newRigWith(t, client)
	r.createOrders(nil)
	r.event("orders", instanceOf(1, "http://v1", r.clock.Now()))
	client.set("http://v1", "review", 3, 0)
	client.set("http://v1", "fulfil", 7, 0)
	r.poll()

	if countsAll := r.f.SetEntryFlows("orders", 1, []string{"fulfil"}); !countsAll {
		t.Error("a version that counted is not said to count all its flows")
	}
	if got := r.summary("orders").Counters.Processed; got != 10 {
		t.Errorf("processed after the entry flows became known = %d, want 10", got)
	}
	client.set("http://v1", "review", 5, 0)
	r.poll()
	if got := r.summary("orders").Counters.Processed; got != 12 {
		t.Errorf("processed = %d, want 12: review still counts", got)
	}
	for _, fl := range r.detail("orders").Flows {
		if fl.Entry != (fl.ID == "fulfil") {
			t.Errorf("flow %s: entry %v", fl.ID, fl.Entry)
		}
	}
	r.reopen()
	if got := r.summary("orders").Counters.Processed; got != 12 {
		t.Errorf("processed after a restart = %d, want 12", got)
	}

	// A version that did not count yet counts by its entry flows.
	r2 := newRigWith(t, client)
	r2.createOrders(nil)
	if countsAll := r2.f.SetEntryFlows("orders", 1, []string{"fulfil"}); countsAll {
		t.Error("a version that never counted counts all its flows")
	}
	r2.event("orders", instanceOf(1, "http://v1", r2.clock.Now()))
	r2.poll()
	if got := r2.summary("orders").Counters.Processed; got != 7 {
		t.Errorf("processed = %d, want 7: fulfil only", got)
	}
}

// TestStatsBucketsKeepWhatWasCounted: the buckets of an integration are
// counted as its counters are, minute by minute; a deploy that changes the
// entry flows changes no minute that is past, and the buckets add up to the
// counters.
func TestStatsBucketsKeepWhatWasCounted(t *testing.T) {
	client := newFlowsClient()
	r := newRigWith(t, client)
	ctx := context.Background()
	r.createOrders([]string{"intake"})
	r.event("orders", instanceOf(1, "http://v1", r.clock.Now()))
	client.set("http://v1", "intake", 0, 0)
	client.set("http://v1", "review", 0, 0)
	r.poll()
	client.set("http://v1", "intake", 5, 0)
	client.set("http://v1", "review", 3, 0)
	r.poll()

	buckets := func() []store.Bucket {
		t.Helper()
		b, err := r.f.Stats(ctx, "orders", "", 3)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := buckets()[2]
	if first.Processed != 5 {
		t.Fatalf("bucket of the first minute = %+v, want 5", first)
	}

	// Version 2 has review as its entry flow; it runs in the next minute.
	for i, entry := range [][]string{{"review"}, {"intake"}} {
		version := i + 2
		if _, err := r.db.AddVersion(ctx, "orders", version-1, store.NewVersion{Source: "v"}); err != nil {
			t.Fatal(err)
		}
		r.f.VersionAdded("orders", version, entry)
		if _, err := r.f.Deploy(ctx, "orders", version); err != nil {
			t.Fatal(err)
		}
		r.clock.advance(time.Minute)
		url := "http://v" + strconv.Itoa(version)
		r.event("orders", instanceOf(version, url, r.clock.Now()))
		client.set(url, "intake", 0, 0)
		client.set(url, "review", 0, 0)
		r.poll()
		client.set(url, "intake", 2, 0)
		client.set(url, "review", 4, 0)
		r.poll()
	}
	b := buckets()
	if b[0].Processed != 5 || b[1].Processed != 4 || b[2].Processed != 2 {
		t.Errorf("buckets = %d, %d, %d; want 5 (intake of v1), 4 (review of v2), 2 (intake of v3)", b[0].Processed, b[1].Processed, b[2].Processed)
	}
	sum := b[0].Processed + b[1].Processed + b[2].Processed
	if got := r.summary("orders").Counters.Processed; got != sum {
		t.Errorf("processed %d, the buckets add up to %d", got, sum)
	}
}

func TestDeployCarriesCountsOn(t *testing.T) {
	client := newFlowsClient()
	r := newRigWith(t, client)
	r.createOrders([]string{"intake"})
	r.event("orders", instanceOf(1, "http://v1", r.clock.Now()))
	client.set("http://v1", "intake", 5, 0)
	client.set("http://v1", "review", 3, 0)
	r.poll()

	// Version 2 is saved: the summary says so; then deployed.
	ctx := context.Background()
	n, err := r.db.AddVersion(ctx, "orders", 1, store.NewVersion{Source: "v2"})
	if err != nil {
		t.Fatal(err)
	}
	r.f.DraftChanged("orders", true)
	if s := r.summary("orders"); !s.HasDraft {
		t.Errorf("no draft: %+v", s)
	}
	published := r.sink.count()
	r.f.VersionAdded("orders", n, []string{"audit"})
	if s := r.summary("orders"); s.LatestVersion != 2 || s.Version != 1 || s.HasDraft || r.sink.count() != published+1 {
		t.Errorf("after save: %+v (published %d)", s, r.sink.count()-published)
	}

	client.set("http://v1", "intake", 6, 0) // completed since the last poll: counted at deploy
	s, err := r.f.Deploy(ctx, "orders", 2)
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != 2 || s.State != StateStarting || s.Counters.Processed != 6 {
		t.Errorf("deploy answered %+v", s)
	}
	specs := r.orch.specs()
	if last := specs[len(specs)-1]; last.Version != 2 || last.Replicas != 1 || last.Source != "v2" {
		t.Errorf("orchestrator got %+v", last)
	}

	// The new runtime counts from zero; its entry flow is another one.
	r.event("orders", instanceOf(2, "http://v2", r.clock.Now().Add(time.Second)))
	client.set("http://v2", "audit", 4, 0)
	client.set("http://v2", "intake", 9, 0)
	r.poll()
	s = r.summary("orders")
	if s.Counters.Processed != 10 || s.State != StateRunning {
		t.Errorf("after deploy: processed %d (want 6 + 4), state %s", s.Counters.Processed, s.State)
	}
	// The flows of version 2 carry the counts of version 1.
	for _, fl := range r.detail("orders").Flows {
		switch fl.ID {
		case "intake":
			if fl.Counters.Processed != 15 || fl.Entry {
				t.Errorf("intake = %+v", fl)
			}
		case "audit":
			if fl.Counters.Processed != 4 || !fl.Entry {
				t.Errorf("audit = %+v", fl)
			}
		default:
			t.Errorf("flow %s is not of version 2", fl.ID)
		}
	}

	// Deploying the deployed version changes nothing.
	before := len(r.orch.specs())
	if s, err := r.f.Deploy(ctx, "orders", 2); err != nil || s.Version != 2 || len(r.orch.specs()) != before {
		t.Errorf("deploy again: %+v, %v, %d applies", s, err, len(r.orch.specs())-before)
	}
	if _, err := r.f.Deploy(ctx, "nope", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("deploy of unknown = %v", err)
	}
	if _, err := r.f.Deploy(ctx, "orders", 7); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deploy of an unknown version = %v", err)
	}
}

func TestDeployWhileStopped(t *testing.T) {
	r := newRig(t)
	r.createOrders([]string{"intake"})
	if _, err := r.f.Stop(context.Background(), "orders"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.AddVersion(context.Background(), "orders", 1, store.NewVersion{Source: "v2"}); err != nil {
		t.Fatal(err)
	}
	s, err := r.f.Deploy(context.Background(), "orders", 2)
	if err != nil || s.Version != 2 || s.State != StateStopped {
		t.Errorf("deploy = %+v, %v", s, err)
	}
	specs := r.orch.specs()
	if last := specs[len(specs)-1]; last.Version != 2 || last.Replicas != 0 {
		t.Errorf("orchestrator got %+v", last)
	}
}

func TestStatsOfFlowsAndEntryFlows(t *testing.T) {
	client := newFlowsClient()
	r := newRigWith(t, client)
	r.createOrders([]string{"intake"})
	r.event("orders", instanceOf(1, "http://v1", r.clock.Now()))
	client.set("http://v1", "intake", 0, 0)
	client.set("http://v1", "review", 0, 0)
	r.poll()
	client.set("http://v1", "intake", 4, 2)
	client.set("http://v1", "review", 3, 5)
	r.poll()
	ctx := context.Background()
	last := func(flow string) store.Bucket {
		t.Helper()
		b, err := r.f.Stats(ctx, "orders", flow, 2)
		if err != nil || len(b) != 2 {
			t.Fatalf("stats(%q) = %+v, %v", flow, b, err)
		}
		return b[1]
	}
	if b := last(""); b.Processed != 4 || b.InFlightMax != 7 {
		t.Errorf("integration bucket = %+v, want 4 processed (entry flows only), 7 in flight", b)
	}
	if b := last("review"); b.Processed != 3 || b.InFlightMax != 5 {
		t.Errorf("review bucket = %+v", b)
	}
	if b := last("nosuch"); b.Processed != 0 || b.InFlightMax != 0 {
		t.Errorf("unknown flow bucket = %+v", b)
	}
}
