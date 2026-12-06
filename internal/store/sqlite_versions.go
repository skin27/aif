package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// insertVersion adds version number of an integration.
func insertVersion(ctx context.Context, tx *sql.Tx, id string, number int, v NewVersion) error {
	sum := sha256.Sum256([]byte(v.Source))
	author := v.Author
	if author == "" {
		author = "human"
	}
	d, derived := Derived{}, 0
	if v.Derived != nil {
		d, derived = *v.Derived, 1
	}
	entries, err := json.Marshal(nonNil(d.EntryFlows))
	if err != nil {
		return fmt.Errorf("create version: %w", err)
	}
	caps, err := encodeCapabilities(d.HasCapabilities, d.Capabilities)
	if err != nil {
		return fmt.Errorf("create version: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO version (integration_id, number, source, sha256, created_at,
			author, message, derived, parsed, canonical_text, canonical_json, graph, flow_count, entry_flows, counts_all,
			scaling, scaling_reason, by_id, by_name, capabilities)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, number, v.Source, hex.EncodeToString(sum[:]), toMillis(v.CreatedAt),
		author, v.Message, derived, d.Parsed, d.CanonicalText, d.CanonicalJSON, d.Graph, d.FlowCount, string(entries), d.CountsAll,
		d.Scaling, d.ScalingReason, v.ByID, v.ByName, caps); err != nil {
		return fmt.Errorf("create version: %w", err)
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// exists reports whether the integration exists.
func exists(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM integration WHERE id = ?`, id).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// Versions implements Store.
func (s *SQLite) Versions(ctx context.Context, id string) ([]VersionHead, error) {
	ok, err := exists(ctx, s.db, id)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT number, sha256, author, message, created_at, derived, parsed, flow_count, by_id, by_name
		FROM version WHERE integration_id = ? ORDER BY number DESC`, id)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	defer rows.Close()
	out := []VersionHead{}
	for rows.Next() {
		var h VersionHead
		var created int64
		if err := rows.Scan(&h.Number, &h.SHA256, &h.Author, &h.Message, &created, &h.IsDerived, &h.Parsed, &h.FlowCount, &h.ByID, &h.ByName); err != nil {
			return nil, fmt.Errorf("list versions: %w", err)
		}
		h.CreatedAt = fromMillis(created)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return out, nil
}

// Version implements Store.
func (s *SQLite) Version(ctx context.Context, id string, number int) (Version, error) {
	var v Version
	var created int64
	var d Derived
	var entries, caps string
	err := s.db.QueryRowContext(ctx, `SELECT number, sha256, author, message, created_at, derived, parsed, flow_count, by_id, by_name,
			source, canonical_text, canonical_json, graph, entry_flows, counts_all, scaling, scaling_reason, capabilities
		FROM version WHERE integration_id = ? AND number = ?`, id, number).Scan(
		&v.Number, &v.SHA256, &v.Author, &v.Message, &created, &v.IsDerived, &v.Parsed, &v.FlowCount, &v.ByID, &v.ByName,
		&v.Source, &d.CanonicalText, &d.CanonicalJSON, &d.Graph, &entries, &d.CountsAll, &d.Scaling, &d.ScalingReason, &caps)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, fmt.Errorf("version %d of integration %q: %w", number, id, ErrNotFound)
	}
	if err != nil {
		return Version{}, fmt.Errorf("read version: %w", err)
	}
	v.CreatedAt = fromMillis(created)
	if v.IsDerived {
		d.Parsed, d.FlowCount = v.Parsed, v.FlowCount
		if err := json.Unmarshal([]byte(entries), &d.EntryFlows); err != nil {
			return Version{}, fmt.Errorf("read version: entry flows: %w", err)
		}
		if d.Capabilities, d.HasCapabilities, err = decodeCapabilities(caps); err != nil {
			return Version{}, fmt.Errorf("read version: %w", err)
		}
		v.Derived = &d
	}
	return v, nil
}

// SetDerived implements Store.
func (s *SQLite) SetDerived(ctx context.Context, id string, number int, d Derived) error {
	entries, err := json.Marshal(nonNil(d.EntryFlows))
	if err != nil {
		return fmt.Errorf("set derived: %w", err)
	}
	caps, err := encodeCapabilities(d.HasCapabilities, d.Capabilities)
	if err != nil {
		return fmt.Errorf("set derived: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE version SET derived = 1, parsed = ?, canonical_text = ?, canonical_json = ?,
			graph = ?, flow_count = ?, entry_flows = ?, counts_all = ?, scaling = ?, scaling_reason = ?,
			capabilities = CASE WHEN capabilities = '' THEN ? ELSE capabilities END
		WHERE integration_id = ? AND number = ? AND derived = 0`,
		d.Parsed, d.CanonicalText, d.CanonicalJSON, d.Graph, d.FlowCount, string(entries), d.CountsAll, d.Scaling, d.ScalingReason, caps, id, number)
	if err != nil {
		return fmt.Errorf("set derived: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("set derived: %w", err)
	} else if n == 0 {
		// Derived already, or no such version: tell the two apart.
		if _, err := s.Source(ctx, id, number); err != nil {
			return err
		}
	}
	return nil
}

// SetScaling implements Store.
func (s *SQLite) SetScaling(ctx context.Context, id string, number int, scaling, reason string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE version SET scaling = ?, scaling_reason = ?
		WHERE integration_id = ? AND number = ? AND scaling = ''`, scaling, reason, id, number)
	if err != nil {
		return fmt.Errorf("set scaling: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("set scaling: %w", err)
	} else if n == 0 {
		if _, err := s.Source(ctx, id, number); err != nil {
			return err
		}
	}
	return nil
}

// AddVersion implements Store.
func (s *SQLite) AddVersion(ctx context.Context, id string, base int, v NewVersion) (number int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("add version: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the first error is the one to report
		}
	}()
	ok, err := exists(ctx, tx, id)
	if err != nil {
		return 0, fmt.Errorf("add version: %w", err)
	}
	if !ok {
		return 0, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	var latest int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) FROM version WHERE integration_id = ?`, id).Scan(&latest); err != nil {
		return 0, fmt.Errorf("add version: %w", err)
	}
	if latest != base {
		return 0, fmt.Errorf("version %d of integration %q, the latest is %d: %w", base, id, latest, ErrStale)
	}
	number = latest + 1
	if err = insertVersion(ctx, tx, id, number, v); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM draft WHERE integration_id = ?`, id); err != nil {
		return 0, fmt.Errorf("add version: discard draft: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("add version: commit: %w", err)
	}
	return number, nil
}

// Deploy implements Store.
func (s *SQLite) Deploy(ctx context.Context, id string, number int, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE integration SET version = ?, updated_at = ?
		WHERE id = ? AND EXISTS (SELECT 1 FROM version WHERE integration_id = ? AND number = ?)`,
		number, toMillis(at), id, id, number)
	if err != nil {
		return fmt.Errorf("deploy: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("deploy: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("version %d of integration %q: %w", number, id, ErrNotFound)
	}
	return nil
}

// DeployRollout implements Store.
func (s *SQLite) DeployRollout(ctx context.Context, id string, number int, at time.Time, r *Rollout) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("deploy: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the first error is the one to report
		}
	}()
	res, err := tx.ExecContext(ctx, `UPDATE integration SET version = ?, updated_at = ?
		WHERE id = ? AND EXISTS (SELECT 1 FROM version WHERE integration_id = ? AND number = ?)`,
		number, toMillis(at), id, id, number)
	if err != nil {
		return fmt.Errorf("deploy: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("deploy: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("version %d of integration %q: %w", number, id, ErrNotFound)
	}
	if r == nil {
		r = &Rollout{}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE integration
		SET rollout_from = ?, rollout_to = ?, rollout_phase = ?, rollout_reason = ?, rollout_started_at = ?, rollout_ended_at = ?
		WHERE id = ?`,
		r.From, r.To, r.Phase, r.Reason, toMillis(r.StartedAt), toMillis(r.EndedAt), id); err != nil {
		return fmt.Errorf("deploy: rollout: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("deploy: commit: %w", err)
	}
	return nil
}

// VersionEntries implements Store.
func (s *SQLite) VersionEntries(ctx context.Context) ([]VersionEntries, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT integration_id, number, entry_flows, counts_all, scaling, scaling_reason FROM version
		WHERE derived = 1 AND parsed = 1 ORDER BY integration_id, number`)
	if err != nil {
		return nil, fmt.Errorf("read entry flows: %w", err)
	}
	defer rows.Close()
	var out []VersionEntries
	for rows.Next() {
		var e VersionEntries
		var flows string
		if err := rows.Scan(&e.IntegrationID, &e.Version, &flows, &e.CountsAll, &e.Scaling, &e.ScalingReason); err != nil {
			return nil, fmt.Errorf("read entry flows: %w", err)
		}
		if err := json.Unmarshal([]byte(flows), &e.Flows); err != nil {
			return nil, fmt.Errorf("read entry flows of %s v%d: %w", e.IntegrationID, e.Version, err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read entry flows: %w", err)
	}
	return out, nil
}
