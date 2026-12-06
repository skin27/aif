package store

import (
	"context"
	"fmt"
	"time"
)

// TraceProfiles implements Runtime.
func (s *SQLite) TraceProfiles(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, trace_profile FROM integration`)
	if err != nil {
		return nil, fmt.Errorf("read trace profiles: %w", err)
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var id, profile string
		if err := rows.Scan(&id, &profile); err != nil {
			return nil, fmt.Errorf("read trace profiles: %w", err)
		}
		out[id] = profile
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read trace profiles: %w", err)
	}
	return out, nil
}

// SetTraceProfile implements Runtime.
func (s *SQLite) SetTraceProfile(ctx context.Context, id, profile string, at time.Time) error {
	if !ValidTraceProfile(profile) {
		return fmt.Errorf("set trace profile: %q is not a trace profile", profile)
	}
	return s.updateIntegration(ctx, "set trace profile", id, `UPDATE integration SET trace_profile = ?, updated_at = ? WHERE id = ?`,
		profile, toMillis(at), id)
}
