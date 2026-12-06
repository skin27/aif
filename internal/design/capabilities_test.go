package design

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

var (
	fixedCap   = workbench.Capability{Flow: "fulfil", Step: "post", Kind: "net.connect", Target: "api.example.com:443"}
	dynamicCap = workbench.Capability{Flow: "fulfil", Step: "post", Kind: "net.connect", Target: "${header.host}:443", Dynamic: true}
)

// validates makes the fake workbench validate source as valid, with caps.
func (r *rig) validates(source string, caps ...workbench.Capability) {
	r.t.Helper()
	if caps == nil {
		caps = []workbench.Capability{}
	}
	r.fake.Answer("dif_validate", source, "", map[string]any{"valid": true, "diagnostics": []any{}, "capabilities": caps})
}

func TestCapabilitiesOfVersionsAndDrafts(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.validates(r.orders(), fixedCap)
	r.createOrders()
	v, err := r.s.Version(ctx, "orders", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.Capabilities, []Capability{fixedCap}) || len(v.Ungrantable) != 0 {
		t.Errorf("version 1: capabilities %+v, ungrantable %+v", v.Capabilities, v.Ungrantable)
	}

	// A draft that needs a target known only per message: listed, saved,
	// and not deployed.
	text := r.teach(periodEdit, periodOld, periodNew, nil)
	r.validates(text, fixedCap, dynamicCap)
	d, err := r.s.PutDraft(ctx, "orders", text, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Validation.Valid || len(d.Capabilities) != 2 || !reflect.DeepEqual(d.Ungrantable, []Capability{dynamicCap}) {
		t.Errorf("draft: valid %v, capabilities %+v, ungrantable %+v", d.Validation.Valid, d.Capabilities, d.Ungrantable)
	}
	if again, err := r.s.Draft(ctx, "orders"); err != nil || !reflect.DeepEqual(again.Ungrantable, d.Ungrantable) {
		t.Errorf("draft read again: %+v, %v", again.Ungrantable, err)
	}
	v2, err := r.s.SaveDraft(ctx, "orders", "dynamic")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v2.Ungrantable, []Capability{dynamicCap}) {
		t.Errorf("saved version: ungrantable %+v", v2.Ungrantable)
	}
	if got := r.fleet.caps["orders/2"]; len(got) != 2 {
		t.Errorf("the fleet was told %+v of version 2", got)
	}
	var ungrantable *fleet.UngrantableError
	if _, err := r.s.Deploy(ctx, "orders", 2); !errors.As(err, &ungrantable) || ungrantable.Capabilities[0].Target != "${header.host}:443" {
		t.Errorf("deploy: %v", err)
	}
	if len(r.fleet.deployed) != 0 {
		t.Errorf("deployed %v", r.fleet.deployed)
	}

	// A draft that is not valid has none.
	bad := readFile(t, fixtures, "orders-bad-options.dil")
	d, err = r.s.PutDraft(ctx, "orders", bad, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Validation.Valid || d.Capabilities != nil || d.Ungrantable != nil {
		t.Errorf("an invalid draft: capabilities %+v, ungrantable %+v", d.Capabilities, d.Ungrantable)
	}
}

// A draft kept before manifests were has its manifest derived when first
// read, and kept: the next read needs no workbench.
func TestDraftCapabilitiesKeptOnceDerived(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createOrders()
	text := r.teach(periodEdit, periodOld, periodNew, nil)
	r.validates(text, fixedCap)
	if _, err := r.s.PutDraft(ctx, "orders", text, nil); err != nil {
		t.Fatal(err)
	}
	old, err := r.db.Draft(ctx, "orders")
	if err != nil {
		t.Fatal(err)
	}
	old.Derived.Capabilities, old.Derived.HasCapabilities = nil, false
	if err := r.db.PutDraft(ctx, old); err != nil {
		t.Fatal(err)
	}
	if d, err := r.s.Draft(ctx, "orders"); err != nil || !reflect.DeepEqual(d.Capabilities, []Capability{fixedCap}) {
		t.Fatalf("derived: %+v, %v", d.Capabilities, err)
	}
	if kept, _ := r.db.Draft(ctx, "orders"); !kept.Derived.HasCapabilities || !kept.UpdatedAt.Equal(old.UpdatedAt) {
		t.Errorf("not kept: %+v", kept.Derived)
	}
	r.fake.Fail(http.StatusServiceUnavailable)
	if d, err := r.s.Draft(ctx, "orders"); err != nil || len(d.Capabilities) != 1 {
		t.Errorf("without a workbench: %+v, %v", d.Capabilities, err)
	}
}

// A step that declares no capabilities cannot be granted: it is listed as
// ungrantable, with * for kind and target, and not deployed.
func TestUndeclaredIsUngrantable(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createOrders()
	text := r.teach(periodEdit, periodOld, periodNew, nil)
	r.validates(text, fixedCap, workbench.Capability{Flow: "fulfil", Step: "custom", Undeclared: true})
	d, err := r.s.PutDraft(ctx, "orders", text, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Capability{Flow: "fulfil", Step: "custom", Kind: "*", Target: "*", Undeclared: true}
	if !reflect.DeepEqual(d.Ungrantable, []Capability{want}) {
		t.Errorf("ungrantable = %+v", d.Ungrantable)
	}
	if _, err := r.s.SaveDraft(ctx, "orders", "a custom step"); err != nil {
		t.Fatal(err)
	}
	var ungrantable *fleet.UngrantableError
	if _, err := r.s.Deploy(ctx, "orders", 2); !errors.As(err, &ungrantable) || !ungrantable.Capabilities[0].Undeclared ||
		!strings.Contains(ungrantable.Error(), "fulfil/custom") {
		t.Errorf("deploy: %v", err)
	}
}

// A version derived before manifests were kept has its manifest derived
// when first read, which needs the workbench.
func TestCapabilitiesDerivedLazily(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.validates(r.orders(), fixedCap)
	r.createOrders()
	stored, err := r.db.Version(ctx, "orders", 1)
	if err != nil {
		t.Fatal(err)
	}
	older := *stored.Derived
	older.Capabilities, older.HasCapabilities = nil, false
	for _, id := range []string{"older", "offline"} {
		if _, err := r.fleet.Create(ctx, fleet.NewIntegration{ID: id, Name: id, Desired: store.DesiredStopped,
			Version: store.NewVersion{Source: r.orders(), Derived: &older}}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := r.s.Version(ctx, "older", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.Capabilities, []Capability{fixedCap}) || v.Ungrantable == nil || len(v.Ungrantable) != 0 {
		t.Errorf("derived: %+v, %+v", v.Capabilities, v.Ungrantable)
	}
	if kept, _ := r.db.Version(ctx, "older", 1); !kept.Derived.HasCapabilities || len(kept.Derived.Capabilities) != 1 {
		t.Errorf("not kept: %+v", kept.Derived)
	}
	if got := r.fleet.caps["older/1"]; len(got) != 1 {
		t.Errorf("the fleet was told %+v", got)
	}

	// Without the workbench: 503, as for the canonical forms.
	r.fake.Fail(http.StatusServiceUnavailable)
	if _, err := r.s.Version(ctx, "offline", 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a workbench: %v", err)
	}
	// What is kept needs no workbench.
	if v, err := r.s.Version(ctx, "older", 1); err != nil || len(v.Capabilities) != 1 {
		t.Errorf("kept, without a workbench: %+v, %v", v.Capabilities, err)
	}
}
