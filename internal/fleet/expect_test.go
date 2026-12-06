package fleet

import (
	"context"
	"errors"
	"testing"

	"github.com/skin27/aif/internal/store"
)

func TestChangesWithAnExpectation(t *testing.T) {
	r := newRig(t)
	r.open()
	r.create("orders", store.DesiredStopped)
	ctx := context.Background()
	var moved *MovedError
	if _, err := r.f.PlayIf(ctx, "orders", Expect{Version: 1, Desired: store.DesiredRunning}); !errors.As(err, &moved) {
		t.Errorf("play expecting it to run: %v", err)
	}
	if _, err := r.f.DeployIf(ctx, "orders", 1, &Expect{Version: 2, Desired: store.DesiredStopped}); !errors.As(err, &moved) {
		t.Errorf("deploy expecting v2: %v", err)
	}
	if s := r.summary("orders"); s.Desired != store.DesiredStopped {
		t.Fatalf("a refused change changed %+v", s)
	}
	if _, err := r.f.PlayIf(ctx, "orders", Expect{Version: 1, Desired: store.DesiredStopped}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.StopIf(ctx, "orders", Expect{Version: 1, Desired: store.DesiredStopped}); !errors.As(err, &moved) {
		t.Errorf("stop expecting it stopped, after the play: %v", err)
	}
	if _, err := r.f.StopIf(ctx, "orders", Expect{Version: 1, Desired: store.DesiredRunning}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.f.LastRan("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("last ran of nothing: %v", err)
	}
	if _, ok, err := r.f.LastRan("orders"); ok || err != nil {
		t.Errorf("a version ran that never did: %v %v", ok, err)
	}
	// Version 1 runs and counts.
	rt := newFakeRuntime(t)
	r.event("orders", running("orders", rt.srv.URL, r.clock.Now(), 0))
	r.poll()
	if v, ok, err := r.f.LastRan("orders"); !ok || v != 1 || err != nil {
		t.Errorf("last ran = v%d %v %v", v, ok, err)
	}
}
