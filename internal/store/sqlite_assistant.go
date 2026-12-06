package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var _ Assistant = (*SQLite)(nil)

// CreateSession implements Assistant.
func (s *SQLite) CreateSession(ctx context.Context, sess Session) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO chat_session (id, title, created_at, updated_at, tokens_used, kind, owner_id, owner_name)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, sess.ID, sess.Title, toMillis(sess.CreatedAt), toMillis(sess.UpdatedAt), sess.TokensUsed,
		sess.Kind, sess.OwnerID, sess.OwnerName); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

const sessionColumns = `id, title, created_at, updated_at, tokens_used, kind, owner_id, owner_name`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var sess Session
	var created, updated int64
	if err := row.Scan(&sess.ID, &sess.Title, &created, &updated, &sess.TokensUsed, &sess.Kind, &sess.OwnerID, &sess.OwnerName); err != nil {
		return Session{}, err
	}
	sess.CreatedAt, sess.UpdatedAt = fromMillis(created), fromMillis(updated)
	return sess, nil
}

// Sessions implements Assistant.
func (s *SQLite) Sessions(ctx context.Context, limit int) ([]Session, error) {
	return s.SessionsBy(ctx, SessionFilter{Limit: limit})
}

// SessionsBy implements Assistant.
func (s *SQLite) SessionsBy(ctx context.Context, f SessionFilter) ([]Session, error) {
	var where []string
	var args []any
	if f.Kind != "" {
		where, args = append(where, "kind = ?"), append(args, f.Kind)
	}
	if f.OwnerID != "" {
		where, args = append(where, "owner_id = ?"), append(args, f.OwnerID)
	}
	query := `SELECT ` + sessionColumns + ` FROM chat_session`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY updated_at DESC, created_at DESC, id LIMIT ?"
	args = append(args, f.Limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("list sessions: %w", err)
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return out, nil
}

// Session implements Assistant.
func (s *SQLite) Session(ctx context.Context, id string) (Session, error) {
	sess, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM chat_session WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, fmt.Errorf("session %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return Session{}, fmt.Errorf("read session: %w", err)
	}
	return sess, nil
}

// DeleteSession implements Assistant.
func (s *SQLite) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_session WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("delete session: %w", err)
	} else if n == 0 {
		return fmt.Errorf("session %q: %w", id, ErrNotFound)
	}
	return nil
}

const messageColumns = `id, role, created_at, text, context, tool_calls, stop_reason, error, delivered, share`

func scanMessage(row interface{ Scan(...any) error }) (ChatMessage, error) {
	var m ChatMessage
	var created int64
	if err := row.Scan(&m.ID, &m.Role, &created, &m.Text, &m.Context, &m.ToolCalls, &m.StopReason, &m.Error, &m.Delivered, &m.Share); err != nil {
		return ChatMessage{}, err
	}
	m.CreatedAt = fromMillis(created)
	return m, nil
}

func (s *SQLite) queryMessages(ctx context.Context, query string, args ...any) ([]ChatMessage, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("read messages: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}
	return out, nil
}

// Messages implements Assistant.
func (s *SQLite) Messages(ctx context.Context, sessionID string) ([]ChatMessage, error) {
	return s.queryMessages(ctx, `SELECT `+messageColumns+` FROM chat_message WHERE session_id = ? ORDER BY seq`, sessionID)
}

// PendingNotes implements Assistant: the notes and the shares the assistant
// has not received yet.
func (s *SQLite) PendingNotes(ctx context.Context, sessionID string) ([]ChatMessage, error) {
	return s.queryMessages(ctx, `SELECT `+messageColumns+` FROM chat_message
		WHERE session_id = ? AND role IN ('note', 'share') AND delivered = 0 ORDER BY seq`, sessionID)
}

// Transcript implements Assistant.
func (s *SQLite) Transcript(ctx context.Context, sessionID string) ([]TranscriptEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT role, content, prompt, created_at FROM chat_transcript
		WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("read transcript: %w", err)
	}
	defer rows.Close()
	out := []TranscriptEntry{}
	for rows.Next() {
		var e TranscriptEntry
		var created int64
		if err := rows.Scan(&e.Role, &e.Content, &e.Prompt, &created); err != nil {
			return nil, fmt.Errorf("read transcript: %w", err)
		}
		e.CreatedAt = fromMillis(created)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read transcript: %w", err)
	}
	return out, nil
}

// inTx runs f in a transaction, which it commits when f returns nil.
func (s *SQLite) inTx(ctx context.Context, what string, f func(tx *sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: begin: %w", what, err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the first error is the one to report
		}
	}()
	if err = f(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("%s: commit: %w", what, err)
	}
	return nil
}

// touchSession moves the time a conversation last changed, and checks that
// it exists.
func touchSession(ctx context.Context, tx *sql.Tx, id string, at time.Time, tokens int64) error {
	res, err := tx.ExecContext(ctx, `UPDATE chat_session SET updated_at = MAX(updated_at, ?), tokens_used = tokens_used + ? WHERE id = ?`,
		toMillis(at), tokens, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("session %q: %w", id, ErrNotFound)
	}
	return nil
}

func insertMessage(ctx context.Context, tx *sql.Tx, sessionID string, m ChatMessage) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, seq, `+messageColumns+`)
		VALUES (?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM chat_message WHERE session_id = ?), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, sessionID, m.ID, m.Role, toMillis(m.CreatedAt), m.Text, m.Context, m.ToolCalls, m.StopReason, m.Error, m.Delivered, m.Share)
	return err
}

func insertEntries(ctx context.Context, tx *sql.Tx, sessionID string, entries []TranscriptEntry) error {
	for _, e := range entries {
		if e.Role != RoleUser && e.Role != RoleAssistant {
			return fmt.Errorf("a transcript entry of role %q", e.Role)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_transcript (session_id, seq, role, content, prompt, created_at)
			VALUES (?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM chat_transcript WHERE session_id = ?), ?, ?, ?, ?)`,
			sessionID, sessionID, e.Role, e.Content, e.Prompt, toMillis(e.CreatedAt)); err != nil {
			return err
		}
	}
	return nil
}

// StartTurn implements Assistant.
func (s *SQLite) StartTurn(ctx context.Context, t TurnStart) error {
	return s.inTx(ctx, "start turn", func(tx *sql.Tx) error {
		if err := touchSession(ctx, tx, t.SessionID, t.Message.CreatedAt, 0); err != nil {
			return err
		}
		if t.Title != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE chat_session SET title = ? WHERE id = ? AND title = ''`, t.Title, t.SessionID); err != nil {
				return fmt.Errorf("start turn: %w", err)
			}
		}
		if err := insertMessage(ctx, tx, t.SessionID, t.Message); err != nil {
			return fmt.Errorf("start turn: %w", err)
		}
		if err := insertEntries(ctx, tx, t.SessionID, []TranscriptEntry{t.Entry}); err != nil {
			return fmt.Errorf("start turn: %w", err)
		}
		for _, id := range t.Delivered {
			if _, err := tx.ExecContext(ctx, `UPDATE chat_message SET delivered = 1 WHERE session_id = ? AND id = ?`, t.SessionID, id); err != nil {
				return fmt.Errorf("start turn: %w", err)
			}
		}
		return nil
	})
}

// AppendTranscript implements Assistant.
func (s *SQLite) AppendTranscript(ctx context.Context, sessionID string, tokens int64, entries ...TranscriptEntry) error {
	return s.inTx(ctx, "append transcript", func(tx *sql.Tx) error {
		at := time.Time{}
		for _, e := range entries {
			at = e.CreatedAt
		}
		if err := touchSession(ctx, tx, sessionID, at, tokens); err != nil {
			return err
		}
		if err := insertEntries(ctx, tx, sessionID, entries); err != nil {
			return fmt.Errorf("append transcript: %w", err)
		}
		return nil
	})
}

// AppendMessage implements Assistant.
func (s *SQLite) AppendMessage(ctx context.Context, sessionID string, m ChatMessage) error {
	return s.inTx(ctx, "append message", func(tx *sql.Tx) error {
		if err := touchSession(ctx, tx, sessionID, m.CreatedAt, 0); err != nil {
			return err
		}
		if err := insertMessage(ctx, tx, sessionID, m); err != nil {
			return fmt.Errorf("append message: %w", err)
		}
		return nil
	})
}

const changeColumns = `id, integration_id, kind, version, replicas, status, title, rationale, payload_hash, assumed_version,
	assumed_desired, assumed_replicas, review, session_id, tool_use_id, created_at, decided_at, outcome,
	requested_by_kind, requested_by_id, requested_by_name, decided_by_id, decided_by_name, replay`

// CreateChange implements Assistant.
func (s *SQLite) CreateChange(ctx context.Context, c Change) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO change_request (`+changeColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.IntegrationID, c.Kind, c.Version, c.Replicas, c.Status, c.Title, c.Rationale, c.PayloadHash, c.AssumedVersion,
		c.AssumedDesired, c.AssumedReplicas, c.Review, c.SessionID, c.ToolUseID, toMillis(c.CreatedAt), toMillis(c.DecidedAt), c.Outcome,
		c.RequestedByKind, c.RequestedByID, c.RequestedByName, c.DecidedByID, c.DecidedByName, c.Replay); err != nil {
		return fmt.Errorf("create change request: %w", err)
	}
	return nil
}

func scanChange(row interface{ Scan(...any) error }) (Change, error) {
	var c Change
	var created, decided int64
	if err := row.Scan(&c.ID, &c.IntegrationID, &c.Kind, &c.Version, &c.Replicas, &c.Status, &c.Title, &c.Rationale, &c.PayloadHash,
		&c.AssumedVersion, &c.AssumedDesired, &c.AssumedReplicas, &c.Review, &c.SessionID, &c.ToolUseID, &created, &decided, &c.Outcome,
		&c.RequestedByKind, &c.RequestedByID, &c.RequestedByName, &c.DecidedByID, &c.DecidedByName, &c.Replay); err != nil {
		return Change{}, err
	}
	c.CreatedAt, c.DecidedAt = fromMillis(created), fromMillis(decided)
	return c, nil
}

// Change implements Assistant.
func (s *SQLite) Change(ctx context.Context, id string) (Change, error) {
	c, err := scanChange(s.db.QueryRowContext(ctx, `SELECT `+changeColumns+` FROM change_request WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, fmt.Errorf("change request %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return Change{}, fmt.Errorf("read change request: %w", err)
	}
	return c, nil
}

// ChangeByToolUse implements Assistant.
func (s *SQLite) ChangeByToolUse(ctx context.Context, sessionID, toolUseID string) (Change, error) {
	c, err := scanChange(s.db.QueryRowContext(ctx, `SELECT `+changeColumns+` FROM change_request
		WHERE session_id = ? AND tool_use_id = ? AND tool_use_id <> '' ORDER BY created_at DESC LIMIT 1`, sessionID, toolUseID))
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, fmt.Errorf("change request of tool call %q: %w", toolUseID, ErrNotFound)
	}
	if err != nil {
		return Change{}, fmt.Errorf("read change request: %w", err)
	}
	return c, nil
}

// Changes implements Assistant.
func (s *SQLite) Changes(ctx context.Context, f ChangeFilter) ([]Change, error) {
	var where []string
	var args []any
	if f.Status != "" {
		where, args = append(where, "status = ?"), append(args, f.Status)
	}
	if f.IntegrationID != "" {
		where, args = append(where, "integration_id = ?"), append(args, f.IntegrationID)
	}
	query := `SELECT ` + changeColumns + ` FROM change_request`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY created_at DESC, rowid DESC"
	if f.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list change requests: %w", err)
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, fmt.Errorf("list change requests: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list change requests: %w", err)
	}
	return out, nil
}

// DecideChange implements Assistant.
func (s *SQLite) DecideChange(ctx context.Context, id, status, outcome string, at time.Time) error {
	return s.DecideChangeBy(ctx, id, status, outcome, at, "", "")
}

// DecideChangeBy implements Assistant.
func (s *SQLite) DecideChangeBy(ctx context.Context, id, status, outcome string, at time.Time, byID, byName string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE change_request SET status = ?, outcome = ?, decided_at = ?, decided_by_id = ?,
		decided_by_name = ? WHERE id = ? AND status = 'pending'`, status, outcome, toMillis(at), byID, byName, id)
	if err != nil {
		return fmt.Errorf("decide change request: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("decide change request: %w", err)
	}
	if n == 1 {
		return nil
	}
	if _, err := s.Change(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("change request %q: %w", id, ErrDecided)
}

// Audit implements Assistant.
func (s *SQLite) Audit(ctx context.Context, e AuditEntry) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO audit_log (at, kind, session_id, tool, tier, change_id, outcome, duration_ms, user_id, token_id,
			integration_id, trace_id, state_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, toMillis(e.At), e.Kind, e.SessionID, e.Tool, e.Tier, e.ChangeID, e.Outcome, e.DurationMs,
		e.UserID, e.TokenID, e.IntegrationID, e.TraceID, e.StateID); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// AuditLog implements Assistant.
func (s *SQLite) AuditLog(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, kind, session_id, tool, tier, change_id, outcome, duration_ms, user_id, token_id,
			integration_id, trace_id, state_id
		FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("read audit log: %w", err)
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&at, &e.Kind, &e.SessionID, &e.Tool, &e.Tier, &e.ChangeID, &e.Outcome, &e.DurationMs, &e.UserID, &e.TokenID,
			&e.IntegrationID, &e.TraceID, &e.StateID); err != nil {
			return nil, fmt.Errorf("read audit log: %w", err)
		}
		e.At = fromMillis(at)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read audit log: %w", err)
	}
	return out, nil
}
