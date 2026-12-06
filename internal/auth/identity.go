// Package auth is who a request is from and what it may do: the two modes
// of api/openapi.yaml (open, and oidc with an OpenID Connect issuer), the
// browser's sign-in and its server-side session, personal access tokens, the
// four cumulative roles, and the check of a role on a route.
//
// The identity of a request is in its context (WithIdentity, FromContext).
// What is made or decided on a user's behalf takes the user from there
// (Actor), so that the services below the API do not need another argument:
// a request without an identity, such as a test or a background task, acts
// as the user local, as everything did before there were users.
package auth

import (
	"context"
	"slices"
	"time"
)

// Role is what a user may do. Each role includes those before it.
type Role string

// The roles, from the least. None is no role at all.
const (
	None     Role = ""
	Viewer   Role = "viewer"
	Operator Role = "operator"
	Approver Role = "approver"
	Admin    Role = "admin"
)

// Roles are the roles in their order.
var Roles = []Role{Viewer, Operator, Approver, Admin}

// rank is the place of a role in Roles, from 1; 0 for None and anything
// that is not a role.
func (r Role) rank() int {
	return slices.Index(Roles, r) + 1
}

// Valid reports whether r is one of Roles.
func (r Role) Valid() bool { return r.rank() > 0 }

// Includes reports whether r includes want: whether a holder of r may do
// what needs want. Every role includes None.
func (r Role) Includes(want Role) bool { return r.rank() >= want.rank() }

// List returns r with every role it includes, in their order: the complete
// list of api/openapi.yaml's Roles. Empty (not nil) for None.
func (r Role) List() []Role {
	return slices.Clone(Roles[:r.rank()])
}

// Strings is List as strings.
func (r Role) Strings() []string {
	out := make([]string, 0, r.rank())
	for _, role := range r.List() {
		out = append(out, string(role))
	}
	return out
}

// Highest returns the highest of roles, None for none; what is not a role
// is ignored.
func Highest(roles ...Role) Role {
	best := None
	for _, r := range roles {
		if r.rank() > best.rank() {
			best = r
		}
	}
	return best
}

// Lowest returns the lower of two roles.
func Lowest(a, b Role) Role {
	if a.rank() < b.rank() {
		return a
	}
	return b
}

// User is a user, as the Factory names one.
type User struct {
	// ID is stable: the issuer's subject in oidc mode, local in open mode.
	ID string
	// Name is for people.
	Name string
	// Email is the issuer's email claim, when it has one.
	Email string
}

// The users that are not people of an issuer.
var (
	// Local is the user of open mode, and the one that made everything
	// made before there were users.
	Local = User{ID: "local", Name: "local"}
	// Sentinel is the identity the sentinel acts as.
	Sentinel = User{ID: "sentinel", Name: "sentinel"}
)

// Via is how a request was authenticated.
type Via int

// The ways a request is authenticated.
const (
	// ViaNone: it is not authenticated.
	ViaNone Via = iota
	// ViaOpen: open mode without a token, the user local.
	ViaOpen
	// ViaSession: a browser's session of oidc mode.
	ViaSession
	// ViaToken: a personal access token, in either mode.
	ViaToken
	// ViaInternal: the Factory acting by itself on a user's behalf, such
	// as the sentinel; never a request.
	ViaInternal
)

// Identity is who a request is from and what it may do.
type Identity struct {
	User User
	// Role is the highest role it has; None for none.
	Role Role
	Via  Via
	// TokenID is the token's id, for ViaToken.
	TokenID string
	// SessionKey names the session, for ViaSession: the hash of its value.
	SessionKey string
	// ExpiresAt is when the session or token ends; zero when it does not.
	ExpiresAt time.Time
	// BadToken says that the request carried credentials in an
	// Authorization header that are not a valid token: unknown, expired,
	// deleted, or not a bearer token at all.
	BadToken bool
	// Payloads says whether it has access to payloads: the message at a
	// state of a trace, which holds customers' data. It is held beside the
	// roles, implied by none: local has it in open mode, a session as its
	// sign-in gave it, a token never.
	Payloads bool
}

// Authenticated reports whether the request is a user's.
func (i Identity) Authenticated() bool { return i.Via != ViaNone }

// Has reports whether the identity is authenticated and has the role want.
func (i Identity) Has(want Role) bool { return i.Authenticated() && i.Role.Includes(want) }

// HasPayloads reports whether the identity is authenticated and has access
// to payloads. A token never has it, whatever its user may.
func (i Identity) HasPayloads() bool { return i.Authenticated() && i.Via != ViaToken && i.Payloads }

// ByToken reports whether the request was authenticated by a token.
func (i Identity) ByToken() bool { return i.Via == ViaToken }

type identityKey struct{}

// WithIdentity returns ctx carrying id.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// FromContext returns the identity ctx carries, and whether it carries one.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identityKey{}).(Identity)
	return id, ok
}

// WithActor returns ctx carrying the Factory itself acting for u, such as
// the assistant's turn for the owner of its conversation, or the sentinel.
// It keeps the token of an identity ctx carries for the same user.
func WithActor(ctx context.Context, u User) context.Context {
	id := Identity{User: u, Via: ViaInternal}
	if have, ok := FromContext(ctx); ok && have.User.ID == u.ID {
		id.TokenID = have.TokenID
	}
	return WithIdentity(ctx, id)
}

// Actor returns the user on whose behalf ctx acts: its identity's user when
// it is authenticated, else Local.
func Actor(ctx context.Context) User {
	if id, ok := FromContext(ctx); ok && id.Authenticated() && id.User.ID != "" {
		return id.User
	}
	return Local
}
