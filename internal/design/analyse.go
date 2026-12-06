package design

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

// Bounds of the text the workbench gives, which is data: it is shortened,
// and never read.
const (
	maxMessageRunes = 1000
	maxFieldRunes   = 200
)

// analysis is what the workbench makes of a document.
type analysis struct {
	validation Validation
	derived    store.Derived
	graph      *dil.Graph // nil when the document does not parse
}

// analyse validates a document and, when it parses, makes its canonical
// forms and its graph. Only a workbench that cannot be reached, or answers
// what it should not, is an error.
func (s *Service) analyse(ctx context.Context, source string) (analysis, error) {
	if len(source) > MaxSourceBytes {
		return analysis{}, fmt.Errorf("%w: the document is larger than 512 KiB", ErrTooLarge)
	}
	// Checking and converting are independent; checking is by far the
	// slower, so they run side by side.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg              sync.WaitGroup
		text, canonical string
		parsed          bool
		convertErr      error
	)
	wg.Go(func() { text, canonical, parsed, convertErr = s.canonicalise(ctx, source) })
	c, checkErr := s.check(ctx, source)
	if checkErr != nil {
		cancel() // what is converted is of no use now
	}
	wg.Wait()
	if checkErr != nil {
		return analysis{}, checkErr
	}
	if convertErr != nil {
		return analysis{}, convertErr
	}
	a := analysis{validation: validationOf(c.validation, parsed, s.now())}
	if !parsed {
		return a, nil
	}
	var doc *dil.Node
	if canonical != "" {
		var err error
		if doc, err = dil.Decode([]byte(canonical)); err != nil {
			return analysis{}, fmt.Errorf("the workbench answered canonical JSON that is not JSON: %w", err)
		}
	}
	return s.finish(ctx, text, canonical, doc, a.validation, c.links, c.validation.Capabilities)
}

// finish derives the graph of a canonical document and what the store keeps
// of it. links are the workbench's, nil when it could not describe the
// document; caps the manifest its validation reported.
func (s *Service) finish(ctx context.Context, text, canonical string, doc *dil.Node, v Validation, links []dil.FlowLink, caps []workbench.Capability) (analysis, error) {
	if !v.Valid {
		links = nil
	}
	g, err := s.deriveGraph(ctx, doc, links)
	if err != nil {
		return analysis{}, err
	}
	a := analysis{validation: v, graph: g}
	a.derived, err = derivedOf(text, canonical, g)
	a.derived.Capabilities, a.derived.HasCapabilities = storeCaps(caps), true
	return a, err
}

// checked is what the workbench says of a document: its validation and,
// when it can describe it, the links between its flows.
type checked struct {
	validation workbench.Validation
	links      []dil.FlowLink // nil when it was not described
}

// check validates and describes a document at once: they are the slowest
// operations of the workbench and do not depend on each other. A document
// that does not validate is not described; that failure is no error.
func (s *Service) check(ctx context.Context, source string) (checked, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg          sync.WaitGroup
		links       []dil.FlowLink
		describeErr error
	)
	wg.Go(func() {
		d, err := s.cfg.Workbench.Describe(ctx, source)
		var te *runtime.ToolError
		switch {
		case errors.As(err, &te):
			// Not valid, or valid and still not describable: the links
			// are derived from the document.
		case err != nil:
			describeErr = fmt.Errorf("describe: %w", err)
		default:
			links = d.Links
			if links == nil {
				links = []dil.FlowLink{}
			}
		}
	})
	v, err := s.cfg.Workbench.Validate(ctx, source)
	if err != nil {
		cancel()
	}
	wg.Wait()
	if err != nil {
		return checked{}, fmt.Errorf("validate: %w", err)
	}
	if describeErr != nil {
		return checked{}, describeErr
	}
	return checked{validation: v, links: links}, nil
}

// canonicalise turns a document into canonical DIL text and JSON. DIL text
// converts to JSON, and that JSON prints as the canonical text; any other
// format prints as text first. parsed is false when the workbench cannot
// read the document. A document without flows prints as nothing.
func (s *Service) canonicalise(ctx context.Context, source string) (text, canonical string, parsed bool, err error) {
	wb := s.cfg.Workbench
	convert := func(src, to string) (string, bool, error) {
		out, err := wb.Convert(ctx, src, to)
		var te *runtime.ToolError
		if errors.As(err, &te) {
			return "", false, nil
		}
		if err != nil {
			return "", false, fmt.Errorf("convert to %s: %w", to, err)
		}
		return out, true, nil
	}
	if !dil.IsText(source) {
		printed, ok, err := convert(source, "dil")
		if err != nil || !ok {
			return "", "", false, err
		}
		if strings.TrimSpace(printed) == "" {
			return "", "", true, nil
		}
		source = printed
	}
	canonical, ok, err := convert(source, "json")
	if err != nil || !ok {
		return "", "", false, err
	}
	text, ok, err = convert(canonical, "dil")
	if err != nil {
		return "", "", false, err
	}
	if !ok {
		return "", "", false, errors.New("the workbench cannot print the canonical JSON it made")
	}
	return text, canonical, true, nil
}

// deriveGraph derives the graph of a canonical document. links are the
// workbench's for a valid document it could describe; nil derives them from
// the document.
func (s *Service) deriveGraph(ctx context.Context, doc *dil.Node, links []dil.FlowLink) (*dil.Graph, error) {
	items, err := s.cfg.Workbench.CatalogList(ctx)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if doc == nil {
		links = nil
	}
	g, err := dil.Derive(doc, workbench.Catalog(items), links)
	if err != nil {
		return nil, fmt.Errorf("derive the graph: %w", err)
	}
	return g, nil
}

// derivedOf is what the store keeps of a document that parses.
func derivedOf(text, canonical string, g *dil.Graph) (store.Derived, error) {
	raw, err := json.Marshal(g)
	if err != nil {
		return store.Derived{}, fmt.Errorf("encode the graph: %w", err)
	}
	entry := g.EntryFlows()
	if entry == nil {
		entry = []string{}
	}
	scaling, reason := scalingOf(g)
	return store.Derived{
		Parsed:        true,
		CanonicalText: text,
		CanonicalJSON: canonical,
		Graph:         string(raw),
		FlowCount:     len(g.Flows),
		EntryFlows:    entry,
		Scaling:       scaling,
		ScalingReason: reason,
	}, nil
}

// scalingOf is the scaling class of a graph, as the store keeps it.
func scalingOf(g *dil.Graph) (scaling, reason string) {
	if singleton, why := dil.Singleton(g); singleton {
		return store.ScalingSingleton, why
	}
	return store.ScalingScalable, ""
}

// graphOf reads the graph the store keeps; nil when the document does not
// parse.
func graphOf(d store.Derived) (*dil.Graph, error) {
	if !d.Parsed {
		return nil, nil
	}
	var g dil.Graph
	if err := json.Unmarshal([]byte(d.Graph), &g); err != nil {
		return nil, fmt.Errorf("read the stored graph: %w", err)
	}
	if g.Flows == nil {
		g.Flows = []dil.Flow{}
	}
	if g.Links == nil {
		g.Links = []dil.FlowLink{}
	}
	return &g, nil
}

// validationOf turns what the workbench says into a Validation: valid when
// the document parses and no diagnostic is an error; error only when no
// diagnostic says why it is not valid; at most MaxDiagnostics diagnostics,
// their texts shortened.
func validationOf(v workbench.Validation, parsed bool, at time.Time) Validation {
	out := Validation{Diagnostics: []Diagnostic{}, CheckedAt: at}
	errorsSeen := false
	for _, d := range v.Diagnostics {
		severity := "error"
		if d.Severity == "warning" {
			severity = "warning"
		} else {
			errorsSeen = true
		}
		if len(out.Diagnostics) == MaxDiagnostics {
			continue
		}
		diag := Diagnostic{
			Severity: severity,
			Code:     runtime.Truncate(d.Code, maxFieldRunes),
			Message:  runtime.Truncate(d.Message, maxMessageRunes),
			Flow:     runtime.Truncate(d.Flow, maxFieldRunes),
			Step:     runtime.Truncate(d.Step, maxFieldRunes),
			Option:   runtime.Truncate(d.Option, maxFieldRunes),
		}
		if d.Line > 0 {
			diag.Line = d.Line
			diag.Col = max(d.Col, 0)
			diag.Length = max(d.Length, 0)
		}
		out.Diagnostics = append(out.Diagnostics, diag)
	}
	out.Valid = v.Valid && parsed && !errorsSeen
	if !out.Valid && !errorsSeen {
		switch {
		case v.Error != "":
			out.Error = runtime.Truncate(orchestrator.OneLine(v.Error), maxMessageRunes)
		case !parsed:
			out.Error = "the document does not parse"
		default:
			out.Error = "the document is not valid"
		}
	}
	return out
}
