// Package authtest is an OpenID Connect issuer for tests, with a signing key
// of its own, and a browser that signs in through it. The issuer serves
// discovery, its keys, an authorization endpoint that signs in whoever the
// test says (without a login page) and a token endpoint that checks the code
// and its PKCE verifier.
package authtest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

// Person is who signs in at the issuer.
type Person struct {
	Subject string
	Name    string
	Email   string
	Groups  []string
}

// Issuer is a running fake issuer.
type Issuer struct {
	// URL is the issuer's URL.
	URL      string
	ClientID string
	Secret   string
	// Now is the issuer's clock, for the times of its ID tokens. Default
	// time.Now.
	Now func() time.Time

	key   *rsa.PrivateKey
	other *rsa.PrivateKey // signs a tampered token
	srv   *httptest.Server

	mu     sync.Mutex
	next   *Person
	deny   bool
	tamper string // "", "signature", "nonce", "audience", "expired"
	grants map[string]grant
}

type grant struct {
	person    Person
	nonce     string
	challenge string
	redirect  string
}

// NewIssuer starts an issuer for one client, stopped when the test ends.
func NewIssuer(t testing.TB, clientID, secret string) *Issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	i := &Issuer{ClientID: clientID, Secret: secret, Now: time.Now, key: key, other: other, grants: map[string]grant{}}
	discovery := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k1", Algorithm: oidc.RS256}}}
	mux := http.NewServeMux()
	mux.Handle("/.well-known/openid-configuration", discovery)
	mux.Handle("/keys", discovery)
	mux.HandleFunc("/auth", i.authorize)
	mux.HandleFunc("/token", i.token)
	i.srv = httptest.NewServer(mux)
	discovery.SetIssuer(i.srv.URL)
	i.URL = i.srv.URL
	t.Cleanup(i.srv.Close)
	return i
}

// SignInAs makes p the one who signs in at the next authorization.
func (i *Issuer) SignInAs(p Person) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.next, i.deny = &p, false
}

// Deny makes the next authorization fail as a user who cancels.
func (i *Issuer) Deny() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.deny = true
}

// Tamper makes the next ID token bad: "signature" (signed with another
// key), "nonce" (another nonce), "audience" (another client) or "expired".
func (i *Issuer) Tamper(how string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tamper = how
}

func (i *Issuer) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect := q.Get("redirect_uri")
	back, err := url.Parse(redirect)
	if err != nil || redirect == "" {
		http.Error(w, "redirect_uri", http.StatusBadRequest)
		return
	}
	if q.Get("client_id") != i.ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		http.Error(w, "not an authorization request with PKCE, a state and a nonce", http.StatusBadRequest)
		return
	}
	i.mu.Lock()
	person, deny := i.next, i.deny
	i.next, i.deny = nil, false
	values := url.Values{"state": {q.Get("state")}}
	if deny || person == nil {
		values.Set("error", "access_denied")
	} else {
		code := random()
		i.grants[code] = grant{person: *person, nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: redirect}
		values.Set("code", code)
	}
	i.mu.Unlock()
	back.RawQuery = values.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (i *Issuer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != i.ClientID || secret != i.Secret {
		tokenError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	i.mu.Lock()
	g, ok := i.grants[r.PostForm.Get("code")]
	delete(i.grants, r.PostForm.Get("code"))
	tamper := i.tamper
	i.tamper = ""
	i.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case !ok || r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("redirect_uri") != g.redirect:
		tokenError(w, http.StatusBadRequest, "invalid_grant")
		return
	case base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge:
		tokenError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	now := i.Now()
	claims := map[string]any{
		"iss": i.URL, "aud": i.ClientID, "sub": g.person.Subject, "nonce": g.nonce,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "groups": g.person.Groups,
	}
	for k, v := range map[string]string{"name": g.person.Name, "email": g.person.Email} {
		if v != "" {
			claims[k] = v
		}
	}
	key := i.key
	switch tamper {
	case "signature":
		key = i.other
	case "nonce":
		claims["nonce"] = "another"
	case "audience":
		claims["aud"] = "another-client"
	case "expired":
		claims["exp"] = now.Add(-time.Minute).Unix()
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	idToken := oidctest.SignIDToken(key, "k1", oidc.RS256, string(raw))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": random(), "token_type": "Bearer", "expires_in": 3600, "id_token": idToken,
	})
}

func tokenError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
