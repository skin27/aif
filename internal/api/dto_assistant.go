package api

import (
	"cmp"

	"github.com/skin27/aif/internal/agent"
	changereq "github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/trace"
)

// The schemas of slice 3 of api/openapi.yaml, field for field, and how the
// Factory's values become them.

type assistantStatus struct {
	Available bool   `json:"available"`
	Model     string `json:"model,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type chatSession struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	CreatedAt   utc      `json:"createdAt"`
	UpdatedAt   utc      `json:"updatedAt"`
	Running     bool     `json:"running"`
	TokensUsed  int64    `json:"tokensUsed"`
	TokenBudget int64    `json:"tokenBudget"`
	Kind        string   `json:"kind"`
	Owner       *userRef `json:"owner,omitempty"`   // none for a sentinel run
	Deleted     bool     `json:"deleted,omitempty"` // only in chat.updated
}

type chatSessionList struct {
	Sessions []chatSession `json:"sessions"`
}

type toolCall struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Tier       string   `json:"tier"`
	Summary    string   `json:"summary"`
	OK         *bool    `json:"ok,omitempty"` // left out of tool.start
	Error      string   `json:"error,omitempty"`
	DurationMs *float64 `json:"durationMs,omitempty"`
	ChangeID   string   `json:"changeId,omitempty"`
}

type tileFilter struct {
	Query  string   `json:"query,omitempty"`
	States []string `json:"states,omitempty"`
}

type chatContext struct {
	Route       *string     `json:"route,omitempty"`
	Integration *string     `json:"integration,omitempty"`
	Flow        *string     `json:"flow,omitempty"`
	Step        *string     `json:"step,omitempty"`
	Filter      *tileFilter `json:"filter,omitempty"`
}

type chatMessage struct {
	ID         string       `json:"id"`
	Role       string       `json:"role"`
	CreatedAt  utc          `json:"createdAt"`
	Text       string       `json:"text"`
	Context    *chatContext `json:"context,omitempty"`
	ToolCalls  []toolCall   `json:"toolCalls,omitempty"`
	StopReason string       `json:"stopReason,omitempty"`
	Error      string       `json:"error,omitempty"`
	// Share is, for a message of role share, what was shared.
	Share *agent.PayloadShare `json:"share,omitempty"`
}

type chatSessionDetail struct {
	chatSession
	Messages []chatMessage `json:"messages"`
}

type uiDirective struct {
	Action      string      `json:"action"`
	Filter      *tileFilter `json:"filter,omitempty"`
	Integration string      `json:"integration,omitempty"`
	Flow        string      `json:"flow,omitempty"`
	Step        string      `json:"step,omitempty"`
}

type usage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
}

type chatEvent struct {
	At         utc            `json:"at"`
	MessageID  string         `json:"messageId,omitempty"`
	Text       string         `json:"text,omitempty"`
	Tool       *toolCall      `json:"tool,omitempty"`
	Directive  *uiDirective   `json:"directive,omitempty"`
	Change     *changeRequest `json:"change,omitempty"`
	StopReason string         `json:"stopReason,omitempty"`
	Error      string         `json:"error,omitempty"`
	Usage      *usage         `json:"usage,omitempty"`
}

type capability struct {
	Flow   string `json:"flow,omitempty"`
	Step   string `json:"step,omitempty"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

type testResult struct {
	Name     string   `json:"name"`
	Flow     string   `json:"flow,omitempty"`
	Passed   bool     `json:"passed"`
	Failures []string `json:"failures,omitempty"`
}

type testReport struct {
	Total   int          `json:"total"`
	Passed  int          `json:"passed"`
	Failed  int          `json:"failed"`
	Results []testResult `json:"results"`
}

type changeReview struct {
	State             string       `json:"state"`
	FromVersion       int          `json:"fromVersion,omitempty"`
	ToVersion         int          `json:"toVersion,omitempty"`
	Diff              *diff        `json:"diff,omitempty"`
	Validation        *validation  `json:"validation,omitempty"`
	Tests             *testReport  `json:"tests,omitempty"`
	Capabilities      []capability `json:"capabilities"`
	CapabilitiesAdded []capability `json:"capabilitiesAdded"`
	FromReplicas      int          `json:"fromReplicas,omitempty"`
	ToReplicas        int          `json:"toReplicas,omitempty"`
	Scaling           *scaling     `json:"scaling,omitempty"`
	// DryRun is, for a replay, the dry run made when it was proposed.
	DryRun *trace.ReplayItem `json:"dryRun,omitempty"`
}

// maskedValue is what a reader without access to payloads reads of a value
// that may come from a payload.
const maskedValue = "***"

// replayChange is the ReplayChange of api/openapi.yaml.
type replayChange struct {
	TraceID string            `json:"traceId"`
	State   string            `json:"state"`
	From    string            `json:"from,omitempty"`
	After   bool              `json:"after,omitempty"`
	Set     map[string]string `json:"set,omitempty"`
	Unset   []string          `json:"unset,omitempty"`
}

type changeRequest struct {
	ID          string          `json:"id"`
	Integration string          `json:"integration"`
	Kind        string          `json:"kind"`
	Version     int             `json:"version,omitempty"`
	Replicas    int             `json:"replicas,omitempty"`
	Replay      *replayChange   `json:"replay,omitempty"`
	Status      string          `json:"status"`
	Title       string          `json:"title"`
	Rationale   string          `json:"rationale,omitempty"`
	PayloadHash string          `json:"payloadHash"`
	Review      changeReview    `json:"review"`
	SessionID   string          `json:"sessionId,omitempty"`
	RequestedBy changeRequester `json:"requestedBy"`
	CreatedAt   utc             `json:"createdAt"`
	DecidedAt   utc             `json:"decidedAt,omitzero"`
	DecidedBy   *userRef        `json:"decidedBy,omitempty"`
	Outcome     string          `json:"outcome,omitempty"`
}

type changeRequestList struct {
	Changes []changeRequest `json:"changes"`
}

func statusView(st agent.Status) assistantStatus {
	out := assistantStatus{Available: st.Available, Model: st.Model}
	if !st.Available {
		out.Reason = st.Reason
	}
	return out
}

func sessionView(s agent.Session) chatSession {
	out := chatSession{
		ID: s.ID, Title: s.Title, CreatedAt: utc(s.CreatedAt), UpdatedAt: utc(s.UpdatedAt),
		Running: s.Running, TokensUsed: s.TokensUsed, TokenBudget: s.TokenBudget, Kind: cmp.Or(s.Kind, store.SessionUser),
	}
	if out.Kind != store.SessionSentinel {
		owner := userRefOf(s.Owner.ID, s.Owner.Name)
		out.Owner = &owner
	}
	return out
}

func toolCallView(tc agent.ToolCall) toolCall {
	out := toolCall{ID: tc.ID, Name: tc.Name, Tier: string(tc.Tier), Summary: tc.Summary}
	if tc.Done {
		ok, duration := tc.OK, tc.DurationMs
		out.OK, out.DurationMs, out.Error, out.ChangeID = &ok, &duration, tc.Error, tc.ChangeID
	}
	return out
}

func filterView(f *agent.TileFilter) *tileFilter {
	if f == nil {
		return nil
	}
	return &tileFilter{Query: f.Query, States: f.States}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func contextView(c *agent.Context) *chatContext {
	if c == nil {
		return nil
	}
	return &chatContext{
		Route: optional(c.Route), Integration: optional(c.Integration), Flow: optional(c.Flow), Step: optional(c.Step),
		Filter: filterView(c.Filter),
	}
}

// messageView renders a message for a reader; a share holds its message
// only for a reader with access to payloads.
func messageView(m agent.ChatMessage, payloads bool) chatMessage {
	share := m.Share
	if !payloads {
		share = share.WithoutPayload()
	}
	out := chatMessage{ID: m.ID, Role: m.Role, CreatedAt: utc(m.CreatedAt), Text: m.Text, Context: contextView(m.Context), StopReason: m.StopReason, Error: m.Error, Share: share}
	for _, tc := range m.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, toolCallView(tc))
	}
	return out
}

func directiveView(d *agent.UIDirective) *uiDirective {
	out := &uiDirective{Action: d.Action, Integration: d.Integration, Flow: d.Flow, Step: d.Step}
	if d.Action == agent.ActionFilterTiles {
		out.Filter = &tileFilter{}
		if d.Filter != nil {
			out.Filter = filterView(d.Filter)
		}
	}
	return out
}

func eventView(e agent.Event, payloads bool) chatEvent {
	out := chatEvent{At: utc(e.At), MessageID: e.MessageID, Text: e.Text, StopReason: e.StopReason, Error: e.Error}
	if e.Tool != nil {
		tc := toolCallView(*e.Tool)
		out.Tool = &tc
	}
	if e.Directive != nil {
		out.Directive = directiveView(e.Directive)
	}
	if e.Change != nil {
		c := changeView(*e.Change, payloads)
		out.Change = &c
	}
	if e.Usage != nil {
		out.Usage = &usage{InputTokens: e.Usage.Input, OutputTokens: e.Usage.Output}
	}
	return out
}

func capabilityViews(list []design.Capability) []capability {
	out := make([]capability, 0, len(list))
	for _, c := range list {
		out = append(out, capability{Flow: c.Flow, Step: c.Step, Kind: c.Kind, Target: c.Target})
	}
	return out
}

// changeView renders a change request; the list and the change.updated
// event leave its diff out.
func changeView(c changereq.Change, payloads bool) changeRequest {
	return changeViewOf(c, true, payloads)
}

// changeViewOf renders a change request for a reader: with the diff or not,
// and, for a reader without access to payloads, the values a replay sets
// read *** (they may come from a payload; the names are shown).
func changeViewOf(c changereq.Change, withDiff, payloads bool) changeRequest {
	r := c.Review
	review := changeReview{
		State: string(r.State), FromVersion: r.FromVersion, ToVersion: r.ToVersion,
		Capabilities: capabilityViews(r.Capabilities), CapabilitiesAdded: capabilityViews(r.CapabilitiesAdded),
		FromReplicas: r.FromReplicas, ToReplicas: r.ToReplicas,
	}
	if r.Scaling != nil {
		s := scalingView(*r.Scaling)
		review.Scaling = &s
	}
	if r.DryRun != nil {
		d := *r.DryRun
		review.DryRun = &d
	}
	var replay *replayChange
	if c.Replay != nil {
		replay = &replayChange{TraceID: c.Replay.TraceID, State: c.Replay.State, From: c.Replay.From, After: c.Replay.After,
			Set: c.Replay.Set, Unset: c.Replay.Unset}
		if !payloads && len(c.Replay.Set) > 0 {
			replay.Set = make(map[string]string, len(c.Replay.Set))
			for k := range c.Replay.Set {
				replay.Set[k] = maskedValue
			}
		}
	}
	if r.Diff != nil && withDiff {
		d := diffView(*r.Diff)
		review.Diff = &d
	}
	if r.Validation != nil {
		v := validationView(*r.Validation)
		review.Validation = &v
	}
	if r.Tests != nil {
		t := testReport{Total: r.Tests.Total, Passed: r.Tests.Passed, Failed: r.Tests.Failed, Results: make([]testResult, 0, len(r.Tests.Results))}
		for _, res := range r.Tests.Results {
			t.Results = append(t.Results, testResult{Name: res.Name, Flow: res.Flow, Passed: res.Passed, Failures: res.Failures})
		}
		review.Tests = &t
	}
	return changeRequest{
		ID: c.ID, Integration: c.Integration, Kind: c.Kind, Version: c.Version, Replicas: c.Replicas, Replay: replay, Status: c.Status, Title: c.Title,
		Rationale: c.Rationale, PayloadHash: c.PayloadHash, Review: review, SessionID: c.SessionID,
		RequestedBy: requesterView(c.RequestedBy), CreatedAt: utc(c.CreatedAt), DecidedAt: utc(c.DecidedAt),
		DecidedBy: decidedByView(c), Outcome: c.Outcome,
	}
}
