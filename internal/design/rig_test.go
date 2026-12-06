package design

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

const testToken = "0123456789abcdef0123456789abcdef"

var fixtures = filepath.Join("..", "..", "api", "fixtures")

func readFile(t *testing.T, path ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// fakeFleet is the fleet as far as the service sees it, on the real store.
type fakeFleet struct {
	db store.Store

	mu       sync.Mutex
	details  map[string]fleet.Detail
	entries  map[string][]string // "id/version" -> entry flows
	deployed []int
	// countsAll is what SetEntryFlows answers: the version counted before.
	countsAll bool
	// scaling is what SetScaling was told: "id/version" -> "class reason".
	scaling map[string]string
	// caps is what SetCapabilities was told: "id/version" -> manifest.
	caps map[string][]store.Capability
}

func (f *fakeFleet) Get(id string) (fleet.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.details[id]
	if !ok {
		return fleet.Detail{}, fmt.Errorf("integration %q: %w", id, fleet.ErrNotFound)
	}
	return d, nil
}

func (f *fakeFleet) Create(ctx context.Context, n fleet.NewIntegration) (fleet.Detail, error) {
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	in := store.Integration{ID: n.ID, Name: n.Name, Desired: n.Desired, Replicas: 1, Version: 1, CreatedAt: at, UpdatedAt: at}
	if err := f.db.CreateIntegration(ctx, in, n.Version); err != nil {
		return fleet.Detail{}, err
	}
	d := fleet.Detail{Summary: fleet.Summary{ID: n.ID, Name: n.Name, Desired: n.Desired, Version: 1, LatestVersion: 1}, CreatedAt: at}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.details[n.ID] = d
	if n.Version.Derived != nil && n.Version.Derived.Parsed {
		f.entries[n.ID+"/1"] = n.Version.Derived.EntryFlows
	}
	return d, nil
}

func (f *fakeFleet) DeployIf(ctx context.Context, id string, version int, expect *fleet.Expect) (fleet.Summary, error) {
	if d, err := f.Get(id); err == nil && expect != nil && d.Version != expect.Version {
		return fleet.Summary{}, &fleet.MovedError{Reason: "moved"}
	}
	if err := f.db.Deploy(ctx, id, version, time.Now()); err != nil {
		return fleet.Summary{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.details[id]
	d.Version = version
	f.details[id] = d
	f.deployed = append(f.deployed, version)
	return d.Summary, nil
}

func (f *fakeFleet) SetEntryFlows(id string, version int, flows []string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[fmt.Sprintf("%s/%d", id, version)] = flows
	return f.countsAll
}

func (f *fakeFleet) SetScaling(id string, version int, scaling, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scaling == nil {
		f.scaling = make(map[string]string)
	}
	f.scaling[fmt.Sprintf("%s/%d", id, version)] = scaling + " " + reason
}

func (f *fakeFleet) SetCapabilities(id string, version int, caps []store.Capability) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.caps == nil {
		f.caps = make(map[string][]store.Capability)
	}
	f.caps[fmt.Sprintf("%s/%d", id, version)] = caps
}

func (f *fakeFleet) VersionAdded(id string, latest int, flows []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.details[id]
	d.LatestVersion, d.HasDraft = latest, false
	f.details[id] = d
	f.entries[fmt.Sprintf("%s/%d", id, latest)] = flows
}

func (f *fakeFleet) DraftChanged(id string, has bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.details[id]
	d.HasDraft = has
	f.details[id] = d
}

// rig is a service on a real store, a fake fleet and a fake workbench that
// replays the recordings.
type rig struct {
	t     *testing.T
	path  string
	db    *store.SQLite
	fake  *runtimetest.MCP
	fleet *fakeFleet
	s     *Service
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, path: filepath.Join(t.TempDir(), "aif.db")}
	r.fake = runtimetest.NewMCP(testToken, fixtures)
	srv := httptest.NewServer(r.fake)
	t.Cleanup(srv.Close)
	client := runtime.NewMCPClient(runtime.MCPConfig{Timeout: 5 * time.Second})
	t.Cleanup(client.Close)
	client.SetEndpoint(srv.URL+"/mcp", testToken)
	r.open(workbench.NewMCP(client))
	return r
}

func (r *rig) open(wb workbench.Workbench) {
	r.t.Helper()
	db, err := store.OpenSQLite(context.Background(), r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = db.Close() })
	r.db = db
	if r.fleet == nil {
		r.fleet = &fakeFleet{details: map[string]fleet.Detail{}, entries: map[string][]string{}}
	}
	r.fleet.db = db
	s, err := New(Config{Store: db, Workbench: wb, Fleet: r.fleet, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		r.t.Fatal(err)
	}
	r.s = s
}

// reopen closes the store and opens a new service on it.
func (r *rig) reopen() {
	r.t.Helper()
	wb := r.s.cfg.Workbench
	if err := r.db.Close(); err != nil {
		r.t.Fatal(err)
	}
	r.open(wb)
}

func (r *rig) orders() string { return readFile(r.t, fixtures, "..", "..", "examples", "orders.dil") }

func (r *rig) canonicalText() string { return readFile(r.t, fixtures, "orders-canonical.dil") }

func (r *rig) canonicalJSON() string {
	r.t.Helper()
	c, err := runtimetest.CanonicalOrdersJSON(fixtures)
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

// recorded returns the structured content of a recording.
func (r *rig) recorded(name string) json.RawMessage {
	r.t.Helper()
	var answer struct {
		Result struct {
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(readFile(r.t, fixtures, "dif-mcp", name)), &answer); err != nil {
		r.t.Fatal(err)
	}
	return answer.Result.StructuredContent
}

func (r *rig) createOrders() {
	r.t.Helper()
	if _, err := r.s.Create(context.Background(), NewIntegration{ID: "orders", Name: "Orders", Source: r.orders()}); err != nil {
		r.t.Fatal(err)
	}
}

// teach makes the fake workbench answer for an edited orders document as
// DIF does (see the test with a real workbench): the edited canonical JSON
// prints as the canonical text with the line changed, which converts back
// to that JSON; it validates with the diagnostics given and, when valid, is
// described as orders is.
func (r *rig) teach(edits []dil.Edit, oldLine, newLine string, diagnostics []workbench.Diagnostic) (text string) {
	r.t.Helper()
	doc, err := dil.Decode([]byte(r.canonicalJSON()))
	if err != nil {
		r.t.Fatal(err)
	}
	edited, err := dil.Apply(doc, edits)
	if err != nil {
		r.t.Fatal(err)
	}
	canonical := string(dil.Encode(edited))
	text = strings.Replace(r.canonicalText(), oldLine, newLine, 1)
	if text == r.canonicalText() {
		r.t.Fatalf("the line %q is not in the canonical text", oldLine)
	}
	r.fake.Answer("dif_convert", canonical, "dil", map[string]string{"format": "dil", "content": text})
	r.fake.Answer("dif_convert", text, "json", map[string]string{"format": "json", "content": canonical})
	valid := len(diagnostics) == 0
	if diagnostics == nil {
		diagnostics = []workbench.Diagnostic{}
	}
	r.fake.Answer("dif_validate", text, "", map[string]any{"valid": valid, "diagnostics": diagnostics, "capabilities": []string{}})
	if valid {
		var d any
		if err := json.Unmarshal(r.recorded("describe-orders.json"), &d); err != nil {
			r.t.Fatal(err)
		}
		r.fake.Answer("dif_describe", text, "", d)
	} else {
		r.fake.Answer("dif_describe", text, "", runtimetest.ToolFailure("does not validate"))
	}
	return text
}

var periodEdit = []dil.Edit{{Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("500")}}

const (
	periodOld = "timer:orders(period: 1000) as tick"
	periodNew = "timer:orders(period: 500) as tick"
)
