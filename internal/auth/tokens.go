package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/skin27/aif/internal/store"
)

// Token is a personal access token, without its value.
type Token struct {
	ID         string
	Name       string
	User       User
	Role       Role
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time // zero when never
}

// Errors of the tokens.
var (
	// ErrNoTokens: the Factory runs without a store, so without tokens.
	ErrNoTokens = errors.New("the Factory keeps no tokens")
	// ErrNeedsSession: a token cannot make a token.
	ErrNeedsSession = errors.New("a new token needs a signed-in session, not a token")
	// ErrTokenLimit: the user has MaxTokens tokens.
	ErrTokenLimit = fmt.Errorf("a user has at most %d tokens, expired ones that are still listed included", MaxTokens)
	// ErrTokenNotFound: no such token.
	ErrTokenNotFound = errors.New("no such token")
)

// RoleError is a token asked for with a role its maker does not have.
type RoleError struct{ Role Role }

func (e *RoleError) Error() string { return "the caller does not have the role " + string(e.Role) }

func tokenID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return "tok-" + hex.EncodeToString(b)
}

// CreateToken makes a token of the caller with roles (and every role they
// include), lasting days. It returns the token and its value, which is
// never kept: only its hash is. The caller must not be authenticated by a
// token (ErrNeedsSession) and must have every role asked for (*RoleError);
// a user has at most MaxTokens tokens (ErrTokenLimit).
func (s *Service) CreateToken(ctx context.Context, caller Identity, name string, roles []Role, days int) (Token, string, error) {
	if s.cfg.Store == nil {
		return Token{}, "", ErrNoTokens
	}
	if caller.ByToken() || !caller.Authenticated() {
		return Token{}, "", ErrNeedsSession
	}
	for _, r := range roles {
		if !r.Valid() || !caller.Role.Includes(r) {
			return Token{}, "", &RoleError{Role: r}
		}
	}
	if days < 1 || days > MaxTokenDays {
		return Token{}, "", fmt.Errorf("a token lasts 1 to %d days", MaxTokenDays)
	}
	now := s.now().Truncate(time.Millisecond)
	if err := s.cfg.Store.DeleteTokensBefore(ctx, now.Add(-TokenKept)); err != nil {
		return Token{}, "", err
	}
	value := TokenPrefix + secret()
	t := Token{ID: tokenID(), Name: name, User: caller.User, Role: Highest(roles...), CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour)}
	err := s.cfg.Store.CreateToken(ctx, store.Token{
		ID: t.ID, Hash: hash(value), UserID: t.User.ID, Name: t.Name, Role: string(t.Role), CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
	}, MaxTokens, now.Add(-TokenKept))
	if errors.Is(err, store.ErrTokenLimit) {
		return Token{}, "", ErrTokenLimit
	}
	if err != nil {
		return Token{}, "", err
	}
	s.log.Info("token made", "token", t.ID, "user", t.User.ID, "role", string(t.Role))
	return t, value, nil
}

// Tokens returns the tokens of a user that are still listed (until
// TokenKept after they expired), newest first. "" is nobody: no token.
func (s *Service) Tokens(ctx context.Context, userID string) ([]Token, error) {
	if userID == "" {
		return []Token{}, nil
	}
	return s.tokens(ctx, userID)
}

// AllTokens returns the tokens of every user that are still listed, newest
// first.
func (s *Service) AllTokens(ctx context.Context) ([]Token, error) {
	return s.tokens(ctx, "")
}

func (s *Service) tokens(ctx context.Context, userID string) ([]Token, error) {
	if s.cfg.Store == nil {
		return []Token{}, nil
	}
	kept := s.now().Add(-TokenKept)
	if err := s.cfg.Store.DeleteTokensBefore(ctx, kept); err != nil {
		return nil, err
	}
	rows, err := s.cfg.Store.Tokens(ctx, userID, kept)
	if err != nil {
		return nil, err
	}
	out := make([]Token, 0, len(rows))
	for _, row := range rows {
		out = append(out, tokenOf(row))
	}
	return out, nil
}

// TokenByID returns a token, or ErrTokenNotFound.
func (s *Service) TokenByID(ctx context.Context, id string) (Token, error) {
	if s.cfg.Store == nil {
		return Token{}, ErrTokenNotFound
	}
	row, err := s.cfg.Store.Token(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !row.ExpiresAt.After(s.now().Add(-TokenKept))) {
		return Token{}, ErrTokenNotFound
	}
	if err != nil {
		return Token{}, err
	}
	return tokenOf(row), nil
}

func tokenOf(row store.Token) Token {
	user := User{ID: row.UserID, Name: row.UserName}
	if user.Name == "" {
		user.Name = user.ID
	}
	return Token{ID: row.ID, Name: row.Name, User: user, Role: Role(row.Role), CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, LastUsedAt: row.LastUsedAt}
}

// DeleteToken deletes a token at once: a request that carries it gets 401
// from then on, and the streams opened with it are closed.
func (s *Service) DeleteToken(ctx context.Context, id string) error {
	if s.cfg.Store == nil {
		return ErrTokenNotFound
	}
	err := s.cfg.Store.DeleteToken(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return ErrTokenNotFound
	}
	if err != nil {
		return err
	}
	s.revoke("token:" + id)
	s.log.Info("token deleted", "token", id)
	return nil
}

// HasTokens reports whether the Factory keeps tokens.
func (s *Service) HasTokens() bool { return s.cfg.Store != nil }
