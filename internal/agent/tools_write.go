package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
)

func uiTools() []*tool {
	return []*tool{
		{
			name: "filter_tiles", tier: TierUI,
			description: "Filter the tiles on the user's page, as the search box does, for example to show what is failing. " +
				"Leave both fields out to clear the filter. It changes only what this user sees.",
			input: object(nil, map[string]*schema{
				"query":  str("Free text over name and id.", 200),
				"states": statesSchema(),
			}),
			run: filterTiles,
		},
		{
			name: "open", tier: TierUI,
			description: "Open an integration, one of its flows or one of its steps on the user's page, to show what you " +
				"talk about. It changes only what this user sees.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"flow":        str("A flow of the integration.", 200),
				"step":        str("A step of the flow; needs flow.", 200),
			}),
			run: openTool,
		},
	}
}

func filterTiles(_ context.Context, c *call) (any, error) {
	var in TileFilter
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	in.Query = strings.TrimSpace(in.Query)
	shown := 0
	for _, s := range c.deps.fleet.List() {
		if matches(s, in.Query, in.States) {
			shown++
		}
	}
	c.directive = &UIDirective{Action: ActionFilterTiles, Filter: &in}
	if in.Query == "" && len(in.States) == 0 {
		c.summary = "Cleared the tile filter"
	} else {
		c.summary = fmt.Sprintf("Filtered the tiles: %d shown", shown)
	}
	return map[string]any{"shown": shown, "done": "the user's page shows the filtered tiles"}, nil
}

func openTool(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Flow        string `json:"flow"`
		Step        string `json:"step"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if in.Step != "" && in.Flow == "" {
		return nil, &toolError{Message: "a step needs its flow"}
	}
	d, err := c.deps.fleet.Get(in.Integration)
	if err != nil {
		return nil, err
	}
	if in.Flow != "" {
		v, err := c.deps.design.Version(ctx, d.ID, d.Version)
		if err != nil {
			return nil, err
		}
		if !hasTarget(v.Graph, in.Flow, in.Step) {
			return nil, &toolError{Message: fmt.Sprintf("the deployed version of %s has no such flow or step", d.ID)}
		}
	}
	c.directive = &UIDirective{Action: ActionOpen, Integration: d.ID, Flow: in.Flow, Step: in.Step}
	target := d.ID
	for _, part := range []string{in.Flow, in.Step} {
		if part != "" {
			target += "/" + part
		}
	}
	c.summary = "Opened " + target
	return map[string]any{"done": "the user's page shows " + target}, nil
}

func hasTarget(g *dil.Graph, flow, step string) bool {
	if g == nil {
		return false
	}
	for _, f := range g.Flows {
		if f.ID != flow {
			continue
		}
		if step == "" {
			return true
		}
		for _, s := range f.Steps {
			if s.ID == step {
				return true
			}
		}
	}
	return false
}

func draftTools() []*tool {
	base := integer("The version a new draft starts from; the latest when left out. Ignored when a draft exists.", 1, 1_000_000_000)
	return []*tool{
		{
			name: "create_integration", tier: TierDraft,
			description: "Create an integration with version 1 from a DIL document. It is created stopped: nothing runs " +
				"until a human approves a proposal to start it. Validate the document first.",
			input: object([]string{"name", "source"}, map[string]*schema{
				"id":     idSchema(),
				"name":   str("A name for people, at most 100 characters.", 100),
				"source": sourceSchema(),
			}),
			run: createIntegration,
		},
		{
			name: "write_draft", tier: TierDraft,
			description: "Replace the source of the draft of an integration with a whole DIL document, making the draft when " +
				"there is none. The draft is validated and kept even when it does not pass. Nothing that runs changes.",
			input: object([]string{"integration", "source"}, map[string]*schema{
				"integration": idSchema(),
				"source":      sourceSchema(),
				"baseVersion": base,
			}),
			run: writeDraft,
		},
		{
			name: "edit_draft", tier: TierDraft,
			description: "Set or remove options of steps in the draft of an integration, making the draft from a version " +
				"when there is none. Use it for small changes; write_draft for anything else. Nothing that runs changes.",
			input: object([]string{"integration", "edits"}, map[string]*schema{
				"integration": idSchema(),
				"baseVersion": base,
				"edits": array("The edits, applied all or none.", design.MaxEdits, object([]string{"op", "flow", "step", "option"}, map[string]*schema{
					"op":     enum("setOption or removeOption.", dil.OpSetOption, dil.OpRemoveOption),
					"flow":   str("The flow of the step.", 200),
					"step":   str("The step.", 200),
					"option": str("The option.", 200),
					"value":  &schema{Type: []string{"string", "number", "boolean"}, Description: "The value, for setOption.", MaxLength: 64 << 10},
				})),
			}),
			run: editDraft,
		},
		{
			name: "save_draft", tier: TierDraft,
			description: "Save the draft of an integration as its next version, when it passes validation and differs from " +
				"its base. The version is not deployed: propose_deploy proposes that.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"message":     str("What the version changes, at most 500 characters.", 500),
			}),
			run: saveDraft,
		},
		{
			name: "discard_draft", tier: TierDraft,
			description: "Discard the draft of an integration.",
			input:       object([]string{"integration"}, map[string]*schema{"integration": idSchema()}),
			run:         discardDraft,
		},
		{
			name: "set_note", tier: TierDraft,
			description: "Write the note of an integration, a flow or a step, as Markdown, marked as written by the " +
				"assistant. It replaces a note of an agent there, never one written by a person, which stays. Use it to leave " +
				"findings for people.",
			input: object([]string{"integration", "markdown"}, map[string]*schema{
				"integration": idSchema(),
				"flow":        str("The flow; leave out for a note on the integration.", 200),
				"step":        str("The step; needs flow.", 200),
				"markdown":    str("The note, at most 4096 characters.", maxNoteBytes),
			}),
			run: setNote,
		},
	}
}

// draftView is what a draft tool answers: never the source, which the
// caller wrote or can read with get_source.
type draftView struct {
	Integration string         `json:"integration"`
	BaseVersion int            `json:"baseVersion"`
	Validation  validationView `json:"validation"`
	Parses      bool           `json:"parses"`
	Changes     *changesView   `json:"changes,omitempty"`
}

func draftOf(id string, d design.Draft) draftView {
	return draftView{Integration: id, BaseVersion: d.BaseVersion, Validation: validationOf(d.Validation), Parses: d.Graph != nil, Changes: changesOf(d.Changes)}
}

func draftSummary(verb, id string, d design.Draft) string {
	if d.Validation.Valid {
		return fmt.Sprintf("%s the draft of %s: valid", verb, id)
	}
	errs := 0
	for _, diag := range d.Validation.Diagnostics {
		if diag.Severity == "error" {
			errs++
		}
	}
	return fmt.Sprintf("%s the draft of %s: not valid, %d errors", verb, id, errs)
}

func createIntegration(ctx context.Context, c *call) (any, error) {
	var in struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Source string `json:"source"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, &toolError{Message: "name must not be blank"}
	}
	id := in.ID
	if id == "" {
		if id = idOf(in.Name); id == "" {
			return nil, &toolError{Message: "no id can be made of the name; give an id"}
		}
	}
	d, err := c.deps.design.Create(ctx, design.NewIntegration{ID: id, Name: in.Name, Source: in.Source, Author: design.AuthorAI})
	if err != nil {
		return nil, err
	}
	c.summary = fmt.Sprintf("Created %s (stopped, v1)", d.ID)
	return map[string]any{"integration": d.ID, "version": d.Version, "state": d.State, "desiredState": d.Desired,
		"note": "created stopped; propose_play proposes to start it"}, nil
}

// idOf makes an integration id of a name, as the REST API does.
func idOf(name string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(name) {
		letter, digit := r >= 'a' && r <= 'z', r >= '0' && r <= '9'
		switch {
		case letter, digit && b.Len() > 0:
			if hyphen {
				b.WriteByte('-')
				hyphen = false
			}
			b.WriteRune(r)
		case digit:
		default:
			hyphen = b.Len() > 0
		}
	}
	id := b.String()
	if len(id) > 40 {
		id = id[:40]
	}
	return strings.TrimRight(id, "-")
}

func writeDraft(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Source      string `json:"source"`
		BaseVersion *int   `json:"baseVersion"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	d, err := c.deps.design.PutDraft(ctx, in.Integration, in.Source, in.BaseVersion)
	if err != nil {
		return nil, err
	}
	c.summary = draftSummary("Wrote", in.Integration, d)
	return draftOf(in.Integration, d), nil
}

func editDraft(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		BaseVersion *int   `json:"baseVersion"`
		Edits       []struct {
			Op     string          `json:"op"`
			Flow   string          `json:"flow"`
			Step   string          `json:"step"`
			Option string          `json:"option"`
			Value  json.RawMessage `json:"value"`
		} `json:"edits"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if len(in.Edits) == 0 {
		return nil, &toolError{Message: "edits must hold at least one edit"}
	}
	edits := make([]dil.Edit, 0, len(in.Edits))
	for i, e := range in.Edits {
		edit := dil.Edit{Op: e.Op, Flow: e.Flow, Step: e.Step, Option: e.Option}
		if e.Op == dil.OpSetOption {
			value, err := literal(e.Value)
			if err != nil {
				return nil, &toolError{Message: fmt.Sprintf("edit %d: %v", i+1, err)}
			}
			edit.Value = value
		}
		edits = append(edits, edit)
	}
	d, err := c.deps.design.EditDraft(ctx, in.Integration, in.BaseVersion, edits)
	if err != nil {
		return nil, err
	}
	c.summary = draftSummary(fmt.Sprintf("Made %d edits in", len(edits)), in.Integration, d)
	return draftOf(in.Integration, d), nil
}

// literal turns a value of an edit into its DIL literal, as the REST API
// does.
func literal(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("value is required for setOption")
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("value is not JSON")
	}
	switch x := v.(type) {
	case string:
		return dil.StringLiteral(x), nil
	case bool:
		return json.RawMessage(strconv.FormatBool(x)), nil
	case json.Number:
		return json.RawMessage(x.String()), nil
	default:
		return nil, fmt.Errorf("value must be a string, a number or a boolean")
	}
}

func saveDraft(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Message     string `json:"message"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	v, err := c.deps.design.SaveDraftBy(ctx, in.Integration, in.Message, design.AuthorAI)
	if err != nil {
		return nil, err
	}
	c.summary = fmt.Sprintf("Saved the draft of %s as v%d", in.Integration, v.Number)
	return map[string]any{"integration": in.Integration, "version": v.Number, "flowCount": v.FlowCount, "deployed": v.Deployed,
		"note": "saved, not deployed; propose_deploy proposes to deploy it"}, nil
}

func discardDraft(ctx context.Context, c *call) (any, error) {
	var in integrationIn
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if err := c.deps.design.DiscardDraft(ctx, in.Integration); err != nil {
		return nil, err
	}
	c.summary = "Discarded the draft of " + in.Integration
	return map[string]any{"done": "the draft of " + in.Integration + " is gone, if it had one"}, nil
}

func setNote(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Flow        string `json:"flow"`
		Step        string `json:"step"`
		Markdown    string `json:"markdown"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if in.Step != "" && in.Flow == "" {
		return nil, &toolError{Message: "a step needs its flow"}
	}
	if len(in.Markdown) > maxNoteBytes {
		return nil, &toolError{Message: "markdown is longer than 4096 bytes"}
	}
	// The sentinel writes over its own notes only; anyone else's agent over
	// any note but a person's.
	onlyBy := ""
	if auth.Actor(ctx).ID == auth.Sentinel.ID {
		onlyBy = auth.Sentinel.ID
	}
	if _, err := c.deps.design.PutAgentNote(ctx, in.Integration, in.Flow, in.Step, in.Markdown, onlyBy); err != nil {
		return nil, err
	}
	target := in.Integration
	for _, part := range []string{in.Flow, in.Step} {
		if part != "" {
			target += "/" + part
		}
	}
	c.summary = "Wrote the note of " + target
	return map[string]any{"done": "the note of " + target + " is written, marked as the assistant's"}, nil
}

func mutateTools() []*tool {
	rationale := str("Why, in a few sentences for the human who decides, at most 2000 characters.", changes.MaxRationaleRunes)
	return []*tool{
		{
			name: "propose_deploy", tier: TierMutate,
			description: "Propose to deploy a saved version of an integration. This executes nothing: it creates a change " +
				"request with a review (diff, validation, tests, capabilities) that a human approves or rejects. " +
				"Validate and test the version before you propose it.",
			input: object([]string{"integration", "version", "rationale"}, map[string]*schema{
				"integration": idSchema(),
				"version":     integer("The version to deploy.", 1, 1_000_000_000),
				"rationale":   rationale,
			}),
			run: propose(changes.KindDeploy),
		},
		{
			name: "propose_play", tier: TierMutate,
			description: "Propose to start an integration. This executes nothing: it creates a change request that a human " +
				"approves or rejects.",
			input: object([]string{"integration", "rationale"}, map[string]*schema{"integration": idSchema(), "rationale": rationale}),
			run:   propose(changes.KindPlay),
		},
		{
			name: "propose_stop", tier: TierMutate,
			description: "Propose to stop an integration. This executes nothing: it creates a change request that a human " +
				"approves or rejects.",
			input: object([]string{"integration", "rationale"}, map[string]*schema{"integration": idSchema(), "rationale": rationale}),
			run:   propose(changes.KindStop),
		},
		{
			name: "propose_scale", tier: TierMutate,
			description: "Propose how many instances of an integration should run. This executes nothing: it creates a change " +
				"request that a human approves or rejects. The number must be within the integration's scaling bounds, and " +
				"a singleton (a flow whose source fires or polls by itself, such as a timer) runs one instance only; " +
				"get_rollout shows both. While the integration is stopped, the number is used when it is started.",
			input: object([]string{"integration", "replicas", "rationale"}, map[string]*schema{
				"integration": idSchema(),
				"replicas":    integer("How many instances should run.", 1, 100),
				"rationale":   rationale,
			}),
			run: propose(changes.KindScale),
		},
	}
}

func propose(kind string) func(ctx context.Context, c *call) (any, error) {
	return func(ctx context.Context, c *call) (any, error) {
		var in struct {
			Integration string `json:"integration"`
			Version     int    `json:"version"`
			Replicas    int    `json:"replicas"`
			Rationale   string `json:"rationale"`
		}
		if err := c.decode(&in); err != nil {
			return nil, err
		}
		ch, err := c.deps.changes.Propose(ctx, changes.Proposal{
			Kind: kind, Integration: in.Integration, Version: in.Version, Replicas: in.Replicas, Rationale: strings.TrimSpace(in.Rationale),
			SessionID: c.session, ToolUseID: c.toolUse, RequestedBy: c.requester,
		})
		if err != nil {
			return nil, err
		}
		c.change = &ch
		c.summary = "Proposed: " + ch.Title
		return proposed(ch), nil
	}
}

// proposed is what a mutate tool answers for the change request it made.
func proposed(ch changes.Change) map[string]any {
	return map[string]any{
		"changeId": ch.ID, "status": ch.Status, "title": ch.Title,
		"note": "Nothing was executed. A human must approve or reject this change request in the Factory; " +
			"you will be told of the decision. Do not claim it is done.",
	}
}
