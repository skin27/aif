package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/auth/authtest"
)

// An ID token whose subject is empty, or one the Factory keeps for itself,
// signs nobody in.
func TestASubjectThatIsNoUserIsRefused(t *testing.T) {
	env := newAccessEnv(t)
	for _, sub := range []string{"", "local", "sentinel", "*"} {
		env.issuer.SignInAs(authtest.Person{Subject: sub, Name: "x", Groups: []string{"admins"}})
		b := authtest.NewBrowser()
		where, err := b.SignIn(env.url, "/")
		if err != nil {
			t.Fatal(err)
		}
		if where != "/?authError=failed" {
			t.Errorf("subject %q signs in to %q", sub, where)
		}
		if info := env.call(t, b.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK); info["authenticated"] != false {
			t.Errorf("subject %q has a session: %v", sub, info)
		}
	}
}

// An identity without an id lists nobody's tokens or conversations, never
// everyone's.
func TestAnEmptyIdIsNobody(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	env.session(t)
	open, err := auth.New(auth.Config{Store: env.rig.DB, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{cfg: Config{Auth: open, Assistant: env.rig.Agent}, log: discard}
	for _, h := range []http.HandlerFunc{s.listTokens, s.listSessions} {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Role: auth.Admin, Via: auth.ViaSession}))
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("a list of no one's: %d %s", rec.Code, rec.Body)
		}
	}
	if list, err := env.rig.Agent.SessionsOf(context.Background(), "user", ""); err != nil || len(list) != 0 {
		t.Errorf("the conversations of no one = %v, %v", list, err)
	}
	if list, err := open.Tokens(context.Background(), ""); err != nil || len(list) != 0 {
		t.Errorf("the tokens of no one = %v, %v", list, err)
	}
}

// A new sign-in in a browser ends the session it had.
func TestASignInEndsTheBrowsersSessionBefore(t *testing.T) {
	env := newAccessEnv(t)
	b := env.signIn(t, "alice", auth.Viewer)
	u, _ := url.Parse(env.url)
	var before string
	for _, c := range b.Jar.Cookies(u) {
		if c.Name == auth.SessionCookie {
			before = c.Value
		}
	}
	if before == "" {
		t.Fatal("no session cookie")
	}
	env.issuer.SignInAs(person("bob", auth.Operator))
	if where, err := b.SignIn(env.url, "/"); err != nil || where != "/" {
		t.Fatalf("second sign-in: %q, %v", where, err)
	}
	req, _ := http.NewRequest(http.MethodGet, env.url+"/api/session", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: before})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if info["authenticated"] != false {
		t.Errorf("the session before the new sign-in = %v", info)
	}
	if got := env.call(t, b.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK); got["user"].(map[string]any)["id"] != "bob" {
		t.Errorf("the browser is %v", got["user"])
	}
}
