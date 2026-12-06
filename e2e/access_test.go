//go:build e2e

package e2e

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/auth/authtest"
)

// freeAddr returns a loopback address with a port that was free a moment
// ago: the public URL of the Factory is given before it listens.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// user is a browser signed in to the Factory.
type user struct {
	t    *testing.T
	base string
	b    *authtest.Browser
}

func (u *user) do(method, path string, body any, want int, out any) {
	u.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			u.t.Fatal(err)
		}
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, u.base+path, reader)
	if err != nil {
		u.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := u.b.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		u.t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			u.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// awaitVersion waits until orders runs a version.
func (u *user) awaitVersion(version int, timeout time.Duration) {
	u.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var s summary
		u.do(http.MethodGet, "/api/integrations/orders", nil, http.StatusOK, &s)
		if s.State == "running" && s.Version == version {
			return
		}
		if time.Now().After(deadline) {
			u.t.Fatalf("orders does not run version %d: %+v", version, s)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// chat sends a message and returns the change a turn proposed.
func (u *user) chat(session, text string) map[string]any {
	u.t.Helper()
	body, _ := json.Marshal(map[string]string{"text": text})
	req, _ := http.NewRequest(http.MethodPost, u.base+"/api/chat/sessions/"+session+"/messages", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := u.b.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		u.t.Fatalf("send: %d", resp.StatusCode)
	}
	var change map[string]any
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	name := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && name == "change.created":
			var e struct {
				Change map[string]any `json:"change"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e); err != nil {
				u.t.Fatal(err)
			}
			change = e.Change
		case strings.HasPrefix(line, "data: ") && name == "turn.end":
			if !strings.Contains(line, `"stopReason":"end"`) {
				u.t.Fatalf("the turn ended with %s", line)
			}
		}
	}
	if change == nil {
		u.t.Fatal("the turn proposed nothing")
	}
	return change
}

// TestAccessDemo is the demo of slice 6's access, with a fake issuer: an
// operator signs in and has the scripted assistant propose a deploy; the
// operator's approval is refused; an approver signs in and approves it.
func TestAccessDemo(t *testing.T) {
	issuer := authtest.NewIssuer(t, "aif", "e2e-client-secret")
	orders, err := filepath.Abs(filepath.Join("..", "examples", "orders.dil"))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "script.json")
	if err := os.WriteFile(script, []byte(demoScript), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	base := "http://" + addr
	t.Setenv("AIF_OIDC_CLIENT_SECRET", "e2e-client-secret")
	f := startBinary(t, aifScriptedBin, t.TempDir(), "--addr", addr, "--seed", "orders="+orders, "--agent-script", script,
		"--oidc-issuer", issuer.URL, "--oidc-client-id", "aif", "--public-url", base,
		"--oidc-role", "operator=ops", "--oidc-role", "approver=leads")
	if !strings.Contains(f.log.String(), "authentication: oidc mode") {
		t.Errorf("the log does not say the mode")
	}
	if strings.Contains(f.log.String(), "e2e-client-secret") {
		t.Error("the log holds the client's secret")
	}

	// Nobody signed in: 401.
	resp, err := http.Get(base + "/api/integrations")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", resp.StatusCode)
	}

	signIn := func(subject, name string, groups ...string) *user {
		t.Helper()
		issuer.SignInAs(authtest.Person{Subject: subject, Name: name, Groups: groups})
		b := authtest.NewBrowser()
		where, err := b.SignIn(base, "/i/orders")
		if err != nil || where != "/i/orders" {
			t.Fatalf("sign-in of %s: %q, %v", subject, where, err)
		}
		return &user{t: t, base: base, b: b}
	}
	olga := signIn("olga", "Olga", "ops")
	var session struct {
		Roles []string `json:"roles"`
		User  struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	olga.do(http.MethodGet, "/api/session", nil, http.StatusOK, &session)
	if session.User.ID != "olga" || strings.Join(session.Roles, ",") != "viewer,operator" {
		t.Errorf("olga's session = %+v", session)
	}
	olga.awaitVersion(1, 20*time.Second)

	// The operator has the assistant propose: a change request for her.
	var conv struct {
		ID string `json:"id"`
	}
	olga.do(http.MethodPost, "/api/chat/sessions", nil, http.StatusCreated, &conv)
	change := olga.chat(conv.ID, "Make intake of orders tick twice as fast and deploy it.")
	by := change["requestedBy"].(map[string]any)
	if by["kind"] != "assistant" || by["user"].(map[string]any)["id"] != "olga" || change["status"] != "pending" {
		t.Fatalf("change = %v", change)
	}
	path := "/api/changes/" + change["id"].(string) + "/approve"
	hash := map[string]string{"payloadHash": change["payloadHash"].(string)}

	// She may not approve it.
	var refused map[string]any
	olga.do(http.MethodPost, path, hash, http.StatusForbidden, &refused)
	if refused["code"] != "forbidden" || !strings.Contains(refused["detail"].(string), "approver") {
		t.Errorf("olga's approval = %v", refused)
	}
	time.Sleep(500 * time.Millisecond)
	olga.awaitVersion(1, time.Second)

	// An approver does; the runtime runs version 2.
	anna := signIn("anna", "Anna", "leads")
	var approved map[string]any
	anna.do(http.MethodPost, path, hash, http.StatusOK, &approved)
	if approved["status"] != "executed" || approved["decidedBy"].(map[string]any)["id"] != "anna" {
		t.Fatalf("approved = %v", approved)
	}
	olga.awaitVersion(2, 30*time.Second)

	// Version 2 was made by the assistant for olga; version 1, the seed, by
	// local.
	var versions struct {
		Versions []struct {
			Number int    `json:"number"`
			Author string `json:"author"`
			By     struct {
				ID string `json:"id"`
			} `json:"by"`
		} `json:"versions"`
	}
	anna.do(http.MethodGet, "/api/integrations/orders/versions", nil, http.StatusOK, &versions)
	for _, v := range versions.Versions {
		want := map[int]string{1: "local", 2: "olga"}[v.Number]
		if v.By.ID != want {
			t.Errorf("version %d is by %q, want %q", v.Number, v.By.ID, want)
		}
	}
	if len(versions.Versions) != 2 || versions.Versions[0].Author != "ai" {
		t.Errorf("versions = %+v", versions)
	}

	// Signed out, the session counts nowhere.
	olga.do(http.MethodPost, "/auth/logout", nil, http.StatusNoContent, nil)
	olga.do(http.MethodGet, "/api/integrations", nil, http.StatusUnauthorized, nil)
	if !strings.Contains(f.log.String(), `msg="signed in" component=auth user=olga`) {
		t.Error("the log does not record the sign-in")
	}
	for _, secret := range []string{"aif_session", "aif_pat_"} {
		if strings.Contains(f.log.String(), secret) {
			t.Errorf("the log holds %s", secret)
		}
	}
	f.stop()
}
