package store

import (
	"context"
	"errors"
	"time"
)

// ErrTokenLimit is returned by CreateToken when the user has as many tokens
// as they may.
var ErrTokenLimit = errors.New("the user has as many tokens as they may")

// ErrNoteProtected is returned by PutAgentNote when the note of the target
// may not be replaced by an agent.
var ErrNoteProtected = errors.New("the note may not be replaced by an agent")

// LocalUser is the id and name of the user of open mode, and of whatever
// was made before there were users.
const LocalUser = "local"

// User is a user as of their last sign-in. Role is the highest role they had
// then, "" for none.
type User struct {
	ID         string
	Name       string
	Email      string
	Role       string
	SignedInAt time.Time
}

// AuthSession is a browser's session. IDHash is the SHA-256 of the cookie's
// value, hexadecimal; the value itself is never stored.
type AuthSession struct {
	IDHash    string
	UserID    string
	Role      string
	CreatedAt time.Time
	ExpiresAt time.Time
	// Payloads says whether the session has access to payloads, as its
	// sign-in gave it.
	Payloads bool
}

// Token is a personal access token. Hash is the SHA-256 of its value,
// hexadecimal; the value itself is never stored. UserName is read from the
// user's row (the id when there is none); CreateToken ignores it.
type Token struct {
	ID         string
	Hash       string
	UserID     string
	UserName   string
	Name       string
	Role       string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
}

// Access is what the Factory keeps of its users: who they are, their
// sessions and their tokens. Every method is safe for concurrent use; the
// SQLite store implements it.
type Access interface {
	// PutUser stores a user, replacing what is kept of them.
	PutUser(ctx context.Context, u User) error
	// User returns a user, or ErrNotFound.
	User(ctx context.Context, id string) (User, error)

	// CreateAuthSession stores a new session.
	CreateAuthSession(ctx context.Context, s AuthSession) error
	// AuthSession returns a session by the hash of its value, or
	// ErrNotFound. It does not look at its expiry.
	AuthSession(ctx context.Context, idHash string) (AuthSession, error)
	// DeleteAuthSession forgets a session; one that does not exist is no
	// error.
	DeleteAuthSession(ctx context.Context, idHash string) error
	// DeleteAuthSessionsBefore forgets every session that expired before t.
	DeleteAuthSessionsBefore(ctx context.Context, t time.Time) error

	// CreateToken stores a new token, unless its user has limit tokens
	// already among those that expire after keptAfter (ErrTokenLimit).
	CreateToken(ctx context.Context, t Token, limit int, keptAfter time.Time) error
	// TokenByHash returns a token by the hash of its value, or ErrNotFound.
	// It does not look at its expiry.
	TokenByHash(ctx context.Context, hash string) (Token, error)
	// Token returns a token by its id, or ErrNotFound.
	Token(ctx context.Context, id string) (Token, error)
	// Tokens returns the tokens of a user ("" for every user's) that expire
	// after keptAfter, newest first.
	Tokens(ctx context.Context, userID string, keptAfter time.Time) ([]Token, error)
	// DeleteToken deletes a token, or returns ErrNotFound.
	DeleteToken(ctx context.Context, id string) error
	// TouchToken records when a token was last used.
	TouchToken(ctx context.Context, id string, at time.Time) error
	// DeleteTokensBefore forgets every token that expired before t.
	DeleteTokensBefore(ctx context.Context, t time.Time) error
}
