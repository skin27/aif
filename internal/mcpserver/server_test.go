package mcpserver_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/mcpserver"
	"github.com/skin27/aif/internal/store"
)

var discard = slog.New(slog.DiscardHandler)

// env is the endpoint on the assistant of a rig, with tokens of a user in
// oidc mode (whose issuer is never reached: nobody signs in here).
type env struct {
	rig      *agentrig.Rig
	url      string
	viewer   string // a viewer's token of ursula
	operator string // an operator's token of ursula
	opID     string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	rig := agentrig.New(t, agentrig.Options{})
	a, err := auth.New(auth.Config{Store: rig.DB, Logger: discard, OIDC: &auth.OIDC{
		Issuer: "http://127.0.0.1:1", ClientID: "aif", PublicURL: "http://127.0.0.1:2",
	}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := mcpserver.New(mcpserver.Config{Tools: rig.Agent, Auth: a, Version: "1.2.3", MaxBodyBytes: 1 << 20, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ctx := context.Background()
	if err := rig.DB.PutUser(ctx, store.User{ID: "ursula", Name: "Ursula", Role: string(auth.Operator)}); err != nil {
		t.Fatal(err)
	}
	ursula := auth.Identity{User: auth.User{ID: "ursula", Name: "Ursula"}, Role: auth.Operator, Via: auth.ViaSession}
	_, viewer, err := a.CreateToken(ctx, ursula, "v", []auth.Role{auth.Viewer}, 1)
	if err != nil {
		t.Fatal(err)
	}
	op, operator, err := a.CreateToken(ctx, ursula, "o", []auth.Role{auth.Operator}, 1)
	if err != nil {
		t.Fatal(err)
	}
	return &env{rig: rig, url: srv.URL, viewer: viewer, operator: operator, opID: op.ID}
}

const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

type reply struct {
	status int
	header http.Header
	body   map[string]any
	raw    string
}

// rpc sends one message of the stateless revision, with its headers.
func (e *env) rpc(t *testing.T, token, method, params, name string, header ...string) reply {
	t.Helper()
	if params != "" {
		params += ","
	}
	body := `{"jsonrpc":"2.0","id":7,"method":"` + method + `","params":{` + params + meta + `}}`
	h := []string{"MCP-Protocol-Version", "2026-07-28", "Mcp-Method", method}
	if name != "" {
		h = append(h, "Mcp-Name", name)
	}
	return e.post(t, token, body, append(h, header...)...)
}

func (e *env) post(t *testing.T, token, body string, header ...string) reply {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := reply{status: resp.StatusCode, header: resp.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (r reply) result(t *testing.T) map[string]any {
	t.Helper()
	res, ok := r.body["result"].(map[string]any)
	if r.status != http.StatusOK || !ok {
		t.Fatalf("no result: %d %s", r.status, r.raw)
	}
	return res
}

func (r reply) rpcError(t *testing.T, status, code int) string {
	t.Helper()
	e, ok := r.body["error"].(map[string]any)
	if r.status != status || !ok || e["code"] != float64(code) {
		t.Fatalf("want error %d with status %d: %d %s", code, status, r.status, r.raw)
	}
	return e["message"].(string)
}

func toolNames(res map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, tl := range res["tools"].([]any) {
		m := tl.(map[string]any)
		out[m["name"].(string)] = m
	}
	return out
}

func TestTheEndpointServesTheAssistantsTools(t *testing.T) {
	e := newEnv(t)
	e.rig.SeedOrders(true)

	// Discover.
	res := e.rpc(t, e.viewer, "server/discover", "", "").result(t)
	info := res["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"].(map[string]any)
	if res["resultType"] != "complete" || info["name"] != "aif" || info["version"] != "1.2.3" ||
		res["supportedVersions"].([]any)[0] != "2026-07-28" || res["capabilities"].(map[string]any)["tools"] == nil {
		t.Errorf("discover = %v", res)
	}
	// The handshake revisions get initialize, without a session.
	init := e.post(t, e.viewer, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`)
	if init.result(t)["protocolVersion"] != "2025-06-18" || init.header.Get("Mcp-Session-Id") != "" {
		t.Errorf("initialize = %s", init.raw)
	}

	// A viewer's token lists the read tools; an operator's the draft and
	// mutate tools too; nobody's the ui tools.
	viewerTools := toolNames(e.rpc(t, e.viewer, "tools/list", "", "").result(t))
	operatorTools := toolNames(e.rpc(t, e.operator, "tools/list", "", "").result(t))
	for name, tl := range operatorTools {
		tier := tl["_meta"].(map[string]any)["aif.dev/tier"]
		_, toViewer := viewerTools[name]
		if (tier == "read") != toViewer {
			t.Errorf("%s (%v) is listed to a viewer: %v", name, tier, toViewer)
		}
		ann := tl["annotations"].(map[string]any)
		if len(ann) != 4 || tl["title"] == "" || tl["description"] == "" || tl["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("%s = %v", name, tl)
		}
		if tier == "read" && ann["readOnlyHint"] != true {
			t.Errorf("%s is read but not read-only: %v", name, ann)
		}
	}
	for _, name := range []string{"filter_tiles", "open"} {
		if _, ok := operatorTools[name]; ok {
			t.Errorf("the ui tool %s is listed", name)
		}
	}
	for _, name := range []string{"list_integrations", "set_note", "save_draft", "propose_deploy", "propose_scale"} {
		if _, ok := operatorTools[name]; !ok {
			t.Errorf("%s is not listed", name)
		}
	}
	if len(viewerTools) < 10 || len(operatorTools) != len(viewerTools)+10 {
		t.Errorf("%d tools for a viewer, %d for an operator", len(viewerTools), len(operatorTools))
	}

	// A read call answers what the assistant's tool answers, twice.
	res = e.rpc(t, e.viewer, "tools/call", `"name":"list_integrations","arguments":{}`, "list_integrations").result(t)
	structured := res["structuredContent"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	var again map[string]any
	if err := json.Unmarshal([]byte(text), &again); err != nil || len(structured["integrations"].([]any)) != 1 || res["isError"] != nil {
		t.Errorf("list_integrations = %v (%v)", res, err)
	}

	// A mutate call executes nothing: it makes a pending change request of
	// the token's user, without a conversation.
	res = e.rpc(t, e.operator, "tools/call", `"name":"propose_stop","arguments":{"integration":"orders","rationale":"for maintenance"}`, "propose_stop").result(t)
	id, _ := res["structuredContent"].(map[string]any)["changeId"].(string)
	c, err := e.rig.Changes.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("the change request of %v: %v", res, err)
	}
	if c.Status != changes.StatusPending || c.RequestedBy.Kind != changes.ByMCP || c.RequestedBy.User.ID != "ursula" ||
		c.RequestedBy.User.Name != "Ursula" || c.SessionID != "" || c.Kind != "stop" {
		t.Errorf("change request = %+v", c)
	}
	if d := e.rig.Detail("orders"); d.Desired != "running" {
		t.Errorf("orders was stopped: %+v", d.Summary)
	}
	// A draft tool acts as the token's user.
	e.rpc(t, e.operator, "tools/call", `"name":"set_note","arguments":{"integration":"orders","markdown":"seen by an agent"}`, "set_note").result(t)
	notes, _ := e.rig.Design.Notes(context.Background(), "orders")
	if len(notes) != 1 || notes[0].Author != design.AuthorAI || notes[0].By != "Ursula" {
		t.Errorf("notes = %+v", notes)
	}
	// It never replaces a note of a person.
	if _, err := e.rig.Design.PutNote(context.Background(), "orders", "intake", "", "a person's"); err != nil {
		t.Fatal(err)
	}
	res = e.rpc(t, e.operator, "tools/call", `"name":"set_note","arguments":{"integration":"orders","flow":"intake","markdown":"mine now"}`, "set_note").result(t)
	if res["isError"] != true || !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), "person") {
		t.Errorf("set_note over a person's note = %v", res)
	}
	notes, _ = e.rig.Design.Notes(context.Background(), "orders")
	for _, n := range notes {
		if n.Flow == "intake" && n.Markdown != "a person's" {
			t.Errorf("the person's note changed: %+v", n)
		}
	}
	// A failing tool is a result with isError.
	res = e.rpc(t, e.viewer, "tools/call", `"name":"get_integration","arguments":{"integration":"nope"}`, "get_integration").result(t)
	if res["isError"] != true {
		t.Errorf("a failing tool = %v", res)
	}

	// A tool the token's roles do not allow is an unknown tool, as one that
	// does not exist, and as a ui tool.
	for token, name := range map[string]string{e.viewer: "propose_stop", e.operator: "no_such_tool"} {
		msg := e.rpc(t, token, "tools/call", `"name":"`+name+`","arguments":{}`, name).rpcError(t, http.StatusBadRequest, -32602)
		if msg != "unknown tool: "+name {
			t.Errorf("message = %q", msg)
		}
	}
	e.rpc(t, e.viewer, "tools/call", `"name":"set_note","arguments":{}`, "set_note").rpcError(t, http.StatusBadRequest, -32602)
	e.rpc(t, e.operator, "tools/call", `"name":"filter_tiles","arguments":{}`, "filter_tiles").rpcError(t, http.StatusBadRequest, -32602)

	// Every call is audited with the user and the token, never the input.
	log, err := e.rig.DB.AuditLog(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range log {
		if l.Kind == "mcp" && l.Tool == "propose_stop" {
			found = l.UserID == "ursula" && l.TokenID == e.opID && l.ChangeID == id
		}
	}
	if !found {
		t.Errorf("no audit line of the proposal: %+v", log)
	}
}

func TestTheTransport(t *testing.T) {
	e := newEnv(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`
	stateless := []string{"MCP-Protocol-Version", "2026-07-28", "Mcp-Method", "tools/list"}

	// The token, before anything.
	r := e.post(t, "", list, stateless...)
	if r.status != http.StatusUnauthorized || r.body["code"] != "unauthenticated" || r.header.Get("WWW-Authenticate") != `Bearer realm="aif"` {
		t.Errorf("no token: %d %v %s", r.status, r.header, r.raw)
	}
	r = e.post(t, "aif_pat_unknown", list, stateless...)
	if r.status != http.StatusUnauthorized || !strings.Contains(r.header.Get("WWW-Authenticate"), "invalid_token") {
		t.Errorf("an unknown token: %d %v", r.status, r.header)
	}
	// No browser origin.
	r = e.post(t, e.viewer, list, append(stateless, "Origin", "http://127.0.0.1:2")...)
	if r.status != http.StatusForbidden || r.body["code"] != "forbidden" || r.header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("an Origin: %d %s", r.status, r.raw)
	}
	// JSON only, POST only, one message, no batch.
	r = e.post(t, e.viewer, list, append(stateless, "Content-Type", "text/plain")...)
	if r.status != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: %d", r.status)
	}
	req, _ := http.NewRequest(http.MethodGet, e.url, nil)
	req.Header.Set("Authorization", "Bearer "+e.viewer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("GET: %d %v", resp.StatusCode, resp.Header)
	}
	e.post(t, e.viewer, "["+list+"]", stateless...).rpcError(t, http.StatusBadRequest, -32600)
	e.post(t, e.viewer, "{", stateless...).rpcError(t, http.StatusBadRequest, -32700)
	if r := e.post(t, e.viewer, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); r.status != http.StatusAccepted || r.raw != "" {
		t.Errorf("a notification: %d %q", r.status, r.raw)
	}
	// The headers match the body, and the revision is one served.
	e.post(t, e.viewer, list, "MCP-Protocol-Version", "2026-07-28", "Mcp-Method", "tools/call").rpcError(t, http.StatusBadRequest, -32020)
	e.post(t, e.viewer, list, "MCP-Protocol-Version", "2026-07-28").rpcError(t, http.StatusBadRequest, -32020)
	e.rpc(t, e.viewer, "tools/call", `"name":"validate","arguments":{}`, "diff").rpcError(t, http.StatusBadRequest, -32020)
	old := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1999-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`
	msg := e.post(t, e.viewer, old, "MCP-Protocol-Version", "1999-01-01", "Mcp-Method", "tools/list")
	msg.rpcError(t, http.StatusBadRequest, -32022)
	if data := msg.body["error"].(map[string]any)["data"].(map[string]any); len(data["supported"].([]any)) != 5 {
		t.Errorf("unsupported = %v", data)
	}
	e.rpc(t, e.viewer, "resources/list", "", "").rpcError(t, http.StatusNotFound, -32601)
	// The body is capped.
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"` + strings.Repeat("x", 1<<20) + `"}}`
	if r := e.post(t, e.viewer, big, stateless...); r.status != http.StatusRequestEntityTooLarge {
		t.Errorf("a large body: %d", r.status)
	}
}

// blocking is a tool set whose one tool waits until it is released.
type blocking struct {
	release chan struct{}
	mu      sync.Mutex
	running int
	started chan struct{}
}

func (b *blocking) ExternalTools() []agent.ExternalTool {
	return []agent.ExternalTool{{Name: "wait", Description: "waits", Tier: agent.TierRead, Schema: json.RawMessage(`{"type":"object"}`)}}
}

func (b *blocking) CallTool(ctx context.Context, _ string, _ json.RawMessage, _ agent.Caller) agent.ToolResult {
	b.mu.Lock()
	b.running++
	b.mu.Unlock()
	b.started <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return agent.ToolResult{Found: true, Tier: agent.TierRead, Answer: json.RawMessage(`{"done":true}`)}
}

func TestAtMostEightRequestsAtOnce(t *testing.T) {
	rig := agentrig.New(t, agentrig.Options{})
	a, err := auth.New(auth.Config{Store: rig.DB, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := a.CreateToken(context.Background(), auth.Identity{User: auth.Local, Role: auth.Admin, Via: auth.ViaOpen}, "t", []auth.Role{auth.Viewer}, 1)
	if err != nil {
		t.Fatal(err)
	}
	tools := &blocking{release: make(chan struct{}), started: make(chan struct{}, 16)}
	h, err := mcpserver.New(mcpserver.Config{Tools: tools, Auth: a, MaxBodyBytes: 1 << 20, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	e := &env{url: srv.URL}
	call := func() reply { return e.rpc(t, token, "tools/call", `"name":"wait","arguments":{}`, "wait") }

	var wg sync.WaitGroup
	results := make(chan reply, 8)
	for range 8 {
		wg.Go(func() { results <- call() })
	}
	for range 8 {
		select {
		case <-tools.started:
		case <-time.After(5 * time.Second):
			t.Fatal("8 calls did not start")
		}
	}
	r := call()
	if r.status != http.StatusServiceUnavailable || r.header.Get("Retry-After") != "1" {
		t.Errorf("a ninth call: %d %v", r.status, r.header)
	}
	close(tools.release)
	wg.Wait()
	close(results)
	for r := range results {
		if r.result(t)["structuredContent"].(map[string]any)["done"] != true {
			t.Errorf("a call = %s", r.raw)
		}
	}
	// The slots are free again.
	if r := call(); r.status != http.StatusOK {
		t.Errorf("after the eight: %d", r.status)
	}
}
