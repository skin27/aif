package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Draft implements Store.
func (s *SQLite) Draft(ctx context.Context, id string) (Draft, error) {
	d := Draft{IntegrationID: id}
	var entries, caps string
	var updated int64
	err := s.db.QueryRowContext(ctx, `SELECT base_version, source, parsed, canonical_text, canonical_json, graph,
			flow_count, entry_flows, validation, updated_at, capabilities
		FROM draft WHERE integration_id = ?`, id).Scan(&d.BaseVersion, &d.Source, &d.Derived.Parsed,
		&d.Derived.CanonicalText, &d.Derived.CanonicalJSON, &d.Derived.Graph, &d.Derived.FlowCount, &entries,
		&d.Validation, &updated, &caps)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, fmt.Errorf("draft of integration %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return Draft{}, fmt.Errorf("read draft: %w", err)
	}
	if err := json.Unmarshal([]byte(entries), &d.Derived.EntryFlows); err != nil {
		return Draft{}, fmt.Errorf("read draft: entry flows: %w", err)
	}
	if d.Derived.Capabilities, d.Derived.HasCapabilities, err = decodeCapabilities(caps); err != nil {
		return Draft{}, fmt.Errorf("read draft: %w", err)
	}
	d.UpdatedAt = fromMillis(updated)
	return d, nil
}

// PutDraft implements Store.
func (s *SQLite) PutDraft(ctx context.Context, d Draft) error {
	entries, err := json.Marshal(nonNil(d.Derived.EntryFlows))
	if err != nil {
		return fmt.Errorf("store draft: %w", err)
	}
	ok, err := exists(ctx, s.db, d.IntegrationID)
	if err != nil {
		return fmt.Errorf("store draft: %w", err)
	}
	if !ok {
		return fmt.Errorf("integration %q: %w", d.IntegrationID, ErrNotFound)
	}
	caps, err := encodeCapabilities(d.Derived.HasCapabilities, d.Derived.Capabilities)
	if err != nil {
		return fmt.Errorf("store draft: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO draft (integration_id, base_version, source, parsed, canonical_text,
			canonical_json, graph, flow_count, entry_flows, validation, updated_at, capabilities)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (integration_id) DO UPDATE SET base_version = excluded.base_version, source = excluded.source,
			parsed = excluded.parsed, canonical_text = excluded.canonical_text, canonical_json = excluded.canonical_json,
			graph = excluded.graph, flow_count = excluded.flow_count, entry_flows = excluded.entry_flows,
			validation = excluded.validation, updated_at = excluded.updated_at, capabilities = excluded.capabilities`,
		d.IntegrationID, d.BaseVersion, d.Source, d.Derived.Parsed, d.Derived.CanonicalText, d.Derived.CanonicalJSON,
		d.Derived.Graph, d.Derived.FlowCount, string(entries), d.Validation, toMillis(d.UpdatedAt), caps); err != nil {
		return fmt.Errorf("store draft: %w", err)
	}
	return nil
}

// DeleteDraft implements Store.
func (s *SQLite) DeleteDraft(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM draft WHERE integration_id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("discard draft: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("discard draft: %w", err)
	}
	return n > 0, nil
}

// Notes implements Store.
func (s *SQLite) Notes(ctx context.Context, id string) ([]Note, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT flow_id, step_id, markdown, author, updated_at, by_id, by_name FROM note
		WHERE integration_id = ? ORDER BY flow_id, step_id`, id)
	if err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		n := Note{IntegrationID: id}
		var updated int64
		if err := rows.Scan(&n.Flow, &n.Step, &n.Markdown, &n.Author, &updated, &n.ByID, &n.By); err != nil {
			return nil, fmt.Errorf("list notes: %w", err)
		}
		n.UpdatedAt = fromMillis(updated)
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	return out, nil
}

// PutNote implements Store.
func (s *SQLite) PutNote(ctx context.Context, n Note) error {
	_, err := s.putNote(ctx, n, "")
	return err
}

// PutAgentNote stores the note of its target, written by an agent, unless
// the target has a note written by a person (author human), or, when onlyBy
// (a user's id) is not empty, one whose ByID is not onlyBy: then it changes nothing and
// returns ErrNoteProtected. The check and the write are one statement.
func (s *SQLite) PutAgentNote(ctx context.Context, n Note, onlyBy string) error {
	n.Author = "ai"
	written, err := s.putNote(ctx, n, `WHERE note.author <> 'human' AND (? = '' OR note.by_id = ?)`, onlyBy, onlyBy)
	if err != nil {
		return err
	}
	if !written {
		return fmt.Errorf("note of %q: %w", n.IntegrationID, ErrNoteProtected)
	}
	return nil
}

// putNote upserts a note; an update happens only when where (a WHERE clause
// on the note there, with its args) holds. It reports whether it wrote.
func (s *SQLite) putNote(ctx context.Context, n Note, where string, args ...any) (bool, error) {
	if n.Step != "" && n.Flow == "" {
		return false, errors.New("store note: a step needs its flow")
	}
	ok, err := exists(ctx, s.db, n.IntegrationID)
	if err != nil {
		return false, fmt.Errorf("store note: %w", err)
	}
	if !ok {
		return false, fmt.Errorf("integration %q: %w", n.IntegrationID, ErrNotFound)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO note (integration_id, flow_id, step_id, markdown, author, updated_at, by_id, by_name)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (integration_id, flow_id, step_id) DO UPDATE SET markdown = excluded.markdown,
			author = excluded.author, updated_at = excluded.updated_at, by_id = excluded.by_id, by_name = excluded.by_name `+where,
		append([]any{n.IntegrationID, n.Flow, n.Step, n.Markdown, n.Author, toMillis(n.UpdatedAt), n.ByID, n.By}, args...)...)
	if err != nil {
		return false, fmt.Errorf("store note: %w", err)
	}
	written, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store note: %w", err)
	}
	return written > 0, nil
}

// DeleteNote implements Store.
func (s *SQLite) DeleteNote(ctx context.Context, id, flow, step string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM note WHERE integration_id = ? AND flow_id = ? AND step_id = ?`,
		id, flow, step); err != nil {
		return fmt.Errorf("delete note: %w", err)
	}
	return nil
}
