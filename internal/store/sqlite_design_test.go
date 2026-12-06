package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func derived(text string, entry ...string) *Derived {
	return &Derived{
		Parsed: true, CanonicalText: text, CanonicalJSON: `{"dil":{}}`,
		Graph: `{"flows":[],"links":[]}`, FlowCount: 4, EntryFlows: entry,
	}
}

func TestVersions(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	in := Integration{ID: "orders", Name: "Orders", Desired: DesiredStopped, Replicas: 1, Version: 1, CreatedAt: t0, UpdatedAt: t0}
	if err := s.CreateIntegration(ctx, in, NewVersion{Source: "v1", Derived: derived("text 1", "intake")}); err != nil {
		t.Fatal(err)
	}

	v, err := s.Version(ctx, "orders", 1)
	if err != nil {
		t.Fatal(err)
	}
	if v.Author != "human" || v.Message != "" || !v.CreatedAt.Equal(t0) || v.Source != "v1" || !v.IsDerived ||
		v.Derived == nil || v.Derived.CanonicalText != "text 1" || !reflect.DeepEqual(v.Derived.EntryFlows, []string{"intake"}) ||
		v.FlowCount != 4 || v.SHA256 != "3bfc269594ef649228e9a74bab00f042efc91d5acc6fbee31a382e80d42388fe" {
		t.Errorf("version 1 = %+v, derived %+v", v, v.Derived)
	}

	// A version after the latest; one after an older version is stale.
	at := t0.Add(time.Minute)
	n, err := s.AddVersion(ctx, "orders", 1, NewVersion{Source: "v2", Author: "human", Message: "faster", CreatedAt: at})
	if err != nil || n != 2 {
		t.Fatalf("add = %d, %v", n, err)
	}
	if _, err := s.AddVersion(ctx, "orders", 1, NewVersion{Source: "v3"}); !errors.Is(err, ErrStale) {
		t.Errorf("stale add = %v", err)
	}
	if _, err := s.AddVersion(ctx, "nope", 0, NewVersion{Source: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("add to unknown = %v", err)
	}

	heads, err := s.Versions(ctx, "orders")
	if err != nil || len(heads) != 2 || heads[0].Number != 2 || heads[1].Number != 1 {
		t.Fatalf("versions = %+v, %v", heads, err)
	}
	if h := heads[0]; h.Message != "faster" || h.IsDerived || !h.CreatedAt.Equal(at) {
		t.Errorf("head of v2 = %+v", h)
	}
	if _, err := s.Versions(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("versions of unknown = %v", err)
	}

	// Derived once: a second call changes nothing.
	v2, err := s.Version(ctx, "orders", 2)
	if err != nil || v2.Derived != nil {
		t.Fatalf("v2 before derive = %+v, %v", v2, err)
	}
	if err := s.SetDerived(ctx, "orders", 2, *derived("text 2", "intake", "audit")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDerived(ctx, "orders", 2, *derived("other")); err != nil {
		t.Fatal(err)
	}
	if v2, _ = s.Version(ctx, "orders", 2); v2.Derived == nil || v2.Derived.CanonicalText != "text 2" {
		t.Errorf("v2 after derive = %+v", v2.Derived)
	}
	if err := s.SetDerived(ctx, "orders", 9, Derived{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("derive of unknown = %v", err)
	}
	if _, err := s.Version(ctx, "orders", 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown version = %v", err)
	}

	entries, err := s.VersionEntries(ctx)
	want := []VersionEntries{
		{IntegrationID: "orders", Version: 1, Flows: []string{"intake"}},
		{IntegrationID: "orders", Version: 2, Flows: []string{"intake", "audit"}},
	}
	if err != nil || !reflect.DeepEqual(entries, want) {
		t.Errorf("entries = %+v, %v", entries, err)
	}

	// Deploy.
	if err := s.Deploy(ctx, "orders", 2, at); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		id string
		n  int
	}{{"orders", 3}, {"nope", 1}} {
		if err := s.Deploy(ctx, bad.id, bad.n, at); !errors.Is(err, ErrNotFound) {
			t.Errorf("deploy %s %d = %v", bad.id, bad.n, err)
		}
	}
	list, err := s.Integrations(ctx)
	if err != nil || list[0].Version != 2 || list[0].Latest != 2 || list[0].HasDraft || !list[0].UpdatedAt.Equal(at) {
		t.Errorf("integration = %+v, %v", list, err)
	}
}

func TestDraftsSurviveReopen(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	create(t, s, "orders", "Orders")
	if _, err := s.Draft(ctx, "orders"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no draft yet = %v", err)
	}
	d := Draft{
		IntegrationID: "orders", BaseVersion: 1, Source: "draft source",
		Derived: *derived("draft text", "intake"), Validation: `{"valid":true}`, UpdatedAt: t0,
	}
	if err := s.PutDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	d.Source = "draft source 2"
	if err := s.PutDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := s.PutDraft(ctx, Draft{IntegrationID: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("draft of unknown = %v", err)
	}

	s = reopen(t, s, path)
	got, err := s.Draft(ctx, "orders")
	if err != nil || !reflect.DeepEqual(got, d) {
		t.Errorf("draft after reopen = %+v, %v\nwant %+v", got, err, d)
	}
	list, _ := s.Integrations(ctx)
	if !list[0].HasDraft || list[0].Latest != 1 {
		t.Errorf("integration = %+v", list[0])
	}

	// Saving a version discards the draft in the same transaction.
	if _, err := s.AddVersion(ctx, "orders", 1, NewVersion{Source: "v2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Draft(ctx, "orders"); !errors.Is(err, ErrNotFound) {
		t.Errorf("draft after save = %v", err)
	}
	if err := s.PutDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		had, err := s.DeleteDraft(ctx, "orders")
		if err != nil || had != want {
			t.Errorf("delete = %v, %v; want %v", had, err, want)
		}
	}
}

func TestNotes(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	notes := []Note{
		{IntegrationID: "orders", Flow: "intake", Step: "tick", Markdown: "step", Author: "human", UpdatedAt: t0},
		{IntegrationID: "orders", Markdown: "integration", Author: "ai", UpdatedAt: t0},
		{IntegrationID: "orders", Flow: "intake", Markdown: "flow", Author: "human", UpdatedAt: t0},
	}
	for _, n := range notes {
		if err := s.PutNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	notes[2].Markdown = "flow, again"
	if err := s.PutNote(ctx, notes[2]); err != nil {
		t.Fatal(err)
	}
	got, err := s.Notes(ctx, "orders")
	want := []Note{notes[1], notes[2], notes[0]}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("notes = %+v, %v\nwant %+v", got, err, want)
	}
	if err := s.PutNote(ctx, Note{IntegrationID: "nope", Markdown: "x", Author: "human"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("note of unknown = %v", err)
	}
	if err := s.PutNote(ctx, Note{IntegrationID: "orders", Step: "x", Markdown: "x", Author: "human"}); err == nil {
		t.Error("a step without a flow was taken")
	}
	if err := s.DeleteNote(ctx, "orders", "intake", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNote(ctx, "orders", "intake", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Notes(ctx, "orders"); len(got) != 2 {
		t.Errorf("notes after delete = %+v", got)
	}
	if got, err := s.Notes(ctx, "nope"); err != nil || len(got) != 0 {
		t.Errorf("notes of unknown = %+v, %v", got, err)
	}
}

func TestStatsOfFlows(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	m0, m1 := t0, t0.Add(time.Minute)
	if err := s.Apply(ctx, Batch{
		Counts: []MinuteCount{
			{IntegrationID: "orders", FlowID: "intake", Minute: m0, Processed: 5, Failed: 1},
			{IntegrationID: "orders", FlowID: "review", Minute: m0, Processed: 2},
			{IntegrationID: "orders", FlowID: "fulfil", Minute: m1, Processed: 4},
		},
		IntegrationCounts: []MinuteCount{
			{IntegrationID: "orders", Minute: m0, Processed: 5, Failed: 1},
			{IntegrationID: "orders", Minute: m1, Processed: 4},
		},
		Gauges: []MinuteGauge{{IntegrationID: "orders", Minute: m0, InFlightMax: 9}},
		FlowGauges: []FlowGauge{
			{IntegrationID: "orders", FlowID: "intake", Minute: m0, InFlightMax: 3},
			{IntegrationID: "orders", FlowID: "fulfil", Minute: m1, InFlightMax: 6},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(ctx, Batch{FlowGauges: []FlowGauge{{IntegrationID: "orders", FlowID: "intake", Minute: m0, InFlightMax: 1}}}); err != nil {
		t.Fatal(err)
	}
	to := m1.Add(time.Minute)
	// The integration's minutes are its own rollup, not a sum of flows.
	if err := s.Apply(ctx, Batch{IntegrationCounts: []MinuteCount{{IntegrationID: "orders", Minute: m1, Processed: 2}}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Stats(ctx, "orders", m0, to)
	if want := []Bucket{{Start: m0, Processed: 5, Failed: 1, InFlightMax: 9}, {Start: m1, Processed: 6}}; err != nil || !sameBuckets(got, want) {
		t.Errorf("integration stats = %+v, %v; want %+v", got, err, want)
	}
	got, err = s.FlowStats(ctx, "orders", "intake", m0, to)
	if err != nil || !sameBuckets(got, []Bucket{{Start: m0, Processed: 5, Failed: 1, InFlightMax: 3}}) {
		t.Errorf("flow stats = %+v, %v", got, err)
	}
	got, err = s.FlowStats(ctx, "orders", "fulfil", m0, to)
	if err != nil || !sameBuckets(got, []Bucket{{Start: m1, Processed: 4, InFlightMax: 6}}) {
		t.Errorf("flow stats = %+v, %v", got, err)
	}
	if got, err = s.FlowStats(ctx, "orders", "nosuch", m0, to); err != nil || len(got) != 0 {
		t.Errorf("unknown flow = %+v, %v", got, err)
	}
	if err := s.PruneStats(ctx, to); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.FlowStats(ctx, "orders", "fulfil", m0, to); len(got) != 0 {
		t.Errorf("after prune = %+v", got)
	}
	if got, _ = s.Stats(ctx, "orders", m0, to); len(got) != 0 {
		t.Errorf("integration stats after prune = %+v", got)
	}
}

func sameBuckets(a, b []Bucket) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Start.Equal(b[i].Start) || a[i].Processed != b[i].Processed || a[i].Failed != b[i].Failed || a[i].InFlightMax != b[i].InFlightMax {
			return false
		}
	}
	return true
}

// TestUpgradeFromSlice1: a database written by slice 1 opens, and its
// versions are there to be derived.
func TestUpgradeFromSlice1(t *testing.T) {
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
	for _, stmt := range []string{
		`CREATE TABLE schema_migration (number INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`,
		ms[0].script,
		`INSERT INTO schema_migration VALUES (1, '0001_init.sql', 0)`,
		`INSERT INTO integration VALUES ('old', 'Old', 'running', 1, 1, 1000, 1000)`,
		`INSERT INTO version (integration_id, number, source, sha256, created_at) VALUES ('old', 1, 'flow x {}', 'abc', 1000)`,
		`INSERT INTO stat_rollup VALUES ('old', 'a', 60, 3, 1), ('old', 'b', 60, 4, 0)`,
	} {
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
	v, err := s.Version(ctx, "old", 1)
	if err != nil || v.IsDerived || v.Derived != nil || v.Author != "human" || v.Source != "flow x {}" {
		t.Errorf("old version = %+v, %v", v, err)
	}
	list, err := s.Integrations(ctx)
	if err != nil || list[0].Latest != 1 || list[0].HasDraft {
		t.Errorf("integrations = %+v, %v", list, err)
	}
	if entries, err := s.VersionEntries(ctx); err != nil || len(entries) != 0 {
		t.Errorf("entries = %+v, %v", entries, err)
	}
	// Slice 1 showed an integration's minutes summed over all its flows.
	stats, err := s.Stats(ctx, "old", time.Unix(60, 0), time.Unix(120, 0))
	if err != nil || !sameBuckets(stats, []Bucket{{Start: time.Unix(60, 0).UTC(), Processed: 7, Failed: 1}}) {
		t.Errorf("minutes of slice 1 = %+v, %v", stats, err)
	}
	// A version that counted keeps counting all flows once derived.
	if err := s.SetDerived(ctx, "old", 1, Derived{Parsed: true, Graph: "{}", EntryFlows: []string{"a"}, CountsAll: true}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.VersionEntries(ctx)
	if err != nil || len(entries) != 1 || !entries[0].CountsAll || entries[0].Flows[0] != "a" {
		t.Errorf("entries after derive = %+v, %v", entries, err)
	}
	if v, err := s.Version(ctx, "old", 1); err != nil || !v.Derived.CountsAll {
		t.Errorf("version = %+v, %v", v.Derived, err)
	}
}
