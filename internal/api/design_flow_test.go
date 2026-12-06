package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/webui"
	"github.com/skin27/aif/internal/workbench"
)

var fixtures = filepath.Join("..", "..", "api", "fixtures")

func fixture(t *testing.T, name ...string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{fixtures}, name...)...))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// nopOrchestrator takes every spec and runs nothing.
type nopOrchestrator struct{ events chan orchestrator.Event }

func (o *nopOrchestrator) Apply(context.Context, orchestrator.Spec) error { return nil }
func (o *nopOrchestrator) Events() <-chan orchestrator.Event              { return o.events }
func (o *nopOrchestrator) Close(context.Context) error                    { return nil }

type nopStatus struct{}

func (nopStatus) Status(context.Context, string) (runtime.Status, error) {
	return runtime.Status{}, nil
}

// flowEnv is the API on the real fleet and Design mode, a real store and a
// fake workbench that replays the recordings.
type flowEnv struct {
	h    http.Handler
	fake *runtimetest.MCP
	hub  *Hub
}

func newFlowEnv(t *testing.T) *flowEnv {
	t.Helper()
	db, err := store.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "aif.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	hub := NewHub(HubConfig{Logger: discard})
	fl, err := fleet.New(fleet.Config{
		Store: db, Orchestrator: &nopOrchestrator{events: make(chan orchestrator.Event)}, Client: nopStatus{},
		Sink: hub, Logger: discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fl.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake := runtimetest.NewMCP("0123456789abcdef0123456789abcdef", fixtures)
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := runtime.NewMCPClient(runtime.MCPConfig{Timeout: 5 * time.Second})
	t.Cleanup(client.Close)
	client.SetEndpoint(srv.URL+"/mcp", "0123456789abcdef0123456789abcdef")
	ds, err := design.New(design.Config{Store: db, Workbench: workbench.NewMCP(client), Fleet: fl, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	ui, closeUI, err := webui.Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })
	h, err := NewHandler(Config{Fleet: fl, Design: ds, Hub: hub, UI: ui, Version: "test", Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	return &flowEnv{h: h, fake: fake, hub: hub}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// sameValue compares a decoded answer with JSON.
func sameValue(t *testing.T, got any, want []byte) bool {
	t.Helper()
	var w any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(got, w)
}

func TestTheFlowOfSlice2(t *testing.T) {
	env := newFlowEnv(t)
	orders := string(fixture(t, "..", "..", "examples", "orders.dil"))

	// Create validates: an invalid document is refused with its diagnostics.
	bad := jsonOf(t, map[string]string{"id": "bad", "name": "Bad", "source": string(fixture(t, "orders-bad-options.dil"))})
	p := problemOf(t, do(t, env.h, http.MethodPost, "/api/integrations", bad), http.StatusUnprocessableEntity)
	if p["code"] != "invalid-document" {
		t.Errorf("code = %v", p["code"])
	}
	var want struct {
		Diagnostics any `json:"diagnostics"`
	}
	if err := json.Unmarshal(fixture(t, "factory-validation-orders-bad-options.json"), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p["diagnostics"], want.Diagnostics) {
		t.Errorf("diagnostics = %v\nwant %v", p["diagnostics"], want.Diagnostics)
	}
	wantProblem(t, do(t, env.h, http.MethodGet, "/api/integrations/bad", ""), http.StatusNotFound)

	m := wantJSON(t, do(t, env.h, http.MethodPost, "/api/integrations", jsonOf(t, map[string]string{"id": "orders", "name": "Orders", "source": orders})), http.StatusCreated)
	if m["latestVersion"] != float64(1) || m["hasDraft"] != false || m["version"] != float64(1) {
		t.Errorf("created = %v", m)
	}

	// Version 1 has the golden graph.
	v := wantJSON(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/versions/1", ""), http.StatusOK)
	wantKeys(t, "version", v, "number", "createdAt", "author", "by", "flowCount", "sha256", "deployed", "source", "canonical", "graph", "capabilities", "ungrantable")
	if !sameValue(t, v["graph"], fixture(t, "factory-graph-orders.json")) {
		t.Errorf("graph = %s", jsonOf(t, v["graph"]))
	}
	if v["canonical"] != string(fixture(t, "orders-canonical.dil")) || v["source"] != orders || v["deployed"] != true || v["flowCount"] != float64(4) {
		t.Errorf("version 1 = %v", v)
	}
	// The options of a step are in the order of the document.
	rec := do(t, env.h, http.MethodGet, "/api/integrations/orders/versions/1", "")
	if !strings.Contains(rec.Body.String(), `"options":{"name":"amount","language":"simple","value":"${body}"}`) {
		t.Error("the options of amount are not in their order")
	}
	list := wantJSON(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/versions", ""), http.StatusOK)
	if versions := list["versions"].([]any); len(versions) != 1 {
		t.Errorf("versions = %v", list)
	} else {
		wantKeys(t, "version summary", versions[0].(map[string]any), "number", "createdAt", "author", "by", "flowCount", "sha256", "deployed")
	}

	// No draft yet; an edit makes one.
	if p := problemOf(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/draft", ""), http.StatusNotFound); p["code"] != "no-draft" {
		t.Errorf("no draft: %v", p)
	}
	teach(t, env.fake, orders)
	d := wantJSON(t, do(t, env.h, http.MethodPost, "/api/integrations/orders/draft/edits",
		`{"edits":[{"op":"setOption","flow":"intake","step":"tick","option":"period","value":500}]}`), http.StatusOK)
	wantKeys(t, "draft", d, "baseVersion", "source", "validation", "graph", "changes", "updatedAt", "capabilities", "ungrantable")
	wantKeys(t, "validation", d["validation"].(map[string]any), "valid", "diagnostics", "checkedAt")
	changes := d["changes"].(map[string]any)
	if jsonOf(t, changes) != `{"flowsAdded":[],"flowsChanged":["intake"],"flowsRemoved":[],"steps":[{"change":"changed","flow":"intake","options":["period"],"step":"tick"}]}` {
		t.Errorf("changes = %s", jsonOf(t, changes))
	}
	summary := wantJSON(t, do(t, env.h, http.MethodGet, "/api/integrations/orders", ""), http.StatusOK)
	if summary["hasDraft"] != true {
		t.Errorf("summary after an edit = %v", summary)
	}

	diff := wantJSON(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/diff?from=1&to=draft", ""), http.StatusOK)
	wantKeys(t, "diff", diff, "from", "to", "lines", "added", "removed", "changes")
	if diff["added"] != float64(1) || diff["removed"] != float64(1) {
		t.Errorf("diff = added %v removed %v", diff["added"], diff["removed"])
	}
	lines := diff["lines"].([]any)
	wantKeys(t, "equal line", lines[0].(map[string]any), "op", "text", "oldLine", "newLine")
	for _, l := range lines {
		line := l.(map[string]any)
		switch line["op"] {
		case "remove":
			wantKeys(t, "removed line", line, "op", "text", "oldLine")
		case "add":
			wantKeys(t, "added line", line, "op", "text", "newLine")
		}
	}

	saved := wantJSON(t, do(t, env.h, http.MethodPost, "/api/integrations/orders/draft/save", `{"message":"twice as fast"}`), http.StatusCreated)
	if saved["number"] != float64(2) || saved["message"] != "twice as fast" || saved["deployed"] != false {
		t.Errorf("saved = %v", saved)
	}
	if p := problemOf(t, do(t, env.h, http.MethodPost, "/api/integrations/orders/draft/save", `{}`), http.StatusNotFound); p["code"] != "no-draft" {
		t.Errorf("save without a draft: %v", p)
	}
	if p := problemOf(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/diff?from=draft&to=1", ""), http.StatusNotFound); p["code"] != nil {
		t.Errorf("a diff is not a draft operation: %v", p)
	}

	s := wantJSON(t, do(t, env.h, http.MethodPost, "/api/integrations/orders/deploy", `{"version":2}`), http.StatusAccepted)
	if s["version"] != float64(2) || s["latestVersion"] != float64(2) || s["hasDraft"] != false {
		t.Errorf("deploy answered %v", s)
	}
	problemOf(t, do(t, env.h, http.MethodPost, "/api/integrations/orders/deploy", `{"version":3}`), http.StatusNotFound)

	// Notes round trip.
	wantJSON(t, do(t, env.h, http.MethodPut, "/api/integrations/orders/notes", `{"target":{"flow":"intake","step":"tick"},"markdown":"twice a second"}`), http.StatusOK)
	wantJSON(t, do(t, env.h, http.MethodPut, "/api/integrations/orders/notes", `{"target":{},"markdown":"the integration"}`), http.StatusOK)
	notes := wantJSON(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/notes", ""), http.StatusOK)
	if jsonOf(t, notes["notes"].([]any)[0].(map[string]any)["target"]) != `{}` || len(notes["notes"].([]any)) != 2 {
		t.Errorf("notes = %v", notes)
	}
	do(t, env.h, http.MethodDelete, "/api/integrations/orders/notes?flow=intake&step=tick", "")
	notes = wantJSON(t, do(t, env.h, http.MethodGet, "/api/integrations/orders/notes", ""), http.StatusOK)
	if len(notes["notes"].([]any)) != 1 {
		t.Errorf("notes after delete = %v", notes)
	}
	problemOf(t, do(t, env.h, http.MethodGet, "/api/integrations/nope/notes", ""), http.StatusNotFound)

	// Without the workbench, what needs it answers 503.
	env.fake.Fail(http.StatusServiceUnavailable)
	if p := problemOf(t, do(t, env.h, http.MethodPut, "/api/integrations/orders/draft", jsonOf(t, map[string]string{"source": orders})), http.StatusServiceUnavailable); p["code"] != "workbench-unavailable" {
		t.Errorf("unavailable: %v", p)
	}
	problemOf(t, do(t, env.h, http.MethodGet, "/api/catalog/timer", ""), http.StatusServiceUnavailable)
	// The catalog was read before: it is kept until the workbench restarts.
	wantJSON(t, do(t, env.h, http.MethodGet, "/api/catalog", ""), http.StatusOK)
}

// teach makes the fake workbench answer for orders.dil with the period of
// tick set to 500, as DIF does.
func teach(t *testing.T, fake *runtimetest.MCP, orders string) {
	t.Helper()
	canonical, err := runtimetest.CanonicalOrdersJSON(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := dil.Decode([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	edited, err := dil.Apply(doc, []dil.Edit{{Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("500")}})
	if err != nil {
		t.Fatal(err)
	}
	editedJSON := string(dil.Encode(edited))
	text := strings.Replace(string(fixture(t, "orders-canonical.dil")), "period: 1000", "period: 500", 1)
	fake.Answer("dif_convert", editedJSON, "dil", map[string]string{"format": "dil", "content": text})
	fake.Answer("dif_convert", text, "json", map[string]string{"format": "json", "content": editedJSON})
	fake.Answer("dif_validate", text, "", map[string]any{"valid": true, "diagnostics": []any{}, "capabilities": []any{}})
	var describe any
	var rec struct {
		Result struct {
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(fixture(t, "dif-mcp", "describe-orders.json"), &rec); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rec.Result.StructuredContent, &describe); err != nil {
		t.Fatal(err)
	}
	fake.Answer("dif_describe", text, "", describe)
	_ = orders
}

func TestCatalogAnswersAsRecorded(t *testing.T) {
	env := newFlowEnv(t)
	m := wantJSON(t, do(t, env.h, http.MethodGet, "/api/catalog", ""), http.StatusOK)
	if !sameValue(t, m, fixture(t, "factory-catalog-list.json")) {
		t.Error("the catalog list differs from factory-catalog-list.json")
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(fixture(t, "factory-catalog-orders.json"), &entries); err != nil {
		t.Fatal(err)
	}
	for name, want := range entries {
		got := wantJSON(t, do(t, env.h, http.MethodGet, "/api/catalog/"+name, ""), http.StatusOK)
		if !sameValue(t, got, want) {
			t.Errorf("%s = %s\nwant %s", name, jsonOf(t, got), want)
		}
	}
	problemOf(t, do(t, env.h, http.MethodGet, "/api/catalog/nosuch", ""), http.StatusNotFound)
}
