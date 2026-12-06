package dil

import (
	"errors"
	"fmt"
	"strings"
)

// ErrShape is wrapped by an error of Derive: the JSON is not shaped as
// canonical DIL JSON is.
var ErrShape = errors.New("not canonical DIL JSON")

// Catalog says which steps the catalog has, by name and kind.
type Catalog interface {
	Has(name, kind string) bool
}

// CatalogSet is a Catalog held in memory: name to its kinds.
type CatalogSet map[string]map[string]bool

// Has implements Catalog.
func (c CatalogSet) Has(name, kind string) bool { return c[name][kind] }

// Add records a step.
func (c CatalogSet) Add(name, kind string) {
	if c[name] == nil {
		c[name] = make(map[string]bool)
	}
	c[name][kind] = true
}

// fromInside reports whether a source step takes messages from another
// flow of the integration, so that a flow with such a source is not an entry
// flow.
func fromInside(function string) bool {
	switch function {
	case "queue", "topic", "flowlink", "subscribe", "service", "reply", "event":
		return true
	}
	return false
}

// Derive reads the graph of a document from its canonical DIL JSON. links
// are the message paths between flows as the workbench describes them; nil
// derives them from the JSON (see FallbackLinks), for a document the
// workbench cannot describe.
func Derive(doc *Node, catalog Catalog, links []FlowLink) (*Graph, error) {
	flows, err := flowNodes(doc)
	if err != nil {
		return nil, err
	}
	g := &Graph{Flows: make([]Flow, 0, len(flows)), Links: []FlowLink{}}
	for _, fn := range flows {
		f, err := deriveFlow(fn, catalog)
		if err != nil {
			return nil, err
		}
		g.Flows = append(g.Flows, f)
	}
	if links == nil {
		g.Links = FallbackLinks(g)
	} else {
		g.Links = append(g.Links, links...)
	}
	return g, nil
}

// flowNodes returns the flow objects of every integration of a document, in
// their order. An empty document has none.
func flowNodes(doc *Node) ([]*Node, error) {
	if doc == nil {
		return nil, nil
	}
	if doc.Kind != KindObject {
		return nil, fmt.Errorf("%w: the document is not an object", ErrShape)
	}
	dil, err := object(doc, "dil")
	if err != nil || dil == nil {
		return nil, err
	}
	integrations, err := collection(dil, "integrations", "integration")
	if err != nil {
		return nil, err
	}
	var out []*Node
	for _, in := range integrations {
		flows, err := collection(in, "flows", "flow")
		if err != nil {
			return nil, err
		}
		out = append(out, flows...)
	}
	return out, nil
}

// object returns the member key of n, which must be an object when it is
// there; nil when it is not there.
func object(n *Node, key string) (*Node, error) {
	v := n.Get(key)
	if v == nil {
		return nil, nil
	}
	if v.Kind != KindObject {
		return nil, fmt.Errorf("%w: %s is not an object", ErrShape, key)
	}
	return v, nil
}

// collection returns the objects of n.outer.inner[], canonical DIL JSON's
// form of every collection.
func collection(n *Node, outer, inner string) ([]*Node, error) {
	o, err := object(n, outer)
	if err != nil || o == nil {
		return nil, err
	}
	list := o.Get(inner)
	if list == nil {
		return nil, nil
	}
	if list.Kind != KindArray {
		return nil, fmt.Errorf("%w: %s.%s is not an array", ErrShape, outer, inner)
	}
	for _, item := range list.Items {
		if item.Kind != KindObject {
			return nil, fmt.Errorf("%w: an element of %s.%s is not an object", ErrShape, outer, inner)
		}
	}
	return list.Items, nil
}

// text returns the string member key of n; "" when it is not there.
func text(n *Node, key string) (string, error) {
	v := n.Get(key)
	if v == nil {
		return "", nil
	}
	s, ok := v.String()
	if !ok {
		return "", fmt.Errorf("%w: %s is not a string", ErrShape, key)
	}
	return s, nil
}

// link is one entry of a step's links.
type link struct {
	id, bound, rule, language, expression, format string
}

// stepNode is a step object with what Derive reads of it first.
type stepNode struct {
	node    *Node
	id      string
	kind    string
	uri     string
	options Options
	links   []link
}

func deriveFlow(fn *Node, catalog Catalog) (Flow, error) {
	var f Flow
	var err error
	if f.ID, err = text(fn, "id"); err != nil {
		return f, err
	}
	if f.ID == "" {
		return f, fmt.Errorf("%w: a flow has no id", ErrShape)
	}
	if f.Name, err = text(fn, "name"); err != nil {
		return f, fmt.Errorf("flow %s: %w", f.ID, err)
	}
	if opts := fn.Get("options"); opts != nil {
		o, err := optionsOf(opts)
		if err != nil {
			return f, fmt.Errorf("flow %s: %w: %w", f.ID, ErrShape, err)
		}
		f.Options = &o
	}
	nodes, err := collection(fn, "steps", "step")
	if err != nil {
		return f, fmt.Errorf("flow %s: %w", f.ID, err)
	}
	steps := make([]stepNode, 0, len(nodes))
	inbound := make(map[string]string) // link id -> the step it leads to
	ids := make(map[string]bool)
	for _, n := range nodes {
		s, err := readStep(n)
		if err != nil {
			return f, fmt.Errorf("flow %s: %w", f.ID, err)
		}
		for _, l := range s.links {
			if l.bound == "in" {
				if _, taken := inbound[l.id]; !taken {
					inbound[l.id] = s.id
				}
			}
		}
		ids[s.id] = true
		steps = append(steps, s)
	}
	formats := inboundFormats(steps)

	f.Steps = make([]Step, 0, len(steps))
	for _, s := range steps {
		step := Step{
			ID:       s.id,
			Kind:     s.kind,
			Function: function(s.uri),
			URI:      s.uri,
			Options:  s.options,
			Links:    []StepLink{},
		}
		if step.Options == nil {
			step.Options = Options{}
		}
		step.CatalogKind = catalogKind(catalog, step.Function, step.Kind)
		if s.kind == KindError {
			if target, ok := scalarString(s.options.Get("errorStep")); ok && ids[target] {
				step.ErrorStep = target
			}
		}
		links, err := stepLinks(s, inbound, formats)
		if err != nil {
			return f, fmt.Errorf("flow %s: %w", f.ID, err)
		}
		step.Links = append(step.Links, links...)
		if s.kind == KindSource && f.Source == "" {
			f.Source = s.id
			f.Entry = !fromInside(step.Function)
		}
		f.Steps = append(f.Steps, step)
	}
	return f, nil
}

func readStep(n *Node) (stepNode, error) {
	s := stepNode{node: n}
	var err error
	if s.id, err = text(n, "id"); err != nil {
		return s, err
	}
	if s.id == "" {
		return s, fmt.Errorf("%w: a step has no id", ErrShape)
	}
	if s.kind, err = text(n, "type"); err != nil {
		return s, fmt.Errorf("step %s: %w", s.id, err)
	}
	switch s.kind {
	case KindSource, KindAction, KindRouter, KindSink, KindError:
	default:
		return s, fmt.Errorf("step %s: %w: unknown type %q", s.id, ErrShape, s.kind)
	}
	if s.uri, err = text(n, "uri"); err != nil {
		return s, fmt.Errorf("step %s: %w", s.id, err)
	}
	if opts := n.Get("options"); opts != nil {
		if s.options, err = optionsOf(opts); err != nil {
			return s, fmt.Errorf("step %s: %w: %w", s.id, ErrShape, err)
		}
	}
	links, err := collection(n, "links", "link")
	if err != nil {
		return s, fmt.Errorf("step %s: %w", s.id, err)
	}
	for _, ln := range links {
		var l link
		fields := []struct {
			key string
			dst *string
		}{
			{"id", &l.id}, {"bound", &l.bound}, {"rule", &l.rule},
			{"language", &l.language}, {"expression", &l.expression}, {"format", &l.format},
		}
		for _, fl := range fields {
			if *fl.dst, err = text(ln, fl.key); err != nil {
				return s, fmt.Errorf("step %s: link: %w", s.id, err)
			}
		}
		s.links = append(s.links, l)
	}
	return s, nil
}

// inboundFormats returns the format declared on the inbound end of a link,
// by link id.
func inboundFormats(steps []stepNode) map[string]string {
	out := make(map[string]string)
	for _, s := range steps {
		for _, l := range s.links {
			if l.bound == "in" && l.format != "" {
				out[l.id] = l.format
			}
		}
	}
	return out
}

// stepLinks returns the outbound links of a step in the order of the
// document: those of its links and, where its compensate object stands, the
// link to its compensation route. A link that leads to no step is left out.
func stepLinks(s stepNode, inbound, formats map[string]string) ([]StepLink, error) {
	kind := LinkNext
	switch s.kind {
	case KindRouter:
		kind = LinkBranch
	case KindError:
		kind = LinkError
	}
	var out []StepLink
	for _, m := range s.node.Members {
		switch m.Key {
		case "links":
			for _, l := range s.links {
				if l.bound != "out" {
					continue
				}
				target, ok := inbound[l.id]
				if !ok {
					continue
				}
				format := l.format
				if format == "" {
					format = formats[l.id]
				}
				out = append(out, StepLink{
					Target: target, Kind: kind, Rule: l.rule,
					Language: l.language, Expression: l.expression, Format: format,
				})
			}
		case "compensate":
			if m.Value.Kind != KindObject {
				return nil, fmt.Errorf("step %s: %w: compensate is not an object", s.id, ErrShape)
			}
			id, err := text(m.Value, "link")
			if err != nil {
				return nil, fmt.Errorf("step %s: compensate: %w", s.id, err)
			}
			if target, ok := inbound[id]; ok {
				out = append(out, StepLink{Target: target, Kind: LinkCompensate, Format: formats[id]})
			}
		}
	}
	return out, nil
}

// function is the step of the catalog a URI selects: its scheme.
func function(uri string) string {
	scheme, _, _ := strings.Cut(uri, ":")
	return scheme
}

// catalogKind is the kind under which a step's function is in the catalog:
// its own kind, or for a sink whose function has no sink, the action.
func catalogKind(catalog Catalog, fn, kind string) string {
	if catalog == nil {
		return ""
	}
	switch {
	case catalog.Has(fn, kind):
		return kind
	case kind == KindSink && catalog.Has(fn, KindAction):
		return KindAction
	}
	return ""
}

// scalarString reads a JSON string literal.
func scalarString(raw []byte) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	return newScalar(raw).String()
}
