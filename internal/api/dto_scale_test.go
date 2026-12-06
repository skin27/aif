package api

import (
	"encoding/json"
	"testing"
	"time"

	changereq "github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
)

// A change request of kind scale carries its replicas, and its review the
// replicas from and to and the scaling.
func TestScaleChangeView(t *testing.T) {
	c := changereq.Change{
		ID: "cr-1", Integration: "api", Kind: changereq.KindScale, Replicas: 3, Status: changereq.StatusPending,
		Title: "Scale api from 1 to 3 instances", PayloadHash: "h", CreatedAt: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
		Review: changereq.Review{
			State: fleet.StateRunning, Capabilities: []design.Capability{}, CapabilitiesAdded: []design.Capability{},
			FromReplicas: 1, ToReplicas: 3, Scaling: &fleet.Scaling{Class: fleet.ClassScalable, Min: 1, Max: 5},
		},
	}
	raw, err := json.Marshal(changeView(c, true))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["kind"] != "scale" || m["replicas"] != float64(3) {
		t.Errorf("change = %v", m)
	}
	review := m["review"].(map[string]any)
	wantKeys(t, "review", review, "state", "capabilities", "capabilitiesAdded", "fromReplicas", "toReplicas", "scaling")
	if review["fromReplicas"] != float64(1) || review["toReplicas"] != float64(3) {
		t.Errorf("review = %v", review)
	}
	wantKeys(t, "scaling", review["scaling"].(map[string]any), "class", "minReplicas", "maxReplicas", "autoscale")

	// A deploy has none of it.
	c.Kind, c.Replicas, c.Review.FromReplicas, c.Review.ToReplicas, c.Review.Scaling = changereq.KindDeploy, 0, 0, 0, nil
	raw, _ = json.Marshal(changeView(c, true))
	m = map[string]any{}
	_ = json.Unmarshal(raw, &m)
	if _, ok := m["replicas"]; ok {
		t.Errorf("a deploy has replicas: %v", m)
	}
	wantKeys(t, "deploy review", m["review"].(map[string]any), "state", "capabilities", "capabilitiesAdded")
}
