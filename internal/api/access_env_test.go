package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/auth/authtest"
	"github.com/skin27/aif/internal/mcpserver"
	"github.com/skin27/aif/internal/sentinel"
	"github.com/skin27/aif/internal/webui"
)

// clock is a time the test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// accessEnv is the API in oidc mode over HTTP: the assistant of a rig, a
// fake issuer, sessions and tokens in the rig's store, and the MCP endpoint.
type accessEnv struct {
	rig    *agentrig.Rig
	hub    *Hub
	auth   *auth.Service
	issuer *authtest.Issuer
	clock  *clock
	url    string
}

// The groups of the fake issuer that give each role.
var testGroups = map[auth.Role][]string{
	auth.Viewer: {"viewers"}, auth.Operator: {"operators"}, auth.Approver: {"approvers"}, auth.Admin: {"admins"},
}

func newAccessEnv(t *testing.T) *accessEnv {
	t.Helper()
	hub := NewHub(HubConfig{Logger: discard, Interval: 10 * time.Millisecond})
	rig := agentrig.New(t, agentrig.Options{Publisher: hub, Sessions: hub})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); hub.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	clk := &clock{t: time.Now().UTC().Truncate(time.Second)}
	issuer := authtest.NewIssuer(t, "aif", "client-secret")
	issuer.Now = clk.Now
	var h http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	a, err := auth.New(auth.Config{
		Store: rig.DB, Now: clk.Now, Logger: discard,
		OIDC: &auth.OIDC{Issuer: issuer.URL, ClientID: "aif", ClientSecret: "client-secret", PublicURL: srv.URL, Groups: testGroups,
			PayloadGroup: payloadGroup},
	})
	if err != nil {
		t.Fatal(err)
	}
	mcp, err := mcpserver.New(mcpserver.Config{Tools: rig.Agent, Auth: a, Version: "test", MaxBodyBytes: MaxBodyBytes, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	ui, closeUI, err := webui.Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })
	sen, err := sentinel.New(context.Background(), sentinel.Config{Store: rig.DB, Fleet: rig.Fleet, Assistant: rig.Agent, Publisher: hub, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := sen.Close(closeCtx); err != nil {
			t.Error(err)
		}
	})
	h, err = NewHandler(Config{
		Fleet: rig.Fleet, Design: rig.Design, Hub: hub, Assistant: rig.Agent, Changes: rig.Changes, Sentinel: sen, Traces: rig.Traces, UI: ui, Auth: a, MCP: mcp,
		Version: "test", Logger: discard, PingInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &accessEnv{rig: rig, hub: hub, auth: a, issuer: issuer, clock: clk, url: srv.URL}
}

// payloadGroup is the group of the fake issuer that gives access to
// payloads.
const payloadGroup = "payload-readers"

// signInWithPayloads signs a new browser in as subject with role and access
// to payloads.
func (e *accessEnv) signInWithPayloads(t *testing.T, subject string, role auth.Role) *authtest.Browser {
	t.Helper()
	p := person(subject, role)
	p.Groups = append(p.Groups, payloadGroup)
	e.issuer.SignInAs(p)
	b := authtest.NewBrowser()
	where, err := b.SignIn(e.url, "/")
	if err != nil {
		t.Fatal(err)
	}
	if where != "/" {
		t.Fatalf("signed in to %q", where)
	}
	return b
}

// person is a user of the fake issuer whose groups give role.
func person(subject string, role auth.Role) authtest.Person {
	p := authtest.Person{Subject: subject, Name: "Name of " + subject, Email: subject + "@example.com", Groups: []string{"staff"}}
	if role != auth.None {
		p.Groups = append(p.Groups, testGroups[role]...)
	}
	return p
}

// signIn signs a new browser in as subject with role.
func (e *accessEnv) signIn(t *testing.T, subject string, role auth.Role) *authtest.Browser {
	t.Helper()
	e.issuer.SignInAs(person(subject, role))
	b := authtest.NewBrowser()
	where, err := b.SignIn(e.url, "/")
	if err != nil {
		t.Fatal(err)
	}
	if where != "/" {
		t.Fatalf("signed in to %q", where)
	}
	return b
}

// answer is an answer, read whole.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a answer) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(a.body, &m); err != nil {
		t.Fatalf("answer %d is not a JSON object: %s", a.status, a.body)
	}
	return m
}

// want checks the status and returns the JSON body.
func (a answer) want(t *testing.T, status int) map[string]any {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d: %s", a.status, status, a.body)
	}
	if len(a.body) == 0 {
		return nil
	}
	return a.json(t)
}

// wantProblem checks a Problem's status and code.
func (a answer) wantProblem(t *testing.T, status int, code string) map[string]any {
	t.Helper()
	m := a.want(t, status)
	if got, _ := m["code"].(string); got != code {
		t.Fatalf("code %q, want %q: %s", got, code, a.body)
	}
	return m
}

// call sends a request with a client (nil: one without cookies) and a
// token ("" for none).
func (e *accessEnv) call(t *testing.T, c *http.Client, token, method, path, body string) answer {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.url+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: raw}
}

// token makes a token of a browser's user.
func (e *accessEnv) token(t *testing.T, b *authtest.Browser, roles string, days int) (id, value string) {
	t.Helper()
	m := e.call(t, b.Client, "", http.MethodPost, "/api/tokens", `{"name":"t","roles":`+roles+`,"expiresInDays":`+itoa(days)+`}`).want(t, http.StatusCreated)
	return m["id"].(string), m["token"].(string)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// sse is an open event stream.
type sse struct {
	events chan sseEvent
	done   chan struct{}
	cancel context.CancelFunc
}

// stream opens /api/events with a client or a token.
func (e *accessEnv) stream(t *testing.T, c *http.Client, token string) *sse {
	t.Helper()
	return e.streamAt(t, c, token, "/api/events")
}

// streamAt opens an event stream at path with a client or a token.
func (e *accessEnv) streamAt(t *testing.T, c *http.Client, token, path string) *sse {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.url+path, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{}
	if c != nil {
		client.Jar = c.Jar
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("events: %d", resp.StatusCode)
	}
	s := &sse{events: make(chan sseEvent, 64), done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(s.done)
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64<<10), 4<<20)
		name := ""
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && name != "ping":
				var m map[string]any
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m)
				select {
				case s.events <- sseEvent{name, m}:
				default:
				}
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-s.done })
	return s
}

// next returns the next event of a name, or fails after a while.
func (s *sse) next(t *testing.T, name string) map[string]any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-s.events:
			if e.name == name {
				return e.data
			}
		case <-deadline:
			t.Fatalf("no %s event", name)
		}
	}
}

// none checks that no event of a name comes within d.
func (s *sse) none(t *testing.T, name string, d time.Duration) {
	t.Helper()
	deadline := time.After(d)
	for {
		select {
		case e := <-s.events:
			if e.name == name {
				t.Fatalf("an unexpected %s event: %v", name, e.data)
			}
		case <-deadline:
			return
		}
	}
}

// ended reports whether the stream ended within d.
func (s *sse) ended(d time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(d):
		return false
	}
}
