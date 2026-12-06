package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var _ Access = (*SQLite)(nil)

// PutUser implements Access.
func (s *SQLite) PutUser(ctx context.Context, u User) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO auth_user (id, name, email, role, signed_in_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, email = excluded.email, role = excluded.role,
			signed_in_at = excluded.signed_in_at`,
		u.ID, u.Name, u.Email, u.Role, toMillis(u.SignedInAt)); err != nil {
		return fmt.Errorf("store user: %w", err)
	}
	return nil
}

// User implements Access.
func (s *SQLite) User(ctx context.Context, id string) (User, error) {
	var u User
	var signedIn int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, email, role, signed_in_at FROM auth_user WHERE id = ?`, id).
		Scan(&u.ID, &u.Name, &u.Email, &u.Role, &signedIn)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("user %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return User{}, fmt.Errorf("read user: %w", err)
	}
	u.SignedInAt = fromMillis(signedIn)
	return u, nil
}

// CreateAuthSession implements Access.
func (s *SQLite) CreateAuthSession(ctx context.Context, a AuthSession) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO auth_session (id_hash, user_id, role, created_at, expires_at, payloads) VALUES (?, ?, ?, ?, ?, ?)`,
		a.IDHash, a.UserID, a.Role, toMillis(a.CreatedAt), toMillis(a.ExpiresAt), a.Payloads); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// AuthSession implements Access.
func (s *SQLite) AuthSession(ctx context.Context, idHash string) (AuthSession, error) {
	var a AuthSession
	var created, expires int64
	err := s.db.QueryRowContext(ctx, `SELECT id_hash, user_id, role, created_at, expires_at, payloads FROM auth_session WHERE id_hash = ?`, idHash).
		Scan(&a.IDHash, &a.UserID, &a.Role, &created, &expires, &a.Payloads)
	if errors.Is(err, sql.ErrNoRows) {
		return AuthSession{}, fmt.Errorf("session: %w", ErrNotFound)
	}
	if err != nil {
		return AuthSession{}, fmt.Errorf("read session: %w", err)
	}
	a.CreatedAt, a.ExpiresAt = fromMillis(created), fromMillis(expires)
	return a, nil
}

// DeleteAuthSession implements Access.
func (s *SQLite) DeleteAuthSession(ctx context.Context, idHash string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM auth_session WHERE id_hash = ?`, idHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteAuthSessionsBefore implements Access.
func (s *SQLite) DeleteAuthSessionsBefore(ctx context.Context, t time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM auth_session WHERE expires_at < ?`, toMillis(t)); err != nil {
		return fmt.Errorf("delete sessions: %w", err)
	}
	return nil
}

// CreateToken implements Access.
func (s *SQLite) CreateToken(ctx context.Context, t Token, limit int, keptAfter time.Time) error {
	return s.inTx(ctx, "create token", func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_token WHERE user_id = ? AND expires_at > ?`,
			t.UserID, toMillis(keptAfter)).Scan(&n); err != nil {
			return fmt.Errorf("create token: %w", err)
		}
		if n >= limit {
			return ErrTokenLimit
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO auth_token (id, hash, user_id, name, role, created_at, expires_at, last_used_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.Hash, t.UserID, t.Name, t.Role, toMillis(t.CreatedAt), toMillis(t.ExpiresAt), toMillis(t.LastUsedAt)); err != nil {
			return fmt.Errorf("create token: %w", err)
		}
		return nil
	})
}

const tokenColumns = `t.id, t.hash, t.user_id, COALESCE(u.name, t.user_id), t.name, t.role, t.created_at, t.expires_at, t.last_used_at`

const tokenFrom = ` FROM auth_token t LEFT JOIN auth_user u ON u.id = t.user_id`

func scanToken(row interface{ Scan(...any) error }) (Token, error) {
	var t Token
	var created, expires, used int64
	if err := row.Scan(&t.ID, &t.Hash, &t.UserID, &t.UserName, &t.Name, &t.Role, &created, &expires, &used); err != nil {
		return Token{}, err
	}
	t.CreatedAt, t.ExpiresAt, t.LastUsedAt = fromMillis(created), fromMillis(expires), fromMillis(used)
	return t, nil
}

func (s *SQLite) oneToken(ctx context.Context, where string, arg any) (Token, error) {
	t, err := scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenColumns+tokenFrom+` WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, fmt.Errorf("token: %w", ErrNotFound)
	}
	if err != nil {
		return Token{}, fmt.Errorf("read token: %w", err)
	}
	return t, nil
}

// TokenByHash implements Access.
func (s *SQLite) TokenByHash(ctx context.Context, hash string) (Token, error) {
	return s.oneToken(ctx, "t.hash = ?", hash)
}

// Token implements Access.
func (s *SQLite) Token(ctx context.Context, id string) (Token, error) {
	return s.oneToken(ctx, "t.id = ?", id)
}

// Tokens implements Access.
func (s *SQLite) Tokens(ctx context.Context, userID string, keptAfter time.Time) ([]Token, error) {
	query := `SELECT ` + tokenColumns + tokenFrom + ` WHERE t.expires_at > ?`
	args := []any{toMillis(keptAfter)}
	if userID != "" {
		query += ` AND t.user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY t.created_at DESC, t.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, fmt.Errorf("list tokens: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	return out, nil
}

// DeleteToken implements Access.
func (s *SQLite) DeleteToken(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM auth_token WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("delete token: %w", err)
	} else if n == 0 {
		return fmt.Errorf("token %q: %w", id, ErrNotFound)
	}
	return nil
}

// TouchToken implements Access.
func (s *SQLite) TouchToken(ctx context.Context, id string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE auth_token SET last_used_at = ? WHERE id = ?`, toMillis(at), id); err != nil {
		return fmt.Errorf("touch token: %w", err)
	}
	return nil
}

// DeleteTokensBefore implements Access.
func (s *SQLite) DeleteTokensBefore(ctx context.Context, t time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM auth_token WHERE expires_at < ?`, toMillis(t)); err != nil {
		return fmt.Errorf("delete tokens: %w", err)
	}
	return nil
}
