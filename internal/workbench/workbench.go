// Package workbench is how the Factory reaches the workbench: a DIF runtime
// without flows that validates, describes and converts DIL documents and
// serves the step catalog over MCP. The Factory never parses DIL itself.
//
// Workbench is the seam. MCP implements it over an MCP endpoint, wherever
// that runs; Local runs the endpoint as a local process. Slice 4 points MCP
// at a workbench Service in Kubernetes instead.
package workbench

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/runtime"
)

// ErrUnavailable is wrapped by the error of an operation when the workbench
// cannot be reached.
var ErrUnavailable = runtime.ErrUnavailable

// ErrTooLarge is wrapped by the error of an operation whose document the
// workbench refuses as too large.
var ErrTooLarge = runtime.ErrTooLarge

// ErrTimeout is wrapped by the error of an operation the workbench did not
// finish in time.
var ErrTimeout = runtime.ErrTimeout

// ErrUnknownStep is wrapped by the error of CatalogGet for a name the
// catalog does not have.
var ErrUnknownStep = errors.New("no such step in the catalog")

// ToolError is an operation the workbench refused for the document, such as
// a conversion of a document that does not parse. Its message is DIF's:
// data, shortened, never read.
type ToolError = runtime.ToolError

// Workbench does what needs DIF. Every method is safe for concurrent use.
type Workbench interface {
	// Validate validates one document. An invalid document is no error.
	Validate(ctx context.Context, source string) (Validation, error)
	// Describe returns the message paths between the flows of a document.
	// It is a *ToolError for a document that does not validate.
	Describe(ctx context.Context, source string) (Description, error)
	// Convert converts a document to the format to: dil, json, yaml or xml.
	// It is a *ToolError for a document that does not parse, and for one
	// that is in that format already.
	Convert(ctx context.Context, source, to string) (string, error)
	// CatalogList lists every step, one entry per name and kind.
	CatalogList(ctx context.Context) ([]CatalogItem, error)
	// CatalogGet returns a step with every kind it has, or ErrUnknownStep.
	CatalogGet(ctx context.Context, name string) (CatalogEntry, error)
}

// Validation is what dif_validate says of a document.
type Validation struct {
	Valid       bool         `json:"valid"`
	Error       string       `json:"error"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// Diagnostic is one problem a validation found, as DIF reports it. Empty
// fields and zero numbers were not given.
type Diagnostic struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Flow     string `json:"flow"`
	Step     string `json:"step"`
	Option   string `json:"option"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	Length   int    `json:"length"`
}

// Description is what the Factory takes of dif_describe.
type Description struct {
	Links []dil.FlowLink `json:"links"`
}

// CatalogItem is one entry of the catalog list.
type CatalogItem struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Tier        string `json:"tier"`
	Pattern     string `json:"pattern"`
	Description string `json:"description"`
}

// CatalogEntry is a step of the catalog with every kind it has.
type CatalogEntry struct {
	Name  string        `json:"name"`
	Steps []CatalogStep `json:"steps"`
}

// CatalogStep is one kind of a step.
type CatalogStep struct {
	Name        string       `json:"name"`
	Kind        string       `json:"kind"`
	Title       string       `json:"title"`
	Tier        string       `json:"tier"`
	Description string       `json:"description"`
	Options     []OptionSpec `json:"options"`
	Examples    []Example    `json:"examples"`
}

// OptionSpec describes one option of a step. Default, Enum and Minimum are
// JSON literals as DIF gives them; nil when not given.
type OptionSpec struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Default     json.RawMessage   `json:"default"`
	Enum        []json.RawMessage `json:"enum"`
	Minimum     json.RawMessage   `json:"minimum"`
	Required    bool              `json:"required"`
}

// Example is an example of a step.
type Example struct {
	Title string `json:"title"`
	DIL   string `json:"dil"`
}

// Catalog returns the catalog as a set of names and kinds, for deriving a
// graph.
func Catalog(items []CatalogItem) dil.CatalogSet {
	set := dil.CatalogSet{}
	for _, it := range items {
		set.Add(it.Name, it.Kind)
	}
	return set
}
