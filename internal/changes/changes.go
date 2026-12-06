// Package changes is the human in the loop: a change to what runs, proposed
// by the assistant, stored as a change request with a review the Factory
// makes, and executed only when a human approves it, through the same code
// paths as the REST calls of that name. Nothing else in the Factory lets the
// assistant change what runs.
package changes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/trace"
)

// The kinds of a change.
const (
	KindDeploy = "deploy"
	KindPlay   = "play"
	KindStop   = "stop"
	KindScale  = "scale"
	KindReplay = "replay"
)

// The statuses of a change request.
const (
	StatusPending  = "pending"
	StatusExecuted = "executed"
	StatusFailed   = "failed"
	StatusRejected = "rejected"
	StatusStale    = "stale"
)

// The limits of what a change request holds.
const (
	MaxRationaleRunes = 2000
	MaxReasonRunes    = 500
	// MaxList is the most change requests List returns.
	MaxList = 200
)

// Change is a change request.
type Change struct {
	ID          string
	Integration string
	Kind        string
	Version     int // for a deploy
	Replicas    int // for a scale
	// Replay is, for a replay, what it replays.
	Replay      *ReplayChange
	Status      string
	Title       string
	Rationale   string
	PayloadHash string
	Review      Review
	SessionID   string
	ToolUseID   string // the tool call of the assistant that proposed it
	CreatedAt   time.Time
	DecidedAt   time.Time // zero while pending
	Outcome     string
	// RequestedBy is who proposed it; DecidedBy who decided it, zero while
	// it is pending.
	RequestedBy Requester
	DecidedBy   auth.User
}

// The kinds of a Requester.
const (
	ByAssistant = "assistant"
	BySentinel  = "sentinel"
	ByMCP       = "mcp"
)

// Requester is who proposed a change: the assistant in a conversation of
// User, the sentinel (no User), or a client of the MCP endpoint with a token
// of User.
type Requester struct {
	Kind string
	User auth.User // zero for the sentinel
}

// Review is what a human needs to decide, made when the change is proposed.
type Review struct {
	State             fleet.State         `json:"state"`
	FromVersion       int                 `json:"fromVersion,omitempty"`
	ToVersion         int                 `json:"toVersion,omitempty"`
	Diff              *design.Diff        `json:"diff,omitempty"`
	Validation        *design.Validation  `json:"validation,omitempty"`
	Tests             *design.TestReport  `json:"tests,omitempty"`
	Capabilities      []design.Capability `json:"capabilities"`
	CapabilitiesAdded []design.Capability `json:"capabilitiesAdded"`
	// For a scale: the replicas from and to, and how the integration may
	// be scaled.
	FromReplicas int            `json:"fromReplicas,omitempty"`
	ToReplicas   int            `json:"toReplicas,omitempty"`
	Scaling      *fleet.Scaling `json:"scaling,omitempty"`
	// DryRun is, for a replay, the dry run made when it was proposed: an
	// approval replays exactly what it planned.
	DryRun *trace.ReplayItem `json:"dryRun,omitempty"`
}

// ReplayChange is what a change request of kind replay replays: the state
// of a trace, where it enters, and the headers it sets and removes. It never
// replaces a body. Its JSON form is what the store keeps.
type ReplayChange struct {
	TraceID string            `json:"traceId"`
	State   string            `json:"state"`
	From    string            `json:"from,omitempty"`
	After   bool              `json:"after,omitempty"`
	Set     map[string]string `json:"set,omitempty"`
	Unset   []string          `json:"unset,omitempty"`
}

// Corrects reports whether the replay sets or removes headers.
func (r ReplayChange) Corrects() bool { return len(r.Set) > 0 || len(r.Unset) > 0 }

// request is the replay a ReplayChange is, as the trace router takes it.
func (r ReplayChange) request() trace.ReplayRequest {
	return trace.ReplayRequest{State: r.State, From: r.From, After: r.After, Set: r.Set, Unset: r.Unset}
}

// Replayer replays the message of a trace: the trace router.
type Replayer interface {
	// Plan makes the dry run of a replay.
	Plan(ctx context.Context, integration, traceID string, r trace.ReplayRequest) (trace.ReplayReport, error)
	// Execute replays.
	Execute(ctx context.Context, integration, traceID string, r trace.ReplayRequest) (trace.ReplayReport, error)
}

// Proposal is a change the assistant proposes.
type Proposal struct {
	Kind        string
	Integration string
	Version     int // for a deploy
	Replicas    int // for a scale
	// Replay is, for a replay, what it replays.
	Replay    *ReplayChange
	Rationale string
	SessionID string
	ToolUseID string
	// RequestedBy is who proposes it. Zero: the assistant, for the user
	// the context acts for.
	RequestedBy Requester
}

// Fleet is what the service needs of the fleet.
type Fleet interface {
	Get(id string) (fleet.Detail, error)
	PlayIf(ctx context.Context, id string, expect fleet.Expect) (fleet.Summary, error)
	StopIf(ctx context.Context, id string, expect fleet.Expect) (fleet.Summary, error)
	ScaleIf(ctx context.Context, id string, replicas int, expect fleet.Expect) (fleet.Summary, error)
	CheckScale(id string, replicas int) error
	LastRan(id string) (version int, ok bool, err error)
}

// Design is what the service needs of the Design mode.
type Design interface {
	Version(ctx context.Context, id string, number int) (design.Version, error)
	Diff(ctx context.Context, id, from, to string) (design.Diff, error)
	Check(ctx context.Context, source string) (design.Validation, []design.Capability, error)
	Test(ctx context.Context, source string) (design.TestReport, error)
	DeployIf(ctx context.Context, id string, number int, expect *fleet.Expect) (fleet.Summary, error)
}

// Publisher is told of every change request that is created or decided.
// Publish must not block.
type Publisher interface {
	PublishChange(c Change)
}

// Config holds what a Service is made of. Store, Fleet and Design are
// required.
type Config struct {
	Store     store.Assistant
	Fleet     Fleet
	Design    Design
	Publisher Publisher // may be nil
	// Replayer serves change requests of kind replay; without it they are
	// not proposed.
	Replayer Replayer
	// Noted, when set, is called once a decision's note is in the
	// conversation that proposed the change, before the change is published.
	Noted  func(ctx context.Context, sessionID string)
	Logger *slog.Logger     // default slog.Default()
	Now    func() time.Time // default time.Now
}

// Service keeps the change requests. The decisions on the requests of one
// integration are taken one at a time.
type Service struct {
	cfg Config
	log *slog.Logger

	mu    sync.Mutex
	locks map[string]*sync.Mutex // per integration; never removed, as integrations are not
}

// executeTimeout bounds the execution of an approved change, which goes on
// when the client that approved it goes.
const executeTimeout = 5 * time.Minute

// lock takes the turn of an integration for a decision.
func (s *Service) lock(id string) func() {
	s.mu.Lock()
	l, ok := s.locks[id]
	if !ok {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// New returns a Service.
func New(cfg Config) (*Service, error) {
	if cfg.Store == nil || cfg.Fleet == nil || cfg.Design == nil {
		return nil, errors.New("changes: store, fleet and design are required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg, log: cfg.Logger, locks: make(map[string]*sync.Mutex)}, nil
}

// SetPublisher sets who is told of change requests, before the service is
// used.
func (s *Service) SetPublisher(p Publisher) { s.cfg.Publisher = p }

// SetReplayer sets what serves change requests of kind replay, before the
// service is used.
func (s *Service) SetReplayer(r Replayer) { s.cfg.Replayer = r }

// SetNoted sets what is called when a note is added to a conversation,
// before the service is used.
func (s *Service) SetNoted(f func(ctx context.Context, sessionID string)) { s.cfg.Noted = f }

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Millisecond) }

// ErrNotFound is wrapped by the error for a change request or an integration
// that does not exist.
var ErrNotFound = store.ErrNotFound

// RefusedError is a proposal the Factory does not take, with the reason in
// words the assistant reads.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// ConflictError is a decision the state of the change request refuses: it
// is decided, stale, or the hash does not match. Change is the request as
// it is after the refusal.
type ConflictError struct {
	Title  string
	Detail string
	Change Change
}

func (e *ConflictError) Error() string { return e.Title + ": " + e.Detail }

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return "cr-" + hex.EncodeToString(b)
}

// payloadHash is the hash of what a change would execute (the version of a
// deploy, the replicas of a scale) and of what it assumes of the
// integration. The id makes it the hash of one request.
func payloadHash(id, kind, integration string, version, replicas, assumedVersion int, assumedDesired string, assumedReplicas int, replay string) string {
	h := sha256.New()
	parts := []string{"aif-change-v2", id, kind, integration, strconv.Itoa(version), strconv.Itoa(replicas),
		strconv.Itoa(assumedVersion), assumedDesired, strconv.Itoa(assumedReplicas)}
	if replay != "" {
		// What a replay replays, and its dry run: the request as it is
		// stored, and the review that holds the dry run.
		parts = append(parts, "replay", replay)
	}
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Propose makes a change request and its review. A proposal the Factory
// refuses (a version that does not exist or does not pass validation, a
// change that changes nothing) is a *RefusedError; an integration that does
// not exist wraps ErrNotFound.
func (s *Service) Propose(ctx context.Context, p Proposal) (Change, error) {
	if utf8.RuneCountInString(p.Rationale) > MaxRationaleRunes {
		return Change{}, &RefusedError{Reason: "the rationale is longer than 2000 characters"}
	}
	d, err := s.cfg.Fleet.Get(p.Integration)
	if err != nil {
		return Change{}, err
	}
	by := p.RequestedBy
	if by.Kind == "" {
		by = requesterFor(auth.Actor(ctx))
	}
	if by.Kind == BySentinel {
		by.User = auth.User{}
	}
	c := Change{
		ID: newID(), Integration: p.Integration, Kind: p.Kind, Status: StatusPending,
		Rationale: p.Rationale, SessionID: p.SessionID, ToolUseID: p.ToolUseID, CreatedAt: s.now(), RequestedBy: by,
	}
	review := Review{State: d.State, Capabilities: []design.Capability{}, CapabilitiesAdded: []design.Capability{}}
	assumedReplicas := 0 // only a scale assumes the replicas
	switch p.Kind {
	case KindDeploy:
		if err := s.reviewDeploy(ctx, d, p.Version, &review); err != nil {
			return Change{}, err
		}
		c.Version = p.Version
		c.Title = fmt.Sprintf("Deploy %s v%d (replaces v%d)", d.ID, p.Version, d.Version)
	case KindPlay:
		if d.Desired == store.DesiredRunning {
			return Change{}, &RefusedError{Reason: fmt.Sprintf("%s is set to run already: there is nothing to start", d.ID)}
		}
		s.reviewPlay(ctx, d, &review)
		c.Title = fmt.Sprintf("Start %s (v%d)", d.ID, d.Version)
	case KindStop:
		if d.Desired == store.DesiredStopped {
			return Change{}, &RefusedError{Reason: fmt.Sprintf("%s is stopped already: there is nothing to stop", d.ID)}
		}
		c.Title = fmt.Sprintf("Stop %s (v%d)", d.ID, d.Version)
	case KindScale:
		if err := s.reviewScale(d, p.Replicas, &review); err != nil {
			return Change{}, err
		}
		c.Replicas = p.Replicas
		c.Title = fmt.Sprintf("Scale %s from %d to %d instances", d.ID, d.Replicas, p.Replicas)
		assumedReplicas = d.Replicas
	case KindReplay:
		title, err := s.reviewReplay(ctx, d, p.Replay, &review)
		if err != nil {
			return Change{}, err
		}
		r := *p.Replay
		c.Replay, c.Title = &r, title
	default:
		return Change{}, fmt.Errorf("changes: no kind %q", p.Kind)
	}
	c.Review = review
	raw, err := json.Marshal(review)
	if err != nil {
		return Change{}, fmt.Errorf("encode the review: %w", err)
	}
	replayJSON := ""
	if c.Replay != nil {
		r, err := json.Marshal(c.Replay)
		if err != nil {
			return Change{}, fmt.Errorf("encode the replay: %w", err)
		}
		replayJSON = string(r)
	}
	hashed := ""
	if replayJSON != "" {
		hashed = replayJSON + "\x00" + string(raw)
	}
	c.PayloadHash = payloadHash(c.ID, c.Kind, c.Integration, c.Version, c.Replicas, d.Version, string(d.Desired), assumedReplicas, hashed)
	if err := s.cfg.Store.CreateChange(ctx, store.Change{
		ID: c.ID, IntegrationID: c.Integration, Kind: c.Kind, Version: c.Version, Replicas: c.Replicas, Status: c.Status, Title: c.Title,
		Rationale: c.Rationale, PayloadHash: c.PayloadHash, AssumedVersion: d.Version, AssumedDesired: string(d.Desired),
		AssumedReplicas: assumedReplicas,
		Review:          string(raw), SessionID: c.SessionID, ToolUseID: c.ToolUseID, CreatedAt: c.CreatedAt,
		RequestedByKind: by.Kind, RequestedByID: by.User.ID, RequestedByName: by.User.Name, Replay: replayJSON,
	}); err != nil {
		return Change{}, err
	}
	s.log.Info("change request proposed", "change", c.ID, "integration", c.Integration, "kind", c.Kind, "session", c.SessionID,
		"requested_by", by.Kind, "user", by.User.ID)
	s.publish(c)
	return c, nil
}

// reviewDeploy reviews the deploy of version n: the diff against the
// deployed version, the new version's validation, tests and capabilities.
func (s *Service) reviewDeploy(ctx context.Context, d fleet.Detail, n int, r *Review) error {
	if n < 1 {
		return &RefusedError{Reason: "a deploy needs a version number, from 1"}
	}
	if n == d.Version {
		return &RefusedError{Reason: fmt.Sprintf("version %d of %s is deployed already", n, d.ID)}
	}
	next, err := s.cfg.Design.Version(ctx, d.ID, n)
	if errors.Is(err, design.ErrNotFound) {
		return &RefusedError{Reason: fmt.Sprintf("%s has no version %d: save a draft as a version first", d.ID, n)}
	}
	if err != nil {
		return err
	}
	r.FromVersion, r.ToVersion = d.Version, n
	validation, caps, err := s.cfg.Design.Check(ctx, next.Source)
	if err != nil {
		return err
	}
	if !validation.Valid {
		return &RefusedError{Reason: fmt.Sprintf("version %d of %s does not pass validation; fix it in a draft, save it and propose that version", n, d.ID)}
	}
	r.Validation = &validation
	tests, err := s.cfg.Design.Test(ctx, next.Source)
	var refused *design.RefusedError
	switch {
	case errors.As(err, &refused):
		// The workbench cannot run them: the review has no tests.
	case err != nil:
		return err
	default:
		r.Tests = &tests
	}
	r.Capabilities = caps
	if d.Version > 0 {
		deployed, err := s.cfg.Design.Version(ctx, d.ID, d.Version)
		if err != nil {
			return err
		}
		_, before, err := s.cfg.Design.Check(ctx, deployed.Source)
		if err != nil {
			return err
		}
		r.CapabilitiesAdded = added(before, caps)
		diff, err := s.cfg.Design.Diff(ctx, d.ID, strconv.Itoa(d.Version), strconv.Itoa(n))
		if err != nil {
			return err
		}
		if diff.Added > 0 || diff.Removed > 0 {
			bounded := Bound(diff)
			r.Diff = &bounded
		}
	} else {
		r.CapabilitiesAdded = slices.Clone(caps)
	}
	return nil
}

// The bounds of what a replay proposes, as a replay request takes them.
const maxReplayTitleRunes = 200

// reviewReplay reviews a replay: the state of the integration now and the
// dry run of the replay, made now, which an approval replays exactly. A
// replay that cannot be valid (no trace mode, a request out of bounds, a
// state that cannot be read, a dry run that says it need not or cannot be
// replayed) is not proposed. It returns the title.
func (s *Service) reviewReplay(ctx context.Context, d fleet.Detail, r *ReplayChange, review *Review) (string, error) {
	if s.cfg.Replayer == nil {
		return "", &RefusedError{Reason: "the Factory runs without trace mode: there is nothing to replay"}
	}
	if r == nil || r.TraceID == "" || r.State == "" {
		return "", &RefusedError{Reason: "a replay needs the trace and the state it continues from"}
	}
	report, err := s.cfg.Replayer.Plan(ctx, d.ID, r.TraceID, r.request())
	var te *trace.Error
	if errors.As(err, &te) {
		return "", &RefusedError{Reason: "not replayable: " + Untrusted(te.Detail)}
	}
	if err != nil {
		return "", err
	}
	it := report.Item
	switch {
	case it.Error != "":
		return "", &RefusedError{Reason: "the dry run says it cannot be replayed: " + Untrusted(it.Error)}
	case it.Skipped != "":
		return "", &RefusedError{Reason: "the dry run says it need not or must not be replayed: " + Untrusted(it.Skipped)}
	}
	review.DryRun = &it
	where := "after the step that made state " + nameOf(r.State)
	if r.From != "" {
		where = "at step " + nameOf(r.From)
		if r.After {
			where = "after step " + nameOf(r.From)
		}
	}
	// The message id and the flow come from the runtime: a title holds them
	// only when they are plain names, as the title reaches the model.
	title := fmt.Sprintf("Replay message %s of %s/%s %s", nameOf(it.MessageID), d.ID, nameOf(it.Flow), where)
	if utf8.RuneCountInString(title) > maxReplayTitleRunes {
		title = string([]rune(title)[:maxReplayTitleRunes-1]) + "…"
	}
	return title, nil
}

// reviewScale reviews a scale: the replicas from and to, and the scaling of
// the integration. A scale the fleet would refuse (more than one instance of
// a singleton, a number outside the bounds) or that changes nothing is not
// proposed.
func (s *Service) reviewScale(d fleet.Detail, replicas int, r *Review) error {
	var single *fleet.SingletonError
	var bounds *fleet.BoundsError
	switch err := s.cfg.Fleet.CheckScale(d.ID, replicas); {
	case errors.As(err, &single):
		return &RefusedError{Reason: fmt.Sprintf("%s is a singleton (%s): it cannot run more than one instance", d.ID, single.Reason)}
	case errors.As(err, &bounds):
		return &RefusedError{Reason: fmt.Sprintf("%d instances is outside the scaling bounds of %s, %d to %d", replicas, d.ID, bounds.Min, bounds.Max)}
	case err != nil:
		return err
	}
	if replicas == d.Replicas {
		return &RefusedError{Reason: fmt.Sprintf("%s is set to run %s already: there is nothing to scale", d.ID, instances(replicas))}
	}
	scaling := d.Scaling
	r.FromReplicas, r.ToReplicas, r.Scaling = d.Replicas, replicas, &scaling
	return nil
}

// instances says how many instances, in words.
func instances(n int) string {
	if n == 1 {
		return "1 instance"
	}
	return strconv.Itoa(n) + " instances"
}

// reviewPlay reviews the start of an integration: what would run (the
// deployed version, its validation and capabilities) and what it may touch
// that the version which ran last did not. What the workbench cannot make is
// left out; the proposal is made all the same.
func (s *Service) reviewPlay(ctx context.Context, d fleet.Detail, r *Review) {
	r.ToVersion = d.Version
	v, err := s.cfg.Design.Version(ctx, d.ID, d.Version)
	if err != nil {
		s.log.Warn("a review without the version", "integration", d.ID, "error", err)
		return
	}
	validation, caps, err := s.cfg.Design.Check(ctx, v.Source)
	if err != nil {
		s.log.Warn("a review without validation", "integration", d.ID, "error", err)
		return
	}
	r.Validation, r.Capabilities = &validation, caps
	r.CapabilitiesAdded = slices.Clone(caps)
	ran, ok, err := s.cfg.Fleet.LastRan(d.ID)
	if err != nil || !ok {
		return
	}
	if ran == d.Version {
		r.CapabilitiesAdded = []design.Capability{}
		return
	}
	before, err := s.cfg.Design.Version(ctx, d.ID, ran)
	if err != nil {
		return
	}
	if _, had, err := s.cfg.Design.Check(ctx, before.Source); err == nil {
		r.CapabilitiesAdded = added(had, caps)
	}
}

// The bounds of the diff of a review.
const (
	diffContext  = 3
	maxDiffLines = 2000
)

// Bound cuts a diff to what a review holds: the changed lines with at most
// 3 equal lines of context around each run, at most 2000 lines. Added and
// Removed stay the totals.
func Bound(d design.Diff) design.Diff {
	keep := make([]bool, len(d.Lines))
	for i, l := range d.Lines {
		if l.Op == dil.DiffEqual {
			continue
		}
		for j := max(0, i-diffContext); j <= min(len(d.Lines)-1, i+diffContext); j++ {
			keep[j] = true
		}
	}
	out := d
	out.Lines = make([]dil.DiffLine, 0)
	for i, l := range d.Lines {
		if !keep[i] {
			continue
		}
		if len(out.Lines) == maxDiffLines {
			out.Truncated = true
			break
		}
		out.Lines = append(out.Lines, l)
	}
	return out
}

// added returns the capabilities of after whose kind and target before does
// not have: a capability that moved to another step is not new.
func added(before, after []design.Capability) []design.Capability {
	had := make(map[string]bool, len(before))
	for _, c := range before {
		had[c.Kind+"\x00"+c.Target] = true
	}
	out := []design.Capability{}
	for _, c := range after {
		if !had[c.Kind+"\x00"+c.Target] {
			out = append(out, c)
		}
	}
	return out
}

// ByToolUse returns the change request a tool call of a conversation made,
// or ErrNotFound.
func (s *Service) ByToolUse(ctx context.Context, sessionID, toolUseID string) (Change, error) {
	row, err := s.cfg.Store.ChangeByToolUse(ctx, sessionID, toolUseID)
	if err != nil {
		return Change{}, err
	}
	return changeOf(row)
}

// Get returns a change request.
func (s *Service) Get(ctx context.Context, id string) (Change, error) {
	row, err := s.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, err
	}
	return changeOf(row)
}

// List returns change requests, newest first, at most MaxList.
func (s *Service) List(ctx context.Context, status, integration string) ([]Change, error) {
	rows, err := s.cfg.Store.Changes(ctx, store.ChangeFilter{Status: status, IntegrationID: integration, Limit: MaxList})
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(rows))
	for _, row := range rows {
		c, err := changeOf(row)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func changeOf(row store.Change) (Change, error) {
	c := Change{
		ID: row.ID, Integration: row.IntegrationID, Kind: row.Kind, Version: row.Version, Replicas: row.Replicas, Status: row.Status,
		Title: row.Title, Rationale: row.Rationale, PayloadHash: row.PayloadHash, SessionID: row.SessionID,
		ToolUseID: row.ToolUseID, CreatedAt: row.CreatedAt, DecidedAt: row.DecidedAt, Outcome: row.Outcome,
		RequestedBy: requesterOf(row), DecidedBy: decidedByOf(row),
	}
	if err := json.Unmarshal([]byte(row.Review), &c.Review); err != nil {
		return Change{}, fmt.Errorf("read the review of %s: %w", row.ID, err)
	}
	if row.Replay != "" {
		var r ReplayChange
		if err := json.Unmarshal([]byte(row.Replay), &r); err != nil {
			return Change{}, fmt.Errorf("read the replay of %s: %w", row.ID, err)
		}
		c.Replay = &r
	}
	if c.Review.Capabilities == nil {
		c.Review.Capabilities = []design.Capability{}
	}
	if c.Review.CapabilitiesAdded == nil {
		c.Review.CapabilitiesAdded = []design.Capability{}
	}
	return c, nil
}

// requesterFor is who proposes for the user a context acts for: the
// sentinel for the sentinel, else the assistant in a conversation of the
// user.
func requesterFor(u auth.User) Requester {
	if u.ID == auth.Sentinel.ID {
		return Requester{Kind: BySentinel}
	}
	return Requester{Kind: ByAssistant, User: u}
}

// requesterOf reads who proposed a stored change request: what is not
// kept reads as the assistant, for the user local.
func requesterOf(row store.Change) Requester {
	r := Requester{Kind: row.RequestedByKind, User: auth.User{ID: row.RequestedByID, Name: row.RequestedByName}}
	if r.Kind == "" {
		r.Kind = ByAssistant
	}
	if r.Kind == BySentinel {
		return Requester{Kind: BySentinel}
	}
	if r.User.ID == "" {
		r.User = auth.Local
	}
	if r.User.Name == "" {
		r.User.Name = r.User.ID
	}
	return r
}

// decidedByOf reads who decided a stored change request: zero while it is
// pending, the user local when it was decided but nobody was kept.
func decidedByOf(row store.Change) auth.User {
	if row.Status == StatusPending {
		return auth.User{}
	}
	u := auth.User{ID: row.DecidedByID, Name: row.DecidedByName}
	if u.ID == "" {
		return auth.Local
	}
	if u.Name == "" {
		u.Name = u.ID
	}
	return u
}

// pending returns a change request that waits for a decision, or a
// *ConflictError for one that does not.
func (s *Service) pending(ctx context.Context, id string) (Change, store.Change, error) {
	row, err := s.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, store.Change{}, err
	}
	c, err := changeOf(row)
	if err != nil {
		return Change{}, store.Change{}, err
	}
	if c.Status != StatusPending {
		return Change{}, store.Change{}, &ConflictError{Title: "The change request is decided", Detail: "it is " + c.Status + " already", Change: c}
	}
	return c, row, nil
}

// Approve approves a pending change request and executes it, when payloadHash
// is its hash and what it assumes of the integration still holds. A request
// that is decided, a hash that does not match and an integration that moved
// on are a *ConflictError; in the last case the request becomes stale. What
// it assumes is checked by the execution itself, under the lock every change
// of the integration takes, so that nothing changes it in between.
// Executing it can fail: the request is then failed, and no error. It goes
// on when the caller goes.
func (s *Service) Approve(ctx context.Context, id, hash string) (Change, error) {
	row, err := s.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, err
	}
	defer s.lock(row.IntegrationID)()
	c, row, err := s.pending(ctx, id)
	if err != nil {
		return Change{}, err
	}
	if hash != c.PayloadHash {
		return Change{}, &ConflictError{Title: "The payload hash does not match", Detail: "payloadHash is not the hash of this change request; reload it and decide again", Change: c}
	}
	// The approver of a replay that sets or removes headers sees what is
	// set: they need access to payloads.
	if c.Kind == KindReplay && c.Replay != nil && c.Replay.Corrects() {
		if id, _ := auth.FromContext(ctx); !id.HasPayloads() {
			return Change{}, ErrNeedsPayloads
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), executeTimeout)
	defer cancel()
	expect := fleet.Expect{Version: row.AssumedVersion, Desired: store.DesiredState(row.AssumedDesired)}
	status, outcome := StatusExecuted, ""
	switch c.Kind {
	case KindDeploy:
		_, err = s.cfg.Design.DeployIf(ctx, c.Integration, c.Version, &expect)
		outcome = fmt.Sprintf("Deployed %s v%d (replaced v%d).", c.Integration, c.Version, row.AssumedVersion)
	case KindPlay:
		_, err = s.cfg.Fleet.PlayIf(ctx, c.Integration, expect)
		outcome = fmt.Sprintf("Started %s.", c.Integration)
	case KindStop:
		_, err = s.cfg.Fleet.StopIf(ctx, c.Integration, expect)
		outcome = fmt.Sprintf("Stopped %s.", c.Integration)
	case KindReplay:
		// The plan of now must be the plan that was reviewed.
		if changed := s.replanned(ctx, c); changed != "" {
			decided, err := s.decide(ctx, c, StatusStale, "Not executed: "+changed+".")
			if err != nil {
				return Change{}, err
			}
			return Change{}, &ConflictError{Title: "The change request is stale", Detail: changed + "; nothing was replayed", Change: decided}
		}
		outcome, err = s.executeReplay(ctx, c)
		if err != nil {
			status, outcome = StatusFailed, outcome+" "+failure(err)
			s.log.Warn("an approved replay failed", "change", c.ID, "error", err)
			err = nil
		}
		return s.decide(ctx, c, status, outcome)
	case KindScale:
		// What a scale assumes is the replicas and the desired state.
		scaleExpect := fleet.Expect{Desired: expect.Desired, Replicas: row.AssumedReplicas}
		// The approver scales: when autoscaling was on, they turned it off.
		u := auth.Actor(ctx)
		_, err = s.cfg.Fleet.ScaleIf(fleet.WithActor(ctx, fleet.Actor{ID: u.ID, Name: u.Name}), c.Integration, c.Replicas, scaleExpect)
		outcome = fmt.Sprintf("Scaled %s from %d to %d instances.", c.Integration, row.AssumedReplicas, c.Replicas)
	default:
		err = fmt.Errorf("no kind %q", c.Kind)
	}
	var moved *fleet.MovedError
	var single *fleet.SingletonError
	var bounds *fleet.BoundsError
	missing := errors.Is(err, fleet.ErrNotFound) && !errors.As(err, new(*design.NotFoundError))
	if errors.As(err, &moved) || missing || errors.As(err, &single) || errors.As(err, &bounds) {
		reason := c.Integration + " does not exist any more"
		switch {
		case moved != nil:
			reason = moved.Reason
		case single != nil:
			reason = fmt.Sprintf("%s is a singleton now (%s)", c.Integration, single.Reason)
		case bounds != nil:
			reason = fmt.Sprintf("its scaling bounds are %d to %d now", bounds.Min, bounds.Max)
		}
		decided, err := s.decide(ctx, c, StatusStale, "Not executed: "+reason+".")
		if err != nil {
			return Change{}, err
		}
		return Change{}, &ConflictError{Title: "The change request is stale", Detail: reason + "; the change was not executed", Change: decided}
	}
	if err != nil {
		status, outcome = StatusFailed, "Approved, but it could not be executed: "+failure(err)
		s.log.Warn("an approved change request failed", "change", c.ID, "error", err)
	}
	return s.decide(ctx, c, status, outcome)
}

// executeReplay replays what an approved change request of kind replay
// planned: the state, the step it enters at and the headers, exactly as its
// review's dry run did. A state that can no longer be read fails it.
func (s *Service) executeReplay(ctx context.Context, c Change) (string, error) {
	if c.Replay == nil || s.cfg.Replayer == nil {
		return "Approved, but it could not be executed:", errors.New("the Factory runs without trace mode")
	}
	report, err := s.cfg.Replayer.Execute(ctx, c.Integration, c.Replay.TraceID, c.Replay.request())
	var te *trace.Error
	switch {
	case errors.As(err, &te) && (te.Code == trace.CodeExpired || te.Code == trace.CodeInstanceGone || te.Status == 404):
		return "Approved, but the state can no longer be read:", err
	case err != nil:
		return "Approved, but it could not be executed:", err
	}
	it := report.Item
	switch {
	case it.Outcome != "":
		// It ran: executed, whatever came of it (a message that failed
		// again too).
		outcome := fmt.Sprintf("Replayed message %s of %s: %s", nameOf(it.MessageID), c.Integration, nameOf(it.Outcome))
		if it.Steps > 0 {
			outcome += fmt.Sprintf(" after %d steps", it.Steps)
		}
		return outcome + ".", nil
	case it.Error != "":
		return "Approved, but it could not be replayed:", errors.New(Untrusted(it.Error))
	case it.Skipped != "":
		return "Approved, but it was not replayed:", errors.New(Untrusted(it.Skipped))
	}
	return "Approved, but the runtime says nothing of it:", errors.New("no outcome")
}

// replanned plans an approved replay again and says what changed against
// the dry run its review holds ("" when nothing did): another step, state,
// flow or way in, new warnings, or a plan that now refuses or skips it.
func (s *Service) replanned(ctx context.Context, c Change) string {
	if c.Replay == nil || s.cfg.Replayer == nil || c.Review.DryRun == nil {
		return ""
	}
	report, err := s.cfg.Replayer.Plan(ctx, c.Integration, c.Replay.TraceID, c.Replay.request())
	if err != nil {
		// What cannot be planned is the execution's to report.
		return ""
	}
	was, now := c.Review.DryRun, report.Item
	switch {
	case now.Error != "":
		return "the replay cannot be made now: " + Untrusted(now.Error)
	case now.Skipped != "":
		return "the replay need not or must not be made now: " + Untrusted(now.Skipped)
	case now.Flow != was.Flow:
		return "it would enter flow " + Untrusted(now.Flow) + ", not " + Untrusted(was.Flow)
	case now.Step != was.Step || now.After != was.After:
		return "it would enter at step " + Untrusted(now.Step) + " (after: " + strconv.FormatBool(now.After) + "), not at " +
			Untrusted(was.Step) + " (after: " + strconv.FormatBool(was.After) + ")"
	case now.State != was.State:
		return "it would be put together from state " + Untrusted(now.State) + ", not " + Untrusted(was.State)
	case !slices.Equal(now.Warnings, was.Warnings):
		return "its warnings changed: " + Untrusted(strings.Join(now.Warnings, "; "))
	}
	return ""
}

// ErrNeedsPayloads is the error of an approval of a replay that sets or
// removes headers by someone without access to payloads.
var ErrNeedsPayloads = errors.New("needs access to payloads")

// Untrusted is text from a runtime in a title, a reason or an outcome, which
// reach the assistant: marked {"untrusted": ...} as the assistant's tools
// mark such text, and cut to 500 characters.
func Untrusted(text string) string {
	if len([]rune(text)) > MaxReasonRunes {
		text = string([]rune(text)[:MaxReasonRunes-1]) + "…"
	}
	raw, _ := json.Marshal(struct {
		Text string `json:"untrusted"`
	}{text})
	return string(raw)
}

// plainName is what a name from a runtime is when it is no more than a
// name.
var plainName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/@+-]{0,99}$`)

// nameOf is a name from a runtime as it is when it is a plain name, and
// marked as untrusted otherwise.
func nameOf(s string) string {
	if plainName.MatchString(s) {
		return s
	}
	return Untrusted(s)
}

// failure says in one line why executing a change failed.
func failure(err error) string {
	var invalid *design.InvalidError
	var missing *design.NotFoundError
	var conflict *design.ConflictError
	switch {
	case errors.As(err, &invalid):
		return "the version does not pass validation."
	case errors.As(err, &missing):
		return missing.What + "."
	case errors.As(err, &conflict):
		return conflict.Title + "."
	case errors.Is(err, design.ErrUnavailable):
		return "the workbench cannot be reached; propose it again later."
	case errors.Is(err, design.ErrTimeout):
		return "the workbench took too long."
	case errors.As(err, new(*trace.Error)):
		var te *trace.Error
		errors.As(err, &te)
		return Untrusted(orchestrator.OneLine(te.Detail)) + "."
	case strings.HasPrefix(err.Error(), "no outcome"):
		return "it reported no outcome."
	default:
		return orchestrator.OneLine(err.Error())
	}
}

// Reject rejects a pending change request. A request that is decided is a
// *ConflictError.
func (s *Service) Reject(ctx context.Context, id, reason string) (Change, error) {
	row, err := s.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, err
	}
	defer s.lock(row.IntegrationID)()
	c, _, err := s.pending(ctx, id)
	if err != nil {
		return Change{}, err
	}
	outcome := "Rejected by a human."
	if reason = strings.TrimSpace(orchestrator.OneLine(reason)); reason != "" {
		outcome = "Rejected by a human: " + reason
	}
	return s.decide(ctx, c, StatusRejected, outcome)
}

// decide stores a decision, tells every page and the conversation that
// proposed the change, and writes the audit line.
func (s *Service) decide(ctx context.Context, c Change, status, outcome string) (Change, error) {
	// What follows is done whether or not the caller still waits.
	ctx = context.WithoutCancel(ctx)
	at := s.now()
	by := auth.Actor(ctx)
	if err := s.cfg.Store.DecideChangeBy(ctx, c.ID, status, outcome, at, by.ID, by.Name); err != nil {
		if errors.Is(err, store.ErrDecided) {
			return Change{}, &ConflictError{Title: "The change request is decided", Detail: "it was decided meanwhile", Change: c}
		}
		return Change{}, err
	}
	c.Status, c.Outcome, c.DecidedAt, c.DecidedBy = status, outcome, at, by
	s.log.Info("audit", "kind", "decision", "change", c.ID, "integration", c.Integration, "change_kind", c.Kind,
		"outcome", status, "session", c.SessionID, "user", by.ID)
	if err := s.cfg.Store.Audit(ctx, store.AuditEntry{At: at, Kind: "decision", SessionID: c.SessionID, ChangeID: c.ID, Outcome: status,
		UserID: by.ID}); err != nil {
		s.log.Error("audit line not written", "change", c.ID, "error", err)
	}
	if c.SessionID != "" {
		note := store.ChatMessage{
			ID: noteID(), Role: store.RoleNote, CreatedAt: at,
			Text: fmt.Sprintf("Change request %s (%s) is %s. %s", c.ID, c.Title, status, outcome),
		}
		err := s.cfg.Store.AppendMessage(ctx, c.SessionID, note)
		switch {
		case err == nil:
			if s.cfg.Noted != nil {
				s.cfg.Noted(ctx, c.SessionID)
			}
		case !errors.Is(err, store.ErrNotFound):
			s.log.Error("the conversation was not told of a decision", "change", c.ID, "error", err)
		}
	}
	s.publish(c)
	return c, nil
}

func noteID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return "msg-" + hex.EncodeToString(b)
}

func (s *Service) publish(c Change) {
	if s.cfg.Publisher != nil {
		s.cfg.Publisher.PublishChange(c)
	}
}
