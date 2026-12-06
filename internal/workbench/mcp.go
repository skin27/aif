package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/skin27/aif/internal/runtime"
)

// Caller is what MCP needs of an MCP client.
type Caller interface {
	CallTool(ctx context.Context, name string, arguments any) (json.RawMessage, error)
}

// MCP is the Workbench over an MCP endpoint of a DIF runtime. It keeps the
// catalog once it has read it, until Reset: the catalog is fixed by the
// runtime's binary, and changes only when the workbench is restarted.
type MCP struct {
	client Caller

	mu      sync.Mutex
	gen     uint64 // counts Resets, so that an answer older than one is not cached
	list    []CatalogItem
	entries map[string]CatalogEntry
}

var _ Workbench = (*MCP)(nil)

// NewMCP returns a Workbench that calls client.
func NewMCP(client Caller) *MCP {
	return &MCP{client: client, entries: make(map[string]CatalogEntry)}
}

// Reset forgets the catalog: the workbench behind the endpoint changed.
func (w *MCP) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gen++
	w.list = nil
	clear(w.entries)
}

func (w *MCP) call(ctx context.Context, tool string, args map[string]any, out any) error {
	raw, err := w.client.CallTool(ctx, tool, args)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: decode: %w", tool, err)
	}
	return nil
}

// Validate implements Workbench.
func (w *MCP) Validate(ctx context.Context, source string) (Validation, error) {
	var v Validation
	if err := w.call(ctx, "dif_validate", map[string]any{"source": source}, &v); err != nil {
		return Validation{}, err
	}
	return v, nil
}

// Describe implements Workbench.
func (w *MCP) Describe(ctx context.Context, source string) (Description, error) {
	var d Description
	if err := w.call(ctx, "dif_describe", map[string]any{"source": source}, &d); err != nil {
		return Description{}, err
	}
	return d, nil
}

// Convert implements Workbench.
func (w *MCP) Convert(ctx context.Context, source, to string) (string, error) {
	var c struct {
		Format  string `json:"format"`
		Content string `json:"content"`
	}
	if err := w.call(ctx, "dif_convert", map[string]any{"source": source, "to": to}, &c); err != nil {
		return "", err
	}
	if c.Format != to {
		return "", fmt.Errorf("dif_convert: asked for %s, answered %s", to, c.Format)
	}
	return c.Content, nil
}

// CatalogList implements Workbench.
func (w *MCP) CatalogList(ctx context.Context) ([]CatalogItem, error) {
	w.mu.Lock()
	list, gen := w.list, w.gen
	w.mu.Unlock()
	if list != nil {
		return list, nil
	}
	var l struct {
		Steps []CatalogItem `json:"steps"`
	}
	if err := w.call(ctx, "dif_catalog_list", map[string]any{}, &l); err != nil {
		return nil, err
	}
	if l.Steps == nil {
		l.Steps = []CatalogItem{}
	}
	w.mu.Lock()
	if w.gen == gen {
		w.list = l.Steps
	}
	w.mu.Unlock()
	return l.Steps, nil
}

// CatalogGet implements Workbench.
func (w *MCP) CatalogGet(ctx context.Context, name string) (CatalogEntry, error) {
	w.mu.Lock()
	entry, ok := w.entries[name]
	gen := w.gen
	w.mu.Unlock()
	if ok {
		return entry, nil
	}
	err := w.call(ctx, "dif_catalog_get", map[string]any{"name": name}, &entry)
	var te *runtime.ToolError
	if errors.As(err, &te) {
		// The tool fails only for a name it does not know (or none).
		return CatalogEntry{}, fmt.Errorf("%w: %s", ErrUnknownStep, te.Message)
	}
	if err != nil {
		return CatalogEntry{}, err
	}
	w.mu.Lock()
	if w.gen == gen && len(w.entries) < maxCachedEntries {
		w.entries[name] = entry
	}
	w.mu.Unlock()
	return entry, nil
}

// Test implements Workbench.
func (w *MCP) Test(ctx context.Context, source string) (TestReport, error) {
	var r TestReport
	if err := w.call(ctx, "dif_test", map[string]any{"source": source}, &r); err != nil {
		return TestReport{}, err
	}
	if r.Results == nil {
		r.Results = []TestResult{}
	}
	return r, nil
}

// Trace implements Workbench.
func (w *MCP) Trace(ctx context.Context, t TraceRequest) (Trace, error) {
	args := map[string]any{"source": t.Source}
	if t.Flow != "" {
		args["flow"] = t.Flow
	}
	if t.Body != nil {
		args["body"] = *t.Body
	}
	if len(t.Headers) > 0 {
		args["headers"] = t.Headers
	}
	var out Trace
	if err := w.call(ctx, "dif_trace", args, &out); err != nil {
		return Trace{}, err
	}
	return out, nil
}

// maxCachedEntries bounds the cache of catalog entries; the catalog has
// fewer steps than this.
const maxCachedEntries = 1024
