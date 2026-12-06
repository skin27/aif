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

func TestUsersSessionsAndTokens(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	if err := s.PutUser(ctx, User{ID: "u1", Name: "Una", Email: "u@x", Role: "operator", SignedInAt: t0}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutUser(ctx, User{ID: "u1", Name: "Una B", Role: "viewer", SignedInAt: t0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if u, err := s.User(ctx, "u1"); err != nil || u.Name != "Una B" || u.Role != "viewer" || u.Email != "" || !u.SignedInAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("user = %+v, %v", u, err)
	}
	if _, err := s.User(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a user who never signed in: %v", err)
	}

	a := AuthSession{IDHash: "h1", UserID: "u1", Role: "viewer", CreatedAt: t0, ExpiresAt: t0.Add(12 * time.Hour)}
	if err := s.CreateAuthSession(ctx, a); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, path) // sessions survive a restart
	if got, err := s.AuthSession(ctx, "h1"); err != nil || got != a {
		t.Errorf("session = %+v, %v", got, err)
	}
	if err := s.DeleteAuthSessionsBefore(ctx, t0.Add(12*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthSession(ctx, "h1"); err != nil {
		t.Errorf("a session that has not expired yet is forgotten: %v", err)
	}
	if err := s.DeleteAuthSession(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthSession(ctx, "h1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted session: %v", err)
	}

	tok := Token{ID: "tok-1", Hash: "th1", UserID: "u1", Name: "ci", Role: "operator", CreatedAt: t0, ExpiresAt: t0.Add(24 * time.Hour)}
	if err := s.CreateToken(ctx, tok, 2, t0); err != nil {
		t.Fatal(err)
	}
	got, err := s.TokenByHash(ctx, "th1")
	tok.UserName = "Una B"
	if err != nil || got != tok {
		t.Errorf("token = %+v, %v", got, err)
	}
	if err := s.CreateToken(ctx, Token{ID: "tok-2", Hash: "th1", UserID: "u2", Name: "x", Role: "viewer", CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)}, 2, t0); err == nil {
		t.Error("two tokens with one hash")
	}
	if err := s.CreateToken(ctx, Token{ID: "tok-2", Hash: "th2", UserID: "u1", Name: "x", Role: "viewer", CreatedAt: t0.Add(time.Second), ExpiresAt: t0.Add(time.Hour)}, 2, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateToken(ctx, Token{ID: "tok-3", Hash: "th3", UserID: "u1", Name: "x", Role: "viewer", CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)}, 2, t0); !errors.Is(err, ErrTokenLimit) {
		t.Errorf("a third token of two: %v", err)
	}
	// A token another user has, and one of a user who never signed in.
	if err := s.CreateToken(ctx, Token{ID: "tok-9", Hash: "th9", UserID: "local", Name: "x", Role: "admin", CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)}, 2, t0); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Tokens(ctx, "u1", t0); err != nil || len(list) != 2 || list[0].ID != "tok-2" {
		t.Errorf("tokens of u1 = %+v, %v", list, err)
	}
	if list, err := s.Tokens(ctx, "", t0); err != nil || len(list) != 3 {
		t.Errorf("every token = %+v, %v", list, err)
	}
	if got, err := s.Token(ctx, "tok-9"); err != nil || got.UserName != "local" {
		t.Errorf("token of local = %+v, %v", got, err)
	}
	if list, err := s.Tokens(ctx, "u1", t0.Add(2*time.Hour)); err != nil || len(list) != 1 {
		t.Errorf("tokens that expire after 2h = %+v, %v", list, err)
	}
	if err := s.TouchToken(ctx, "tok-1", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Token(ctx, "tok-1"); !got.LastUsedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("last used = %v", got.LastUsedAt)
	}
	if err := s.DeleteToken(ctx, "tok-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteToken(ctx, "tok-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a token deleted twice: %v", err)
	}
	if err := s.DeleteTokensBefore(ctx, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Tokens(ctx, "", time.Time{}); len(list) != 0 {
		t.Errorf("tokens left = %+v", list)
	}
}

func TestAnAgentNeverReplacesAPersonsNote(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	person := Note{IntegrationID: "orders", Flow: "intake", Markdown: "mine", Author: "human", UpdatedAt: t0, By: "Una"}
	if err := s.PutNote(ctx, person); err != nil {
		t.Fatal(err)
	}
	agentNote := Note{IntegrationID: "orders", Flow: "intake", Markdown: "the agent's", UpdatedAt: t0.Add(time.Minute), By: "Una"}
	if err := s.PutAgentNote(ctx, agentNote, ""); !errors.Is(err, ErrNoteProtected) {
		t.Errorf("an agent over a person's note: %v", err)
	}
	if notes, _ := s.Notes(ctx, "orders"); len(notes) != 1 || notes[0] != person {
		t.Errorf("notes = %+v", notes)
	}
	// On an empty target, and over an agent's note, it writes.
	agentNote.Flow = "fulfil"
	if err := s.PutAgentNote(ctx, agentNote, ""); err != nil {
		t.Fatal(err)
	}
	agentNote.Markdown = "again"
	if err := s.PutAgentNote(ctx, agentNote, ""); err != nil {
		t.Fatal(err)
	}
	// The sentinel writes over its own notes only.
	sentinel := Note{IntegrationID: "orders", Flow: "fulfil", Markdown: "s", UpdatedAt: t0, ByID: "sentinel", By: "sentinel"}
	if err := s.PutAgentNote(ctx, sentinel, "sentinel"); !errors.Is(err, ErrNoteProtected) {
		t.Errorf("the sentinel over Una's agent note: %v", err)
	}
	sentinel.Flow = "ship"
	if err := s.PutAgentNote(ctx, sentinel, "sentinel"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentNote(ctx, sentinel, "sentinel"); err != nil {
		t.Errorf("the sentinel over its own note: %v", err)
	}
	notes, _ := s.Notes(ctx, "orders")
	if len(notes) != 3 || notes[0].Markdown != "again" || notes[0].Author != "ai" || notes[2].By != "sentinel" {
		t.Errorf("notes = %+v", notes)
	}
	// A person replaces any note.
	person.Flow = "ship"
	if err := s.PutNote(ctx, person); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentNote(ctx, Note{IntegrationID: "nope", Markdown: "x"}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a note of no integration: %v", err)
	}
}

// What was made before slice 6 was made by local.
func TestUpgradeFromSlice4(t *testing.T) {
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
	for _, m := range ms[:4] {
		stmts = append(stmts, m.script, `INSERT INTO schema_migration VALUES (`+strconv.Itoa(m.number)+`, '`+m.name+`', 0)`)
	}
	stmts = append(stmts,
		`INSERT INTO integration (id, name, desired_state, desired_replicas, version, created_at, updated_at) VALUES ('old', 'Old', 'running', 1, 1, 1000, 1000)`,
		`INSERT INTO version (integration_id, number, source, sha256, created_at) VALUES ('old', 1, 'flow x {}', 'h', 1000)`,
		`INSERT INTO note (integration_id, flow_id, step_id, markdown, author, updated_at) VALUES ('old', '', '', 'n', 'human', 1000)`,
		`INSERT INTO chat_session (id, title, created_at, updated_at) VALUES ('cs-old', 't', 1000, 1000)`,
		`INSERT INTO change_request (id, integration_id, kind, version, status, title, rationale, payload_hash, assumed_version,
			assumed_desired, review, created_at, decided_at) VALUES ('cr-done', 'old', 'stop', 0, 'executed', 'Stop', '', 'h', 1, 'running', '{}', 1000, 2000)`,
		`INSERT INTO change_request (id, integration_id, kind, version, status, title, rationale, payload_hash, assumed_version,
			assumed_desired, review, created_at) VALUES ('cr-open', 'old', 'stop', 0, 'pending', 'Stop', '', 'h', 1, 'running', '{}', 1000)`)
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
	if v, err := s.Versions(ctx, "old"); err != nil || v[0].ByID != LocalUser || v[0].ByName != LocalUser {
		t.Errorf("versions = %+v, %v", v, err)
	}
	if n, err := s.Notes(ctx, "old"); err != nil || n[0].By != LocalUser {
		t.Errorf("notes = %+v, %v", n, err)
	}
	if sess, err := s.Session(ctx, "cs-old"); err != nil || sess.Kind != SessionUser || sess.OwnerID != LocalUser || sess.OwnerName != LocalUser {
		t.Errorf("session = %+v, %v", sess, err)
	}
	if c, err := s.Change(ctx, "cr-done"); err != nil || c.RequestedByKind != "assistant" || c.RequestedByID != LocalUser || c.DecidedByID != LocalUser {
		t.Errorf("a decided change = %+v, %v", c, err)
	}
	if c, err := s.Change(ctx, "cr-open"); err != nil || c.DecidedByID != "" || c.RequestedByID != LocalUser {
		t.Errorf("a pending change = %+v, %v", c, err)
	}
}
