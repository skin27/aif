package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) (*SQLite, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "aif.db")
	s, err := OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func reopen(t *testing.T, s *SQLite, path string) *SQLite {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	s2, err := OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	return s2
}

var t0 = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

func create(t *testing.T, s *SQLite, id, name string) {
	t.Helper()
	in := Integration{ID: id, Name: name, Desired: DesiredStopped, Replicas: 1, Version: 1, CreatedAt: t0, UpdatedAt: t0}
	if err := s.CreateIntegration(context.Background(), in, NewVersion{Source: "source of " + id}); err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
}

func TestMigrationsApplyOnce(t *testing.T) {
	s, path := openTemp(t)
	s = reopen(t, s, path)
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migration`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if n != len(ms) {
		t.Errorf("schema_migration has %d rows, want %d", n, len(ms))
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	s, path := openTemp(t)
	if _, err := s.db.Exec(`INSERT INTO schema_migration (number, name, applied_at) VALUES (9999, '9999_future.sql', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s2, err := OpenSQLite(context.Background(), path); err == nil {
		_ = s2.Close()
		t.Fatal("a database at a newer schema was opened")
	}
}

func TestIntegrations(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "zeta", "Zeta")
	create(t, s, "alpha", "Alpha")

	err := s.CreateIntegration(ctx, Integration{ID: "alpha", Name: "again", Desired: DesiredStopped, Replicas: 1, Version: 1}, NewVersion{Source: "x"})
	if !errors.Is(err, ErrExists) {
		t.Errorf("create of an existing id = %v, want ErrExists", err)
	}

	list, err := s.Integrations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "alpha" || list[1].ID != "zeta" {
		t.Fatalf("integrations = %+v", list)
	}
	a := list[0]
	if a.Name != "Alpha" || a.Desired != DesiredStopped || a.Replicas != 1 || a.Version != 1 ||
		!a.CreatedAt.Equal(t0) || !a.UpdatedAt.Equal(t0) {
		t.Errorf("alpha = %+v", a)
	}

	at := t0.Add(time.Minute)
	if err := s.SetDesired(ctx, "alpha", DesiredRunning, at); err != nil {
		t.Fatal(err)
	}
	list, _ = s.Integrations(ctx)
	if list[0].Desired != DesiredRunning || !list[0].UpdatedAt.Equal(at) {
		t.Errorf("after SetDesired: %+v", list[0])
	}
	if err := s.SetDesired(ctx, "nope", DesiredRunning, at); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetDesired of unknown = %v, want ErrNotFound", err)
	}

	src, err := s.Source(ctx, "alpha", 1)
	if err != nil || src != "source of alpha" {
		t.Errorf("source = %q, %v", src, err)
	}
	for _, tt := range []struct {
		id      string
		version int
	}{{"alpha", 2}, {"nope", 1}} {
		if _, err := s.Source(ctx, tt.id, tt.version); !errors.Is(err, ErrNotFound) {
			t.Errorf("Source(%s, %d) = %v, want ErrNotFound", tt.id, tt.version, err)
		}
	}
}

func TestApplyTotalsNeverGoDown(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	steps := []struct {
		processed, failed int64
		lastProcessed     time.Time
		wantP, wantF      int64
		wantLast          time.Time
	}{
		{10, 1, t0, 10, 1, t0},
		{15, 1, t0.Add(time.Second), 15, 1, t0.Add(time.Second)},
		{3, 0, t0, 15, 1, t0.Add(time.Second)}, // lower values are ignored
		{20, 2, t0.Add(2 * time.Second), 20, 2, t0.Add(2 * time.Second)},
	}
	for i, st := range steps {
		b := Batch{Totals: []FlowTotal{{IntegrationID: "orders", Version: 1, FlowID: "f",
			Processed: st.processed, Failed: st.failed, LastProcessedAt: st.lastProcessed}}}
		if err := s.Apply(ctx, b); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		got, err := s.FlowTotals(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Processed != st.wantP || got[0].Failed != st.wantF ||
			!got[0].LastProcessedAt.Equal(st.wantLast) || !got[0].LastFailedAt.IsZero() {
			t.Errorf("step %d: totals = %+v", i, got)
		}
	}
}

func TestApplyMinutesAndStats(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	create(t, s, "other", "Other")
	m0, m1, m2 := t0, t0.Add(time.Minute), t0.Add(2*time.Minute)

	batches := []Batch{
		{
			IntegrationCounts: []MinuteCount{
				{IntegrationID: "orders", FlowID: "a", Minute: m0.Add(10 * time.Second), Processed: 2, Failed: 1},
				{IntegrationID: "orders", FlowID: "b", Minute: m0, Processed: 3},
				{IntegrationID: "orders", FlowID: "a", Minute: m2, Processed: 7},
				{IntegrationID: "other", FlowID: "a", Minute: m0, Processed: 100},
			},
			Gauges: []MinuteGauge{{IntegrationID: "orders", Minute: m0, InFlightMax: 4}},
		},
		{
			IntegrationCounts: []MinuteCount{{IntegrationID: "orders", FlowID: "a", Minute: m0.Add(50 * time.Second), Processed: 1}},
			Gauges: []MinuteGauge{
				{IntegrationID: "orders", Minute: m0, InFlightMax: 2}, // lower: kept at 4
				{IntegrationID: "orders", Minute: m1, InFlightMax: 5}, // a minute with a gauge only
			},
		},
	}
	for _, b := range batches {
		if err := s.Apply(ctx, b); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Stats(ctx, "orders", m0, m2.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	want := []Bucket{
		{Start: m0, Processed: 6, Failed: 1, InFlightMax: 4},
		{Start: m1, InFlightMax: 5},
		{Start: m2, Processed: 7},
	}
	if len(got) != len(want) {
		t.Fatalf("stats = %+v, want %+v", got, want)
	}
	for i := range want {
		if !got[i].Start.Equal(want[i].Start) || got[i].Processed != want[i].Processed ||
			got[i].Failed != want[i].Failed || got[i].InFlightMax != want[i].InFlightMax {
			t.Errorf("bucket %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// [from, to): the minute that starts at to is out.
	got, err = s.Stats(ctx, "orders", m0, m2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("stats of [m0, m2) = %+v, want 2 buckets", got)
	}

	if err := s.PruneStats(ctx, m2); err != nil {
		t.Fatal(err)
	}
	got, err = s.Stats(ctx, "orders", m0, m2.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Start.Equal(m2) {
		t.Errorf("after prune: %+v", got)
	}
}

func TestApplyCheckpoints(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	run1, run2 := t0, t0.Add(time.Hour)
	cp := func(inst, flow string, run time.Time, c, f int64) Checkpoint {
		return Checkpoint{IntegrationID: "orders", InstanceID: inst, FlowID: flow, RunStartedAt: run, Completed: c, Failed: f}
	}
	if err := s.Apply(ctx, Batch{Checkpoints: []Checkpoint{
		cp("i-0", "a", run1, 5, 0), cp("i-0", "b", run1, 1, 1), cp("i-1", "a", run1, 9, 0),
	}}); err != nil {
		t.Fatal(err)
	}
	// Replace one; drop i-0 and write a new run of it in the same batch.
	if err := s.Apply(ctx, Batch{
		Checkpoints:   []Checkpoint{cp("i-1", "a", run1, 12, 1), cp("i-0", "a", run2, 2, 0)},
		DropInstances: []InstanceKey{{IntegrationID: "orders", InstanceID: "i-0"}},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Checkpoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Checkpoint{cp("i-0", "a", run2, 2, 0), cp("i-1", "a", run1, 12, 1)}
	if len(got) != len(want) {
		t.Fatalf("checkpoints = %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.InstanceID != w.InstanceID || g.FlowID != w.FlowID || !g.RunStartedAt.Equal(w.RunStartedAt) ||
			g.Completed != w.Completed || g.Failed != w.Failed {
			t.Errorf("checkpoint %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestApplyTouches(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	at := t0.Add(42 * time.Second)
	if err := s.Apply(ctx, Batch{Touches: []Touch{{IntegrationID: "orders", UpdatedAt: at}}}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Integrations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !list[0].UpdatedAt.Equal(at) {
		t.Errorf("updatedAt = %v, want %v", list[0].UpdatedAt, at)
	}
}

func TestEmptyBatch(t *testing.T) {
	s, _ := openTemp(t)
	var b Batch
	if !b.Empty() {
		t.Error("zero batch is not empty")
	}
	if err := s.Apply(context.Background(), b); err != nil {
		t.Errorf("apply of an empty batch: %v", err)
	}
	for _, b := range []Batch{
		{Totals: []FlowTotal{{}}}, {Counts: []MinuteCount{{}}}, {Gauges: []MinuteGauge{{}}},
		{DropInstances: []InstanceKey{{}}}, {Checkpoints: []Checkpoint{{}}}, {Touches: []Touch{{}}},
	} {
		if b.Empty() {
			t.Errorf("batch %+v reports empty", b)
		}
	}
}

func TestApplyIsOneTransaction(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	// The second total refers to an integration that does not exist: the
	// foreign key fails the batch, and the first total must not be stored.
	err := s.Apply(ctx, Batch{Totals: []FlowTotal{
		{IntegrationID: "orders", Version: 1, FlowID: "a", Processed: 1},
		{IntegrationID: "ghost", Version: 1, FlowID: "a", Processed: 1},
	}})
	if err == nil {
		t.Fatal("a batch that breaks a foreign key was applied")
	}
	got, err := s.FlowTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("totals after a failed batch = %+v", got)
	}
}

func TestEverythingSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	create(t, s, "orders", "Orders")
	if err := s.Apply(ctx, Batch{
		Totals:            []FlowTotal{{IntegrationID: "orders", Version: 1, FlowID: "a", Processed: 41, Failed: 2, LastProcessedAt: t0, LastFailedAt: t0}},
		IntegrationCounts: []MinuteCount{{IntegrationID: "orders", FlowID: "a", Minute: t0, Processed: 41, Failed: 2}},
		Gauges:            []MinuteGauge{{IntegrationID: "orders", Minute: t0, InFlightMax: 3}},
		Checkpoints:       []Checkpoint{{IntegrationID: "orders", InstanceID: "orders-0", FlowID: "a", RunStartedAt: t0, Completed: 41, Failed: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDesired(ctx, "orders", DesiredRunning, t0); err != nil {
		t.Fatal(err)
	}

	s = reopen(t, s, path)
	list, err := s.Integrations(ctx)
	if err != nil || len(list) != 1 || list[0].Desired != DesiredRunning {
		t.Fatalf("integrations after reopen = %+v, %v", list, err)
	}
	totals, err := s.FlowTotals(ctx)
	if err != nil || len(totals) != 1 || totals[0].Processed != 41 || totals[0].Failed != 2 || !totals[0].LastFailedAt.Equal(t0) {
		t.Errorf("totals after reopen = %+v, %v", totals, err)
	}
	cps, err := s.Checkpoints(ctx)
	if err != nil || len(cps) != 1 || cps[0].Completed != 41 || !cps[0].RunStartedAt.Equal(t0) {
		t.Errorf("checkpoints after reopen = %+v, %v", cps, err)
	}
	stats, err := s.Stats(ctx, "orders", t0, t0.Add(time.Minute))
	if err != nil || len(stats) != 1 || stats[0].Processed != 41 || stats[0].InFlightMax != 3 {
		t.Errorf("stats after reopen = %+v, %v", stats, err)
	}
	src, err := s.Source(ctx, "orders", 1)
	if err != nil || src != "source of orders" {
		t.Errorf("source after reopen = %q, %v", src, err)
	}
}

func TestDatabaseIsWAL(t *testing.T) {
	s, _ := openTemp(t)
	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal mode = %q, want wal", mode)
	}
	var fk int
	if err := s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
}
