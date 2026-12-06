package dil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fixtures is api/fixtures, the recorded answers of the contract.
var fixtures = filepath.Join("..", "..", "api", "fixtures")

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtures, name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// structured returns result.structuredContent of a recorded MCP answer.
func structured(t *testing.T, name string) json.RawMessage {
	t.Helper()
	var answer struct {
		Result struct {
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(readFixture(t, filepath.Join("dif-mcp", name)), &answer); err != nil {
		t.Fatal(err)
	}
	return answer.Result.StructuredContent
}

// ordersCanonical is the canonical DIL JSON of examples/orders.dil, as the
// workbench converted it.
func ordersCanonical(t *testing.T) []byte {
	t.Helper()
	var c struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(structured(t, "convert-orders-to-json.json"), &c); err != nil {
		t.Fatal(err)
	}
	return []byte(c.Content)
}

// ordersText is the canonical DIL text of examples/orders.dil.
func ordersText(t *testing.T) string {
	t.Helper()
	return string(readFixture(t, "orders-canonical.dil"))
}

// ordersLinks are the links the workbench describes for examples/orders.dil.
func ordersLinks(t *testing.T) []FlowLink {
	t.Helper()
	var d struct {
		Links []FlowLink `json:"links"`
	}
	if err := json.Unmarshal(structured(t, "describe-orders.json"), &d); err != nil {
		t.Fatal(err)
	}
	return d.Links
}

// recordedCatalog is the catalog the workbench listed.
func recordedCatalog(t *testing.T) CatalogSet {
	t.Helper()
	var list struct {
		Steps []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(structured(t, "catalog-list.json"), &list); err != nil {
		t.Fatal(err)
	}
	set := CatalogSet{}
	for _, s := range list.Steps {
		set.Add(s.Name, s.Kind)
	}
	return set
}

func mustDecode(t *testing.T, raw []byte) *Node {
	t.Helper()
	n, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// sameJSON compares two JSON documents by value.
func sameJSON(t *testing.T, got, want []byte) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v", err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	return string(gb) == string(wb)
}
