package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A database of slice 6 (through 0006) takes 0007: every integration
// records all; conversations, their messages and change requests stay as
// they were; a session has no access to payloads; shares, replays and the
// audit of payload reads can be kept.
func TestUpgradeTo0007(t *testing.T) {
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
	if len(ms) < 7 || !strings.HasPrefix(ms[6].name, "0007_") {
		t.Fatalf("migrations = %v", ms)
	}
	stmts := []string{`CREATE TABLE schema_migration (number INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`}
	for _, m := range ms[:6] {
		stmts = append(stmts, m.script, `INSERT INTO schema_migration VALUES (`+strconv.Itoa(m.number)+`, '`+m.name+`', 0)`)
	}
	stmts = append(stmts,
		`INSERT INTO integration (id, name, desired_state, desired_replicas, version, created_at, updated_at) VALUES ('old', 'Old', 'running', 1, 1, 1000, 1000)`,
		`INSERT INTO chat_session (id, title, created_at, updated_at, kind, owner_id, owner_name) VALUES ('cs-1', 'T', 1000, 1000, 'user', 'ann', 'Ann')`,
		`INSERT INTO chat_message (session_id, seq, id, role, created_at, text, delivered) VALUES ('cs-1', 1, 'msg-1', 'user', 1000, 'hello', 1)`,
		`INSERT INTO chat_message (session_id, seq, id, role, created_at, text, delivered) VALUES ('cs-1', 2, 'msg-2', 'note', 1001, 'decided', 0)`,
		`INSERT INTO change_request (id, integration_id, kind, version, replicas, status, title, rationale, payload_hash, assumed_version,
			assumed_desired, assumed_replicas, review, session_id, created_at, requested_by_kind, requested_by_id, requested_by_name)
			VALUES ('cr-1', 'old', 'scale', 0, 3, 'pending', 'Scale', 'why', 'h', 1, 'running', 1, '{}', 'cs-1', 1000, 'mcp', 'ann', 'Ann')`,
		`INSERT INTO auth_session (id_hash, user_id, role, created_at, expires_at) VALUES ('h', 'ann', 'operator', 1000, 99999999999999)`)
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
	if profiles, err := s.TraceProfiles(ctx); err != nil || profiles["old"] != TraceAll {
		t.Errorf("profiles = %v, %v", profiles, err)
	}
	if a, err := s.AuthSession(ctx, "h"); err != nil || a.Payloads || a.Role != "operator" {
		t.Errorf("session = %+v, %v", a, err)
	}
	msgs, err := s.Messages(ctx, "cs-1")
	if err != nil || len(msgs) != 2 || msgs[0].Text != "hello" || msgs[1].Delivered {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
	c, err := s.Change(ctx, "cr-1")
	if err != nil || c.Kind != "scale" || c.Replicas != 3 || c.RequestedByKind != "mcp" || c.RequestedByName != "Ann" || c.Replay != "" {
		t.Errorf("change = %+v, %v", c, err)
	}

	// What slice 5 keeps.
	if err := s.SetTraceProfile(ctx, "old", TraceOff, time.UnixMilli(2000)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTraceProfile(ctx, "old", "sometimes", time.UnixMilli(2000)); err == nil {
		t.Error("a profile that is none was kept")
	}
	if err := s.SetTraceProfile(ctx, "nope", TraceOff, time.UnixMilli(2000)); err == nil {
		t.Error("the profile of an integration that does not exist")
	}
	if err := s.AppendMessage(ctx, "cs-1", ChatMessage{ID: "msg-3", Role: RoleShare, CreatedAt: time.UnixMilli(3000), Text: "Shared",
		Share: `{"state":"1.2.3"}`}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingNotes(ctx, "cs-1")
	if err != nil || len(pending) != 2 || pending[1].Role != RoleShare || pending[1].Share != `{"state":"1.2.3"}` {
		t.Errorf("pending = %+v, %v", pending, err)
	}
	if err := s.CreateChange(ctx, Change{ID: "cr-2", IntegrationID: "old", Kind: "replay", Status: "pending", Title: "Replay", Review: "{}",
		PayloadHash: "h", AssumedDesired: "running", CreatedAt: time.UnixMilli(3000), Replay: `{"traceId":"t1.x","state":"1.2.3"}`}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Change(ctx, "cr-2"); err != nil || c.Replay != `{"traceId":"t1.x","state":"1.2.3"}` {
		t.Errorf("replay = %+v, %v", c, err)
	}
	if err := s.Audit(ctx, AuditEntry{At: time.UnixMilli(4000), Kind: "payload-read", Outcome: "ok", UserID: "ann",
		IntegrationID: "old", TraceID: "t1.x", StateID: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	if lines, err := s.AuditLog(ctx, 1); err != nil || lines[0].TraceID != "t1.x" || lines[0].StateID != "1.2.3" || lines[0].IntegrationID != "old" {
		t.Errorf("audit = %+v, %v", lines, err)
	}
	if err := s.CreateAuthSession(ctx, AuthSession{IDHash: "p", UserID: "bob", Role: "viewer", CreatedAt: time.UnixMilli(1), ExpiresAt: time.UnixMilli(99999999999999), Payloads: true}); err != nil {
		t.Fatal(err)
	}
	if a, err := s.AuthSession(ctx, "p"); err != nil || !a.Payloads {
		t.Errorf("session with payloads = %+v, %v", a, err)
	}
}
