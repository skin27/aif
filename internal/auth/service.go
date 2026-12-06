package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/store"
)

// Mode is how the Factory authenticates, as GET /api/session reports it.
type Mode string

// The modes.
const (
	// ModeOpen: no issuer; a request without credentials is the user local
	// with every role.
	ModeOpen Mode = "open"
	// ModeOIDC: users sign in with an OpenID Connect issuer.
	ModeOIDC Mode = "oidc"
)

// The names of the cookies.
const (
	SessionCookie = "aif_session"
	LoginCookie   = "aif_login"
)

// The limits of api/openapi.yaml.
const (
	// SessionTTL is how long a session lasts after its sign-in.
	SessionTTL = 12 * time.Hour
	// LoginTTL is how long a sign-in may take.
	LoginTTL = 10 * time.Minute
	// MaxTokens is the most tokens a user has, expired ones still listed
	// included.
	MaxTokens = 50
	// TokenKept is how long a token is listed after it expired.
	TokenKept = 30 * 24 * time.Hour
	// MaxTokenDays is the longest a token lasts.
	MaxTokenDays = 365
	// TokenPrefix starts the value of every token, for secret scanners.
	TokenPrefix = "aif_pat_"
)

// secretBytes is the size of every random secret: a session's value, a
// token's value, a sign-in's state and nonce, the key of the login cookie.
const secretBytes = 32

// Config holds what a Service is made of.
type Config struct {
	// Store keeps users, sessions and tokens. Without it there are no
	// tokens, and only open mode.
	Store store.Access
	// OIDC selects oidc mode; nil is open mode.
	OIDC *OIDC
	// HTTPClient reaches the issuer. Default a client with a timeout of
	// 10 seconds.
	HTTPClient *http.Client
	Logger     *slog.Logger     // default slog.Default()
	Now        func() time.Time // default time.Now
}

// OIDC configures oidc mode.
type OIDC struct {
	// Issuer is the issuer's URL, from which its configuration is read.
	Issuer string
	// ClientID and ClientSecret are the Factory's client at the issuer; the
	// secret is empty for a public client.
	ClientID     string
	ClientSecret string
	// PublicURL is where browsers reach the Factory: scheme and host, such
	// as https://aif.example. The redirect URI is PublicURL/auth/callback.
	PublicURL string
	// RolesClaim is the claim of the ID token that holds the user's groups.
	// Default "groups".
	RolesClaim string
	// Groups maps a role to the groups that give it.
	Groups map[Role][]string
	// PayloadGroup is the group of the roles claim that gives access to
	// payloads; "" gives it to nobody.
	PayloadGroup string
}

// Service authenticates requests and keeps sessions and tokens.
type Service struct {
	cfg   Config
	log   *slog.Logger
	mode  Mode
	oidc  *oidcClient // nil in open mode
	key   []byte      // signs the login cookie
	group map[string]Role

	mu       sync.Mutex
	watchers map[string]map[chan struct{}]struct{}
}

// New returns a Service. In oidc mode it reads the issuer's configuration
// when it is first needed, not here: an issuer that cannot be reached at
// start is retried at the next sign-in.
func New(cfg Config) (*Service, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	s := &Service{cfg: cfg, log: cfg.Logger.With("component", "auth"), mode: ModeOpen, watchers: map[string]map[chan struct{}]struct{}{}}
	s.key = randomBytes(secretBytes)
	if cfg.OIDC == nil {
		return s, nil
	}
	o := *cfg.OIDC
	if cfg.Store == nil {
		return nil, errors.New("auth: oidc mode needs a store for its sessions")
	}
	if o.Issuer == "" || o.ClientID == "" || o.PublicURL == "" {
		return nil, errors.New("auth: oidc mode needs an issuer, a client id and the public URL")
	}
	u, err := url.Parse(o.PublicURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("auth: public URL %q: not an http or https URL", o.PublicURL)
	}
	if o.RolesClaim == "" {
		o.RolesClaim = "groups"
	}
	s.group = map[string]Role{}
	for role, groups := range o.Groups {
		if !role.Valid() {
			return nil, fmt.Errorf("auth: %q is not a role", role)
		}
		for _, g := range groups {
			s.group[g] = Highest(s.group[g], role)
		}
	}
	s.mode = ModeOIDC
	s.oidc = &oidcClient{cfg: o, secure: u.Scheme == "https", redirect: strings.TrimRight(o.PublicURL, "/") + "/auth/callback"}
	return s, nil
}

// Mode returns the mode.
func (s *Service) Mode() Mode { return s.mode }

func (s *Service) now() time.Time { return s.cfg.Now().UTC() }

// randomBytes returns n random bytes.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return b
}

// secret returns a new random secret, as text.
func secret() string { return base64.RawURLEncoding.EncodeToString(randomBytes(secretBytes)) }

// hash is the SHA-256 of a secret, as it is kept.
func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// Middleware puts the identity of each request in its context.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), s.Authenticate(r))))
	})
}

// Authenticate returns who a request is from. An Authorization header alone
// counts when there is one: a valid bearer token is its user with the
// token's roles, anything else is not authenticated (BadToken). Without
// one, in open mode the request is the user local with every role, and in
// oidc mode the session of its cookie, if it is valid.
func (s *Service) Authenticate(r *http.Request) Identity {
	if values := r.Header.Values("Authorization"); len(values) > 0 {
		return s.byToken(r.Context(), values)
	}
	if s.mode == ModeOpen {
		return Identity{User: Local, Role: Admin, Via: ViaOpen, Payloads: true}
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return Identity{}
	}
	return s.bySession(r.Context(), c.Value)
}

// bearer returns the token of an Authorization header, "" when it does not
// hold exactly one bearer token.
func bearer(values []string) string {
	if len(values) != 1 {
		return ""
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// BearerToken returns the bearer token of a request, "" when it has none.
func BearerToken(r *http.Request) string { return bearer(r.Header.Values("Authorization")) }

func (s *Service) byToken(ctx context.Context, values []string) Identity {
	bad := Identity{BadToken: true}
	value := bearer(values)
	if s.cfg.Store == nil || !strings.HasPrefix(value, TokenPrefix) || len(value) > len(TokenPrefix)+64 {
		return bad
	}
	h := hash(value)
	t, err := s.cfg.Store.TokenByHash(ctx, h)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Error("a token was not read", "error", err)
		}
		return bad
	}
	if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 {
		return bad
	}
	now := s.now()
	if !now.Before(t.ExpiresAt) {
		return bad
	}
	user, userRole := s.user(ctx, t.UserID)
	if minute := now.Truncate(time.Minute); t.LastUsedAt.Before(minute) {
		if err := s.cfg.Store.TouchToken(context.WithoutCancel(ctx), t.ID, minute); err != nil {
			s.log.Warn("a token's last use was not recorded", "token", t.ID, "error", err)
		}
	}
	return Identity{User: user, Role: Lowest(Role(t.Role), userRole), Via: ViaToken, TokenID: t.ID, ExpiresAt: t.ExpiresAt}
}

// user returns a user and the role they had at their last sign-in. The
// user local has every role in open mode and none in oidc mode, where
// nobody signs in as local.
func (s *Service) user(ctx context.Context, id string) (User, Role) {
	if id == Local.ID {
		if s.mode == ModeOpen {
			return Local, Admin
		}
		return Local, None
	}
	if s.cfg.Store == nil {
		return User{ID: id, Name: id}, None
	}
	u, err := s.cfg.Store.User(ctx, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Error("a user was not read", "error", err)
		}
		return User{ID: id, Name: id}, None
	}
	return User{ID: u.ID, Name: u.Name, Email: u.Email}, Role(u.Role)
}

func (s *Service) bySession(ctx context.Context, value string) Identity {
	key := hash(value)
	a, err := s.cfg.Store.AuthSession(ctx, key)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Error("a session was not read", "error", err)
		}
		return Identity{}
	}
	if !s.now().Before(a.ExpiresAt) {
		return Identity{}
	}
	user, _ := s.user(ctx, a.UserID)
	return Identity{User: user, Role: Role(a.Role), Via: ViaSession, SessionKey: key, ExpiresAt: a.ExpiresAt, Payloads: a.Payloads}
}

// Watch returns a channel that is closed when the session or the token of
// id ends: when it is deleted (logout, a deleted token) or expires. stop
// releases it. For an identity that does not end, the channel is never
// closed.
func (s *Service) Watch(id Identity) (ended <-chan struct{}, stop func()) {
	key := watchKey(id)
	if key == "" {
		return nil, func() {}
	}
	ch := make(chan struct{})
	s.mu.Lock()
	if s.watchers[key] == nil {
		s.watchers[key] = map[chan struct{}]struct{}{}
	}
	s.watchers[key][ch] = struct{}{}
	s.mu.Unlock()
	var timer *time.Timer
	if !id.ExpiresAt.IsZero() {
		timer = time.AfterFunc(id.ExpiresAt.Sub(s.now()), func() { s.end(key, ch) })
	}
	// A logout or a deleted token between the authentication of the request
	// and now revoked no watcher of it: look again, now that this one is
	// registered and a revoke from here on closes it.
	if !s.alive(context.Background(), id) {
		s.end(key, ch)
	}
	return ch, func() {
		if timer != nil {
			timer.Stop()
		}
		s.mu.Lock()
		delete(s.watchers[key], ch)
		if len(s.watchers[key]) == 0 {
			delete(s.watchers, key)
		}
		s.mu.Unlock()
	}
}

// alive reports whether the session or token of id is still kept and has
// not expired. An error of the store counts as alive: the stream ends at the
// next revoke or at its expiry all the same.
func (s *Service) alive(ctx context.Context, id Identity) bool {
	var expires time.Time
	var err error
	switch id.Via {
	case ViaSession:
		var a store.AuthSession
		a, err = s.cfg.Store.AuthSession(ctx, id.SessionKey)
		expires = a.ExpiresAt
	case ViaToken:
		var t store.Token
		t, err = s.cfg.Store.Token(ctx, id.TokenID)
		expires = t.ExpiresAt
	default:
		return true
	}
	if errors.Is(err, store.ErrNotFound) {
		return false
	}
	if err != nil {
		s.log.Warn("a session or token was not read again", "error", err)
		return true
	}
	return s.now().Before(expires)
}

func watchKey(id Identity) string {
	switch id.Via {
	case ViaSession:
		return "session:" + id.SessionKey
	case ViaToken:
		return "token:" + id.TokenID
	}
	return ""
}

// end closes one watcher, once.
func (s *Service) end(key string, ch chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.watchers[key][ch]; ok {
		delete(s.watchers[key], ch)
		close(ch)
	}
}

// revoke closes every watcher of a session or token.
func (s *Service) revoke(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.watchers[key] {
		close(ch)
	}
	delete(s.watchers, key)
}

// Logout ends the session of a request: the Factory forgets it and its
// streams are closed. A request with an Authorization header, or in open
// mode, changes nothing. It reports whether the session cookie is to be
// cleared, and an error when the Factory could not forget the session,
// which then still counts.
func (s *Service) Logout(r *http.Request) (clear bool, err error) {
	if s.mode != ModeOIDC || len(r.Header.Values("Authorization")) > 0 {
		return false, nil
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return true, nil
	}
	if err := s.endSession(context.WithoutCancel(r.Context()), c.Value); err != nil {
		return false, err
	}
	s.log.Info("signed out")
	return true, nil
}

// endSession forgets the session of a cookie's value and closes its
// streams.
func (s *Service) endSession(ctx context.Context, value string) error {
	key := hash(value)
	if err := s.cfg.Store.DeleteAuthSession(ctx, key); err != nil {
		return fmt.Errorf("forget the session: %w", err)
	}
	s.revoke("session:" + key)
	return nil
}

// ClearSessionCookie is the cookie that clears aif_session.
func (s *Service) ClearSessionCookie() *http.Cookie {
	return &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure()}
}

func (s *Service) secure() bool { return s.oidc != nil && s.oidc.secure }
