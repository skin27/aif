package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestScalingAndRolloutsSurviveReopen(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	create(t, s, "orders", "Orders")
	if err := s.SetReplicas(ctx, "orders", 3, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBounds(ctx, "orders", 2, 8, 4, t0); err != nil {
		t.Fatal(err)
	}
	r := &Rollout{From: 1, To: 2, Phase: RolloutReverted, Reason: "did not start", StartedAt: t0, EndedAt: t0.Add(time.Minute)}
	if err := s.SetRollout(ctx, "orders", r); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, path)
	list, err := s.Integrations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	in := list[0]
	if in.Replicas != 4 || in.MinReplicas != 2 || in.MaxReplicas != 8 || in.Rollout == nil || *in.Rollout != *r {
		t.Errorf("integration = %+v, rollout %+v", in, in.Rollout)
	}
	// A deploy and its rollout go together.
	if _, err := s.AddVersion(ctx, "orders", 1, NewVersion{Source: "v2"}); err != nil {
		t.Fatal(err)
	}
	r2 := &Rollout{From: 1, To: 2, Phase: RolloutProgressing, StartedAt: t0}
	if err := s.DeployRollout(ctx, "orders", 2, t0, r2); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Integrations(ctx); list[0].Version != 2 || list[0].Rollout == nil || *list[0].Rollout != *r2 {
		t.Errorf("after DeployRollout: %+v, %+v", list[0], list[0].Rollout)
	}
	if err := s.DeployRollout(ctx, "orders", 9, t0, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeployRollout of a version that does not exist: %v", err)
	}
	if list, _ := s.Integrations(ctx); list[0].Version != 2 || list[0].Rollout == nil {
		t.Errorf("a failed DeployRollout changed something: %+v", list[0])
	}
	if err := s.SetRollout(ctx, "orders", nil); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Integrations(ctx); list[0].Rollout != nil {
		t.Errorf("rollout after forgetting it = %+v", list[0].Rollout)
	}
	for name, err := range map[string]error{
		"replicas": s.SetReplicas(ctx, "nope", 1, t0),
		"bounds":   s.SetBounds(ctx, "nope", 1, 1, 1, t0),
		"rollout":  s.SetRollout(ctx, "nope", r),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of an unknown integration: %v", name, err)
		}
	}
}

func TestScalingOfVersions(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	in := Integration{ID: "tick", Name: "Tick", Desired: DesiredStopped, Replicas: 1, Version: 1, CreatedAt: t0, UpdatedAt: t0}
	d := Derived{Parsed: true, Graph: "{}", EntryFlows: []string{"a"}, Scaling: ScalingSingleton, ScalingReason: "flow a, source t (timer)"}
	if err := s.CreateIntegration(ctx, in, NewVersion{Source: "x", Derived: &d}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Version(ctx, "tick", 1)
	if err != nil || v.Derived.Scaling != ScalingSingleton || v.Derived.ScalingReason != d.ScalingReason {
		t.Errorf("version = %+v, %v", v.Derived, err)
	}
	// A class that is known stays.
	if err := s.SetScaling(ctx, "tick", 1, ScalingScalable, ""); err != nil {
		t.Fatal(err)
	}
	entries, err := s.VersionEntries(ctx)
	if err != nil || entries[0].Scaling != ScalingSingleton || entries[0].ScalingReason != d.ScalingReason {
		t.Errorf("entries = %+v, %v", entries, err)
	}
	// One that is not known is filled in once.
	if _, err := s.AddVersion(ctx, "tick", 1, NewVersion{Source: "y", Derived: &Derived{Parsed: true, Graph: "{}"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetScaling(ctx, "tick", 2, ScalingScalable, ""); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Version(ctx, "tick", 2); err != nil || v.Derived.Scaling != ScalingScalable {
		t.Errorf("version 2 = %+v, %v", v.Derived, err)
	}
	if err := s.SetScaling(ctx, "tick", 9, ScalingScalable, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("scaling of a version that does not exist: %v", err)
	}
}

func TestScaleChangeRequests(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	c := Change{
		ID: "cr-1", IntegrationID: "orders", Kind: "scale", Replicas: 3, Status: "pending", Title: "Scale",
		PayloadHash: "h", AssumedVersion: 1, AssumedDesired: "running", AssumedReplicas: 1, Review: "{}", CreatedAt: t0,
	}
	if err := s.CreateChange(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := s.Change(ctx, "cr-1")
	if err != nil || got != c {
		t.Errorf("change = %+v, %v", got, err)
	}
	c.ID, c.Kind = "cr-2", "rescale"
	if err := s.CreateChange(ctx, c); err == nil {
		t.Error("a change of an unknown kind was stored")
	}
}

// A database of slice 3 with a change request keeps it through the
// migration that makes the table again.
func TestUpgradeFromSlice3(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "aif.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{`CREATE TABLE schema_migration (number INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`}
	for _, m := range ms[:3] {
		stmts = append(stmts, m.script, `INSERT INTO schema_migration VALUES (`+strconv.Itoa(m.number)+`, '`+m.name+`', 0)`)
	}
	stmts = append(stmts,
		`INSERT INTO integration (id, name, desired_state, desired_replicas, version, created_at, updated_at) VALUES ('old', 'Old', 'running', 2, 1, 1000, 1000)`,
		`INSERT INTO change_request (id, integration_id, kind, version, status, title, rationale, payload_hash, assumed_version,
			assumed_desired, review, created_at) VALUES ('cr-old', 'old', 'deploy', 2, 'pending', 'Deploy', '', 'h', 1, 'running', '{}', 1000)`)
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := s.Change(ctx, "cr-old")
	if err != nil || c.Kind != "deploy" || c.Version != 2 || c.Replicas != 0 || c.AssumedReplicas != 0 {
		t.Errorf("change after the upgrade = %+v, %v", c, err)
	}
	list, err := s.Integrations(ctx)
	if err != nil || list[0].Replicas != 2 || list[0].MinReplicas != 0 || list[0].MaxReplicas != 0 || list[0].Rollout != nil {
		t.Errorf("integrations = %+v, %v", list, err)
	}
}
