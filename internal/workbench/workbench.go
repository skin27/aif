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
	// Test runs the test blocks of a document in DIF's sandbox. It is a
	// *ToolError for a document the tool cannot run.
	Test(ctx context.Context, source string) (TestReport, error)
	// Trace runs one message through a flow of a document in DIF's sandbox.
	// It is a *ToolError for a flow the tool refuses to trace.
	Trace(ctx context.Context, t TraceRequest) (Trace, error)
}

// Validation is what dif_validate says of a document.
type Validation struct {
	Valid       bool         `json:"valid"`
	Error       string       `json:"error"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	// Capabilities are what the program may touch outside its process.
	Capabilities []Capability `json:"capabilities"`
}

// Capability is one thing a program may touch outside its process, as
// dif_validate reports it: net.connect, net.listen, fs.read, fs.write or
// env, and its target. Dynamic says that DIF knows the target only per
// message: it shows it with its placeholders, such as ${header.host}:443,
// or as *.
type Capability struct {
	Flow    string `json:"flow"`
	Step    string `json:"step"`
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Dynamic bool   `json:"dynamic,omitempty"`
	// Undeclared says that the step declares no capabilities, so that
	// nobody can tell what it touches: Kind and Target are then *.
	Undeclared bool `json:"undeclared,omitempty"`
}

// TestReport is what dif_test says of the test blocks of a document. The
// trace of each test, with message bodies, is left out.
type TestReport struct {
	Total      int          `json:"total"`
	Passed     int          `json:"passed"`
	Failed     int          `json:"failed"`
	DurationMs float64      `json:"durationMs"`
	Results    []TestResult `json:"results"`
}

// TestResult is one test of a TestReport.
type TestResult struct {
	Name     string   `json:"name"`
	Flow     string   `json:"flow"`
	Passed   bool     `json:"passed"`
	Failures []string `json:"failures"`
}

// TraceRequest is what dif_trace is asked: a document, the flow (needed when
// it has several), and the body and headers of the message, when given.
type TraceRequest struct {
	Source  string
	Flow    string
	Body    *string
	Headers map[string]string
}

// Trace is what dif_trace answers: the message through each step.
type Trace struct {
	Flow       string      `json:"flow"`
	Status     string      `json:"status"`
	Error      string      `json:"error"`
	DurationMs *float64    `json:"durationMs"`
	Trail      []string    `json:"trail"`
	Output     TraceOutput `json:"output"`
	Steps      []TraceStep `json:"steps"`
}

// TraceOutput is the message a trace ended with. A body or a header that is
// not text in DIF's answer is its JSON, as text.
type TraceOutput struct {
	Body    string            `json:"body"`
	Headers map[string]string `json:"headers"`
}

// UnmarshalJSON reads DIF's output, whose body and headers may be any
// value.
func (o *TraceOutput) UnmarshalJSON(raw []byte) error {
	var w struct {
		Body    json.RawMessage            `json:"body"`
		Headers map[string]json.RawMessage `json:"headers"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	o.Body = textOf(w.Body)
	o.Headers = nil
	if len(w.Headers) > 0 {
		o.Headers = make(map[string]string, len(w.Headers))
		for k, v := range w.Headers {
			o.Headers[k] = textOf(v)
		}
	}
	return nil
}

// TraceStep is one step of a trace, with the body before and after it and
// the headers it added, changed and removed. A body that is not text in
// DIF's answer is its JSON, as text.
type TraceStep struct {
	StepID         string                     `json:"stepId"`
	Kind           string                     `json:"kind"`
	URI            string                     `json:"uri"`
	Error          string                     `json:"error"`
	DurationMs     *float64                   `json:"durationMs"`
	BodyBefore     string                     `json:"bodyBefore"`
	BodyAfter      string                     `json:"bodyAfter"`
	HeadersAdded   map[string]json.RawMessage `json:"headersAdded"`
	HeadersChanged map[string]HeaderChange    `json:"headersChanged"`
	HeadersRemoved []string                   `json:"headersRemoved"`
}

// HeaderChange is a header a step changed: its value before and after.
type HeaderChange struct {
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

// UnmarshalJSON reads a step of DIF's trace, whose bodies may be any value.
func (t *TraceStep) UnmarshalJSON(raw []byte) error {
	type plain TraceStep
	var w struct {
		plain
		BodyBefore json.RawMessage `json:"bodyBefore"`
		BodyAfter  json.RawMessage `json:"bodyAfter"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	*t = TraceStep(w.plain)
	t.BodyBefore, t.BodyAfter = textOf(w.BodyBefore), textOf(w.BodyAfter)
	return nil
}

// textOf is a JSON value as text: a string as it is, null as nothing, any
// other value as its JSON.
func textOf(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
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
