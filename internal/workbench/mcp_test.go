package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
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

func ordersSource(t *testing.T) string {
	return readFile(t, fixtures, "..", "..", "examples", "orders.dil")
}

// newFake returns the Workbench over a fake endpoint that replays the
// recordings.
func newFake(t *testing.T) (*MCP, *runtimetest.MCP) {
	t.Helper()
	fake := runtimetest.NewMCP(testToken, fixtures)
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := runtime.NewMCPClient(runtime.MCPConfig{Timeout: 5 * time.Second})
	t.Cleanup(client.Close)
	client.SetEndpoint(srv.URL+"/mcp", testToken)
	return NewMCP(client), fake
}

func TestMCPOperations(t *testing.T) {
	w, _ := newFake(t)
	ctx := context.Background()
	orders := ordersSource(t)

	v, err := w.Validate(ctx, orders)
	if err != nil || !v.Valid || len(v.Diagnostics) != 0 {
		t.Errorf("validate orders: %+v, %v", v, err)
	}
	bad, err := w.Validate(ctx, readFile(t, fixtures, "orders-bad-options.dil"))
	if err != nil || bad.Valid || len(bad.Diagnostics) != 2 {
		t.Fatalf("validate bad options: %+v, %v", bad, err)
	}
	if d := bad.Diagnostics[0]; d.Flow != "review" || d.Step != "next" || d.Option != "nosuch" || d.Line != 21 || d.Col != 16 || d.Length != 6 || d.Code != "unknown-option" {
		t.Errorf("first diagnostic: %+v", d)
	}

	d, err := w.Describe(ctx, orders)
	want := []dil.FlowLink{
		{From: "intake", Step: "to-review", To: "review", Kind: "queue"},
		{From: "intake", Step: "to-fulfil", To: "fulfil", Kind: "queue"},
		{From: "review", Step: "to-fulfil", To: "fulfil", Kind: "queue"},
		{From: "fulfil", Step: "ask-price", To: "price", Kind: "flowlink"},
	}
	if err != nil || !reflect.DeepEqual(d.Links, want) {
		t.Errorf("describe: %+v, %v", d, err)
	}
	var te *ToolError
	if _, err := w.Describe(ctx, readFile(t, fixtures, "orders-bad-options.dil")); !errors.As(err, &te) {
		t.Errorf("describe of an invalid document: err = %v, want a ToolError", err)
	}

	canonical, err := w.Convert(ctx, orders, "json")
	if err != nil {
		t.Fatal(err)
	}
	text, err := w.Convert(ctx, canonical, "dil")
	if err != nil || text != readFile(t, fixtures, "orders-canonical.dil") {
		t.Errorf("convert back: %q, %v", text, err)
	}
}

func TestMCPCatalogIsCachedUntilReset(t *testing.T) {
	w, fake := newFake(t)
	ctx := context.Background()
	count := func(tool string) int {
		n := 0
		for _, c := range fake.Calls() {
			if c.Tool == tool {
				n++
			}
		}
		return n
	}
	for range 3 {
		list, err := w.CatalogList(ctx)
		if err != nil || len(list) != 139 {
			t.Fatalf("list: %d, %v", len(list), err)
		}
		entry, err := w.CatalogGet(ctx, "setbody")
		if err != nil || entry.Name != "setbody" || len(entry.Steps) != 1 || len(entry.Steps[0].Options) != 2 {
			t.Fatalf("get: %+v, %v", entry, err)
		}
	}
	if count("dif_catalog_list") != 1 || count("dif_catalog_get") != 1 {
		t.Errorf("calls: list %d, get %d; want one each", count("dif_catalog_list"), count("dif_catalog_get"))
	}
	w.Reset()
	if _, err := w.CatalogList(ctx); err != nil {
		t.Fatal(err)
	}
	if count("dif_catalog_list") != 2 {
		t.Error("the catalog was not read again after a reset")
	}

	for range 2 {
		if _, err := w.CatalogGet(ctx, "nosuch"); !errors.Is(err, ErrUnknownStep) {
			t.Errorf("unknown step: err = %v", err)
		}
	}
	if count("dif_catalog_get") != 3 {
		t.Error("an unknown step was cached")
	}

	entry, err := w.CatalogGet(ctx, "setbody")
	if err != nil {
		t.Fatal(err)
	}
	if lang := entry.Steps[0].Options[1]; lang.Name != "language" || string(lang.Default) != `"constant"` || len(lang.Enum) != 2 {
		t.Errorf("option language: %+v", lang)
	}
}

func TestMCPUnavailable(t *testing.T) {
	w, fake := newFake(t)
	fake.Fail(http.StatusServiceUnavailable)
	ctx := context.Background()
	if _, err := w.Validate(ctx, "flow x {}"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("validate: err = %v", err)
	}
	if _, err := w.CatalogList(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("catalog: err = %v", err)
	}
	if _, err := w.CatalogGet(ctx, "setbody"); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnknownStep) {
		t.Errorf("catalog get: err = %v", err)
	}
}

func TestConvertChecksTheFormat(t *testing.T) {
	w, fake := newFake(t)
	fake.Answer("dif_convert", "x", "json", map[string]string{"format": "yaml", "content": "a: 1"})
	if _, err := w.Convert(context.Background(), "x", "json"); err == nil {
		t.Error("a conversion to another format was taken")
	}
}

func TestCatalogSet(t *testing.T) {
	set := Catalog([]CatalogItem{{Name: "queue", Kind: "source"}, {Name: "queue", Kind: "action"}})
	if !set.Has("queue", "action") || set.Has("queue", "sink") {
		t.Errorf("set: %v", set)
	}
	raw, _ := json.Marshal(set)
	if len(raw) == 0 {
		t.Error("empty")
	}
}
