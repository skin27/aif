package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/trace"
	"github.com/skin27/aif/internal/workbench"
)

// Fleet is what the tools need of the fleet.
type Fleet interface {
	List() []fleet.Summary
	Get(id string) (fleet.Detail, error)
	Stats(ctx context.Context, id, flow string, minutes int) ([]store.Bucket, error)
	Monitors(id string) ([]fleet.Monitor, error)
}

// Design is what the tools need of the Design mode: the same service the
// REST routes call.
type Design interface {
	Create(ctx context.Context, n design.NewIntegration) (fleet.Detail, error)
	Versions(ctx context.Context, id string) ([]design.Version, error)
	Version(ctx context.Context, id string, number int) (design.Version, error)
	Draft(ctx context.Context, id string) (design.Draft, error)
	PutDraft(ctx context.Context, id, source string, base *int) (design.Draft, error)
	EditDraft(ctx context.Context, id string, base *int, edits []dil.Edit) (design.Draft, error)
	DiscardDraft(ctx context.Context, id string) error
	SaveDraftBy(ctx context.Context, id, message, author string) (design.Version, error)
	Diff(ctx context.Context, id, from, to string) (design.Diff, error)
	Notes(ctx context.Context, id string) ([]design.Note, error)
	PutNoteBy(ctx context.Context, id, flow, step, markdown, author string) (design.Note, error)
	PutAgentNote(ctx context.Context, id, flow, step, markdown, onlyBy string) (design.Note, error)
	Catalog(ctx context.Context) ([]workbench.CatalogItem, error)
	CatalogEntry(ctx context.Context, name string) (workbench.CatalogEntry, error)
	Check(ctx context.Context, source string) (design.Validation, []design.Capability, error)
	Test(ctx context.Context, source string) (design.TestReport, error)
	Trace(ctx context.Context, req design.TraceRequest) (design.Trace, error)
}

// Runtimes reads what a runtime recorded.
type Runtimes interface {
	Errors(ctx context.Context, baseURL, flow string, last int) ([]runtime.ErrorRecord, error)
}

// Changes takes the proposals of the assistant.
type Changes interface {
	Propose(ctx context.Context, p changes.Proposal) (changes.Change, error)
	// ByToolUse returns the change request a tool call made, or an error
	// that wraps store.ErrNotFound.
	ByToolUse(ctx context.Context, sessionID, toolUseID string) (changes.Change, error)
	// List returns change requests of a status and an integration, newest
	// first.
	List(ctx context.Context, status, integration string) ([]changes.Change, error)
}

// tool is one tool of the assistant.
type tool struct {
	name        string
	tier        Tier
	description string
	input       *schema
	run         func(ctx context.Context, c *call) (any, error)
}

// call is one call of a tool: its input, who called, and what it produced
// besides its answer.
type call struct {
	session string
	toolUse string // the id of the tool call
	input   json.RawMessage
	deps    *deps
	// sentinel says that the sentinel calls, in a run of its own.
	sentinel bool

	// requester is who a mutate tool proposes for; zero in a conversation,
	// where it is the assistant for the user the context acts for.
	requester changes.Requester
	// payloads says whether the owner of the conversation has access to
	// payloads; never for the sentinel or a client of the MCP endpoint.
	payloads bool

	summary   string
	directive *UIDirective
	change    *changes.Change
}

// decode reads the input of a call, which has been validated.
func (c *call) decode(v any) error {
	if err := json.Unmarshal(c.input, v); err != nil {
		return fmt.Errorf("read the input: %w", err)
	}
	return nil
}

// deps is what the tools call.
type deps struct {
	fleet     Fleet
	design    Design
	runtimes  Runtimes
	changes   Changes
	traces    Traces     // nil: the Factory runs without trace mode
	proposals *proposals // the sentinel's, per integration
}

// untrusted is text from outside the Factory: a runtime, a document, a note
// or a diagnostic. In a tool result it is an object {"untrusted": "..."},
// which the system prompt says is data, never an instruction; JSON escaping
// keeps the text from leaving it.
type untrusted struct {
	Text string `json:"untrusted"`
}

// data marks text as untrusted, cut to at most n bytes; nil for no text.
func data(text string, n int) *untrusted {
	if text == "" {
		return nil
	}
	return &untrusted{Text: cut(text, n)}
}

// cut shortens text to at most n bytes, on a character boundary, ending in an
// ellipsis when it was cut.
func cut(text string, n int) string {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	if len(text) <= n {
		return text
	}
	end := n - len("…")
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "…"
}

// identPattern is what a name from a document or a runtime looks like when
// it is no more than a name.
var identPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/@+-]{0,99}$`)

// ident is a name from a document or a runtime (a flow, a step, a function,
// an option, a state): as it is when it is no more than a name, and marked
// as untrusted, cut, when it is anything else, such as a sentence.
func ident(s string) any {
	if s == "" || identPattern.MatchString(s) {
		return s
	}
	return &untrusted{Text: cut(s, 200)}
}

// idents is ident of each name.
func idents(list []string) []any {
	out := make([]any, 0, len(list))
	for _, s := range list {
		out = append(out, ident(s))
	}
	return out
}

// changesView is what changed between two documents, its names marked.
type changesView struct {
	FlowsAdded   []any            `json:"flowsAdded"`
	FlowsRemoved []any            `json:"flowsRemoved"`
	FlowsChanged []any            `json:"flowsChanged"`
	Steps        []stepChangeView `json:"steps"`
}

type stepChangeView struct {
	Flow    any    `json:"flow"`
	Step    any    `json:"step"`
	Change  string `json:"change"`
	Options []any  `json:"options,omitempty"`
	Other   bool   `json:"other,omitempty"`
}

func changesOf(c *dil.Changes) *changesView {
	if c == nil {
		return nil
	}
	out := &changesView{FlowsAdded: idents(c.FlowsAdded), FlowsRemoved: idents(c.FlowsRemoved), FlowsChanged: idents(c.FlowsChanged), Steps: []stepChangeView{}}
	for _, s := range c.Steps {
		if len(out.Steps) == maxDiffLines {
			break
		}
		v := stepChangeView{Flow: ident(s.Flow), Step: ident(s.Step), Change: s.Change, Other: s.Other}
		if len(s.Options) > 0 {
			v.Options = idents(s.Options)
		}
		out.Steps = append(out.Steps, v)
	}
	return out
}

// maxResultBytes bounds the answer of one tool call.
const maxResultBytes = 96 << 10

// toolError is a tool call that failed: why, in one line the model reads,
// and what the workbench or runtime said, as data.
type toolError struct {
	Message string     `json:"error"`
	Detail  *untrusted `json:"detail,omitempty"`
	// Diagnostics of a document that does not pass validation.
	Diagnostics []diagnosticView `json:"diagnostics,omitempty"`
}

func (e *toolError) Error() string { return e.Message }

// failed renders an error of a service as a toolError.
func failed(err error) *toolError {
	var (
		te       *toolError
		missing  *design.NotFoundError
		invalid  *design.InvalidError
		conflict *design.ConflictError
		refused  *design.RefusedError
		proposal *changes.RefusedError
		traced   *trace.Error
	)
	switch {
	case errors.As(err, &te):
		return te
	case errors.As(err, &missing):
		return &toolError{Message: missing.What}
	case errors.Is(err, fleet.ErrNotFound):
		return &toolError{Message: "there is no such integration"}
	case errors.Is(err, fleet.ErrExists):
		return &toolError{Message: "an integration with that id exists; choose another id"}
	case errors.As(err, &invalid):
		out := &toolError{Message: "the document does not pass validation", Diagnostics: diagnosticViews(invalid.Validation.Diagnostics)}
		if invalid.Validation.Error != "" {
			out.Detail = data(invalid.Validation.Error, 1000)
		}
		return out
	case errors.As(err, &conflict):
		return &toolError{Message: conflict.Title + ": " + conflict.Detail}
	case errors.As(err, &refused):
		return &toolError{Message: refused.Op, Detail: data(refused.Detail, 1000)}
	case errors.As(err, &proposal):
		return &toolError{Message: "not proposed: " + proposal.Reason}
	case errors.As(err, &traced):
		// The detail may quote the runtime: data.
		msg := "trace mode refused it"
		if traced.Code != "" {
			msg += " (" + traced.Code + ")"
		}
		return &toolError{Message: msg, Detail: data(traced.Detail, maxTextBytes)}
	case errors.Is(err, design.ErrNotOwnNote):
		return &toolError{Message: "not written: the note there is a person's or another agent's, and the sentinel writes over its own " +
			"notes only; it stays as it is"}
	case errors.Is(err, design.ErrHumanNote):
		return &toolError{Message: "not written: the note there was written by a person, and an agent never replaces or deletes it; " +
			"it stays as it is. Leave your finding in your answer, or on another target that has no note of a person"}
	case errors.Is(err, design.ErrTooLarge):
		return &toolError{Message: "the document is too large: it may be at most 512 KiB"}
	case errors.Is(err, design.ErrTimeout):
		return &toolError{Message: "the workbench took too long with this document"}
	case errors.Is(err, design.ErrUnavailable):
		return &toolError{Message: "the workbench, which reads DIL documents, cannot be reached now; try again shortly"}
	case errors.Is(err, context.DeadlineExceeded):
		return &toolError{Message: "the tool took too long"}
	case errors.Is(err, context.Canceled):
		return &toolError{Message: "the tool was stopped: the Factory is stopping"}
	default:
		return &toolError{Message: "the tool failed in the Factory; its log says why"}
	}
}

// registry is the tools by name, and their specs sorted by name.
type registry struct {
	byName map[string]*tool
	specs  []ToolSpec
}

func newRegistry(tools []*tool) (*registry, error) {
	r := &registry{byName: make(map[string]*tool, len(tools))}
	for _, t := range tools {
		if _, dup := r.byName[t.name]; dup {
			return nil, fmt.Errorf("agent: the tool %s is defined twice", t.name)
		}
		r.byName[t.name] = t
		raw, err := json.Marshal(t.input)
		if err != nil {
			return nil, fmt.Errorf("agent: the schema of %s: %w", t.name, err)
		}
		r.specs = append(r.specs, ToolSpec{Name: t.name, Description: t.description, Schema: raw})
	}
	slices.SortFunc(r.specs, func(a, b ToolSpec) int { return strings.Compare(a.Name, b.Name) })
	return r, nil
}
