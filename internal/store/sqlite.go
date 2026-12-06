package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// SQLite is the Store on one SQLite file in WAL mode.
type SQLite struct {
	db *sql.DB
}

var _ Store = (*SQLite)(nil)

// OpenSQLite opens (and creates) the database file at path and brings its
// schema up to date.
func OpenSQLite(ctx context.Context, path string) (*SQLite, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// One connection: SQLite has one writer, and the Factory's reads are
	// small. It also keeps the pragmas above on the only connection there is.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("open %s: %w", path, err), db.Close())
	}
	if err := migrate(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &SQLite{db: db}, nil
}

// Close checkpoints the write-ahead log and closes the file.
func (s *SQLite) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close database: %w", err)
	}
	return nil
}

func toMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func minuteOf(t time.Time) int64 { return t.Unix() - t.Unix()%60 }

// CreateIntegration implements Store.
func (s *SQLite) CreateIntegration(ctx context.Context, in Integration, v NewVersion) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("create integration: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the first error is the one to report
		}
	}()
	var exists int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM integration WHERE id = ?`, in.ID).Scan(&exists); err != nil {
		return fmt.Errorf("create integration: %w", err)
	}
	if exists > 0 {
		return fmt.Errorf("integration %q: %w", in.ID, ErrExists)
	}
	r := in.Rollout
	if r == nil {
		r = &Rollout{}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO integration
		(id, name, desired_state, desired_replicas, version, created_at, updated_at, min_replicas, max_replicas,
			rollout_from, rollout_to, rollout_phase, rollout_reason, rollout_started_at, rollout_ended_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.Name, string(in.Desired), in.Replicas, in.Version, toMillis(in.CreatedAt), toMillis(in.UpdatedAt),
		in.MinReplicas, in.MaxReplicas, r.From, r.To, r.Phase, r.Reason, toMillis(r.StartedAt), toMillis(r.EndedAt)); err != nil {
		return fmt.Errorf("create integration: %w", err)
	}
	if v.CreatedAt.IsZero() {
		v.CreatedAt = in.CreatedAt
	}
	if err = insertVersion(ctx, tx, in.ID, in.Version, v); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("create integration: commit: %w", err)
	}
	return nil
}

// Integrations implements Store.
func (s *SQLite) Integrations(ctx context.Context) ([]Integration, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, desired_state, desired_replicas, version, created_at, updated_at,
			(SELECT COALESCE(MAX(number), 0) FROM version WHERE integration_id = integration.id),
			EXISTS (SELECT 1 FROM draft WHERE integration_id = integration.id),
			min_replicas, max_replicas, rollout_from, rollout_to, rollout_phase, rollout_reason, rollout_started_at, rollout_ended_at
		FROM integration ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list integrations: %w", err)
	}
	defer rows.Close()
	var out []Integration
	for rows.Next() {
		var in Integration
		var desired string
		var created, updated, started, ended int64
		var r Rollout
		if err := rows.Scan(&in.ID, &in.Name, &desired, &in.Replicas, &in.Version, &created, &updated, &in.Latest, &in.HasDraft,
			&in.MinReplicas, &in.MaxReplicas, &r.From, &r.To, &r.Phase, &r.Reason, &started, &ended); err != nil {
			return nil, fmt.Errorf("list integrations: %w", err)
		}
		in.Desired, in.CreatedAt, in.UpdatedAt = DesiredState(desired), fromMillis(created), fromMillis(updated)
		if r.To != 0 {
			r.StartedAt, r.EndedAt = fromMillis(started), fromMillis(ended)
			in.Rollout = &r
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list integrations: %w", err)
	}
	return out, nil
}

// SetDesired implements Store.
func (s *SQLite) SetDesired(ctx context.Context, id string, desired DesiredState, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE integration SET desired_state = ?, updated_at = ? WHERE id = ?`,
		string(desired), toMillis(at), id)
	if err != nil {
		return fmt.Errorf("set desired state: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set desired state: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	return nil
}

// SetReplicas implements Store.
func (s *SQLite) SetReplicas(ctx context.Context, id string, replicas int, at time.Time) error {
	return s.updateIntegration(ctx, "set replicas", id, `UPDATE integration SET desired_replicas = ?, updated_at = ? WHERE id = ?`,
		replicas, toMillis(at), id)
}

// SetBounds implements Store.
func (s *SQLite) SetBounds(ctx context.Context, id string, min, max, replicas int, at time.Time) error {
	return s.updateIntegration(ctx, "set scaling bounds", id, `UPDATE integration
		SET min_replicas = ?, max_replicas = ?, desired_replicas = ?, updated_at = ? WHERE id = ?`,
		min, max, replicas, toMillis(at), id)
}

// SetRollout implements Store.
func (s *SQLite) SetRollout(ctx context.Context, id string, r *Rollout) error {
	if r == nil {
		r = &Rollout{}
	}
	return s.updateIntegration(ctx, "set rollout", id, `UPDATE integration
		SET rollout_from = ?, rollout_to = ?, rollout_phase = ?, rollout_reason = ?, rollout_started_at = ?, rollout_ended_at = ?
		WHERE id = ?`,
		r.From, r.To, r.Phase, r.Reason, toMillis(r.StartedAt), toMillis(r.EndedAt), id)
}

// updateIntegration runs an UPDATE of one integration; ErrNotFound when it
// changed no row.
func (s *SQLite) updateIntegration(ctx context.Context, what, id, query string, args ...any) error {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if n == 0 {
		return fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	return nil
}

// Source implements Store.
func (s *SQLite) Source(ctx context.Context, id string, version int) (string, error) {
	var source string
	err := s.db.QueryRowContext(ctx, `SELECT source FROM version WHERE integration_id = ? AND number = ?`, id, version).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("version %d of integration %q: %w", version, id, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("read version: %w", err)
	}
	return source, nil
}

// FlowTotals implements Store.
func (s *SQLite) FlowTotals(ctx context.Context) ([]FlowTotal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT integration_id, version, flow_id, processed, failed, last_processed_at, last_failed_at
		FROM flow_total ORDER BY integration_id, version, flow_id`)
	if err != nil {
		return nil, fmt.Errorf("read totals: %w", err)
	}
	defer rows.Close()
	var out []FlowTotal
	for rows.Next() {
		var t FlowTotal
		var lastProcessed, lastFailed int64
		if err := rows.Scan(&t.IntegrationID, &t.Version, &t.FlowID, &t.Processed, &t.Failed, &lastProcessed, &lastFailed); err != nil {
			return nil, fmt.Errorf("read totals: %w", err)
		}
		t.LastProcessedAt, t.LastFailedAt = fromMillis(lastProcessed), fromMillis(lastFailed)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read totals: %w", err)
	}
	return out, nil
}

// Checkpoints implements Store.
func (s *SQLite) Checkpoints(ctx context.Context) ([]Checkpoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT integration_id, instance_id, flow_id, run_started_at, completed, failed
		FROM counter_checkpoint ORDER BY integration_id, instance_id, flow_id`)
	if err != nil {
		return nil, fmt.Errorf("read checkpoints: %w", err)
	}
	defer rows.Close()
	var out []Checkpoint
	for rows.Next() {
		var c Checkpoint
		var started int64
		if err := rows.Scan(&c.IntegrationID, &c.InstanceID, &c.FlowID, &started, &c.Completed, &c.Failed); err != nil {
			return nil, fmt.Errorf("read checkpoints: %w", err)
		}
		c.RunStartedAt = fromMillis(started)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read checkpoints: %w", err)
	}
	return out, nil
}

// Apply implements Store.
func (s *SQLite) Apply(ctx context.Context, b Batch) (err error) {
	if b.Empty() {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("apply batch: begin: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the first error is the one to report
		}
	}()
	if err = applyTotals(ctx, tx, b.Totals); err != nil {
		return err
	}
	if err = applyMinutes(ctx, tx, b.Counts, b.Gauges); err != nil {
		return err
	}
	if err = applyFlowGauges(ctx, tx, b.FlowGauges); err != nil {
		return err
	}
	if err = applyIntegrationCounts(ctx, tx, b.IntegrationCounts); err != nil {
		return err
	}
	if err = applyCheckpoints(ctx, tx, b.DropInstances, b.Checkpoints); err != nil {
		return err
	}
	for _, t := range b.Touches {
		if _, err = tx.ExecContext(ctx, `UPDATE integration SET updated_at = ? WHERE id = ?`, toMillis(t.UpdatedAt), t.IntegrationID); err != nil {
			return fmt.Errorf("apply batch: touch: %w", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("apply batch: commit: %w", err)
	}
	return nil
}

func applyTotals(ctx context.Context, tx *sql.Tx, totals []FlowTotal) error {
	if len(totals) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO flow_total
		(integration_id, version, flow_id, processed, failed, last_processed_at, last_failed_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (integration_id, version, flow_id) DO UPDATE SET
			processed = MAX(processed, excluded.processed),
			failed = MAX(failed, excluded.failed),
			last_processed_at = MAX(last_processed_at, excluded.last_processed_at),
			last_failed_at = MAX(last_failed_at, excluded.last_failed_at)`)
	if err != nil {
		return fmt.Errorf("apply batch: totals: %w", err)
	}
	defer stmt.Close()
	for _, t := range totals {
		if _, err := stmt.ExecContext(ctx, t.IntegrationID, t.Version, t.FlowID, t.Processed, t.Failed,
			toMillis(t.LastProcessedAt), toMillis(t.LastFailedAt)); err != nil {
			return fmt.Errorf("apply batch: totals: %w", err)
		}
	}
	return nil
}

func applyMinutes(ctx context.Context, tx *sql.Tx, counts []MinuteCount, gauges []MinuteGauge) error {
	if len(counts) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO stat_rollup (integration_id, flow_id, minute, processed, failed) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (integration_id, flow_id, minute) DO UPDATE SET
				processed = processed + excluded.processed, failed = failed + excluded.failed`)
		if err != nil {
			return fmt.Errorf("apply batch: rollups: %w", err)
		}
		defer stmt.Close()
		for _, c := range counts {
			if _, err := stmt.ExecContext(ctx, c.IntegrationID, c.FlowID, minuteOf(c.Minute), c.Processed, c.Failed); err != nil {
				return fmt.Errorf("apply batch: rollups: %w", err)
			}
		}
	}
	if len(gauges) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO stat_gauge (integration_id, minute, in_flight_max) VALUES (?, ?, ?)
			ON CONFLICT (integration_id, minute) DO UPDATE SET in_flight_max = MAX(in_flight_max, excluded.in_flight_max)`)
		if err != nil {
			return fmt.Errorf("apply batch: gauges: %w", err)
		}
		defer stmt.Close()
		for _, g := range gauges {
			if _, err := stmt.ExecContext(ctx, g.IntegrationID, minuteOf(g.Minute), g.InFlightMax); err != nil {
				return fmt.Errorf("apply batch: gauges: %w", err)
			}
		}
	}
	return nil
}

func applyCheckpoints(ctx context.Context, tx *sql.Tx, drop []InstanceKey, checkpoints []Checkpoint) error {
	for _, k := range drop {
		if _, err := tx.ExecContext(ctx, `DELETE FROM counter_checkpoint WHERE integration_id = ? AND instance_id = ?`,
			k.IntegrationID, k.InstanceID); err != nil {
			return fmt.Errorf("apply batch: drop checkpoints: %w", err)
		}
	}
	if len(checkpoints) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO counter_checkpoint
		(integration_id, instance_id, flow_id, run_started_at, completed, failed) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (integration_id, instance_id, flow_id) DO UPDATE SET
			run_started_at = excluded.run_started_at, completed = excluded.completed, failed = excluded.failed`)
	if err != nil {
		return fmt.Errorf("apply batch: checkpoints: %w", err)
	}
	defer stmt.Close()
	for _, c := range checkpoints {
		if _, err := stmt.ExecContext(ctx, c.IntegrationID, c.InstanceID, c.FlowID, toMillis(c.RunStartedAt), c.Completed, c.Failed); err != nil {
			return fmt.Errorf("apply batch: checkpoints: %w", err)
		}
	}
	return nil
}

func applyFlowGauges(ctx context.Context, tx *sql.Tx, gauges []FlowGauge) error {
	if len(gauges) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO stat_flow_gauge (integration_id, flow_id, minute, in_flight_max) VALUES (?, ?, ?, ?)
		ON CONFLICT (integration_id, flow_id, minute) DO UPDATE SET in_flight_max = MAX(in_flight_max, excluded.in_flight_max)`)
	if err != nil {
		return fmt.Errorf("apply batch: flow gauges: %w", err)
	}
	defer stmt.Close()
	for _, g := range gauges {
		if _, err := stmt.ExecContext(ctx, g.IntegrationID, g.FlowID, minuteOf(g.Minute), g.InFlightMax); err != nil {
			return fmt.Errorf("apply batch: flow gauges: %w", err)
		}
	}
	return nil
}

func applyIntegrationCounts(ctx context.Context, tx *sql.Tx, counts []MinuteCount) error {
	if len(counts) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO stat_integration_rollup (integration_id, minute, processed, failed) VALUES (?, ?, ?, ?)
		ON CONFLICT (integration_id, minute) DO UPDATE SET
			processed = processed + excluded.processed, failed = failed + excluded.failed`)
	if err != nil {
		return fmt.Errorf("apply batch: integration rollups: %w", err)
	}
	defer stmt.Close()
	for _, c := range counts {
		if _, err := stmt.ExecContext(ctx, c.IntegrationID, minuteOf(c.Minute), c.Processed, c.Failed); err != nil {
			return fmt.Errorf("apply batch: integration rollups: %w", err)
		}
	}
	return nil
}

// Stats implements Store.
func (s *SQLite) Stats(ctx context.Context, id string, from, to time.Time) ([]Bucket, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT minute, SUM(processed), SUM(failed), SUM(in_flight_max) FROM (
			SELECT minute, processed, failed, 0 AS in_flight_max FROM stat_integration_rollup
				WHERE integration_id = ?1 AND minute >= ?2 AND minute < ?3
			UNION ALL
			SELECT minute, 0, 0, in_flight_max FROM stat_gauge
				WHERE integration_id = ?1 AND minute >= ?2 AND minute < ?3
		) GROUP BY minute ORDER BY minute`, id, minuteOf(from), to.Unix())
	if err != nil {
		return nil, fmt.Errorf("read stats: %w", err)
	}
	return scanBuckets(rows)
}

// FlowStats implements Store.
func (s *SQLite) FlowStats(ctx context.Context, id, flow string, from, to time.Time) ([]Bucket, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT minute, SUM(processed), SUM(failed), SUM(in_flight_max) FROM (
			SELECT minute, processed, failed, 0 AS in_flight_max FROM stat_rollup
				WHERE integration_id = ?1 AND flow_id = ?4 AND minute >= ?2 AND minute < ?3
			UNION ALL
			SELECT minute, 0, 0, in_flight_max FROM stat_flow_gauge
				WHERE integration_id = ?1 AND flow_id = ?4 AND minute >= ?2 AND minute < ?3
		) GROUP BY minute ORDER BY minute`, id, minuteOf(from), to.Unix(), flow)
	if err != nil {
		return nil, fmt.Errorf("read flow stats: %w", err)
	}
	return scanBuckets(rows)
}

func scanBuckets(rows *sql.Rows) ([]Bucket, error) {
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		var b Bucket
		var minute int64
		if err := rows.Scan(&minute, &b.Processed, &b.Failed, &b.InFlightMax); err != nil {
			return nil, fmt.Errorf("read stats: %w", err)
		}
		b.Start = time.Unix(minute, 0).UTC()
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read stats: %w", err)
	}
	return out, nil
}

// PruneStats implements Store.
func (s *SQLite) PruneStats(ctx context.Context, before time.Time) error {
	for _, table := range []string{"stat_rollup", "stat_integration_rollup", "stat_gauge", "stat_flow_gauge"} {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE minute < ?`, minuteOf(before)); err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
	}
	return nil
}
