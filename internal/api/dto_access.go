package api

import (
	"github.com/skin27/aif/internal/auth"
	changereq "github.com/skin27/aif/internal/changes"
)

// The schemas of slice 6 of api/openapi.yaml about users, sessions and
// tokens, field for field, and how the Factory's values become them.

type userRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type userInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type sessionInfo struct {
	Mode          string    `json:"mode"`
	Authenticated bool      `json:"authenticated"`
	User          *userInfo `json:"user,omitempty"`
	Roles         []string  `json:"roles"`
	ExpiresAt     utc       `json:"expiresAt,omitzero"`
	// Payloads says whether the request has access to payloads.
	Payloads bool `json:"payloads"`
}

type tokenView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	User       userRef  `json:"user"`
	Roles      []string `json:"roles"`
	CreatedAt  utc      `json:"createdAt"`
	ExpiresAt  utc      `json:"expiresAt"`
	LastUsedAt utc      `json:"lastUsedAt,omitzero"`
}

type createdToken struct {
	tokenView
	Token string `json:"token"`
}

type tokenList struct {
	Tokens []tokenView `json:"tokens"`
}

type changeRequester struct {
	Kind string   `json:"kind"`
	User *userRef `json:"user,omitempty"`
}

// userRefOf is a UserRef; what was made before there were users is the
// user local's.
func userRefOf(id, name string) userRef {
	if id == "" {
		return userRef{ID: auth.Local.ID, Name: auth.Local.Name}
	}
	if name == "" {
		name = id
	}
	return userRef{ID: id, Name: name}
}

func sessionInfoView(mode auth.Mode, id auth.Identity) sessionInfo {
	out := sessionInfo{Mode: string(mode), Authenticated: id.Authenticated(), Roles: []string{}}
	if !out.Authenticated {
		return out
	}
	out.User = &userInfo{ID: id.User.ID, Name: id.User.Name, Email: id.User.Email}
	out.Roles = id.Role.Strings()
	out.ExpiresAt = utc(id.ExpiresAt)
	out.Payloads = id.HasPayloads()
	return out
}

func tokenViewOf(t auth.Token) tokenView {
	return tokenView{
		ID: t.ID, Name: t.Name, User: userRefOf(t.User.ID, t.User.Name), Roles: t.Role.Strings(),
		CreatedAt: utc(t.CreatedAt), ExpiresAt: utc(t.ExpiresAt), LastUsedAt: utc(t.LastUsedAt),
	}
}

func requesterView(r changereq.Requester) changeRequester {
	if r.Kind == "" {
		r.Kind = changereq.ByAssistant
	}
	out := changeRequester{Kind: r.Kind}
	if r.Kind != changereq.BySentinel {
		u := userRefOf(r.User.ID, r.User.Name)
		out.User = &u
	}
	return out
}

func decidedByView(c changereq.Change) *userRef {
	if c.Status == changereq.StatusPending {
		return nil
	}
	u := userRefOf(c.DecidedBy.ID, c.DecidedBy.Name)
	return &u
}
