package dil

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestGoldenGraph is the golden test of slice 2: the graph of
// examples/orders.dil, derived from the recorded answers of the workbench,
// is api/fixtures/factory-graph-orders.json.
func TestGoldenGraph(t *testing.T) {
	g, err := Derive(mustDecode(t, ordersCanonical(t)), recordedCatalog(t), ordersLinks(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if want := readFixture(t, "factory-graph-orders.json"); !sameJSON(t, got, want) {
		t.Errorf("graph differs from the golden file\ngot:  %s\nwant: %s", got, want)
	}
	// Options keep the order of the document.
	opts, err := json.Marshal(g.Flows[0].Steps[1].Options)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"amount","language":"simple","value":"${body}"}`; string(opts) != want {
		t.Errorf("options of amount = %s, want %s", opts, want)
	}
	if entry := g.EntryFlows(); !reflect.DeepEqual(entry, []string{"intake"}) {
		t.Errorf("entry flows = %v", entry)
	}
}

// TestFallbackLinksMatchDescribe: for a document that validates, the links
// derived without the workbench are those it describes.
func TestFallbackLinksMatchDescribe(t *testing.T) {
	g, err := Derive(mustDecode(t, ordersCanonical(t)), recordedCatalog(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := ordersLinks(t); !reflect.DeepEqual(g.Links, want) {
		t.Errorf("fallback links\ngot:  %+v\nwant: %+v", g.Links, want)
	}
}

// TestGraphOfRoutes reads a recorded document with a catch, a compensation,
// an error route, a typed link, flow options and an option that is a list.
func TestGraphOfRoutes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "routes.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := Derive(mustDecode(t, raw), recordedCatalog(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	a := g.Flow("a")
	if a == nil || a.Options == nil {
		t.Fatalf("flow a: %+v", a)
	}
	if opts, _ := json.Marshal(a.Options); string(opts) != `{"concurrency":2,"history":true}` {
		t.Errorf("flow options = %s", opts)
	}
	if opts, _ := json.Marshal(a.Step("in").Options); string(opts) != `{"period":1000,"tags":["x","y"]}` {
		t.Errorf("options of in = %s", opts)
	}
	tests := []struct {
		step  string
		links []StepLink
		catch string
	}{
		{"in", []StepLink{{Target: "s", Kind: LinkNext}}, ""},
		{"h", []StepLink{{Target: "out", Kind: LinkNext, Format: "json"}, {Target: "undo", Kind: LinkCompensate}}, ""},
		{"catch-1", []StepLink{{Target: "c1", Kind: LinkError}}, "s"},
		{"eh", []StepLink{{Target: "e1", Kind: LinkError}}, ""},
		{"e1", []StepLink{{Target: "e2", Kind: LinkNext}}, ""},
		{"out", []StepLink{}, ""},
	}
	for _, tt := range tests {
		s := a.Step(tt.step)
		if s == nil {
			t.Errorf("no step %s", tt.step)
			continue
		}
		if !reflect.DeepEqual(s.Links, tt.links) {
			t.Errorf("links of %s = %+v, want %+v", tt.step, s.Links, tt.links)
		}
		if s.ErrorStep != tt.catch {
			t.Errorf("errorStep of %s = %q, want %q", tt.step, s.ErrorStep, tt.catch)
		}
	}
	if s := a.Step("catch-1"); s.Kind != KindError || s.Function != "failedexchange" || s.CatalogKind != "" {
		t.Errorf("catch: %+v", s)
	}
	// What the workbench describes for the valid variant of this document.
	want := []FlowLink{
		{From: "a", Step: "out", To: "b", Kind: "topic"},
		{From: "a", Step: "e2", To: "c", Kind: "queue"},
	}
	if !reflect.DeepEqual(g.Links, want) {
		t.Errorf("links = %+v, want %+v", g.Links, want)
	}
	for _, f := range []struct {
		id    string
		entry bool
	}{{"a", true}, {"b", false}, {"c", false}} {
		if got := g.Flow(f.id).Entry; got != f.entry {
			t.Errorf("entry of %s = %v", f.id, got)
		}
	}
}

func TestDeriveRefusesOtherShapes(t *testing.T) {
	tests := map[string]string{
		"not an object":       `[1]`,
		"integrations list":   `{"dil":{"integrations":[]}}`,
		"flow without id":     `{"dil":{"integrations":{"integration":[{"flows":{"flow":[{"name":"x"}]}}]}}}`,
		"step type unknown":   `{"dil":{"integrations":{"integration":[{"flows":{"flow":[{"id":"f","steps":{"step":[{"id":"s","type":"magic","uri":"x"}]}}]}}]}}}`,
		"options not object":  `{"dil":{"integrations":{"integration":[{"flows":{"flow":[{"id":"f","steps":{"step":[{"id":"s","type":"sink","uri":"x","options":[1]}]}}]}}]}}}`,
		"link id not string":  `{"dil":{"integrations":{"integration":[{"flows":{"flow":[{"id":"f","steps":{"step":[{"id":"s","type":"sink","uri":"x","links":{"link":[{"id":1}]}}]}}]}}]}}}`,
		"compensate a string": `{"dil":{"integrations":{"integration":[{"flows":{"flow":[{"id":"f","steps":{"step":[{"id":"s","type":"sink","uri":"x","compensate":"l1"}]}}]}}]}}}`,
	}
	for name, doc := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Derive(mustDecode(t, []byte(doc)), nil, nil); !errors.Is(err, ErrShape) {
				t.Errorf("err = %v, want ErrShape", err)
			}
		})
	}
}

func TestDeriveEmptyDocuments(t *testing.T) {
	for _, doc := range []string{`{}`, `{"dil":{}}`, `{"dil":{"integrations":{}}}`} {
		g, err := Derive(mustDecode(t, []byte(doc)), nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		if raw, _ := json.Marshal(g); string(raw) != `{"flows":[],"links":[]}` {
			t.Errorf("%s: %s", doc, raw)
		}
	}
	g, err := Derive(nil, nil, nil)
	if err != nil || len(g.Flows) != 0 || g.Links == nil {
		t.Errorf("nil document: %+v, %v", g, err)
	}
}

func TestCatalogKind(t *testing.T) {
	c := CatalogSet{}
	c.Add("queue", "source")
	c.Add("queue", "action")
	c.Add("file", "sink")
	tests := []struct{ fn, kind, want string }{
		{"queue", "source", "source"},
		{"queue", "sink", "action"},
		{"file", "sink", "sink"},
		{"file", "action", ""},
		{"failedexchange", "error", ""},
		{"nosuch", "sink", ""},
	}
	for _, tt := range tests {
		if got := catalogKind(c, tt.fn, tt.kind); got != tt.want {
			t.Errorf("catalogKind(%s, %s) = %q, want %q", tt.fn, tt.kind, got, tt.want)
		}
	}
}

func TestGraphJSONRoundTrip(t *testing.T) {
	g, err := Derive(mustDecode(t, ordersCanonical(t)), recordedCatalog(t), ordersLinks(t))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var back Graph
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*g, back) {
		t.Errorf("graph changed through JSON:\n%+v\n%+v", *g, back)
	}
}
