package trace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/skin27/aif/internal/auth"
)

// The bounds of a replay request, as api/openapi.yaml sets them.
const (
	MaxCorrections      = 50
	MaxHeaderValueBytes = 64 << 10
	MaxReplayBodyBytes  = 4 << 20
	DefaultReplayMs     = 30_000
	MinReplayMs         = 1_000
	MaxReplayMs         = 600_000
)

// maskedValue is how a credential header reads in a message; it is never
// sent back as a correction.
const maskedValue = "***"

// ReplayRequest is a replay of the message of a trace from one of its
// states: ReplayRequest of api/openapi.yaml.
type ReplayRequest struct {
	State string `json:"state"`
	// From is the step it enters at, with the message as it was at State
	// (not before that step); to run a step again on its input, State is
	// the step's parent state.
	From       string            `json:"from,omitempty"`
	After      bool              `json:"after,omitempty"`
	Set        map[string]string `json:"set,omitempty"`
	Unset      []string          `json:"unset,omitempty"`
	Body       *string           `json:"body,omitempty"`
	DryRun     bool              `json:"dryRun"`
	DryRunHash string            `json:"dryRunHash,omitempty"`
	TimeoutMs  int               `json:"timeoutMs,omitempty"`
}

// Corrects reports whether the request changes the message: it then needs
// access to payloads, as its corrections are made by someone who read it.
func (r ReplayRequest) Corrects() bool { return len(r.Set) > 0 || len(r.Unset) > 0 || r.Body != nil }

// Check checks a request against the bounds of api/openapi.yaml.
func (r ReplayRequest) Check() error {
	switch {
	case !ValidState(r.State):
		return invalid("state", "state must be a state id of the trace")
	case r.From != "" && !validStep(r.From):
		return invalid("from", "from must be a step id")
	case r.After && r.From == "":
		return invalid("after", "after needs from: the step the message continues after")
	case len(r.Set) > MaxCorrections:
		return invalid("set", "at most 50 headers can be set")
	case len(r.Unset) > MaxCorrections:
		return invalid("unset", "at most 50 headers can be removed")
	case r.Body != nil && len(*r.Body) > MaxReplayBodyBytes:
		return invalid("body", "the body may be at most 4 MiB")
	case r.TimeoutMs != 0 && (r.TimeoutMs < MinReplayMs || r.TimeoutMs > MaxReplayMs):
		return invalid("timeoutMs", "timeoutMs must be between 1000 and 600000")
	}
	for k, v := range r.Set {
		switch {
		case strings.TrimSpace(k) == "" || utf8.RuneCountInString(k) > 200:
			return invalid("set", "a header to set needs a name of at most 200 characters")
		case len(v) > MaxHeaderValueBytes:
			return invalid("set", "a header value may be at most 64 KiB")
		case v == maskedValue:
			return invalid("set", "header "+k+" reads *** because it is masked: set its real value, or leave it out")
		case strings.EqualFold(k, "Message-Id"):
			return invalid("set", "Message-Id cannot be changed: a replay continues the same message")
		}
	}
	for _, k := range r.Unset {
		if strings.TrimSpace(k) == "" || utf8.RuneCountInString(k) > 200 {
			return invalid("unset", "a header to remove needs a name of at most 200 characters")
		}
		if _, both := r.Set[k]; both {
			return invalid("unset", "header "+k+" is both set and removed")
		}
	}
	return nil
}

// ReplayItem is what DIF planned for the message and, for a replay, what
// came of it: ReplayItem of api/openapi.yaml.
type ReplayItem struct {
	MessageID string   `json:"messageId"`
	Flow      string   `json:"flow"`
	Step      string   `json:"step,omitempty"`
	After     bool     `json:"after,omitempty"`
	State     string   `json:"state,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
	Skipped   string   `json:"skipped,omitempty"`
	Error     string   `json:"error,omitempty"`
	Outcome   string   `json:"outcome,omitempty"`
	NewState  string   `json:"newState,omitempty"`
	Steps     int      `json:"steps,omitempty"`
	TraceID   string   `json:"traceId,omitempty"`
}

// ReplayReport is the answer of a replay: ReplayReport.
type ReplayReport struct {
	DryRun bool       `json:"dryRun"`
	Hash   string     `json:"hash"`
	Item   ReplayItem `json:"item"`
}

// Hash is the hash of a replay: the integration, the trace, the state,
// where it enters and every correction. A dry run's is sent back with the
// replay of the same thing.
func Hash(integration, traceID string, r ReplayRequest) string {
	h := sha256.New()
	write := func(parts ...string) {
		for _, p := range parts {
			h.Write([]byte(p))
			h.Write([]byte{0})
		}
	}
	after := "0"
	if r.After {
		after = "1"
	}
	write("aif-replay-v1", integration, traceID, r.State, r.From, after)
	keys := make([]string, 0, len(r.Set))
	for k := range r.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	write("set", itoa(len(keys)))
	for _, k := range keys {
		write(k, r.Set[k])
	}
	unset := slices.Clone(r.Unset)
	sort.Strings(unset)
	write("unset", itoa(len(unset)))
	write(unset...)
	if r.Body != nil {
		write("body", *r.Body)
	} else {
		write("no body")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// dryRun is a dry run a user made, which a replay of the same request may
// follow until it expires.
type dryRun struct {
	at   time.Time
	item ReplayItem
}

// incompleteText is how DIF says that a state lacks values its history did
// not store, so that the message cannot be put together.
const incompleteText = "the history did not store"

// Replay serves the replay of api/openapi.yaml for the user of ctx: a dry
// run plans, reports and is remembered by its hash for DryRunTTL; a replay
// needs the hash of such a dry run of the same request by the same user
// (409 no-dry-run otherwise), which it uses up. A state whose message is not
// whole is refused (422 incomplete). Both are audited, without values.
func (s *Service) Replay(ctx context.Context, integration, traceID string, r ReplayRequest) (ReplayReport, error) {
	if err := r.Check(); err != nil {
		return ReplayReport{}, err
	}
	hash := Hash(integration, traceID, r)
	key := auth.Actor(ctx).ID + "\x00" + hash
	if r.DryRun {
		report, err := s.run(ctx, integration, traceID, r, true)
		if err != nil {
			return ReplayReport{}, err
		}
		s.mu.Lock()
		s.pruneDryRuns()
		s.dryRuns[key] = dryRun{at: s.now(), item: report.Item}
		s.mu.Unlock()
		return report, nil
	}
	// The dry run is taken out at once, so that two replays of one hash
	// cannot both use it; it is put back only when nothing reached the
	// runtime.
	s.mu.Lock()
	s.pruneDryRuns()
	planned, ok := s.dryRuns[key]
	if ok && r.DryRunHash == hash {
		delete(s.dryRuns, key)
	}
	s.mu.Unlock()
	if !ok || r.DryRunHash != hash {
		s.audit(ctx, "replay", integration, traceID, r.State, CodeNoDryRun)
		return ReplayReport{}, &Error{Status: http.StatusConflict, Code: CodeNoDryRun,
			Detail: "a replay needs the hash of a dry run of the same request, made by you in the last 10 minutes: make the dry run first"}
	}
	if strings.Contains(planned.item.Error, incompleteText) {
		s.putBack(key, planned)
		s.audit(ctx, "replay", integration, traceID, r.State, CodeIncomplete)
		return ReplayReport{}, incompleteError(planned.item.Error)
	}
	report, sent, err := s.runSent(ctx, integration, traceID, r, false)
	if err != nil && !sent {
		s.putBack(key, planned)
	}
	return report, err
}

// putBack returns a dry run that was taken out for a replay that reached
// no runtime, unless another took its place.
func (s *Service) putBack(key string, d dryRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.dryRuns[key]; !ok {
		s.dryRuns[key] = d
	}
}

// pruneDryRuns forgets the dry runs that expired. The caller holds s.mu.
func (s *Service) pruneDryRuns() {
	limit := s.now().Add(-s.cfg.DryRunTTL)
	for k, d := range s.dryRuns {
		if d.at.Before(limit) {
			delete(s.dryRuns, k)
		}
	}
}

func incompleteError(detail string) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: CodeIncomplete,
		Detail: "the message at the state is not whole and cannot be replayed: " + detail}
}

// Plan makes a dry run of a replay without remembering it: what a change
// request of kind replay holds in its review. It is audited as a dry run.
func (s *Service) Plan(ctx context.Context, integration, traceID string, r ReplayRequest) (ReplayReport, error) {
	if err := r.Check(); err != nil {
		return ReplayReport{}, err
	}
	return s.run(ctx, integration, traceID, r, true)
}

// Execute replays without a dry run of its own: what an approved change
// request of kind replay does, whose review holds the dry run the approver
// saw. It is audited as a replay.
func (s *Service) Execute(ctx context.Context, integration, traceID string, r ReplayRequest) (ReplayReport, error) {
	if err := r.Check(); err != nil {
		return ReplayReport{}, err
	}
	return s.run(ctx, integration, traceID, r, false)
}

// run asks the instance of the trace to replay, or to plan.
func (s *Service) run(ctx context.Context, integration, traceID string, r ReplayRequest, dry bool) (ReplayReport, error) {
	report, _, err := s.runSent(ctx, integration, traceID, r, dry)
	return report, err
}

// runSent is run, and says whether the request was sent to the runtime.
func (s *Service) runSent(ctx context.Context, integration, traceID string, r ReplayRequest, dry bool) (ReplayReport, bool, error) {
	kind := "replay"
	if dry {
		kind = "dry-run"
	}
	report, sent, err := s.replay(ctx, integration, traceID, r, dry)
	outcome := outcomeOf(err)
	if err == nil {
		switch it := report.Item; {
		case it.Outcome != "":
			outcome = it.Outcome
		case it.Error != "":
			outcome = "refused"
		case it.Skipped != "":
			outcome = "skipped"
		default:
			outcome = "planned"
		}
	}
	s.audit(ctx, kind, integration, traceID, r.State, outcome)
	return report, sent, err
}

// replay asks the runtime; sent says whether the request reached it (or
// may have).
func (s *Service) replay(ctx context.Context, integration, traceID string, r ReplayRequest, dry bool) (ReplayReport, bool, error) {
	id, m, err := s.resolve(integration, traceID)
	if err != nil {
		return ReplayReport{}, false, err
	}
	t, err := s.tokens(ctx, integration)
	if err != nil {
		return ReplayReport{}, false, err
	}
	if id.MessageID == "" {
		// A trace id without its message (one too long to carry): the
		// message of its execution, from the timeline, so that DIF refuses a
		// state of another message.
		if id.MessageID, err = s.messageOf(ctx, m.URL, t.Inspect, id.Exec); err != nil {
			return ReplayReport{}, false, err
		}
	}
	timeoutMs := r.TimeoutMs
	if timeoutMs == 0 {
		timeoutMs = DefaultReplayMs
	}
	req := difReplayRequest{
		// The message of the trace: DIF refuses a state of another message.
		MessageID: id.MessageID,
		// For one message DIF selects by the state and the message id alone:
		// status selects nothing then (it narrows only a set of messages, by
		// flow). It only lets a message whose failure an error route handled
		// be replayed too, as DIF refuses one otherwise ("replay it with
		// status handled"); a failed one replays either way. A message whose
		// last execution, or replay, completed is skipped: there is no force.
		Status: "handled",
		State:  r.State, From: r.From, After: r.After, DryRun: dry,
		Set: r.Set, Unset: r.Unset, Body: r.Body, TimeoutMS: timeoutMs,
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond+30*time.Second)
	defer cancel()
	var got difReplayReport
	if err := s.client.post(callCtx, m.URL, "/replay", t.Replay, req, &got); err != nil {
		return ReplayReport{}, true, s.replayError(err)
	}
	if len(got.Items) == 0 {
		return ReplayReport{}, true, unavailable("the instance planned nothing for the message")
	}
	it := got.Items[0]
	item := ReplayItem{
		MessageID: it.MessageID, Flow: it.Flow, Step: it.Step, After: it.After, State: it.State, Warnings: it.Warnings,
		Skipped: it.Skipped, Error: it.Error, Outcome: it.Outcome, NewState: it.NewState, Steps: it.Steps,
	}
	if !dry && strings.Contains(item.Error, incompleteText) {
		return ReplayReport{}, true, incompleteError(item.Error)
	}
	if !dry && item.Outcome != "" {
		item.TraceID = s.replayedTrace(callCtx, integration, m.URL, m.Instance, item.MessageID)
	}
	return ReplayReport{DryRun: dry, Hash: Hash(integration, traceID, r), Item: item}, true, nil
}

// messageOf is the message of an execution, read from its timeline:
// transitions, no payload.
func (s *Service) messageOf(ctx context.Context, base, token, exec string) (string, error) {
	readCtx, cancel := context.WithTimeout(ctx, s.cfg.ReadTimeout)
	defer cancel()
	var tl difTimeline
	err := s.withBusy(readCtx, func() error {
		return s.client.get(readCtx, base, "/inspect/timeline", url.Values{"exec": {exec}, "limit": {"1"}}, token, &tl)
	})
	if err != nil {
		return "", s.readError(err, "the trace")
	}
	if len(tl.Transitions) == 0 || tl.Transitions[0].MessageID == "" {
		return "", expired("the instance's history no longer holds this trace")
	}
	return tl.Transitions[0].MessageID, nil
}

// replayedTrace finds the trace of the execution a replay started: the
// newest execution of the message whose first state is replayed. "" when it
// cannot be found.
func (s *Service) replayedTrace(ctx context.Context, integration, base, instance, messageID string) string {
	if messageID == "" {
		return ""
	}
	q := url.Values{"message": {messageID}, "status": {statusReplayed}, "last": {"1"}}
	var list []difTransition
	if err := s.client.get(ctx, base, "/history", q, "", &list); err != nil || len(list) == 0 {
		return ""
	}
	t := list[len(list)-1]
	return ID{Integration: integration, Instance: instance, Exec: t.Exec, MessageID: messageID}.String()
}

// replayError maps an error of DIF's replay: its text errors to trace
// mode's codes.
func (s *Service) replayError(err error) error {
	if timedOut(err) {
		return timeout()
	}
	d, ok := asDIF(err)
	if !ok {
		if errors.Is(err, context.Canceled) {
			return err
		}
		s.log.Warn("an instance could not be asked to replay", "error", err)
		return unavailable("the instance that holds it could not be asked")
	}
	switch d.Status {
	case http.StatusBadRequest:
		switch {
		case strings.Contains(d.Detail, "older than the history"):
			return expired("the instance's history no longer holds the state")
		case strings.Contains(d.Detail, "not in the history"):
			return notFound("the instance's history has no such state")
		case strings.Contains(d.Detail, "keeps no message history"):
			return expired("the instance keeps no message history now")
		}
		return &Error{Status: http.StatusBadRequest, Detail: "the runtime refused the replay: " + d.Detail}
	case http.StatusNotFound:
		return unavailable("the instance does not replay (it runs without a replay token)")
	case http.StatusUnauthorized:
		s.log.Error("an instance refused the Factory's replay token", "error", err)
		return unavailable("the instance refused the Factory's token")
	case http.StatusServiceUnavailable:
		return unavailable("the instance cannot replay now: " + d.Detail)
	}
	s.log.Warn("an instance failed a replay", "error", err)
	return unavailable("the instance failed to replay")
}
