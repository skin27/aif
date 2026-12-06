// Package agentrig is the assistant on the Factory's real services for tests:
// a real store, fleet (without runtimes), Design mode and change requests,
// a fake workbench that replays the recordings of api/fixtures, fake
// runtimes for their failures, and a scripted model.
package agentrig

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agenttest"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	rt "github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/trace"
	"github.com/skin27/aif/internal/trace/tracetest"
	"github.com/skin27/aif/internal/workbench"
)

const token = "0123456789abcdef0123456789abcdef"

// Fixtures is the directory api/fixtures.
func Fixtures() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "api", "fixtures")
}

// Read reads a file under api/fixtures.
func Read(t testing.TB, path ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{Fixtures()}, path...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Orders is examples/orders.dil.
func Orders(t testing.TB) string { return Read(t, "..", "..", "examples", "orders.dil") }

// Options configures a Rig. A zero value selects the defaults of the
// assistant.
type Options struct {
	Budget       int64
	MaxToolCalls int
	Checker      agent.Checker
	// Publisher is told of change requests besides the rig's Published.
	Publisher changes.Publisher
	// Sessions is told of changes of conversations.
	Sessions agent.SessionPublisher
	// Model, when set, is the model instead of the script, and Workbench
	// the workbench instead of the fake one: the live evaluations use both.
	Model     agent.Model
	Workbench workbench.Workbench
}

// Rig is the assistant on the Factory's services.
type Rig struct {
	T        testing.TB
	Path     string
	Opts     Options
	DB       *store.SQLite
	Fake     *runtimetest.MCP
	WB       workbench.Workbench
	Fleet    *fleet.Fleet
	Monitors *MonitorFleet
	Design   *design.Service
	Changes  *changes.Service
	// Traces is the trace router, on the runtimes of Monitors, whose tokens
	// are tracetest.Tokens.
	Traces   *trace.Service
	Runtimes *Runtimes
	Script   *agenttest.Script
	Agent    *agent.Service
	Hub      *Published
}

// New returns a Rig with no integration.
func New(t testing.TB, opts Options) *Rig {
	t.Helper()
	r := &Rig{T: t, Path: filepath.Join(t.TempDir(), "aif.db"), Opts: opts, Script: agenttest.New(), Runtimes: &Runtimes{}, Hub: &Published{}}
	r.Fake = runtimetest.NewMCP(token, Fixtures())
	srv := httptest.NewServer(r.Fake)
	t.Cleanup(srv.Close)
	client := rt.NewMCPClient(rt.MCPConfig{Timeout: 10 * time.Second})
	t.Cleanup(client.Close)
	client.SetEndpoint(srv.URL+"/mcp", token)
	r.WB = workbench.NewMCP(client)
	if opts.Workbench != nil {
		r.WB = opts.Workbench
	}
	r.open()
	t.Cleanup(r.close)
	return r
}

var discard = slog.New(slog.DiscardHandler)

func (r *Rig) open() {
	t := r.T
	t.Helper()
	db, err := store.OpenSQLite(context.Background(), r.Path)
	if err != nil {
		t.Fatal(err)
	}
	r.DB = db
	fl, err := fleet.New(fleet.Config{
		Store: db, Orchestrator: &nopOrchestrator{events: make(chan orchestrator.Event)}, Client: nopStatus{},
		Sink: nopSink{}, Logger: discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	r.Fleet = fl
	r.Monitors = &MonitorFleet{Fleet: fl}
	ds, err := design.New(design.Config{Store: db, Workbench: r.WB, Fleet: fl, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.Prime(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := fl.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.Design = ds
	var pub changes.Publisher = r.Hub
	if r.Opts.Publisher != nil {
		pub = both{r.Hub, r.Opts.Publisher}
	}
	traces, err := trace.New(trace.Config{Fleet: r.Monitors, Tokens: tracetest.TokenSource{}, Design: ds, Audit: db, Logger: discard,
		FollowInterval: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	r.Traces = traces
	chg, err := changes.New(changes.Config{Store: db, Fleet: fl, Design: ds, Publisher: pub, Replayer: traces, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	r.Changes = chg
	var model agent.Model = r.Script
	name := "scripted"
	if r.Opts.Model != nil {
		model, name = r.Opts.Model, "live"
	}
	a, err := agent.New(agent.Config{
		Store: db, Model: model, Checker: r.Opts.Checker, ModelName: name,
		Fleet: r.Monitors, Design: ds, Runtimes: r.Runtimes, Changes: chg, Traces: traces, Sessions: r.Opts.Sessions,
		Budget: r.Opts.Budget, MaxToolCalls: r.Opts.MaxToolCalls, Logger: discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	r.Agent = a
	chg.SetNoted(a.SessionChanged)
}

func (r *Rig) close() {
	if r.Traces != nil {
		r.Traces.Close()
	}
	if r.Agent != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = r.Agent.Close(ctx)
		cancel()
	}
	if r.DB != nil {
		_ = r.DB.Close()
	}
	r.Agent, r.DB, r.Traces = nil, nil, nil
}

// Reopen stops the assistant, closes the store and opens everything again,
// as a restart of the Factory does. The script stays.
func (r *Rig) Reopen() {
	r.T.Helper()
	r.close()
	r.open()
}

// SeedOrders creates the integration orders from examples/orders.dil,
// running when running is set.
func (r *Rig) SeedOrders(running bool) {
	r.T.Helper()
	if _, err := r.Design.Create(context.Background(), design.NewIntegration{ID: "orders", Name: "Orders", Source: Orders(r.T), Running: running}); err != nil {
		r.T.Fatal(err)
	}
}

// V2 is the document of version 2 of orders: tick every 500 ms.
type V2 struct {
	Text string // its canonical DIL text, what a draft of it holds
	// Capabilities are what its validation reports.
	Capabilities []design.Capability
}

// TeachV2 makes the fake workbench answer for version 2 of orders, as DIF
// does: its conversions, its description, its validation with the given
// capabilities, and its tests as the recording test-fail.json.
func (r *Rig) TeachV2(caps []design.Capability) V2 {
	t := r.T
	t.Helper()
	canonical, err := runtimetest.CanonicalOrdersJSON(Fixtures())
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
	text := strings.Replace(Read(t, "orders-canonical.dil"), "period: 1000", "period: 500", 1)
	r.Fake.Answer("dif_convert", editedJSON, "dil", map[string]string{"format": "dil", "content": text})
	r.Fake.Answer("dif_convert", text, "json", map[string]string{"format": "json", "content": editedJSON})
	if caps == nil {
		caps = []design.Capability{}
	}
	r.Fake.Answer("dif_validate", text, "", map[string]any{"valid": true, "diagnostics": []any{}, "capabilities": caps})
	describe, err := runtimetest.Structured(Fixtures(), "describe-orders.json")
	if err != nil {
		t.Fatal(err)
	}
	r.Fake.Answer("dif_describe", text, "", describe)
	tests, err := runtimetest.Structured(Fixtures(), "test-fail.json")
	if err != nil {
		t.Fatal(err)
	}
	r.Fake.Answer("dif_test", text, "", tests)
	return V2{Text: text, Capabilities: caps}
}

// SaveV2 makes version 2 of orders through the Design mode, as a person
// would.
func (r *Rig) SaveV2(v V2) {
	r.T.Helper()
	ctx := context.Background()
	if _, err := r.Design.PutDraft(ctx, "orders", v.Text, nil); err != nil {
		r.T.Fatal(err)
	}
	if _, err := r.Design.SaveDraft(ctx, "orders", "twice as fast"); err != nil {
		r.T.Fatal(err)
	}
}

// Session starts a conversation.
func (r *Rig) Session() string {
	r.T.Helper()
	s, err := r.Agent.CreateSession(context.Background())
	if err != nil {
		r.T.Fatal(err)
	}
	return s.ID
}

// Turn sends a message and waits for the end of the turn, which it returns
// with its events.
func (r *Rig) Turn(session, text string) (*agent.Turn, []agent.Event) {
	r.T.Helper()
	turn, err := r.Agent.Send(context.Background(), session, text, nil)
	if err != nil {
		r.T.Fatalf("send: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !turn.Wait(ctx) {
		r.T.Fatal("the turn did not end")
	}
	return turn, turn.Events()
}

// Detail returns an integration as the fleet sees it.
func (r *Rig) Detail(id string) fleet.Detail {
	r.T.Helper()
	d, err := r.Fleet.Get(id)
	if err != nil {
		r.T.Fatal(err)
	}
	return d
}

// MonitorFleet is the fleet with runtimes that answer on fake monitor ports.
type MonitorFleet struct {
	*fleet.Fleet

	mu       sync.Mutex
	monitors map[string][]fleet.Monitor
}

// SetMonitors makes an integration have these runtimes.
func (m *MonitorFleet) SetMonitors(id string, monitors ...fleet.Monitor) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.monitors == nil {
		m.monitors = map[string][]fleet.Monitor{}
	}
	m.monitors[id] = monitors
}

// Monitors implements agent.Fleet.
func (m *MonitorFleet) Monitors(id string) ([]fleet.Monitor, error) {
	m.mu.Lock()
	list, ok := m.monitors[id]
	m.mu.Unlock()
	if ok {
		return list, nil
	}
	return m.Fleet.Monitors(id)
}

// Runtimes answers /errors of fake runtimes by URL.
type Runtimes struct {
	mu      sync.Mutex
	records map[string][]rt.ErrorRecord
	// Gate, when set, is waited for by every call, with the number of calls
	// in flight; it lets a test see calls that run at once.
	Gate func(inFlight int)
	busy int
	Peak int
}

// Set sets the failures of the runtime at url.
func (f *Runtimes) Set(url string, records ...rt.ErrorRecord) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.records == nil {
		f.records = map[string][]rt.ErrorRecord{}
	}
	f.records[url] = records
}

// Errors implements agent.Runtimes.
func (f *Runtimes) Errors(_ context.Context, url, flow string, last int) ([]rt.ErrorRecord, error) {
	f.mu.Lock()
	f.busy++
	f.Peak = max(f.Peak, f.busy)
	busy, gate := f.busy, f.Gate
	records, ok := f.records[url]
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.busy--
		f.mu.Unlock()
	}()
	if gate != nil {
		gate(busy)
	}
	if !ok {
		return nil, fmt.Errorf("dial %s: connection refused", url)
	}
	var out []rt.ErrorRecord
	for _, r := range records {
		if flow == "" || r.Flow == flow {
			out = append(out, r)
		}
	}
	if last > 0 && len(out) > last {
		out = out[len(out)-last:]
	}
	return out, nil
}

// Published records the change requests that were published.
type Published struct {
	mu   sync.Mutex
	list []changes.Change
	// Seen, when set, is called with every change as it is published.
	Seen func(c changes.Change)
}

// PublishChange implements changes.Publisher.
func (p *Published) PublishChange(c changes.Change) {
	p.mu.Lock()
	seen := p.Seen
	p.list = append(p.list, c)
	p.mu.Unlock()
	if seen != nil {
		seen(c)
	}
}

// List returns what was published.
func (p *Published) List() []changes.Change {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]changes.Change(nil), p.list...)
}

type both [2]changes.Publisher

func (b both) PublishChange(c changes.Change) {
	b[0].PublishChange(c)
	b[1].PublishChange(c)
}

type nopOrchestrator struct{ events chan orchestrator.Event }

func (o *nopOrchestrator) Apply(context.Context, orchestrator.Spec) error { return nil }
func (o *nopOrchestrator) Events() <-chan orchestrator.Event              { return o.events }
func (o *nopOrchestrator) Close(context.Context) error                    { return nil }

type nopStatus struct{}

func (nopStatus) Status(context.Context, string) (rt.Status, error) { return rt.Status{}, nil }

type nopSink struct{}

func (nopSink) Publish(fleet.Summary) {}

// Checker is a status that a test sets.
type Checker struct {
	mu sync.Mutex
	St agent.Status
}

// Status implements agent.Checker.
func (c *Checker) Status(context.Context) agent.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.St
}

// Set sets the status.
func (c *Checker) Set(st agent.Status) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.St = st
}

// ToolResults returns the tool results of the last user message of a
// request, by tool use id.
func ToolResults(req agent.Request) map[string]agent.Block {
	out := map[string]agent.Block{}
	if n := len(req.Messages); n > 0 {
		for _, b := range req.Messages[n-1].Content {
			if b.Type == agent.BlockToolResult {
				out[b.ToolUseID] = b
			}
		}
	}
	return out
}

// Decode decodes the content of a tool result.
func Decode(t testing.TB, b agent.Block) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(b.Content), &m); err != nil {
		t.Fatalf("tool result %q: %v", b.Content, err)
	}
	return m
}
