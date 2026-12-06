package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var _ Runtime = (*SQLite)(nil)

// encodeCapabilities is the column of a manifest: ” when it is not known.
func encodeCapabilities(known bool, caps []Capability) (string, error) {
	if !known {
		return "", nil
	}
	if caps == nil {
		caps = []Capability{}
	}
	raw, err := json.Marshal(caps)
	if err != nil {
		return "", fmt.Errorf("encode capabilities: %w", err)
	}
	return string(raw), nil
}

// decodeCapabilities reads the column of a manifest.
func decodeCapabilities(column string) (caps []Capability, known bool, err error) {
	if column == "" {
		return nil, false, nil
	}
	if err := json.Unmarshal([]byte(column), &caps); err != nil {
		return nil, false, fmt.Errorf("read capabilities: %w", err)
	}
	if caps == nil {
		caps = []Capability{}
	}
	return caps, true, nil
}

// SetCapabilities implements Runtime.
func (s *SQLite) SetCapabilities(ctx context.Context, id string, number int, caps []Capability) error {
	column, err := encodeCapabilities(true, caps)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE version SET capabilities = ?
		WHERE integration_id = ? AND number = ? AND capabilities = ''`, column, id, number)
	if err != nil {
		return fmt.Errorf("set capabilities: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("set capabilities: %w", err)
	} else if n == 0 {
		if _, err := s.Source(ctx, id, number); err != nil {
			return err
		}
	}
	return nil
}

// SetDraftCapabilities implements Runtime.
func (s *SQLite) SetDraftCapabilities(ctx context.Context, id string, updatedAt time.Time, caps []Capability) error {
	column, err := encodeCapabilities(true, caps)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE draft SET capabilities = ?
		WHERE integration_id = ? AND updated_at = ? AND capabilities = ''`, column, id, toMillis(updatedAt)); err != nil {
		return fmt.Errorf("set draft capabilities: %w", err)
	}
	return nil
}

// VersionCapabilities implements Runtime.
func (s *SQLite) VersionCapabilities(ctx context.Context) ([]VersionCapabilities, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT integration_id, number, capabilities FROM version
		WHERE capabilities <> '' ORDER BY integration_id, number`)
	if err != nil {
		return nil, fmt.Errorf("read capabilities: %w", err)
	}
	defer rows.Close()
	var out []VersionCapabilities
	for rows.Next() {
		var v VersionCapabilities
		var column string
		if err := rows.Scan(&v.IntegrationID, &v.Version, &column); err != nil {
			return nil, fmt.Errorf("read capabilities: %w", err)
		}
		if v.Capabilities, _, err = decodeCapabilities(column); err != nil {
			return nil, fmt.Errorf("%s v%d: %w", v.IntegrationID, v.Version, err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read capabilities: %w", err)
	}
	return out, nil
}

// Autoscales implements Runtime.
func (s *SQLite) Autoscales(ctx context.Context) (map[string]AutoscaleState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, autoscale_enabled, autoscale_target, autoscale_cooldown,
			autoscale_disabled_at, autoscale_disabled_cause, autoscale_disabled_by_id, autoscale_disabled_by_name,
			autoscale_step_at, autoscale_step_from, autoscale_step_to, autoscale_step_reason
		FROM integration`)
	if err != nil {
		return nil, fmt.Errorf("read autoscaling: %w", err)
	}
	defer rows.Close()
	out := make(map[string]AutoscaleState)
	for rows.Next() {
		var id string
		var a AutoscaleState
		var disabledAt, stepAt int64
		if err := rows.Scan(&id, &a.Enabled, &a.TargetInFlight, &a.CooldownSeconds, &disabledAt, &a.DisabledCause,
			&a.DisabledByID, &a.DisabledByName, &stepAt, &a.StepFrom, &a.StepTo, &a.StepReason); err != nil {
			return nil, fmt.Errorf("read autoscaling: %w", err)
		}
		a.DisabledAt, a.StepAt = fromMillis(disabledAt), fromMillis(stepAt)
		out[id] = a
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read autoscaling: %w", err)
	}
	return out, nil
}

const autoscaleSet = `autoscale_enabled = ?, autoscale_target = ?, autoscale_cooldown = ?,
	autoscale_disabled_at = ?, autoscale_disabled_cause = ?, autoscale_disabled_by_id = ?, autoscale_disabled_by_name = ?,
	autoscale_step_at = ?, autoscale_step_from = ?, autoscale_step_to = ?, autoscale_step_reason = ?`

func autoscaleArgs(a AutoscaleState) []any {
	return []any{a.Enabled, a.TargetInFlight, a.CooldownSeconds,
		toMillis(a.DisabledAt), a.DisabledCause, a.DisabledByID, a.DisabledByName,
		toMillis(a.StepAt), a.StepFrom, a.StepTo, a.StepReason}
}

// SetAutoscale implements Runtime.
func (s *SQLite) SetAutoscale(ctx context.Context, id string, a AutoscaleState) error {
	return s.updateIntegration(ctx, "set autoscaling", id, `UPDATE integration SET `+autoscaleSet+` WHERE id = ?`,
		append(autoscaleArgs(a), id)...)
}

// AutoscaleStep implements Runtime.
func (s *SQLite) AutoscaleStep(ctx context.Context, id string, replicas int, a AutoscaleState, at time.Time) error {
	args := append([]any{replicas, toMillis(at)}, autoscaleArgs(a)...)
	return s.updateIntegration(ctx, "autoscale", id, `UPDATE integration SET desired_replicas = ?, updated_at = ?, `+autoscaleSet+` WHERE id = ?`,
		append(args, id)...)
}

// SentinelSettings implements Runtime.
func (s *SQLite) SentinelSettings(ctx context.Context) (SentinelSettings, error) {
	out := SentinelSettings{IntervalMinutes: DefaultSentinelInterval}
	var next int64
	err := s.db.QueryRowContext(ctx, `SELECT enabled, interval_minutes, next_run_at FROM sentinel_settings WHERE id = 1`).
		Scan(&out.Enabled, &out.IntervalMinutes, &next)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return SentinelSettings{}, fmt.Errorf("read the sentinel's settings: %w", err)
	}
	out.NextRunAt = fromMillis(next)
	return out, nil
}

// SetSentinelSettings implements Runtime.
func (s *SQLite) SetSentinelSettings(ctx context.Context, set SentinelSettings) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sentinel_settings (id, enabled, interval_minutes, next_run_at) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, interval_minutes = excluded.interval_minutes,
			next_run_at = excluded.next_run_at`, set.Enabled, set.IntervalMinutes, toMillis(set.NextRunAt)); err != nil {
		return fmt.Errorf("store the sentinel's settings: %w", err)
	}
	return nil
}

// PutSentinelRun implements Runtime.
func (s *SQLite) PutSentinelRun(ctx context.Context, r SentinelRun) error {
	integrations, err := json.Marshal(nonNil(r.Integrations))
	if err != nil {
		return fmt.Errorf("store a sentinel run: %w", err)
	}
	changes, err := json.Marshal(nonNil(r.Changes))
	if err != nil {
		return fmt.Errorf("store a sentinel run: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sentinel_run (id, started_at, ended_at, session_id, result, detail, integrations, notes, changes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET started_at = excluded.started_at, ended_at = excluded.ended_at, session_id = excluded.session_id,
			result = excluded.result, detail = excluded.detail, integrations = excluded.integrations, notes = excluded.notes,
			changes = excluded.changes`,
		r.ID, toMillis(r.StartedAt), toMillis(r.EndedAt), r.SessionID, r.Result, r.Detail, string(integrations), r.Notes, string(changes)); err != nil {
		return fmt.Errorf("store a sentinel run: %w", err)
	}
	return nil
}

// LastSentinelRun implements Runtime.
func (s *SQLite) LastSentinelRun(ctx context.Context) (SentinelRun, error) {
	var r SentinelRun
	var started, ended int64
	var integrations, changes string
	err := s.db.QueryRowContext(ctx, `SELECT id, started_at, ended_at, session_id, result, detail, integrations, notes, changes
		FROM sentinel_run ORDER BY started_at DESC, id DESC LIMIT 1`).
		Scan(&r.ID, &started, &ended, &r.SessionID, &r.Result, &r.Detail, &integrations, &r.Notes, &changes)
	if errors.Is(err, sql.ErrNoRows) {
		return SentinelRun{}, fmt.Errorf("sentinel run: %w", ErrNotFound)
	}
	if err != nil {
		return SentinelRun{}, fmt.Errorf("read the last sentinel run: %w", err)
	}
	r.StartedAt, r.EndedAt = fromMillis(started), fromMillis(ended)
	if err := json.Unmarshal([]byte(integrations), &r.Integrations); err != nil {
		return SentinelRun{}, fmt.Errorf("read the last sentinel run: %w", err)
	}
	if err := json.Unmarshal([]byte(changes), &r.Changes); err != nil {
		return SentinelRun{}, fmt.Errorf("read the last sentinel run: %w", err)
	}
	return r, nil
}

// LastSentinelSession implements Runtime.
func (s *SQLite) LastSentinelSession(ctx context.Context) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT r.session_id FROM sentinel_run r JOIN chat_session c ON c.id = r.session_id
		ORDER BY r.started_at DESC, r.id DESC LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the last sentinel conversation: %w", err)
	}
	return id, nil
}

// ExpireSentinelRuns implements Runtime.
func (s *SQLite) ExpireSentinelRuns(ctx context.Context, before time.Time) ([]string, error) {
	var deleted []string
	err := s.inTx(ctx, "expire sentinel runs", func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT c.id FROM chat_session c JOIN sentinel_run r ON r.session_id = c.id
			WHERE r.started_at < ? ORDER BY c.id`, toMillis(before))
		if err != nil {
			return fmt.Errorf("expire sentinel runs: %w", err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return fmt.Errorf("expire sentinel runs: %w", err)
			}
			deleted = append(deleted, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("expire sentinel runs: %w", err)
		}
		for _, id := range deleted {
			if _, err := tx.ExecContext(ctx, `DELETE FROM chat_session WHERE id = ?`, id); err != nil {
				return fmt.Errorf("expire sentinel runs: %w", err)
			}
		}
		// The last run stays, for what the sentinel did last.
		if _, err := tx.ExecContext(ctx, `DELETE FROM sentinel_run WHERE started_at < ? AND id <> (
				SELECT id FROM sentinel_run ORDER BY started_at DESC, id DESC LIMIT 1)`, toMillis(before)); err != nil {
			return fmt.Errorf("expire sentinel runs: %w", err)
		}
		return nil
	})
	return deleted, err
}

// SentinelSessions implements Runtime.
func (s *SQLite) SentinelSessions(ctx context.Context, limit int) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, created_at, updated_at, tokens_used, 1 FROM chat_session
		WHERE id IN (SELECT session_id FROM sentinel_run) ORDER BY updated_at DESC, created_at DESC, id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list sentinel sessions: %w", err)
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("list sentinel sessions: %w", err)
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sentinel sessions: %w", err)
	}
	return out, nil
}

// MarkSentinelNote implements Runtime.
func (s *SQLite) MarkSentinelNote(ctx context.Context, id, flow, step string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sentinel_note (integration_id, flow_id, step_id, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (integration_id, flow_id, step_id) DO UPDATE SET updated_at = excluded.updated_at`,
		id, flow, step, toMillis(at)); err != nil {
		return fmt.Errorf("mark a sentinel note: %w", err)
	}
	return nil
}

// SentinelWrote implements Runtime.
func (s *SQLite) SentinelWrote(ctx context.Context, id, flow, step string, at time.Time) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sentinel_note
		WHERE integration_id = ? AND flow_id = ? AND step_id = ? AND updated_at = ?`, id, flow, step, toMillis(at)).Scan(&n); err != nil {
		return false, fmt.Errorf("read sentinel notes: %w", err)
	}
	return n > 0, nil
}
