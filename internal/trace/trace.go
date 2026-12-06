// Package trace is the Factory's trace router: it asks the runtimes of an
// integration for their message history and routes the questions of Trace
// mode to them. The runtimes are the store of provenance: the Factory keeps
// no transition and no payload. A list of traces fans out to every instance
// and merges by time; a trace, a state and a replay go to the instance that
// holds it, named by its opaque traceId. The live stream follows each
// instance's history while a client watches. Every payload read, share, dry
// run and replay is audited, never with a value.
package trace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// The codes of the errors of trace mode, as api/openapi.yaml names them.
const (
	CodeExpired             = "expired"
	CodeInstanceGone        = "instance-gone"
	CodeInstanceUnavailable = "instance-unavailable"
	CodeTimeout             = "trace-timeout"
	CodeNoDryRun            = "no-dry-run"
	CodeIncomplete          = "incomplete"
	CodeNotHermetic         = "not-hermetic"
)

// Error is what trace mode refuses, with the status and code of the
// Problem it answers. Field names the request's field it is about, if any;
// Capabilities, for not-hermetic, what the flow needs.
type Error struct {
	Status       int
	Code         string
	Detail       string
	Field        string
	Capabilities []design.Capability
}

func (e *Error) Error() string { return e.Detail }

func notFound(detail string) *Error { return &Error{Status: http.StatusNotFound, Detail: detail} }

func invalid(field, detail string) *Error {
	return &Error{Status: http.StatusBadRequest, Field: field, Detail: detail}
}

func gone(instance string) *Error {
	return &Error{Status: http.StatusGone, Code: CodeInstanceGone, Detail: "the instance " + instance + " that held it is gone, and its history with it"}
}

func expired(detail string) *Error {
	return &Error{Status: http.StatusGone, Code: CodeExpired, Detail: detail}
}

func unavailable(detail string) *Error {
	return &Error{Status: http.StatusServiceUnavailable, Code: CodeInstanceUnavailable, Detail: detail}
}

func timeout() *Error {
	return &Error{Status: http.StatusServiceUnavailable, Code: CodeTimeout, Detail: "the instance did not answer in time; try again, or narrow the question"}
}

// Fleet is what the router needs of the fleet.
type Fleet interface {
	Get(id string) (fleet.Detail, error)
	Monitors(id string) ([]fleet.Monitor, error)
	TraceProfile(id string) (string, error)
}

// Design is what sandbox runs need of the Design mode.
type Design interface {
	Version(ctx context.Context, id string, number int) (design.Version, error)
	Draft(ctx context.Context, id string) (design.Draft, error)
	Check(ctx context.Context, source string) (design.Validation, []design.Capability, error)
	Trace(ctx context.Context, req design.TraceRequest) (design.Trace, error)
}

// Auditor keeps the audit log.
type Auditor interface {
	Audit(ctx context.Context, e store.AuditEntry) error
}

// Config holds what a Service is made of. Fleet and Tokens are required.
type Config struct {
	Fleet  Fleet
	Tokens orchestrator.TokenSource
	// Design serves sandbox runs; without it they answer 503.
	Design Design
	// Audit keeps the audit log; without it the audit is the log alone.
	Audit Auditor
	// Transport reaches the monitor listeners (the API server's, for a
	// Factory outside the cluster); nil is a transport of its own.
	Transport http.RoundTripper
	// NoTokens, when set, says why the runtime's tokens must not be sent
	// over Transport: the Kubernetes API server's pod proxy would receive
	// them as credentials. A trace, a state and a replay then answer 503
	// instance-unavailable with it; lists and streams, which carry no
	// token, still work.
	NoTokens string
	// ListTimeout bounds what each instance may take to answer a list.
	// Default 5s.
	ListTimeout time.Duration
	// ReadTimeout bounds a trace and a state. Default 10s.
	ReadTimeout time.Duration
	// FollowInterval is how often the live stream asks each instance.
	// Default 2s.
	FollowInterval time.Duration
	// DryRunTTL is how long a dry run counts for its replay. Default 10m.
	DryRunTTL time.Duration
	// BusyWait is the wait before asking again an instance that was busy.
	// Default 250ms.
	BusyWait time.Duration
	Logger   *slog.Logger     // default slog.Default()
	Now      func() time.Time // default time.Now
}

// Service is the trace router. Its methods are safe for concurrent use.
type Service struct {
	cfg    Config
	log    *slog.Logger
	client *client

	// pagesPerTick and pageSize bound one look of the live stream at an
	// instance; tests make them small.
	pagesPerTick, pageSize int

	mu        sync.Mutex
	dryRuns   map[string]dryRun // by user and hash
	followers map[string]*follower
	closed    bool
}

// New returns a Service.
func New(cfg Config) (*Service, error) {
	if cfg.Fleet == nil || cfg.Tokens == nil {
		return nil, errors.New("trace: fleet and tokens are required")
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&cfg.ListTimeout, 5*time.Second)
	def(&cfg.ReadTimeout, 10*time.Second)
	def(&cfg.FollowInterval, 2*time.Second)
	def(&cfg.DryRunTTL, 10*time.Minute)
	def(&cfg.BusyWait, 250*time.Millisecond)
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	transport := cfg.Transport
	if transport == nil {
		transport = &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 15 * time.Minute}
	}
	return &Service{
		cfg: cfg, log: cfg.Logger.With("component", "trace"), client: &client{http: &http.Client{Transport: transport}},
		dryRuns: map[string]dryRun{}, followers: map[string]*follower{},
		pagesPerTick: maxPagesPerTick, pageSize: pageSize,
	}, nil
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC() }

// Filter selects the executions of a list or a stream.
type Filter struct {
	Flow    string
	Step    string
	Status  string // a TraceStatus; "" for any
	Message string // for a list
	Since   time.Time
	Limit   int // for a list: 1 to 200, 50 when 0
}

// The bounds of a list.
const (
	DefaultLimit = 50
	MaxLimit     = 200
	// historyMax is the most transitions a runtime answers at once.
	historyMax = 1000
	// timelineMax is the most transitions of a trace.
	timelineMax = 1000
	// maxErrorRunes bounds an error text of a runtime in an answer.
	maxErrorRunes = 500
)

// Summary is one execution that ended: TraceSummary of api/openapi.yaml.
type Summary struct {
	ID         string     `json:"id"`
	Instance   string     `json:"instance"`
	Version    int        `json:"version,omitempty"`
	MessageID  string     `json:"messageId"`
	Flow       string     `json:"flow"`
	Status     string     `json:"status"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	EndedAt    time.Time  `json:"endedAt"`
	DurationMs *float64   `json:"durationMs,omitempty"`
	FailedAt   string     `json:"failedAt,omitempty"`
	Error      string     `json:"error,omitempty"`
	Replayed   bool       `json:"replayed,omitempty"`
	// steps are the steps the execution went through, when the stream knew
	// them; never answered.
	steps map[string]bool
}

// InstanceStatus says whether an instance answered a list.
type InstanceStatus struct {
	Instance string `json:"instance"`
	Answered bool   `json:"answered"`
	Reason   string `json:"reason,omitempty"`
}

// The reasons an instance did not answer a list.
const (
	ReasonNoHistory   = "no-history"
	ReasonUnreachable = "unreachable"
	ReasonTimeout     = "timeout"
)

// List is a list of executions: TraceList of api/openapi.yaml.
type List struct {
	Traces    []Summary        `json:"traces"`
	Instances []InstanceStatus `json:"instances"`
	Complete  bool             `json:"complete"`
}

// Transition is one state of an execution: TraceTransition.
type Transition struct {
	State      string    `json:"state"`
	Parent     string    `json:"parent,omitempty"`
	Exec       string    `json:"exec,omitempty"`
	Flow       string    `json:"flow"`
	Step       string    `json:"step,omitempty"`
	Kind       string    `json:"kind,omitempty"`
	Scheme     string    `json:"scheme,omitempty"`
	Status     string    `json:"status"`
	Time       time.Time `json:"time"`
	DurationMs *float64  `json:"durationMs,omitempty"`
	Error      string    `json:"error,omitempty"`
	Link       *int      `json:"link,omitempty"`
	Detached   bool      `json:"detached,omitempty"`
	Joins      []string  `json:"joins,omitempty"`
	// messageID is the message of the transition; never answered.
	messageID string
}

// Trace is one execution, or all of its message: Trace.
type Trace struct {
	ID string `json:"id"`
	// Exec is the execution the id names: the state that began it. With
	// related, its transitions are those with this exec.
	Exec          string       `json:"exec"`
	Instance      string       `json:"instance"`
	MessageID     string       `json:"messageId"`
	Status        string       `json:"status,omitempty"`
	Transitions   []Transition `json:"transitions"`
	Truncated     bool         `json:"truncated"`
	ExpiredBefore bool         `json:"expiredBefore,omitempty"`
}

// ValueCut is a value that was cut or left out: TraceValueCut.
type ValueCut struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
	Kept int64  `json:"kept"`
}

// Message is a message at a state: TraceMessage. Body is the JSON of the
// body, nil for none.
type Message struct {
	Headers    map[string]json.RawMessage `json:"headers"`
	Body       json.RawMessage            `json:"body,omitempty"`
	BodyType   string                     `json:"bodyType"`
	Masked     []string                   `json:"masked"`
	Incomplete []string                   `json:"incomplete"`
	Truncated  []ValueCut                 `json:"truncated"`
}

// Side is a parent state: TraceStateSide.
type Side struct {
	State      string      `json:"state"`
	Transition *Transition `json:"transition,omitempty"`
	Message    *Message    `json:"message,omitempty"`
	Error      string      `json:"error,omitempty"`
}

// State is the message at a state, and at its parent: TraceState.
type State struct {
	State      string     `json:"state"`
	Transition Transition `json:"transition"`
	Message    Message    `json:"message"`
	Parent     *Side      `json:"parent,omitempty"`
}

// ----- the list

// List asks every instance of an integration that runs for the executions
// that ended and match, within ListTimeout each, and merges them by the
// time they ended, newest first. An instance that does not answer is listed
// with why; the list is still answered.
func (s *Service) List(ctx context.Context, integration string, f Filter) (List, error) {
	if _, err := s.cfg.Fleet.Get(integration); err != nil {
		return List{}, s.fleetError(integration, err)
	}
	if f.Limit <= 0 {
		f.Limit = DefaultLimit
	}
	if f.Limit > MaxLimit {
		f.Limit = MaxLimit
	}
	monitors, err := s.cfg.Fleet.Monitors(integration)
	if err != nil {
		return List{}, s.fleetError(integration, err)
	}
	profile, err := s.cfg.Fleet.TraceProfile(integration)
	if err != nil {
		return List{}, s.fleetError(integration, err)
	}
	out := List{Traces: []Summary{}, Instances: make([]InstanceStatus, len(monitors)), Complete: true}
	if profile == store.TraceOff {
		// Nothing is recorded: no instance is asked.
		for i, m := range monitors {
			out.Instances[i] = InstanceStatus{Instance: m.Instance, Reason: ReasonNoHistory}
		}
		return out, nil
	}
	found := make([][]Summary, len(monitors))
	var wg sync.WaitGroup
	for i, m := range monitors {
		wg.Go(func() {
			callCtx, cancel := context.WithTimeout(ctx, s.cfg.ListTimeout)
			defer cancel()
			list, err := s.listInstance(callCtx, integration, m, f)
			status := InstanceStatus{Instance: m.Instance, Answered: err == nil}
			if err != nil {
				status.Reason = reasonOf(err)
				s.log.Debug("an instance did not answer a list", "integration", integration, "instance", m.Instance, "error", err)
			}
			out.Instances[i], found[i] = status, list
		})
	}
	wg.Wait()
	for i := range monitors {
		if !out.Instances[i].Answered {
			out.Complete = false
		}
		out.Traces = append(out.Traces, found[i]...)
	}
	sortSummaries(out.Traces)
	if len(out.Traces) > f.Limit {
		out.Traces = out.Traces[:f.Limit]
	}
	return out, nil
}

// sortSummaries sorts by the time they ended, newest first, then by id.
func sortSummaries(list []Summary) {
	slices.SortStableFunc(list, func(a, b Summary) int {
		if c := b.EndedAt.Compare(a.EndedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// reasonOf says why an instance did not answer a list.
func reasonOf(err error) string {
	if d, ok := asDIF(err); ok && d.Status == http.StatusNotFound {
		return ReasonNoHistory
	}
	if timedOut(err) {
		return ReasonTimeout
	}
	return ReasonUnreachable
}

// statusesOf are the end statuses a filter selects.
func statusesOf(status string) string {
	if status == "" {
		return strings.Join(endStatusList, ",")
	}
	return "exchange." + status
}

// listInstance asks one instance for the executions that ended and match.
func (s *Service) listInstance(ctx context.Context, integration string, m fleet.Monitor, f Filter) ([]Summary, error) {
	base := url.Values{}
	if f.Flow != "" {
		base.Set("flow", f.Flow)
	}
	if f.Message != "" {
		base.Set("message", f.Message)
	}
	if !f.Since.IsZero() {
		// The history matches the time an execution started; the filter is
		// on when it ended, checked below.
		base.Set("since", f.Since.Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	}
	var execs map[string]bool // with a step: the executions that went through it
	ends := cloneValues(base)
	ends.Set("status", statusesOf(f.Status))
	ends.Set("last", itoa(f.Limit))
	if f.Step != "" {
		q := cloneValues(base)
		q.Set("step", f.Step)
		q.Set("last", itoa(historyMax))
		var at []difTransition
		if err := s.client.get(ctx, m.URL, "/history", q, "", &at); err != nil {
			return nil, err
		}
		execs = map[string]bool{}
		for _, t := range at {
			execs[t.Exec] = true
		}
		ends.Set("last", itoa(historyMax))
	}
	var list []difTransition
	if err := s.client.get(ctx, m.URL, "/history", ends, "", &list); err != nil {
		return nil, err
	}
	var out []Summary
	var oldest time.Time
	for _, t := range list {
		if !t.end() || (execs != nil && !execs[t.Exec]) {
			continue
		}
		sum := s.summaryOf(integration, m, t)
		if !f.Since.IsZero() && sum.EndedAt.Before(f.Since) {
			continue
		}
		out = append(out, sum)
		if oldest.IsZero() || t.Time.Before(oldest) {
			oldest = t.Time
		}
	}
	sortSummaries(out)
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	if len(out) == 0 {
		return out, nil
	}
	// Which of them a replay started: their first state is replayed.
	q := cloneValues(base)
	q.Set("status", statusReplayed)
	q.Set("last", itoa(historyMax))
	q.Set("since", oldest.UTC().Format(time.RFC3339Nano))
	var replayed []difTransition
	if err := s.client.get(ctx, m.URL, "/history", q, "", &replayed); err != nil {
		return nil, err
	}
	started := map[string]bool{}
	for _, t := range replayed {
		started[t.Exec] = true
	}
	for i := range out {
		exec := idExec(out[i].ID)
		out[i].Replayed = started[exec]
	}
	return out, nil
}

// idExec is the execution a traceId of the Factory names.
func idExec(traceID string) string {
	id, err := ParseID(traceID)
	if err != nil {
		return ""
	}
	return id.Exec
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = slices.Clone(vs)
	}
	return out
}

// summaryOf makes the summary of an execution of its end. The end has the
// time the execution started and how long it took, and for a failure the
// step that failed and its error.
func (s *Service) summaryOf(integration string, m fleet.Monitor, end difTransition) Summary {
	started := end.Time.UTC()
	duration := float64(end.DurationNanos) / 1e6
	sum := Summary{
		ID:         ID{Integration: integration, Instance: m.Instance, Exec: end.Exec, MessageID: end.MessageID}.String(),
		Instance:   m.Instance,
		Version:    m.Version,
		MessageID:  end.MessageID,
		Flow:       end.Flow,
		Status:     endStatuses[end.Status],
		StartedAt:  &started,
		EndedAt:    started.Add(time.Duration(end.DurationNanos)),
		DurationMs: &duration,
	}
	if (sum.Status == "failed" || sum.Status == "handled") && end.Step != "" {
		sum.FailedAt = end.Flow + "/" + end.Step
	}
	if sum.Status == "failed" || sum.Status == "handled" {
		sum.Error = cutRunes(end.Error, maxErrorRunes)
	}
	return sum
}

// ----- one trace

// resolve finds the instance of a traceId of an integration: a traceId of
// another integration, or one the Factory did not make, is not found; one
// whose instance runs no more is gone. The instance is always one of the
// integration of the URL.
func (s *Service) resolve(integration, traceID string) (ID, fleet.Monitor, error) {
	if _, err := s.cfg.Fleet.Get(integration); err != nil {
		return ID{}, fleet.Monitor{}, s.fleetError(integration, err)
	}
	id, err := ParseID(traceID)
	if err != nil || id.Integration != integration {
		return ID{}, fleet.Monitor{}, notFound("there is no such trace of " + integration)
	}
	monitors, err := s.cfg.Fleet.Monitors(integration)
	if err != nil {
		return ID{}, fleet.Monitor{}, s.fleetError(integration, err)
	}
	for _, m := range monitors {
		if m.Instance == id.Instance {
			return id, m, nil
		}
	}
	return ID{}, fleet.Monitor{}, gone(id.Instance)
}

// tokens returns the runtime tokens of an integration, unless they must
// not be sent to the runtimes (NoTokens).
func (s *Service) tokens(ctx context.Context, integration string) (orchestrator.Tokens, error) {
	if s.cfg.NoTokens != "" {
		return orchestrator.Tokens{}, unavailable(s.cfg.NoTokens)
	}
	t, err := s.cfg.Tokens.RuntimeTokens(ctx, integration)
	if err != nil {
		s.log.Error("the runtime tokens were not read", "integration", integration, "error", err)
		return orchestrator.Tokens{}, unavailable("the Factory cannot reach the instance's history now")
	}
	return t, nil
}

// Get returns one execution with every transition it made, in log order,
// cut at 1,000; with related, every execution of its message on its
// instance.
func (s *Service) Get(ctx context.Context, integration, traceID string, related bool) (Trace, error) {
	id, m, err := s.resolve(integration, traceID)
	if err != nil {
		return Trace{}, err
	}
	t, err := s.tokens(ctx, integration)
	if err != nil {
		return Trace{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.ReadTimeout)
	defer cancel()
	timeline := func(q url.Values) (difTimeline, error) {
		q.Set("limit", itoa(timelineMax))
		var out difTimeline
		err := s.withBusy(ctx, func() error { return s.client.get(ctx, m.URL, "/inspect/timeline", q, t.Inspect, &out) })
		return out, err
	}
	own, err := timeline(url.Values{"exec": {id.Exec}})
	if err != nil {
		return Trace{}, s.readError(err, "the trace")
	}
	if len(own.Transitions) == 0 {
		return Trace{}, expired("the instance's history no longer holds this trace")
	}
	out := Trace{ID: traceID, Exec: id.Exec, Instance: id.Instance, MessageID: id.MessageID}
	if out.MessageID == "" {
		out.MessageID = own.Transitions[0].MessageID
	}
	for _, tr := range own.Transitions {
		if tr.end() && tr.Exec == id.Exec {
			out.Status = endStatuses[tr.Status]
		}
	}
	list := own
	if related && out.MessageID != "" {
		if list, err = timeline(url.Values{"message": {out.MessageID}}); err != nil {
			return Trace{}, s.readError(err, "the trace")
		}
	}
	out.Truncated = list.Truncated
	out.Transitions = make([]Transition, 0, len(list.Transitions))
	sawStart := false
	for _, tr := range list.Transitions {
		if tr.ID == id.Exec {
			sawStart = true
		}
		out.Transitions = append(out.Transitions, transitionOf(tr))
	}
	out.ExpiredBefore = !sawStart
	return out, nil
}

// transitionOf maps a transition of DIF's history: identities, step, times,
// status and error, never a value.
func transitionOf(t difTransition) Transition {
	out := Transition{
		State: t.ID, Parent: t.Parent, Exec: t.Exec, Flow: t.Flow, Step: t.Step, Kind: t.Kind, Scheme: t.Scheme,
		Status: t.Status, Time: t.Time.UTC(), Detached: t.Detached, messageID: t.MessageID,
	}
	if t.end() {
		out.Step = "" // the exchange, not a step; its step is the failure's
	}
	switch t.Status {
	case "completed", "failed":
		d := float64(t.DurationNanos) / 1e6
		out.DurationMs = &d
	}
	switch t.Status {
	case "failed", "caught":
		out.Error = cutRunes(t.Error, maxErrorRunes)
	case "routed":
		if t.Link >= 0 {
			link := t.Link
			out.Link = &link
		}
	case "gathered":
		out.Joins = slices.Clone(t.Joins)
	}
	return out
}

// ----- the message at a state

// The purposes of a read of a state, which its audit line says.
const (
	PurposeRead  = "payload-read"
	PurposeShare = "share"
)

// State returns the message at a state of a trace, and with parent at its
// parent state. It holds payloads: the caller checks access to them. Each
// read is audited for purpose, with who, the integration, the trace and the
// state, and never a value. A state of another message than the trace's is
// not found.
func (s *Service) State(ctx context.Context, integration, traceID, stateID string, parent bool, purpose string) (State, error) {
	if !ValidState(stateID) {
		return State{}, notFound("there is no such state of this trace")
	}
	id, m, err := s.resolve(integration, traceID)
	if err != nil {
		return State{}, err
	}
	t, err := s.tokens(ctx, integration)
	if err != nil {
		return State{}, err
	}
	readCtx, cancel := context.WithTimeout(ctx, s.cfg.ReadTimeout)
	defer cancel()
	q := url.Values{}
	if parent {
		q.Set("parent", "true")
	}
	var st difState
	err = s.withBusy(readCtx, func() error {
		return s.client.get(readCtx, m.URL, "/inspect/states/"+url.PathEscape(stateID), q, t.Inspect, &st)
	})
	if err == nil && !ofTrace(id, st.Transition) {
		err = notFound("there is no such state of this trace")
	}
	s.audit(ctx, purpose, integration, traceID, stateID, outcomeOf(err))
	if err != nil {
		var te *Error
		if errors.As(err, &te) {
			return State{}, te
		}
		return State{}, s.readError(err, "the state")
	}
	out := State{State: st.State, Transition: transitionOf(st.Transition), Message: messageOf(st.Message)}
	if out.State == "" {
		out.State = stateID
	}
	if st.Parent != nil {
		side := &Side{State: st.Parent.State, Error: sideError(st.Parent.Error)}
		if st.Parent.Transition != nil {
			tr := transitionOf(*st.Parent.Transition)
			side.Transition = &tr
		}
		if st.Parent.Message != nil {
			msg := messageOf(*st.Parent.Message)
			side.Message = &msg
		}
		out.Parent = side
	}
	return out, nil
}

// sideError is why a parent could not be read, as the contract names it:
// expired, or not-found for anything else (DIF also says read, for a read
// error of its history files).
func sideError(e string) string {
	switch e {
	case "", CodeExpired:
		return e
	}
	return "not-found"
}

// ofTrace reports whether a state belongs to a trace: of its message when
// the trace knows it (an execution with related ones), else of its
// execution.
func ofTrace(id ID, t difTransition) bool {
	if id.MessageID != "" {
		return t.MessageID == id.MessageID
	}
	return t.Exec == id.Exec
}

// messageOf maps a message, with its lists never null.
func messageOf(m difMessage) Message {
	out := Message{Headers: m.Headers, Body: m.Body, BodyType: m.BodyType, Masked: m.Masked, Incomplete: m.Incomplete, Truncated: m.Truncated}
	if out.Headers == nil {
		out.Headers = map[string]json.RawMessage{}
	}
	if out.BodyType == "" {
		out.BodyType = "none"
	}
	if out.BodyType == "none" || string(out.Body) == "null" {
		out.Body = nil
	}
	if out.Masked == nil {
		out.Masked = []string{}
	}
	if out.Incomplete == nil {
		out.Incomplete = []string{}
	}
	if out.Truncated == nil {
		out.Truncated = []ValueCut{}
	}
	return out
}

// withBusy runs f, and again after a short wait when the instance said it
// is busy (DIF serves four reads at once), while ctx allows.
func (s *Service) withBusy(ctx context.Context, f func() error) error {
	var err error
	for range 3 {
		err = f()
		d, ok := asDIF(err)
		if !ok || d.Status != http.StatusServiceUnavailable {
			return err
		}
		timer := time.NewTimer(s.cfg.BusyWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
	}
	return err
}

// readError maps an error of a trace or a state read to trace mode's: DIF's
// codes to the contract's.
func (s *Service) readError(err error, what string) error {
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	if timedOut(err) {
		return timeout()
	}
	d, ok := asDIF(err)
	if !ok {
		s.log.Warn("an instance could not be asked", "error", err)
		return unavailable("the instance that holds it could not be asked")
	}
	switch {
	case d.Status == http.StatusGone:
		return expired("the instance's history no longer holds " + what)
	case d.Status == http.StatusNotFound && d.Code == "no-history":
		return expired("the instance keeps no message history now")
	case d.Status == http.StatusNotFound && d.Code == "not-found" && what == "the state":
		return notFound("the instance's history has no such state")
	case d.Status == http.StatusNotFound && d.Code == "not-found":
		return expired("the instance's history no longer holds " + what)
	case d.Status == http.StatusNotFound:
		return unavailable("the instance does not serve its message history (it runs without an inspect token)")
	case d.Status == http.StatusServiceUnavailable:
		return unavailable("the instance is busy; try again")
	case d.Status == http.StatusUnauthorized:
		s.log.Error("an instance refused the Factory's token", "error", err)
		return unavailable("the instance refused the Factory's token")
	case d.Status == http.StatusBadRequest:
		return notFound("the instance's history has no such " + strings.TrimPrefix(what, "the "))
	}
	s.log.Warn("an instance failed a read", "error", err)
	return unavailable("the instance failed to read its history")
}

// fleetError maps an error of the fleet.
func (s *Service) fleetError(integration string, err error) error {
	if errors.Is(err, fleet.ErrNotFound) {
		return notFound("there is no integration " + integration)
	}
	return err
}

// outcomeOf is the outcome of an audited call: ok, or the code of why not.
func outcomeOf(err error) string {
	if err == nil {
		return "ok"
	}
	var te *Error
	if errors.As(err, &te) && te.Code != "" {
		return te.Code
	}
	if timedOut(err) {
		return CodeTimeout
	}
	return "error"
}

// audit writes an audit line of a payload read, a share, a dry run or a
// replay: who (the user and token of ctx), what (integration, trace, state)
// and how it went; never a value.
func (s *Service) audit(ctx context.Context, kind, integration, traceID, stateID, outcome string) {
	id, _ := auth.FromContext(ctx)
	user := auth.Actor(ctx)
	s.log.Info("audit", "kind", kind, "integration", integration, "trace", traceID, "state", stateID, "outcome", outcome,
		"user", user.ID, "token", id.TokenID)
	if s.cfg.Audit == nil {
		return
	}
	if err := s.cfg.Audit.Audit(context.WithoutCancel(ctx), store.AuditEntry{
		At: s.now(), Kind: kind, Outcome: outcome, UserID: user.ID, TokenID: id.TokenID,
		IntegrationID: integration, TraceID: traceID, StateID: stateID,
	}); err != nil {
		s.log.Error("audit line not written", "kind", kind, "error", err)
	}
}

// String is for a trace id in a log line or an error.
var _ fmt.Stringer = ID{}
