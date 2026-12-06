package design

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// blocks runs op while the turn of orders is taken and checks that op waits
// for it, then that it goes on once the turn is given back.
func blocks(t *testing.T, r *rig, name string, op func(ctx context.Context) error) {
	t.Helper()
	unlock, err := r.s.lock(context.Background(), "orders")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- op(context.Background()) }()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("%s did not wait for the change that runs: %v", name, err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not go on", name)
	}
}

// TestChangesRunOneAtATime: every change of an integration's draft or
// deployed version waits for the one that runs.
func TestChangesRunOneAtATime(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	r.teach(periodEdit, periodOld, periodNew, nil)
	blocks(t, r, "put", func(ctx context.Context) error {
		_, err := r.s.PutDraft(ctx, "orders", r.orders(), nil)
		return err
	})
	blocks(t, r, "discard", func(ctx context.Context) error { return r.s.DiscardDraft(ctx, "orders") })
	blocks(t, r, "edit", func(ctx context.Context) error {
		_, err := r.s.EditDraft(ctx, "orders", nil, periodEdit)
		return err
	})
	blocks(t, r, "save", func(ctx context.Context) error {
		_, err := r.s.SaveDraft(ctx, "orders", "")
		return err
	})
	blocks(t, r, "deploy", func(ctx context.Context) error {
		_, err := r.s.Deploy(ctx, "orders", 2)
		return err
	})
	if d := r.fleet.details["orders"]; d.Version != 2 || d.LatestVersion != 2 {
		t.Errorf("after the changes: %+v", d.Summary)
	}
}

// TestNoTurnForAnUnknownIntegration: a change of an integration that does
// not exist is refused before it takes a turn, which would be kept.
func TestNoTurnForAnUnknownIntegration(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for i, id := range []string{"nope", "Nope", "../x", strings.Repeat("x", 300)} {
		calls := []error{
			func() error { _, err := r.s.PutDraft(ctx, id, "x", nil); return err }(),
			func() error { _, err := r.s.EditDraft(ctx, id, nil, periodEdit); return err }(),
			r.s.DiscardDraft(ctx, id),
			func() error { _, err := r.s.SaveDraft(ctx, id, ""); return err }(),
			func() error { _, err := r.s.Deploy(ctx, id, 1); return err }(),
		}
		for j, err := range calls {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("id %d, call %d: %v", i, j, err)
			}
		}
	}
	if n := len(r.s.locks); n != 0 {
		t.Errorf("%d turns kept for integrations that do not exist", n)
	}
}

// TestEditsThatChangeNothingMakeNoDraft: without a draft, edits that change
// nothing answer the draft the base would make and keep nothing.
func TestEditsThatChangeNothingMakeNoDraft(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	d, err := r.s.EditDraft(ctx, "orders", nil, []dil.Edit{{Op: dil.OpRemoveOption, Flow: "intake", Step: "tick", Option: "nosuch"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.BaseVersion != 1 || d.Source != r.canonicalText() || !d.Validation.Valid || d.Graph == nil || d.Changes == nil ||
		len(d.Changes.Steps) != 0 || len(d.Changes.FlowsChanged) != 0 {
		t.Errorf("draft = %+v", d)
	}
	if _, err := r.s.Draft(ctx, "orders"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a draft was kept: %v", err)
	}
	if r.fleet.details["orders"].HasDraft {
		t.Error("the fleet was told of a draft")
	}

	// With a draft, the same edit keeps it as it is, and says so.
	r.teach(periodEdit, periodOld, periodNew, nil)
	if _, err := r.s.EditDraft(ctx, "orders", nil, periodEdit); err != nil {
		t.Fatal(err)
	}
	d, err = r.s.EditDraft(ctx, "orders", nil, []dil.Edit{{Op: dil.OpRemoveOption, Flow: "intake", Step: "tick", Option: "nosuch"}})
	if err != nil || d.Changes == nil || len(d.Changes.Steps) != 1 {
		t.Errorf("edit of a draft = %+v, %v", d, err)
	}
}

// TestLazyDerivationNeedsTheWorkbench: a version of slice 1 that is not
// derived yet cannot be shown, diffed or be a draft's base while the
// workbench is down.
func TestLazyDerivationNeedsTheWorkbench(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	in := store.Integration{ID: "old", Name: "Old", Desired: store.DesiredStopped, Replicas: 1, Version: 1}
	if err := r.db.CreateIntegration(ctx, in, store.NewVersion{Source: r.orders()}); err != nil {
		t.Fatal(err)
	}
	r.fleet.details["old"] = fleet.Detail{Summary: fleet.Summary{ID: "old", Version: 1, LatestVersion: 1}}
	if err := r.db.PutDraft(ctx, store.Draft{IntegrationID: "old", BaseVersion: 1, Source: "x", Validation: `{"valid":false,"diagnostics":[]}`,
		Derived: store.Derived{Parsed: true, Graph: `{"flows":[],"links":[]}`}}); err != nil {
		t.Fatal(err)
	}
	r.fake.Fail(http.StatusServiceUnavailable)
	if _, err := r.s.Version(ctx, "old", 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("version: %v", err)
	}
	if _, err := r.s.Draft(ctx, "old"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("draft: %v", err)
	}
	if _, err := r.s.Diff(ctx, "old", "1", "draft"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("diff: %v", err)
	}
}

// TestPrimeKeepsHowCountedVersionsCount: a version that has counted before
// it is derived goes on counting all its flows; one that has not counts by
// its entry flows.
func TestPrimeKeepsHowCountedVersionsCount(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for _, id := range []string{"ran", "idle"} {
		in := store.Integration{ID: id, Name: id, Desired: store.DesiredRunning, Replicas: 1, Version: 1}
		if err := r.db.CreateIntegration(ctx, in, store.NewVersion{Source: r.orders()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.db.Apply(ctx, store.Batch{Totals: []store.FlowTotal{{IntegrationID: "ran", Version: 1, FlowID: "fulfil", Processed: 9}}}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.Prime(ctx); err != nil {
		t.Fatal(err)
	}
	entries, err := r.db.VersionEntries(ctx)
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	for _, e := range entries {
		if want := e.IntegrationID == "ran"; e.CountsAll != want || len(e.Flows) != 1 || e.Flows[0] != "intake" {
			t.Errorf("%+v, want counts all %v", e, want)
		}
	}

	// When the fleet says a version counted already, the store keeps that.
	r.fleet.countsAll = true
	in := store.Integration{ID: "late", Name: "late", Desired: store.DesiredRunning, Replicas: 1, Version: 1}
	if err := r.db.CreateIntegration(ctx, in, store.NewVersion{Source: r.orders()}); err != nil {
		t.Fatal(err)
	}
	r.fleet.details["late"] = fleet.Detail{Summary: fleet.Summary{ID: "late", Version: 1, LatestVersion: 1}}
	if _, err := r.s.Version(ctx, "late", 1); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.db.Version(ctx, "late", 1); v.Derived == nil || !v.Derived.CountsAll {
		t.Errorf("late = %+v", v.Derived)
	}
}

func TestDocumentsOver512KiBAreRefused(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	big := strings.Repeat("#", MaxSourceBytes+1)
	calls := len(r.fake.Calls())
	if _, err := r.s.Create(ctx, NewIntegration{ID: "big", Name: "big", Source: big}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("create: %v", err)
	}
	if _, err := r.s.PutDraft(ctx, "orders", big, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("put draft: %v", err)
	}
	if len(r.fake.Calls()) != calls {
		t.Error("the workbench was asked")
	}
}
