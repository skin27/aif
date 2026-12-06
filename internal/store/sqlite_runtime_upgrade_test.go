package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A database of slice 6's access (through 0005) takes 0006: versions and
// drafts have no manifest known, autoscaling is off with its defaults, the
// sentinel is off, and a run of the sentinel is a conversation of kind
// sentinel.
func TestUpgradeTo0006(t *testing.T) {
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
	if len(ms) < 6 || !strings.HasPrefix(ms[4].name, "0005_") || !strings.HasPrefix(ms[5].name, "0006_") {
		t.Fatalf("migrations = %v", ms)
	}
	stmts := []string{`CREATE TABLE schema_migration (number INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`}
	for _, m := range ms[:5] {
		stmts = append(stmts, m.script, `INSERT INTO schema_migration VALUES (`+strconv.Itoa(m.number)+`, '`+m.name+`', 0)`)
	}
	stmts = append(stmts,
		`INSERT INTO integration (id, name, desired_state, desired_replicas, version, created_at, updated_at) VALUES ('old', 'Old', 'running', 1, 1, 1000, 1000)`,
		`INSERT INTO version (integration_id, number, source, sha256, created_at, derived, parsed) VALUES ('old', 1, 'flow x {}', 'h', 1000, 1, 1)`,
		`INSERT INTO draft (integration_id, base_version, source, parsed, canonical_text, canonical_json, graph, flow_count, entry_flows, validation, updated_at)
			VALUES ('old', 1, 'flow y {}', 1, '', '', '{}', 1, '[]', '{"valid":true}', 1000)`,
		`INSERT INTO chat_session (id, title, created_at, updated_at, kind, owner_id, owner_name) VALUES ('cs-run', 'Sentinel', 1000, 1000, 'sentinel', '', '')`)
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
	if v, err := s.Version(ctx, "old", 1); err != nil || v.Derived == nil || v.Derived.HasCapabilities {
		t.Errorf("version = %+v, %v", v.Derived, err)
	}
	if d, err := s.Draft(ctx, "old"); err != nil || d.Derived.HasCapabilities {
		t.Errorf("draft = %+v, %v", d.Derived, err)
	}
	if all, err := s.Autoscales(ctx); err != nil || all["old"] != DefaultAutoscale() {
		t.Errorf("autoscaling = %+v, %v", all["old"], err)
	}
	if set, err := s.SentinelSettings(ctx); err != nil || set.Enabled || set.IntervalMinutes != DefaultSentinelInterval {
		t.Errorf("sentinel = %+v, %v", set, err)
	}
	if id, err := s.LastSentinelSession(ctx); err != nil || id != "cs-run" {
		t.Errorf("last sentinel conversation = %q, %v", id, err)
	}
}
