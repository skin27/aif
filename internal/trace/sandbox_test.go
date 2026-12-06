package trace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/workbench"
)

// fakeDesign is the Design mode with one version and a draft, whose trace
// is the recording of dif_trace on flow price of orders.
type fakeDesign struct {
	t       *testing.T
	version design.Version
	draft   *design.Draft
	traced  []design.TraceRequest
}

func (d *fakeDesign) Version(_ context.Context, _ string, n int) (design.Version, error) {
	if n != d.version.Number {
		return design.Version{}, &design.NotFoundError{What: "there is no such version"}
	}
	return d.version, nil
}

func (d *fakeDesign) Draft(context.Context, string) (design.Draft, error) {
	if d.draft == nil {
		return design.Draft{}, &design.NotFoundError{What: "there is no draft", Code: "no-draft"}
	}
	return *d.draft, nil
}

func (d *fakeDesign) Check(context.Context, string) (design.Validation, []design.Capability, error) {
	return design.Validation{Valid: true}, d.version.Capabilities, nil
}

// Trace answers the recording of api/fixtures/dif-mcp/trace-orders-price.json.
func (d *fakeDesign) Trace(_ context.Context, req design.TraceRequest) (design.Trace, error) {
	d.traced = append(d.traced, req)
	raw, err := os.ReadFile(filepath.Join("..", "..", "api", "fixtures", "dif-mcp", "trace-orders-price.json"))
	if err != nil {
		d.t.Fatal(err)
	}
	var rec struct {
		Result struct {
			Structured json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		d.t.Fatal(err)
	}
	var out design.Trace
	if err := json.Unmarshal(rec.Result.Structured, &out); err != nil {
		d.t.Fatal(err)
	}
	return out, nil
}

// ordersGraph is the graph of orders, enough for a sandbox run: price is
// hermetic, intake reaches outside in a step that is not its source.
func ordersGraph() *dil.Graph {
	return &dil.Graph{Flows: []dil.Flow{
		{ID: "price", Source: "in", Steps: []dil.Step{{ID: "in"}, {ID: "total"}}},
		{ID: "intake", Source: "tick", Steps: []dil.Step{{ID: "tick"}, {ID: "post"}}},
		{ID: "poller", Source: "poll", Steps: []dil.Step{{ID: "poll"}, {ID: "log"}}},
	}}
}

func TestSandboxRun(t *testing.T) {
	d := &fakeDesign{t: t, version: design.Version{Number: 1, Source: "flow price ...", Graph: ordersGraph(), Capabilities: []design.Capability{
		{Flow: "intake", Step: "post", Kind: "net.connect", Target: "api.example.com:443"},
		{Flow: "poller", Step: "poll", Kind: "net.connect", Target: "feed.example.com:443"},
	}}}
	e := newEnv(t, Config{Design: d})
	e.fleet.set("orders")
	ctx := context.Background()
	body := `{"amount":42}`

	run, err := e.svc.Sandbox(ctx, "orders", SandboxRequest{Version: 1, Flow: "price", Body: &body, Headers: map[string]string{"orderId": "3"}})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Sandbox || run.Flow != "price" || run.Status != "ok" || len(run.Trail) != 2 || run.Output == nil || *run.Output.Body != `{"total":42}` ||
		len(run.Steps) != 1 || run.Steps[0].Step != "total" || run.Steps[0].Scheme != "setbody" || *run.Steps[0].BodyBefore != body ||
		run.DurationMs == nil {
		raw, _ := json.Marshal(run)
		t.Errorf("run = %s", raw)
	}
	if got := d.traced[0]; got.Flow != "price" || *got.Body != body || got.Headers["orderId"] != "3" {
		t.Errorf("traced %+v", got)
	}
	raw, _ := json.Marshal(run)
	if !strings.Contains(string(raw), `"sandbox":true`) {
		t.Errorf("not labelled a sandbox run: %s", raw)
	}

	// A step other than the source reaches outside: refused before it runs.
	_, err = e.svc.Sandbox(ctx, "orders", SandboxRequest{Version: 1, Flow: "intake"})
	te := wantError(t, err, http.StatusUnprocessableEntity, CodeNotHermetic)
	if len(te.Capabilities) != 1 || te.Capabilities[0].Target != "api.example.com:443" {
		t.Errorf("capabilities = %+v", te.Capabilities)
	}
	// Its source may: the message is the request's.
	if _, err := e.svc.Sandbox(ctx, "orders", SandboxRequest{Version: 1, Flow: "poller"}); err != nil {
		t.Errorf("a flow whose source reaches outside: %v", err)
	}
	if len(d.traced) != 2 {
		t.Errorf("traced %d times", len(d.traced))
	}

	// No draft: the Design mode's 404.
	_, err = e.svc.Sandbox(ctx, "orders", SandboxRequest{Flow: "price"})
	var missing *design.NotFoundError
	if !errors.As(err, &missing) || missing.Code != "no-draft" {
		t.Errorf("without a draft: %v", err)
	}
	// A draft that does not validate.
	d.draft = &design.Draft{Source: "x", Validation: design.Validation{Valid: false, Error: "bad"}}
	var invalid *design.InvalidError
	if _, err := e.svc.Sandbox(ctx, "orders", SandboxRequest{Flow: "price"}); !errors.As(err, &invalid) {
		t.Errorf("an invalid draft: %v", err)
	}
	// A flow it does not have, bounds.
	_, err = e.svc.Sandbox(ctx, "orders", SandboxRequest{Version: 1, Flow: "nope"})
	wantError(t, err, http.StatusBadRequest, "")
	huge := strings.Repeat("x", MaxSandboxBodyBytes+1)
	_, err = e.svc.Sandbox(ctx, "orders", SandboxRequest{Version: 1, Flow: "price", Body: &huge})
	wantError(t, err, http.StatusBadRequest, "")
}

// TestSandboxCutsBodies: bodies are cut at 256 KiB, on a character.
func TestSandboxCutsBodies(t *testing.T) {
	long := strings.Repeat("é", 200<<10)
	run := sandboxRunOf(design.Trace{Flow: "f", Status: "failed", Error: "boom", Output: workbench.TraceOutput{Body: long},
		Steps: []workbench.TraceStep{{StepID: "s", Kind: "action", URI: "setbody:x", BodyBefore: long, BodyAfter: "short"}}})
	if run.Status != "failed" || run.Error != "boom" || len(*run.Output.Body) > 256<<10 || len(*run.Steps[0].BodyBefore) > 256<<10 ||
		!strings.HasPrefix(long, *run.Steps[0].BodyBefore) || *run.Steps[0].BodyAfter != "short" {
		t.Errorf("run = %d %d", len(*run.Output.Body), len(*run.Steps[0].BodyBefore))
	}
	_ = fleet.Monitor{}
}
