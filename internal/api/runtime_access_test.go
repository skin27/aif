package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/auth"
	changereq "github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// A scale by a person, through the API or by approving a change request,
// turns autoscaling off for that person, by name.
func TestAScaleTurnsAutoscalingOffForItsUser(t *testing.T) {
	env := newAccessEnv(t)
	ctx := context.Background()
	if _, err := env.rig.Fleet.Create(ctx, fleet.NewIntegration{ID: "api", Name: "API", Desired: store.DesiredStopped, Version: store.NewVersion{
		Source: "x", Derived: &store.Derived{Parsed: true, Graph: "{}", FlowCount: 1, Scaling: store.ScalingScalable},
	}}); err != nil {
		t.Fatal(err)
	}
	autoscale := func() {
		t.Helper()
		if _, err := env.rig.Fleet.ConfigureScaling(ctx, "api", 1, 5, &fleet.AutoscaleSettings{Enabled: true, TargetInFlight: 10, CooldownSeconds: 60}); err != nil {
			t.Fatal(err)
		}
	}
	disabledBy := func() map[string]any {
		t.Helper()
		a := env.rig.Fleet.List()
		for _, s := range a {
			if s.ID == "api" {
				v := summaryView(s)
				if v.Scaling.Autoscale.Disabled == nil || v.Scaling.Autoscale.Disabled.By == nil {
					t.Fatalf("autoscaling = %+v", v.Scaling.Autoscale)
				}
				return map[string]any{"id": v.Scaling.Autoscale.Disabled.By.ID, "name": v.Scaling.Autoscale.Disabled.By.Name}
			}
		}
		t.Fatal("no integration api")
		return nil
	}

	autoscale()
	op := env.signIn(t, "u-op", auth.Operator)
	m := env.call(t, op.Client, "", http.MethodPost, "/api/integrations/api/scale", `{"replicas":2}`).want(t, http.StatusAccepted)
	dis := m["scaling"].(map[string]any)["autoscale"].(map[string]any)["disabled"].(map[string]any)
	if dis["cause"] != "scale" || dis["by"].(map[string]any)["id"] != "u-op" || dis["by"].(map[string]any)["name"] != "Name of u-op" {
		t.Errorf("after a scale by u-op: %v", dis)
	}

	autoscale()
	ch, err := env.rig.Changes.Propose(ctx, changereq.Proposal{Kind: changereq.KindScale, Integration: "api", Replicas: 3, Rationale: "busy"})
	if err != nil {
		t.Fatal(err)
	}
	approver := env.signIn(t, "u-approver", auth.Approver)
	env.call(t, approver.Client, "", http.MethodPost, "/api/changes/"+ch.ID+"/approve", `{"payloadHash":"`+ch.PayloadHash+`"}`).want(t, http.StatusOK)
	if by := disabledBy(); by["id"] != "u-approver" || by["name"] != "Name of u-approver" {
		t.Errorf("after an approved scale: %v", by)
	}
}

// Sending to a run of the sentinel is refused as read-only, whichever way
// it reaches the assistant.
func TestASentinelRunIsReadOnly(t *testing.T) {
	s := &server{log: discard}
	rec := httptest.NewRecorder()
	s.sessionError(rec, httptest.NewRequest(http.MethodPost, "/api/chat/sessions/cs-x/messages", nil), agent.ErrSentinelRun)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"forbidden"`) || !strings.Contains(rec.Body.String(), "read-only") {
		t.Errorf("answer = %d %s", rec.Code, rec.Body)
	}
}
