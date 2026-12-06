package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/trace"
)

// Traces is what the trace tools need of the trace router: transitions
// only, never a payload.
type Traces interface {
	List(ctx context.Context, integration string, f trace.Filter) (trace.List, error)
	Get(ctx context.Context, integration, traceID string, related bool) (trace.Trace, error)
}

// The bounds of what the trace tools answer.
const (
	maxTracesListed  = 50
	maxTraceShown    = 150
	defaultTracesAsk = 20
)

func boolean(desc string) *schema { return &schema{Type: []string{"boolean"}, Description: desc} }

var traceStatuses = []string{"completed", "handled", "failed", "rolled_back", "rollback_failed"}

func traceIDSchema() *schema {
	return str("A trace's id, as history_search gives it.", trace.MaxIDLength).matching(`^[A-Za-z0-9._~-]+$`)
}

func stateSchema(desc string) *schema {
	return str(desc, 64).matching(`^[A-Za-z0-9._:-]{1,64}$`)
}

// traceTools are the read tools of trace mode: the executions of an
// integration and their transitions, from the runtimes' message history.
func traceTools() []*tool {
	return []*tool{
		{
			name: "history_search", tier: TierRead,
			description: "Search the message history the runtimes of an integration record: the executions of messages that ended, " +
				"newest first, with how they ended, the step that failed and its error. Transitions only: never a header value " +
				"or a body. Call this to find the messages that failed, or one message by its id.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"flow":        str("Only executions that started in this flow.", 200),
				"step":        str("Only executions with a transition at this step.", 200),
				"status":      enum("Only executions that ended so.", traceStatuses...),
				"message":     str("A Message-Id: every execution of that message.", 200),
				"since":       str("Only executions that ended at or after this time, RFC 3339.", 40),
				"limit":       integer("How many at most; 20 when left out.", 1, maxTracesListed),
			}),
			run: historySearch,
		},
		{
			name: "trace_get", tier: TierRead,
			description: "Read one execution of a message: every transition it made, in the order its instance logged them, with " +
				"step, status, time, duration and error, and the state ids a replay is made from. With related, every execution " +
				"of the same message on that instance (its replays, and the flows it reached). Never a header value or a body.",
			input: object([]string{"integration", "traceId"}, map[string]*schema{
				"integration": idSchema(),
				"traceId":     traceIDSchema(),
				"related":     boolean("Every execution of the same message, not only this one."),
			}),
			run: traceGet,
		},
	}
}

// replayTool is the mutate tool of trace mode.
func replayTool() *tool {
	return &tool{
		name: "replay", tier: TierMutate,
		description: "Propose to replay a message from a state of its trace, on the instance that holds it: the message is put " +
			"together as it was at that state and continues its flow after the step that made the state, or at the step from " +
			"(with the message as it was at the state, not before that step). To run a step again on its input, give the step's " +
			"parent state as state and the step as from. It may set or remove headers first, never replace the body. A message " +
			"whose last execution, or whose replay, completed is not replayed again: the dry run says so and nothing is proposed. " +
			"This executes nothing: it creates a change request with the dry run of the replay, which a human approves or rejects. " +
			"Setting or removing headers needs an owner of the conversation with access to payloads. " +
			"Read the trace with trace_get first and pick the state.",
		input: object([]string{"integration", "traceId", "state", "rationale"}, map[string]*schema{
			"integration": idSchema(),
			"traceId":     traceIDSchema(),
			"state":       stateSchema("The state id the message is put together from, as trace_get gives it."),
			"from":        str("The step it enters at, with the message as it was at state.", 200),
			"after":       boolean("With from: continue after that step instead."),
			"set": array("Headers to set before it continues; not Message-Id.", trace.MaxCorrections, object([]string{"name", "value"}, map[string]*schema{
				"name":  str("The header name.", 200),
				"value": &schema{Type: []string{"string"}, Description: "The header value.", MaxLength: 4096},
			})),
			"unset":     array("Headers to remove before it continues.", trace.MaxCorrections, str("A header name.", 200)),
			"rationale": str("Why, in a few sentences for the human who decides, at most 2000 characters.", changes.MaxRationaleRunes),
		}),
		run: proposeReplay,
	}
}

// traceSummaryRow is an execution as the model reads it: names marked
// when they are not plain names, error texts always marked.
type traceSummaryRow struct {
	ID         string     `json:"traceId"`
	Instance   any        `json:"instance"`
	MessageID  any        `json:"messageId"`
	Flow       any        `json:"flow"`
	Status     string     `json:"status"`
	StartedAt  string     `json:"startedAt,omitempty"`
	EndedAt    string     `json:"endedAt"`
	DurationMs *float64   `json:"durationMs,omitempty"`
	FailedAt   any        `json:"failedAt,omitempty"`
	Error      *untrusted `json:"error,omitempty"`
	Replayed   bool       `json:"replayed,omitempty"`
}

func historySearch(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Flow        string `json:"flow"`
		Step        string `json:"step"`
		Status      string `json:"status"`
		Message     string `json:"message"`
		Since       string `json:"since"`
		Limit       int    `json:"limit"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if c.deps.traces == nil {
		return nil, &toolError{Message: "the Factory runs without trace mode"}
	}
	f := trace.Filter{Flow: in.Flow, Step: in.Step, Status: in.Status, Message: in.Message, Limit: in.Limit}
	if f.Limit == 0 {
		f.Limit = defaultTracesAsk
	}
	if in.Since != "" {
		t, err := time.Parse(time.RFC3339, in.Since)
		if err != nil {
			return nil, &toolError{Message: "since must be an RFC 3339 time, such as 2026-12-06T10:00:00Z"}
		}
		f.Since = t
	}
	list, err := c.deps.traces.List(ctx, in.Integration, f)
	if err != nil {
		return nil, err
	}
	type instanceRow struct {
		Instance any    `json:"instance"`
		Answered bool   `json:"answered"`
		Reason   string `json:"reason,omitempty"`
	}
	out := struct {
		Traces    []traceSummaryRow `json:"traces"`
		Instances []instanceRow     `json:"instances"`
		Complete  bool              `json:"complete"`
		Note      string            `json:"note,omitempty"`
	}{Traces: []traceSummaryRow{}, Instances: []instanceRow{}, Complete: list.Complete}
	for _, s := range list.Traces {
		row := traceSummaryRow{
			ID: s.ID, Instance: ident(s.Instance), MessageID: ident(s.MessageID), Flow: ident(s.Flow), Status: s.Status,
			EndedAt: stamp(s.EndedAt), DurationMs: s.DurationMs, Error: data(s.Error, maxTextBytes), Replayed: s.Replayed,
		}
		if s.StartedAt != nil {
			row.StartedAt = stamp(*s.StartedAt)
		}
		if s.FailedAt != "" {
			row.FailedAt = ident(s.FailedAt)
		}
		out.Traces = append(out.Traces, row)
	}
	for _, i := range list.Instances {
		out.Instances = append(out.Instances, instanceRow{Instance: ident(i.Instance), Answered: i.Answered, Reason: i.Reason})
	}
	switch {
	case len(list.Instances) == 0:
		out.Note = "no runtime of this integration runs now: the history is kept by each runtime and gone with it"
	case !list.Complete:
		out.Note = "some instances did not answer; the list holds what the others recorded"
	}
	c.summary = fmt.Sprintf("Searched the history of %s: %d executions", in.Integration, len(out.Traces))
	return out, nil
}

func traceGet(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		TraceID     string `json:"traceId"`
		Related     bool   `json:"related"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if c.deps.traces == nil {
		return nil, &toolError{Message: "the Factory runs without trace mode"}
	}
	t, err := c.deps.traces.Get(ctx, in.Integration, in.TraceID, in.Related)
	if err != nil {
		return nil, err
	}
	type transitionRow struct {
		State      any        `json:"state"`
		Parent     any        `json:"parent,omitempty"`
		Exec       any        `json:"exec,omitempty"`
		Flow       any        `json:"flow"`
		Step       any        `json:"step,omitempty"`
		Kind       any        `json:"kind,omitempty"`
		Scheme     any        `json:"scheme,omitempty"`
		Status     any        `json:"status"`
		Time       string     `json:"time"`
		DurationMs *float64   `json:"durationMs,omitempty"`
		Error      *untrusted `json:"error,omitempty"`
		Link       *int       `json:"link,omitempty"`
		Detached   bool       `json:"detached,omitempty"`
		Joins      []any      `json:"joins,omitempty"`
	}
	out := struct {
		ID            string          `json:"traceId"`
		Instance      any             `json:"instance"`
		MessageID     any             `json:"messageId"`
		Status        string          `json:"status,omitempty"`
		Transitions   []transitionRow `json:"transitions"`
		Truncated     bool            `json:"truncated"`
		ExpiredBefore bool            `json:"expiredBefore,omitempty"`
		Note          string          `json:"note,omitempty"`
	}{ID: t.ID, Instance: ident(t.Instance), MessageID: ident(t.MessageID), Status: t.Status, Transitions: []transitionRow{},
		Truncated: t.Truncated, ExpiredBefore: t.ExpiredBefore}
	for _, tr := range t.Transitions {
		if len(out.Transitions) == maxTraceShown {
			out.Truncated = true
			out.Note = fmt.Sprintf("only the first %d transitions are shown", maxTraceShown)
			break
		}
		row := transitionRow{
			State: ident(tr.State), Flow: ident(tr.Flow), Status: ident(tr.Status), Time: stamp(tr.Time), DurationMs: tr.DurationMs,
			Error: data(tr.Error, maxTextBytes), Link: tr.Link, Detached: tr.Detached,
		}
		for name, v := range map[string]string{"parent": tr.Parent, "exec": tr.Exec, "step": tr.Step, "kind": tr.Kind, "scheme": tr.Scheme} {
			if v == "" {
				continue
			}
			switch name {
			case "parent":
				row.Parent = ident(v)
			case "exec":
				row.Exec = ident(v)
			case "step":
				row.Step = ident(v)
			case "kind":
				row.Kind = ident(v)
			case "scheme":
				row.Scheme = ident(v)
			}
		}
		if len(tr.Joins) > 0 {
			row.Joins = idents(tr.Joins)
		}
		out.Transitions = append(out.Transitions, row)
	}
	c.summary = fmt.Sprintf("Read a trace of %s: %d transitions", in.Integration, len(out.Transitions))
	return out, nil
}

func proposeReplay(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		TraceID     string `json:"traceId"`
		State       string `json:"state"`
		From        string `json:"from"`
		After       bool   `json:"after"`
		Set         []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"set"`
		Unset     []string `json:"unset"`
		Rationale string   `json:"rationale"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if len(in.Set) > 0 || len(in.Unset) > 0 {
		// Corrections are made by someone who read the message.
		switch {
		case c.requester.Kind == changes.ByMCP:
			return nil, &toolError{Message: "not proposed: a replay through the MCP endpoint may not set or remove headers, as a token " +
				"has no access to payloads; propose it without them"}
		case !c.payloads:
			return nil, &toolError{Message: "not proposed: the owner of this conversation has no access to payloads, so a replay " +
				"proposed here may not set or remove headers; propose it without them, or ask someone with access"}
		}
	}
	r := &changes.ReplayChange{TraceID: in.TraceID, State: in.State, From: in.From, After: in.After, Unset: in.Unset}
	if len(in.Set) > 0 {
		r.Set = make(map[string]string, len(in.Set))
		for _, h := range in.Set {
			r.Set[h.Name] = h.Value
		}
	}
	ch, err := c.deps.changes.Propose(ctx, changes.Proposal{
		Kind: changes.KindReplay, Integration: in.Integration, Replay: r, Rationale: strings.TrimSpace(in.Rationale),
		SessionID: c.session, ToolUseID: c.toolUse, RequestedBy: c.requester,
	})
	if err != nil {
		return nil, err
	}
	c.change = &ch
	c.summary = "Proposed: " + ch.Title
	return proposed(ch), nil
}
