package fleet

import (
	"context"
	"errors"
	"testing"

	"github.com/skin27/aif/internal/store"
)

// Bounds belong to the integration: a version that is a singleton runs 1 to
// 1 without changing them, and a later version that scales has them again.
func TestBoundsSurviveASingletonVersion(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createScaled("api", store.ScalingScalable, "", store.DesiredStopped)
	if _, err := r.f.SetBounds(ctx, "api", 2, 8); err != nil {
		t.Fatal(err)
	}
	r.addVersion("api", 2, store.ScalingSingleton)
	if _, err := r.f.Deploy(ctx, "api", 2); err != nil {
		t.Fatal(err)
	}
	if s := r.summary("api").Scaling; s.Class != ClassSingleton || s.Min != 1 || s.Max != 1 {
		t.Errorf("a singleton's scaling = %+v", s)
	}
	var single *SingletonError
	if _, err := r.f.SetBounds(ctx, "api", 1, 4); !errors.As(err, &single) {
		t.Errorf("bounds above 1 for a singleton: %v", err)
	}
	if _, err := r.f.SetBounds(ctx, "api", 1, 1); err != nil {
		t.Errorf("bounds of 1 for a singleton: %v", err)
	}
	r.addVersion("api", 3, store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "api", 3); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	if s := r.summary("api"); s.Scaling.Min != 2 || s.Scaling.Max != 8 || s.Replicas != 2 {
		t.Errorf("the bounds of a later version that scales: %+v, replicas %d", s.Scaling, s.Replicas)
	}
}
