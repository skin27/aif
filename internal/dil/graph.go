package dil

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Graph is the structure of a document: its flows with their steps, and the
// message paths between flows. It is the Graph of api/openapi.yaml; its JSON
// form is what the store caches.
type Graph struct {
	Flows []Flow     `json:"flows"`
	Links []FlowLink `json:"links"`
}

// Flow is one flow of a document.
type Flow struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Source is the id of the flow's source step; "" when it has none.
	Source string `json:"source,omitempty"`
	// Entry: the flow takes messages from outside the integration.
	Entry bool `json:"entry"`
	// Options are the flow's options as written; nil when it has none.
	Options *Options `json:"options,omitempty"`
	Steps   []Step   `json:"steps"`
}

// Step is one step of a flow, error handlers and their routes included.
type Step struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Function string `json:"function"`
	// CatalogKind is the kind of Function in the catalog whose options
	// describe this step's; "" when the catalog has no such step.
	CatalogKind string     `json:"catalogKind,omitempty"`
	URI         string     `json:"uri"`
	Options     Options    `json:"options"`
	Links       []StepLink `json:"links"`
	// ErrorStep is, for an error handler of one step, the id of that step.
	ErrorStep string `json:"errorStep,omitempty"`
}

// StepLink is a link from a step to another step of its flow.
type StepLink struct {
	Target     string `json:"target"`
	Kind       string `json:"kind"`
	Rule       string `json:"rule,omitempty"`
	Language   string `json:"language,omitempty"`
	Expression string `json:"expression,omitempty"`
	Format     string `json:"format,omitempty"`
}

// FlowLink is a message path between two flows: step Step of flow From
// sends to flow To, through a channel of kind Kind.
type FlowLink struct {
	From string `json:"from"`
	Step string `json:"step"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// The kinds of a step, as canonical DIL JSON types them.
const (
	KindSource = "source"
	KindAction = "action"
	KindRouter = "router"
	KindSink   = "sink"
	KindError  = "error"
)

// The kinds of a StepLink.
const (
	LinkNext       = "next"
	LinkBranch     = "branch"
	LinkError      = "error"
	LinkCompensate = "compensate"
)

// Options are the options of a step or flow in the order they are written.
// A value is the compact JSON literal as written; options are scalars in
// DIF's catalog, but a document may write a list or an object.
type Options []Option

// Option is one option.
type Option struct {
	Name  string
	Value json.RawMessage
}

// Get returns the value of an option, or nil.
func (o Options) Get(name string) json.RawMessage {
	for _, opt := range o {
		if opt.Name == name {
			return opt.Value
		}
	}
	return nil
}

// MarshalJSON writes the options as one object, in their order.
func (o Options) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, opt := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(StringLiteral(opt.Name))
		b.WriteByte(':')
		if !json.Valid(opt.Value) {
			return nil, fmt.Errorf("option %q: not a JSON value", opt.Name)
		}
		b.Write(opt.Value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// UnmarshalJSON reads an object and keeps the order of its keys.
func (o *Options) UnmarshalJSON(data []byte) error {
	n, err := Decode(data)
	if err != nil {
		return err
	}
	opts, err := optionsOf(n)
	if err != nil {
		return err
	}
	*o = opts
	return nil
}

// optionsOf reads an object of options.
func optionsOf(n *Node) (Options, error) {
	if n.Kind != KindObject {
		return nil, fmt.Errorf("options must be an object")
	}
	out := make(Options, 0, len(n.Members))
	for _, m := range n.Members {
		out = append(out, Option{Name: m.Key, Value: m.Value.Compact()})
	}
	return out, nil
}

// EntryFlows returns the ids of the entry flows, in the order of the
// document.
func (g *Graph) EntryFlows() []string {
	var out []string
	for _, f := range g.Flows {
		if f.Entry {
			out = append(out, f.ID)
		}
	}
	return out
}

// Flow returns the flow with the id, or nil.
func (g *Graph) Flow(id string) *Flow {
	for i := range g.Flows {
		if g.Flows[i].ID == id {
			return &g.Flows[i]
		}
	}
	return nil
}

// Step returns the step with the id, or nil.
func (f *Flow) Step(id string) *Step {
	for i := range f.Steps {
		if f.Steps[i].ID == id {
			return &f.Steps[i]
		}
	}
	return nil
}
