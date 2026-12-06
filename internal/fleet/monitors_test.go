package fleet

import (
	"errors"
	"testing"

	"github.com/skin27/aif/internal/store"
)

func TestMonitorsListsTheRuntimesThatRun(t *testing.T) {
	r := newRig(t)
	r.open()
	r.create("orders", store.DesiredRunning)
	if m, err := r.f.Monitors("orders"); err != nil || len(m) != 0 {
		t.Fatalf("before an instance: %+v, %v", m, err)
	}
	started := r.clock.Now()
	r.event("orders", running("orders", "http://127.0.0.1:9", started, 0))
	m, err := r.f.Monitors("orders")
	if err != nil || len(m) != 1 || m[0].Instance != "orders-0" || m[0].URL != "http://127.0.0.1:9" || m[0].Version != 1 {
		t.Fatalf("monitors = %+v, %v", m, err)
	}
	r.event("orders", exited("orders", started, 1, "gone"))
	if m, err := r.f.Monitors("orders"); err != nil || len(m) != 0 {
		t.Errorf("after the exit: %+v, %v", m, err)
	}
	if _, err := r.f.Monitors("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}
