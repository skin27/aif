package agent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// createAPI creates a scalable integration that runs, as the fleet knows it
// once its version is derived.
func createAPI(t *testing.T, r *agentrig.Rig) {
	t.Helper()
	_, err := r.Fleet.Create(context.Background(), fleet.NewIntegration{ID: "api", Name: "API", Desired: store.DesiredRunning, Version: store.NewVersion{
		Source: "integration api {}", Derived: &store.Derived{Parsed: true, Graph: "{}", EntryFlows: []string{"in"}, Scaling: store.ScalingScalable},
	}})
	if err != nil {
		t.Fatal(err)
	}
}

// proposeScale makes the assistant propose to scale an integration, and
// returns the change request it made, or nil and the tool's error.
func proposeScale(t *testing.T, r *agentrig.Rig, id string, replicas int) (*changes.Change, agent.Block) {
	t.Helper()
	r.Script.Add(
		step{Tools: []use{{Name: "propose_scale", Input: map[string]any{"integration": id, "replicas": replicas, "rationale": "More load."}}}},
		step{Text: "Proposed."},
	)
	_, events := r.Turn(r.Session(), "scale it")
	var created *changes.Change
	for _, e := range events {
		if e.Kind == "change.created" {
			created = e.Change
		}
	}
	reqs := r.Script.Requests()
	var result agent.Block
	for _, b := range agentrig.ToolResults(reqs[len(reqs)-1]) {
		result = b // the one tool call of the turn
	}
	return created, result
}

func TestProposeScaleRefusedForASingleton(t *testing.T) {
	r := agentrig.New(t, agentrig.Options{})
	r.SeedOrders(true) // its intake ticks: a timer
	if s := r.Detail("orders").Scaling; s.Class != fleet.ClassSingleton || s.Reason != "flow intake, source tick (timer)" {
		t.Fatalf("scaling of orders = %+v", s)
	}
	created, result := proposeScale(t, r, "orders", 2)
	if created != nil {
		t.Fatalf("a change request was made: %+v", created)
	}
	if !result.IsError || !strings.Contains(result.Content, "not proposed: orders is a singleton (flow intake, source tick (timer))") {
		t.Errorf("tool result = %+v", result)
	}
	if list, _ := r.Changes.List(context.Background(), "", ""); len(list) != 0 {
		t.Errorf("change requests = %+v", list)
	}

	createAPI(t, r)
	for _, tt := range []struct {
		replicas int
		want     string
	}{
		{9, "9 instances is outside the scaling bounds of api, 1 to 5"},
		{1, "api is set to run 1 instance already"},
	} {
		created, result := proposeScale(t, r, "api", tt.replicas)
		if created != nil || !result.IsError || !strings.Contains(result.Content, tt.want) {
			t.Errorf("scale to %d: %+v, %+v", tt.replicas, created, result)
		}
	}
}

func TestProposeScaleApprovedExecutes(t *testing.T) {
	r := agentrig.New(t, agentrig.Options{})
	createAPI(t, r)
	created, result := proposeScale(t, r, "api", 3)
	if created == nil {
		t.Fatalf("no change request: %+v", result)
	}
	c, err := r.Changes.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Kind != "scale" || c.Replicas != 3 || c.Title != "Scale api from 1 to 3 instances" || c.Status != "pending" {
		t.Errorf("change = %+v", c)
	}
	rv := c.Review
	if rv.FromReplicas != 1 || rv.ToReplicas != 3 || rv.Scaling == nil || *rv.Scaling != (fleet.Scaling{Class: fleet.ClassScalable, Min: 1, Max: 5, Autoscale: fleet.Autoscale{TargetInFlight: 10, CooldownSeconds: 60}}) || rv.State == "" {
		t.Errorf("review = %+v", rv)
	}
	if d := r.Detail("api"); d.Replicas != 1 {
		t.Errorf("scaled without an approval: %+v", d.Summary)
	}
	done, err := r.Changes.Approve(context.Background(), c.ID, c.PayloadHash)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != "executed" || done.Outcome != "Scaled api from 1 to 3 instances." {
		t.Errorf("approved = %+v", done)
	}
	if d := r.Detail("api"); d.Replicas != 3 || d.ReplicasDesired != 3 {
		t.Errorf("after the approval: %+v", d.Summary)
	}
}

func TestProposeScaleApprovedAfterARestScaleIsStale(t *testing.T) {
	r := agentrig.New(t, agentrig.Options{})
	createAPI(t, r)
	created, result := proposeScale(t, r, "api", 3)
	if created == nil {
		t.Fatalf("no change request: %+v", result)
	}
	// A person scales it through the REST path first.
	if _, err := r.Fleet.Scale(context.Background(), "api", 2); err != nil {
		t.Fatal(err)
	}
	var conflict *changes.ConflictError
	_, err := r.Changes.Approve(context.Background(), created.ID, created.PayloadHash)
	if !errors.As(err, &conflict) || conflict.Change.Status != "stale" {
		t.Fatalf("approve after a REST scale: %v", err)
	}
	got, _ := r.Changes.Get(context.Background(), created.ID)
	if got.Status != "stale" || !strings.Contains(got.Outcome, "api is set to 2 replicas now, not 1") {
		t.Errorf("stale = %+v", got)
	}
	if d := r.Detail("api"); d.Replicas != 2 {
		t.Errorf("replicas = %d", d.Replicas)
	}
	// A stop after the proposal makes it stale too: it assumed a running
	// integration.
	created, _ = proposeScale(t, r, "api", 4)
	if _, err := r.Fleet.Stop(context.Background(), "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Changes.Approve(context.Background(), created.ID, created.PayloadHash); !errors.As(err, &conflict) || conflict.Change.Status != "stale" {
		t.Errorf("approve after a stop: %v", err)
	}
}

func TestGetRollout(t *testing.T) {
	r := agentrig.New(t, agentrig.Options{})
	r.SeedOrders(true)
	r.Script.Add(
		step{Tools: []use{{Name: "get_rollout", Input: map[string]any{"integration": "orders"}}}},
		step{Text: "It rolls out version 1."},
	)
	r.Turn(r.Session(), "how is orders rolled out?")
	result := agentrig.Decode(t, agentrig.ToolResults(r.Script.Requests()[1])["toolu_0"])
	scaling := result["scaling"].(map[string]any)
	if result["integration"] != "orders" || scaling["class"] != "singleton" || scaling["maxReplicas"] != float64(1) {
		t.Errorf("result = %v", result)
	}
	if reason, _ := scaling["reason"].(map[string]any); reason["untrusted"] != "flow intake, source tick (timer)" {
		t.Errorf("the reason is not marked as data: %v", scaling["reason"])
	}
	rollout := result["rollout"].(map[string]any)
	if rollout["toVersion"] != float64(1) || rollout["phase"] != "progressing" {
		t.Errorf("rollout = %v", rollout)
	}
	if _, ok := result["instances"].([]any); !ok {
		t.Errorf("instances = %v", result["instances"])
	}
}
