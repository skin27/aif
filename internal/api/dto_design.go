package api

import (
	"cmp"
	"encoding/json"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/workbench"
)

// The schemas of slice 2 of api/openapi.yaml, field for field, and how the
// Factory's values become them.

type diagnostic struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Flow     string `json:"flow,omitempty"`
	Step     string `json:"step,omitempty"`
	Option   string `json:"option,omitempty"`
	Line     *int   `json:"line,omitempty"`
	Col      *int   `json:"col,omitempty"`
	Length   *int   `json:"length,omitempty"`
}

type validation struct {
	Valid       bool         `json:"valid"`
	Error       string       `json:"error,omitempty"`
	Diagnostics []diagnostic `json:"diagnostics"`
	CheckedAt   utc          `json:"checkedAt"`
}

type stepLink struct {
	Target     string `json:"target"`
	Kind       string `json:"kind"`
	Rule       string `json:"rule,omitempty"`
	Language   string `json:"language,omitempty"`
	Expression string `json:"expression,omitempty"`
	Format     string `json:"format,omitempty"`
}

type stepNode struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Function    string      `json:"function"`
	CatalogKind string      `json:"catalogKind,omitempty"`
	URI         string      `json:"uri"`
	Options     dil.Options `json:"options"` // an object, in the order of the document
	Links       []stepLink  `json:"links"`
	ErrorStep   string      `json:"errorStep,omitempty"`
}

type flowNode struct {
	ID      string       `json:"id"`
	Name    string       `json:"name,omitempty"`
	Source  string       `json:"source,omitempty"`
	Entry   bool         `json:"entry"`
	Options *dil.Options `json:"options,omitempty"`
	Steps   []stepNode   `json:"steps"`
}

type flowLink struct {
	From string `json:"from"`
	Step string `json:"step"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

type graph struct {
	Flows []flowNode `json:"flows"`
	Links []flowLink `json:"links"`
}

type versionSummary struct {
	Number    int     `json:"number"`
	CreatedAt utc     `json:"createdAt"`
	Author    string  `json:"author"`
	Message   string  `json:"message,omitempty"`
	FlowCount int     `json:"flowCount"`
	SHA256    string  `json:"sha256"`
	Deployed  bool    `json:"deployed"`
	By        userRef `json:"by"`
}

type versionDetail struct {
	versionSummary
	Source       string       `json:"source"`
	Canonical    string       `json:"canonical"`
	Graph        graph        `json:"graph"`
	Capabilities []capability `json:"capabilities"`
	Ungrantable  []capability `json:"ungrantable"`
}

type versionList struct {
	Versions []versionSummary `json:"versions"`
}

type target struct {
	Flow *string `json:"flow,omitempty"`
	Step *string `json:"step,omitempty"`
}

type stepChange struct {
	Flow    string   `json:"flow"`
	Step    string   `json:"step"`
	Change  string   `json:"change"`
	Options []string `json:"options,omitempty"`
	Other   bool     `json:"other,omitempty"`
}

type changes struct {
	FlowsAdded   []string     `json:"flowsAdded"`
	FlowsRemoved []string     `json:"flowsRemoved"`
	FlowsChanged []string     `json:"flowsChanged"`
	Steps        []stepChange `json:"steps"`
}

type draft struct {
	BaseVersion int        `json:"baseVersion"`
	Source      string     `json:"source"`
	Validation  validation `json:"validation"`
	Graph       *graph     `json:"graph,omitempty"`
	Changes     *changes   `json:"changes,omitempty"`
	UpdatedAt   utc        `json:"updatedAt"`
	// Present, empty or not, when the draft is valid; absent otherwise.
	Capabilities *[]capability `json:"capabilities,omitempty"`
	Ungrantable  *[]capability `json:"ungrantable,omitempty"`
}

type putDraft struct {
	BaseVersion *int    `json:"baseVersion"`
	Source      *string `json:"source"`
}

type editRequest struct {
	BaseVersion *int              `json:"baseVersion"`
	Edits       []json.RawMessage `json:"edits"`
}

type edit struct {
	Op     *string         `json:"op"`
	Flow   *string         `json:"flow"`
	Step   *string         `json:"step"`
	Option *string         `json:"option"`
	Value  json.RawMessage `json:"value"`
}

type saveDraft struct {
	Message *string `json:"message"`
}

type deployRequest struct {
	Version *int `json:"version"`
}

type diffLine struct {
	Op      string `json:"op"`
	Text    string `json:"text"`
	OldLine int    `json:"oldLine,omitempty"`
	NewLine int    `json:"newLine,omitempty"`
}

type diff struct {
	From      string     `json:"from"`
	To        string     `json:"to"`
	Lines     []diffLine `json:"lines"`
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Truncated bool       `json:"truncated,omitempty"`
	Changes   *changes   `json:"changes,omitempty"`
}

type note struct {
	Target    target `json:"target"`
	Markdown  string `json:"markdown"`
	Author    string `json:"author"`
	By        string `json:"by"`
	UpdatedAt utc    `json:"updatedAt"`
}

type noteList struct {
	Notes []note `json:"notes"`
}

type putNote struct {
	Target   *target `json:"target"`
	Markdown *string `json:"markdown"`
}

type catalogItem struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Tier        string `json:"tier"`
	Pattern     string `json:"pattern,omitempty"`
	Description string `json:"description"`
}

type catalogList struct {
	Steps []catalogItem `json:"steps"`
}

type optionSpec struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description"`
	Default     json.RawMessage   `json:"default,omitempty"`
	Enum        []json.RawMessage `json:"enum,omitempty"`
	Minimum     json.RawMessage   `json:"minimum,omitempty"`
	Required    bool              `json:"required,omitempty"`
}

type catalogExample struct {
	Title string `json:"title"`
	DIL   string `json:"dil"`
}

type catalogStep struct {
	Name        string           `json:"name"`
	Kind        string           `json:"kind"`
	Title       string           `json:"title,omitempty"`
	Tier        string           `json:"tier"`
	Description string           `json:"description"`
	Options     []optionSpec     `json:"options"`
	Examples    []catalogExample `json:"examples,omitempty"`
}

type catalogEntry struct {
	Name  string        `json:"name"`
	Steps []catalogStep `json:"steps"`
}

func diagnosticViews(list []design.Diagnostic) []diagnostic {
	out := make([]diagnostic, 0, len(list))
	for _, d := range list {
		v := diagnostic{Severity: d.Severity, Code: d.Code, Message: d.Message, Flow: d.Flow, Step: d.Step, Option: d.Option}
		if d.Line > 0 {
			line, length := d.Line, d.Length
			v.Line, v.Length = &line, &length
			if d.Col > 0 {
				col := d.Col
				v.Col = &col
			}
		}
		out = append(out, v)
	}
	return out
}

func validationView(v design.Validation) validation {
	return validation{Valid: v.Valid, Error: v.Error, Diagnostics: diagnosticViews(v.Diagnostics), CheckedAt: utc(v.CheckedAt)}
}

func graphView(g *dil.Graph) graph {
	out := graph{Flows: make([]flowNode, 0), Links: make([]flowLink, 0)}
	if g == nil {
		return out
	}
	for _, f := range g.Flows {
		fn := flowNode{ID: f.ID, Name: f.Name, Source: f.Source, Entry: f.Entry, Options: f.Options, Steps: make([]stepNode, 0, len(f.Steps))}
		for _, s := range f.Steps {
			sn := stepNode{
				ID: s.ID, Kind: s.Kind, Function: s.Function, CatalogKind: s.CatalogKind, URI: s.URI,
				Options: s.Options, Links: make([]stepLink, 0, len(s.Links)), ErrorStep: s.ErrorStep,
			}
			if sn.Options == nil {
				sn.Options = dil.Options{}
			}
			for _, l := range s.Links {
				sn.Links = append(sn.Links, stepLink(l))
			}
			fn.Steps = append(fn.Steps, sn)
		}
		out.Flows = append(out.Flows, fn)
	}
	for _, l := range g.Links {
		out.Links = append(out.Links, flowLink(l))
	}
	return out
}

func changesView(c *dil.Changes) *changes {
	if c == nil {
		return nil
	}
	out := &changes{
		FlowsAdded: nonNil(c.FlowsAdded), FlowsRemoved: nonNil(c.FlowsRemoved), FlowsChanged: nonNil(c.FlowsChanged),
		Steps: make([]stepChange, 0, len(c.Steps)),
	}
	for _, s := range c.Steps {
		out.Steps = append(out.Steps, stepChange(s))
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func versionSummaryView(v design.Version) versionSummary {
	return versionSummary{
		Number: v.Number, CreatedAt: utc(v.CreatedAt), Author: v.Author, Message: v.Message,
		FlowCount: v.FlowCount, SHA256: v.SHA256, Deployed: v.Deployed, By: userRefOf(v.ByID, v.ByName),
	}
}

func versionDetailView(v design.Version) versionDetail {
	return versionDetail{versionSummary: versionSummaryView(v), Source: v.Source, Canonical: v.Canonical, Graph: graphView(v.Graph),
		Capabilities: capabilityViews(v.Capabilities), Ungrantable: capabilityViews(v.Ungrantable)}
}

func draftView(d design.Draft) draft {
	out := draft{BaseVersion: d.BaseVersion, Source: d.Source, Validation: validationView(d.Validation), Changes: changesView(d.Changes), UpdatedAt: utc(d.UpdatedAt)}
	if d.Validation.Valid {
		caps, ungrantable := capabilityViews(d.Capabilities), capabilityViews(d.Ungrantable)
		out.Capabilities, out.Ungrantable = &caps, &ungrantable
	}
	if d.Graph != nil {
		g := graphView(d.Graph)
		out.Graph = &g
	}
	return out
}

func diffView(d design.Diff) diff {
	out := diff{From: d.From, To: d.To, Lines: make([]diffLine, 0, len(d.Lines)), Added: d.Added, Removed: d.Removed, Truncated: d.Truncated, Changes: changesView(d.Changes)}
	for _, l := range d.Lines {
		out.Lines = append(out.Lines, diffLine(l))
	}
	return out
}

func noteView(n design.Note) note {
	out := note{Markdown: n.Markdown, Author: n.Author, By: cmp.Or(n.By, auth.Local.Name), UpdatedAt: utc(n.UpdatedAt)}
	if n.Flow != "" {
		flow := n.Flow
		out.Target.Flow = &flow
	}
	if n.Step != "" {
		step := n.Step
		out.Target.Step = &step
	}
	return out
}

func catalogItemView(it workbench.CatalogItem) catalogItem {
	return catalogItem{Name: it.Name, Kind: it.Kind, Tier: it.Tier, Pattern: it.Pattern, Description: it.Description}
}

// literal keeps a JSON literal of the catalog, or drops it when it is null.
func literal(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

func catalogEntryView(e workbench.CatalogEntry) catalogEntry {
	out := catalogEntry{Name: e.Name, Steps: make([]catalogStep, 0, len(e.Steps))}
	for _, s := range e.Steps {
		step := catalogStep{Name: s.Name, Kind: s.Kind, Title: s.Title, Tier: s.Tier, Description: s.Description, Options: make([]optionSpec, 0, len(s.Options))}
		for _, o := range s.Options {
			spec := optionSpec{
				Name: o.Name, Type: o.Type, Title: o.Title, Description: o.Description,
				Default: literal(o.Default), Minimum: literal(o.Minimum), Required: o.Required,
			}
			for _, v := range o.Enum {
				spec.Enum = append(spec.Enum, v)
			}
			step.Options = append(step.Options, spec)
		}
		for _, ex := range s.Examples {
			step.Examples = append(step.Examples, catalogExample(ex))
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}
