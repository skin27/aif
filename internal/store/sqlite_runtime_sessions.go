package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// LastSentinelSession implements Runtime.
func (s *SQLite) LastSentinelSession(ctx context.Context) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM chat_session WHERE kind = ?
		ORDER BY created_at DESC, id DESC LIMIT 1`, SessionSentinel).Scan(&id)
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
		// A run's conversation is as old as its run; one without a run row
		// is as old as itself.
		rows, err := tx.QueryContext(ctx, `SELECT id FROM chat_session WHERE kind = ? AND (
				id IN (SELECT session_id FROM sentinel_run WHERE started_at < ?) OR
				(id NOT IN (SELECT session_id FROM sentinel_run) AND created_at < ?))
			ORDER BY id`, SessionSentinel, toMillis(before), toMillis(before))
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
