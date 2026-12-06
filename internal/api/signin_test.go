package api

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/auth/authtest"
)

// cookieOf returns a cookie an answer sets, or fails.
func cookieOf(t *testing.T, h http.Header, name string) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: h}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no cookie %s in %v", name, h.Values("Set-Cookie"))
	return nil
}

func roles(m map[string]any) []string {
	out := []string{}
	for _, r := range m["roles"].([]any) {
		out = append(out, r.(string))
	}
	return out
}

func TestSignInWithTheIssuer(t *testing.T) {
	env := newAccessEnv(t)

	// Without a session: not signed in, and the API answers 401.
	info := env.call(t, nil, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK)
	if info["mode"] != "oidc" || info["authenticated"] != false || len(roles(info)) != 0 || info["user"] != nil {
		t.Errorf("session without a cookie = %v", info)
	}
	a := env.call(t, nil, "", http.MethodGet, "/api/integrations", "")
	a.wantProblem(t, http.StatusUnauthorized, "unauthenticated")
	if got := a.header.Get("WWW-Authenticate"); got != `Bearer realm="aif"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}

	// The browser goes to the issuer with PKCE, a state and a nonce, which
	// the login cookie keeps.
	env.issuer.SignInAs(person("u-ops", auth.Operator))
	b := authtest.NewBrowser()
	resp, err := b.Get(env.url + "/auth/login?redirect=" + url.QueryEscape("/i/orders?tab=notes"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	to, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(to.String(), env.issuer.URL+"/auth?") {
		t.Fatalf("login sends the browser to %q", resp.Header.Get("Location"))
	}
	q := to.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("nonce") == "" ||
		q.Get("client_id") != "aif" || q.Get("redirect_uri") != env.url+"/auth/callback" || !strings.Contains(q.Get("scope"), "openid") {
		t.Errorf("authorization request = %v", q)
	}
	login := cookieOf(t, resp.Header, auth.LoginCookie)
	if !login.HttpOnly || login.SameSite != http.SameSiteLaxMode || login.MaxAge != 600 || login.Secure {
		t.Errorf("login cookie = %+v", login)
	}
	for _, secret := range []string{q.Get("state"), q.Get("nonce")} {
		if strings.Contains(login.Value, secret) {
			t.Error("the login cookie holds a secret in the clear") // it is encoded, and signed
		}
	}

	// The issuer sends it back; the Factory starts a session and redirects
	// to the path of the sign-in.
	callback, err := b.Get(to.String())
	if err != nil {
		t.Fatal(err)
	}
	callback.Body.Close()
	resp, err = b.Get(callback.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/i/orders?tab=notes" {
		t.Fatalf("callback: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	session := cookieOf(t, resp.Header, auth.SessionCookie)
	if !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Path != "/" || session.Secure || len(session.Value) < 43 {
		t.Errorf("session cookie = %+v", session)
	}
	if c := cookieOf(t, resp.Header, auth.LoginCookie); c.MaxAge >= 0 {
		t.Errorf("the login cookie is not cleared: %+v", c)
	}

	// The session: the user, roles from the groups, 12 hours.
	info = env.call(t, b.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK)
	user := info["user"].(map[string]any)
	if info["authenticated"] != true || user["id"] != "u-ops" || user["name"] != "Name of u-ops" || user["email"] != "u-ops@example.com" ||
		!reflect.DeepEqual(roles(info), []string{"viewer", "operator"}) {
		t.Errorf("session = %v", info)
	}
	if want := env.clock.Now().Add(12 * time.Hour).Format(time.RFC3339); info["expiresAt"] != want {
		t.Errorf("expiresAt = %v, want %s", info["expiresAt"], want)
	}
	env.call(t, b.Client, "", http.MethodGet, "/api/integrations", "").want(t, http.StatusOK)
	env.call(t, b.Client, "", http.MethodPost, "/api/changes/cr-x/approve", `{"payloadHash":"x"}`).wantProblem(t, http.StatusForbidden, "forbidden")

	// The roles are cumulative: approvers and admins have every role before.
	for role, want := range map[auth.Role][]string{
		auth.Viewer:   {"viewer"},
		auth.Approver: {"viewer", "operator", "approver"},
		auth.Admin:    {"viewer", "operator", "approver", "admin"},
	} {
		other := env.signIn(t, "u-"+string(role), role)
		if got := roles(env.call(t, other.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s has %v, want %v", role, got, want)
		}
	}

	// A user whose groups map to no role signs in, and reads only
	// /api/session.
	nobody := env.signIn(t, "u-nobody", auth.None)
	info = env.call(t, nobody.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK)
	if info["authenticated"] != true || len(roles(info)) != 0 {
		t.Errorf("session of a user without a role = %v", info)
	}
	p2 := env.call(t, nobody.Client, "", http.MethodGet, "/api/integrations", "").wantProblem(t, http.StatusForbidden, "forbidden")
	if p2["detail"] != "needs the role viewer" {
		t.Errorf("403 = %v", p2)
	}

	// Logout: the Factory forgets the session, so its cookie counts nowhere.
	value := session.Value
	out := env.call(t, b.Client, "", http.MethodPost, "/auth/logout", "")
	if out.status != http.StatusNoContent || cookieOf(t, out.header, auth.SessionCookie).MaxAge >= 0 {
		t.Fatalf("logout = %d %v", out.status, out.header)
	}
	req, _ := http.NewRequest(http.MethodGet, env.url+"/api/integrations", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: value})
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the cookie of a session that ended: %d", resp.StatusCode)
	}
	// Logout without a session changes nothing, and is 204 all the same.
	if a := env.call(t, nil, "", http.MethodPost, "/auth/logout", ""); a.status != http.StatusNoContent {
		t.Errorf("logout without a session: %d", a.status)
	}
}

func TestASessionEndsAfterTwelveHours(t *testing.T) {
	env := newAccessEnv(t)
	b := env.signIn(t, "u1", auth.Viewer)
	env.clock.Add(12*time.Hour - time.Second)
	env.call(t, b.Client, "", http.MethodGet, "/api/integrations", "").want(t, http.StatusOK)
	env.clock.Add(time.Second)
	env.call(t, b.Client, "", http.MethodGet, "/api/integrations", "").wantProblem(t, http.StatusUnauthorized, "unauthenticated")
	if info := env.call(t, b.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK); info["authenticated"] != false {
		t.Errorf("an expired session = %v", info)
	}
}

// failedSignIn runs a sign-in whose callback is spoiled by spoil, and
// checks where it ends and that it has no session.
func failedSignIn(t *testing.T, env *accessEnv, b *authtest.Browser, callback, want string) {
	t.Helper()
	where, err := b.Callback(callback)
	if err != nil {
		t.Fatal(err)
	}
	if where != "/?authError="+want {
		t.Errorf("a failed sign-in ends at %q, want /?authError=%s", where, want)
	}
	if info := env.call(t, b.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK); info["authenticated"] != false {
		t.Errorf("a failed sign-in has a session: %v", info)
	}
}

func TestASignInThatFails(t *testing.T) {
	env := newAccessEnv(t)
	authorize := func(b *authtest.Browser) string {
		t.Helper()
		env.issuer.SignInAs(person("u1", auth.Operator))
		callback, err := b.Authorize(env.url, "/")
		if err != nil {
			t.Fatal(err)
		}
		return callback
	}

	t.Run("a state that does not match", func(t *testing.T) {
		b := authtest.NewBrowser()
		u, _ := url.Parse(authorize(b))
		q := u.Query()
		q.Set("state", "forged")
		u.RawQuery = q.Encode()
		failedSignIn(t, env, b, u.String(), "expired")
	})
	t.Run("another browser's callback", func(t *testing.T) {
		callback := authorize(authtest.NewBrowser())
		failedSignIn(t, env, authtest.NewBrowser(), callback, "expired")
	})
	t.Run("a sign-in that took longer than 10 minutes", func(t *testing.T) {
		b := authtest.NewBrowser()
		callback := authorize(b)
		env.clock.Add(10*time.Minute + time.Second)
		failedSignIn(t, env, b, callback, "expired")
	})
	t.Run("the user cancelled", func(t *testing.T) {
		b := authtest.NewBrowser()
		env.issuer.Deny()
		callback, err := b.Authorize(env.url, "/")
		if err != nil {
			t.Fatal(err)
		}
		failedSignIn(t, env, b, callback, "denied")
	})
	for _, how := range []string{"signature", "nonce", "audience", "expired"} {
		t.Run("an ID token with a bad "+how, func(t *testing.T) {
			b := authtest.NewBrowser()
			callback := authorize(b)
			env.issuer.Tamper(how)
			failedSignIn(t, env, b, callback, "failed")
		})
	}
	t.Run("a code the issuer does not know", func(t *testing.T) {
		b := authtest.NewBrowser()
		u, _ := url.Parse(authorize(b))
		q := u.Query()
		q.Set("code", "made-up")
		u.RawQuery = q.Encode()
		failedSignIn(t, env, b, u.String(), "failed")
	})
	t.Run("a login cookie that is not the Factory's", func(t *testing.T) {
		b := authtest.NewBrowser()
		callback := authorize(b)
		u, _ := url.Parse(env.url + "/auth/")
		cookies := b.Jar.Cookies(u)
		for _, c := range cookies {
			if c.Name == auth.LoginCookie {
				c.Value = "x" + c.Value
				c.Path = "/auth/"
			}
		}
		b.Jar.SetCookies(u, cookies)
		failedSignIn(t, env, b, callback, "expired")
	})
}

func TestTheCallbackRedirectsOnlyWithinTheApp(t *testing.T) {
	env := newAccessEnv(t)
	for _, tc := range []struct{ redirect, want string }{
		{"/i/orders?tab=notes", "/i/orders?tab=notes"},
		{"", "/"},
		{"//evil.example/x", "/"},
		{"https://evil.example/", "/"},
		{"/\\evil.example", "/"},
		{"evil", "/"},
		{"/a\r\nSet-Cookie: x=1", "/"},
		{"javascript:alert(1)", "/"},
		{"/" + strings.Repeat("a", 2000), "/"},
	} {
		env.issuer.SignInAs(person("u1", auth.Viewer))
		b := authtest.NewBrowser()
		callback, err := b.Authorize(env.url, tc.redirect)
		if err != nil {
			t.Fatal(err)
		}
		where, err := b.Callback(callback)
		if err != nil {
			t.Fatal(err)
		}
		if where != tc.want {
			t.Errorf("redirect %q ends at %q, want %q", tc.redirect, where, tc.want)
		}
	}
	// SafeRedirect, on its own.
	for raw, want := range map[string]string{"/ok": "/ok", "/ok?a=b": "/ok?a=b", "/%2F%2Fevil": "/%2F%2Fevil", "//x": "/", "/\tx": "/"} {
		if got := auth.SafeRedirect(raw); got != want {
			t.Errorf("SafeRedirect(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestOpenModeHasNoSignIn(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	for _, path := range []string{"/auth/login", "/auth/callback"} {
		problemOf(t, do(t, env.h, http.MethodGet, path, ""), http.StatusNotFound)
	}
	wantStatus(t, do(t, env.h, http.MethodPost, "/auth/logout", ""), http.StatusNoContent)
	m := wantJSON(t, do(t, env.h, http.MethodGet, "/api/session", ""), http.StatusOK)
	if m["mode"] != "open" || m["authenticated"] != true || m["user"].(map[string]any)["id"] != "local" || len(roles(m)) != 4 || m["expiresAt"] != nil {
		t.Errorf("session in open mode = %v", m)
	}
	// A token that is not valid is 401 in either mode; /api/session says
	// it is not authenticated.
	rec := do(t, env.h, http.MethodGet, "/api/integrations", "", "Authorization", "Bearer aif_pat_nope")
	p := problemOf(t, rec, http.StatusUnauthorized)
	if p["code"] != "unauthenticated" || rec.Header().Get("WWW-Authenticate") != `Bearer realm="aif", error="invalid_token"` {
		t.Errorf("a bad token: %v %v", p, rec.Header())
	}
	m = wantJSON(t, do(t, env.h, http.MethodGet, "/api/session", "", "Authorization", "Bearer aif_pat_nope"), http.StatusOK)
	if m["authenticated"] != false || len(roles(m)) != 0 {
		t.Errorf("session with a bad token = %v", m)
	}
	// Health needs nothing, whatever is sent.
	wantStatus(t, do(t, env.h, http.MethodGet, "/api/health", "", "Authorization", "Basic x"), http.StatusOK)
}
