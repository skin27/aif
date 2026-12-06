package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/skin27/aif/internal/store"
)

// oidcClient is the Factory as a client of its issuer.
type oidcClient struct {
	cfg      OIDC
	secure   bool   // the public URL is https
	redirect string // the redirect URI

	mu       sync.Mutex
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

// ErrNotOIDC is returned by the sign-in in open mode.
var ErrNotOIDC = errors.New("the Factory runs in open mode: nobody signs in")

// The words of a failed sign-in, as /auth/callback redirects with them.
const (
	FailureDenied  = "denied"
	FailureExpired = "expired"
	FailureFailed  = "failed"
)

// client returns the OAuth 2 configuration and the ID token verifier, reading
// the issuer's configuration the first time it is reached.
func (s *Service) client(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	o := s.oidc
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.oauth != nil {
		return o.oauth, o.verifier, nil
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, s.cfg.HTTPClient), o.cfg.Issuer)
	if err != nil {
		return nil, nil, err
	}
	o.oauth = &oauth2.Config{
		ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, Endpoint: provider.Endpoint(),
		RedirectURL: o.redirect, Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
	}
	o.verifier = provider.VerifierContext(oidc.ClientContext(context.WithoutCancel(ctx), s.cfg.HTTPClient),
		&oidc.Config{ClientID: o.cfg.ClientID, Now: s.cfg.Now})
	return o.oauth, o.verifier, nil
}

// Prepare reads the issuer's configuration now, so that a wrong issuer is
// seen at start. In open mode it does nothing.
func (s *Service) Prepare(ctx context.Context) error {
	if s.oidc == nil {
		return nil
	}
	_, _, err := s.client(ctx)
	return err
}

// login is what the login cookie holds while a sign-in runs.
type login struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Redirect string `json:"r"`
	Expires  int64  `json:"e"` // Unix seconds
}

// SafeRedirect returns where a browser may be sent after it signed in: a
// path of this app with its query, or "/" for anything else (another host,
// a scheme, `//`, a backslash, a control character, more than 2000 bytes).
func SafeRedirect(raw string) string {
	if raw == "" || len(raw) > 2000 || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsRune(raw, '\\') {
		return "/"
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "/"
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") {
		return "/"
	}
	return raw
}

// BeginLogin starts a sign-in: it returns where to send the browser (the
// issuer's authorization endpoint, for the code flow with PKCE, a state and
// a nonce) and the login cookie that keeps them for LoginTTL. redirect is
// where the browser goes after it signed in; see SafeRedirect.
func (s *Service) BeginLogin(ctx context.Context, redirect string) (string, *http.Cookie, error) {
	if s.oidc == nil {
		return "", nil, ErrNotOIDC
	}
	conf, _, err := s.client(ctx)
	if err != nil {
		return "", nil, err
	}
	l := login{State: secret(), Nonce: secret(), Verifier: oauth2.GenerateVerifier(), Redirect: SafeRedirect(redirect),
		Expires: s.now().Add(LoginTTL).Unix()}
	value, err := s.seal(l)
	if err != nil {
		return "", nil, err
	}
	cookie := &http.Cookie{Name: LoginCookie, Value: value, Path: "/auth/", MaxAge: int(LoginTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure()}
	return conf.AuthCodeURL(l.State, oauth2.S256ChallengeOption(l.Verifier), oidc.Nonce(l.Nonce)), cookie, nil
}

// ClearLoginCookie is the cookie that clears aif_login.
func (s *Service) ClearLoginCookie() *http.Cookie {
	return &http.Cookie{Name: LoginCookie, Value: "", Path: "/auth/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure()}
}

// seal encodes and signs a login.
func (s *Service) seal(l login) (string, error) {
	raw, err := json.Marshal(l)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + base64.RawURLEncoding.EncodeToString(s.mac(payload)), nil
}

func (s *Service) mac(payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(LoginCookie + "\x00" + payload))
	return m.Sum(nil)
}

// open checks and decodes a login cookie.
func (s *Service) open(value string) (login, bool) {
	payload, sig, ok := strings.Cut(value, ".")
	if !ok {
		return login{}, false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(payload)) {
		return login{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return login{}, false
	}
	var l login
	if err := json.Unmarshal(raw, &l); err != nil {
		return login{}, false
	}
	return l, true
}

// Completed is the end of a sign-in.
type Completed struct {
	// Session is the session cookie; nil when the sign-in failed.
	Session *http.Cookie
	// Redirect is where the browser goes: the path of the sign-in, or
	// "/?authError=<Failure>".
	Redirect string
	// Failure is FailureDenied, FailureExpired or FailureFailed; "" when
	// the sign-in succeeded.
	Failure string
}

// FinishLogin ends a sign-in where the issuer sent the browser back: it
// exchanges the code, verifies the ID token and its nonce, maps its claim to
// a role, keeps the user and starts a session.
func (s *Service) FinishLogin(ctx context.Context, r *http.Request) (Completed, error) {
	if s.oidc == nil {
		return Completed{}, ErrNotOIDC
	}
	fail := func(word, reason string, err error) Completed {
		attrs := []any{"failure", word, "reason", reason}
		if err != nil {
			attrs = append(attrs, "error", err)
		}
		s.log.Warn("sign-in failed", attrs...)
		return Completed{Redirect: "/?authError=" + word, Failure: word}
	}
	query := r.URL.Query()
	if query.Get("error") != "" {
		return fail(FailureDenied, "the issuer refused, or the user cancelled", nil), nil
	}
	c, err := r.Cookie(LoginCookie)
	if err != nil {
		return fail(FailureExpired, "no sign-in in progress in this browser", nil), nil
	}
	l, ok := s.open(c.Value)
	switch {
	case !ok:
		return fail(FailureExpired, "the sign-in cookie is not the Factory's", nil), nil
	case s.now().Unix() > l.Expires:
		return fail(FailureExpired, "the sign-in took longer than 10 minutes", nil), nil
	case subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(l.State)) != 1:
		return fail(FailureExpired, "the state does not match", nil), nil
	case query.Get("code") == "":
		return fail(FailureFailed, "the issuer sent no code", nil), nil
	}
	conf, verifier, err := s.client(ctx)
	if err != nil {
		return fail(FailureFailed, "the issuer's configuration cannot be read", err), nil
	}
	tok, err := conf.Exchange(oidc.ClientContext(ctx, s.cfg.HTTPClient), query.Get("code"), oauth2.VerifierOption(l.Verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil {
			// The body may say more than the status; it is not logged.
			return fail(FailureFailed, "the issuer refused the code", errors.New(re.Response.Status)), nil
		}
		return fail(FailureFailed, "the code could not be exchanged", errors.New("the issuer's token endpoint failed")), nil
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return fail(FailureFailed, "the issuer sent no ID token", nil), nil
	}
	idToken, err := verifier.Verify(ctx, raw)
	if err != nil {
		return fail(FailureFailed, "the ID token does not verify", err), nil
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(l.Nonce)) != 1 {
		return fail(FailureFailed, "the ID token's nonce does not match", nil), nil
	}
	var claims map[string]json.RawMessage
	if err := idToken.Claims(&claims); err != nil {
		return fail(FailureFailed, "the ID token's claims cannot be read", err), nil
	}
	if !validSubject(idToken.Subject) {
		// An empty subject would be nobody, and local and sentinel are the
		// Factory's own: no issuer's user takes them.
		return fail(FailureFailed, "the ID token's subject is empty or one the Factory keeps for itself", nil), nil
	}
	user := userOf(idToken.Subject, claims)
	role := s.roleOf(claims[s.oidc.cfg.RolesClaim])
	payloads := s.payloadsOf(claims[s.oidc.cfg.RolesClaim])
	now := s.now()
	ctx = context.WithoutCancel(ctx)
	// The session the browser had, if any, ends with this sign-in.
	if old, err := r.Cookie(SessionCookie); err == nil && old.Value != "" {
		if err := s.endSession(ctx, old.Value); err != nil {
			return Completed{}, err
		}
	}
	if err := s.cfg.Store.PutUser(ctx, store.User{ID: user.ID, Name: user.Name, Email: user.Email, Role: string(role), SignedInAt: now}); err != nil {
		return Completed{}, err
	}
	value := secret()
	expires := now.Add(SessionTTL)
	if err := s.cfg.Store.CreateAuthSession(ctx, store.AuthSession{IDHash: hash(value), UserID: user.ID, Role: string(role),
		CreatedAt: now, ExpiresAt: expires, Payloads: payloads}); err != nil {
		return Completed{}, err
	}
	if err := s.cfg.Store.DeleteAuthSessionsBefore(ctx, now); err != nil {
		s.log.Warn("expired sessions were not forgotten", "error", err)
	}
	s.log.Info("signed in", "user", user.ID, "role", string(role), "payloads", payloads)
	return Completed{
		Session: &http.Cookie{Name: SessionCookie, Value: value, Path: "/", Expires: expires, MaxAge: int(SessionTTL / time.Second),
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure()},
		Redirect: l.Redirect,
	}, nil
}

// validSubject reports whether an issuer's subject can be a user of the
// Factory: not empty, and none of the ids the Factory keeps for itself.
func validSubject(sub string) bool {
	return strings.TrimSpace(sub) != "" && sub != Local.ID && sub != Sentinel.ID && sub != "*"
}

// userOf reads a user of the claims of an ID token: the name is the name
// claim, else preferred_username, else email, else the subject.
func userOf(subject string, claims map[string]json.RawMessage) User {
	str := func(name string) string {
		var v string
		if raw, ok := claims[name]; ok && json.Unmarshal(raw, &v) == nil {
			return strings.TrimSpace(v)
		}
		return ""
	}
	u := User{ID: subject, Email: str("email")}
	for _, name := range []string{str("name"), str("preferred_username"), u.Email, subject} {
		if name != "" {
			u.Name = name
			break
		}
	}
	return u
}

// roleOf maps the groups of the roles claim to the highest role they give.
func (s *Service) roleOf(raw json.RawMessage) Role {
	role := None
	for _, g := range groupsOf(raw) {
		role = Highest(role, s.group[g])
	}
	return role
}

// payloadsOf reports whether the groups of the roles claim give access to
// payloads: whether they hold the payload group.
func (s *Service) payloadsOf(raw json.RawMessage) bool {
	want := s.oidc.cfg.PayloadGroup
	return want != "" && slices.Contains(groupsOf(raw), want)
}

// groupsOf reads the groups of the roles claim: a list of strings, or one
// string.
func groupsOf(raw json.RawMessage) []string {
	var groups []string
	if err := json.Unmarshal(raw, &groups); err != nil {
		var one string
		if json.Unmarshal(raw, &one) == nil {
			groups = []string{one}
		}
	}
	return groups
}
