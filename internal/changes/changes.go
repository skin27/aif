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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// The kinds of a change.
const (
	KindDeploy = "deploy"
	KindPlay   = "play"
	KindStop   = "stop"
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
	Status      string
	Title       string
	Rationale   string
	PayloadHash string
	Review      Review
	SessionID   string
	CreatedAt   time.Time
	DecidedAt   time.Time // zero while pending
	Outcome     string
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
}

// Proposal is a change the assistant proposes.
type Proposal struct {
	Kind        string
	Integration string
	Version     int // for a deploy
	Rationale   string
	SessionID   string
}

// Fleet is what the service needs of the fleet.
type Fleet interface {
	Get(id string) (fleet.Detail, error)
	Play(ctx context.Context, id string) (fleet.Summary, error)
	Stop(ctx context.Context, id string) (fleet.Summary, error)
}

// Design is what the service needs of the Design mode.
type Design interface {
	Version(ctx context.Context, id string, number int) (design.Version, error)
	Diff(ctx context.Context, id, from, to string) (design.Diff, error)
	Check(ctx context.Context, source string) (design.Validation, []design.Capability, error)
	Test(ctx context.Context, source string) (design.TestReport, error)
	Deploy(ctx context.Context, id string, number int) (fleet.Summary, error)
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
	// Noted, when set, is called once a decision's note is in the
	// conversation that proposed the change, before the change is published.
	Noted  func(ctx context.Context, sessionID string)
	Logger *slog.Logger     // default slog.Default()
	Now    func() time.Time // default time.Now
}

// Service keeps the change requests. Decisions are taken one at a time.
type Service struct {
	cfg Config
	log *slog.Logger

	deciding sync.Mutex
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
	return &Service{cfg: cfg, log: cfg.Logger}, nil
}

// SetPublisher sets who is told of change requests, before the service is
// used.
func (s *Service) SetPublisher(p Publisher) { s.cfg.Publisher = p }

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

// payloadHash is the hash of what a change would execute and of what it
// assumes of the integration. The id makes it the hash of one request.
func payloadHash(id, kind, integration string, version, assumedVersion int, assumedDesired string) string {
	h := sha256.New()
	for _, part := range []string{"aif-change-v1", id, kind, integration, strconv.Itoa(version), strconv.Itoa(assumedVersion), assumedDesired} {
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
	c := Change{
		ID: newID(), Integration: p.Integration, Kind: p.Kind, Status: StatusPending,
		Rationale: p.Rationale, SessionID: p.SessionID, CreatedAt: s.now(),
	}
	review := Review{State: d.State, Capabilities: []design.Capability{}, CapabilitiesAdded: []design.Capability{}}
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
		c.Title = fmt.Sprintf("Start %s (v%d)", d.ID, d.Version)
	case KindStop:
		if d.Desired == store.DesiredStopped {
			return Change{}, &RefusedError{Reason: fmt.Sprintf("%s is stopped already: there is nothing to stop", d.ID)}
		}
		c.Title = fmt.Sprintf("Stop %s (v%d)", d.ID, d.Version)
	default:
		return Change{}, fmt.Errorf("changes: no kind %q", p.Kind)
	}
	c.Review = review
	c.PayloadHash = payloadHash(c.ID, c.Kind, c.Integration, c.Version, d.Version, string(d.Desired))
	raw, err := json.Marshal(review)
	if err != nil {
		return Change{}, fmt.Errorf("encode the review: %w", err)
	}
	if err := s.cfg.Store.CreateChange(ctx, store.Change{
		ID: c.ID, IntegrationID: c.Integration, Kind: c.Kind, Version: c.Version, Status: c.Status, Title: c.Title,
		Rationale: c.Rationale, PayloadHash: c.PayloadHash, AssumedVersion: d.Version, AssumedDesired: string(d.Desired),
		Review: string(raw), SessionID: c.SessionID, CreatedAt: c.CreatedAt,
	}); err != nil {
		return Change{}, err
	}
	s.log.Info("change request proposed", "change", c.ID, "integration", c.Integration, "kind", c.Kind, "session", c.SessionID)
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
		// The workbench cannot run them: the review says there are none it ran.
		tests = design.TestReport{Results: []design.TestResult{}}
	case err != nil:
		return err
	}
	r.Tests = &tests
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
			r.Diff = &diff
		}
	} else {
		r.CapabilitiesAdded = slices.Clone(caps)
	}
	return nil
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
		ID: row.ID, Integration: row.IntegrationID, Kind: row.Kind, Version: row.Version, Status: row.Status,
		Title: row.Title, Rationale: row.Rationale, PayloadHash: row.PayloadHash, SessionID: row.SessionID,
		CreatedAt: row.CreatedAt, DecidedAt: row.DecidedAt, Outcome: row.Outcome,
	}
	if err := json.Unmarshal([]byte(row.Review), &c.Review); err != nil {
		return Change{}, fmt.Errorf("read the review of %s: %w", row.ID, err)
	}
	if c.Review.Capabilities == nil {
		c.Review.Capabilities = []design.Capability{}
	}
	if c.Review.CapabilitiesAdded == nil {
		c.Review.CapabilitiesAdded = []design.Capability{}
	}
	return c, nil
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
// on are a *ConflictError; in the last case the request becomes stale.
// Executing it can fail: the request is then failed, and no error.
func (s *Service) Approve(ctx context.Context, id, hash string) (Change, error) {
	s.deciding.Lock()
	defer s.deciding.Unlock()
	c, row, err := s.pending(ctx, id)
	if err != nil {
		return Change{}, err
	}
	if hash != c.PayloadHash {
		return Change{}, &ConflictError{Title: "The payload hash does not match", Detail: "payloadHash is not the hash of this change request; reload it and decide again", Change: c}
	}
	d, err := s.cfg.Fleet.Get(c.Integration)
	moved := ""
	switch {
	case errors.Is(err, fleet.ErrNotFound):
		moved = c.Integration + " does not exist any more"
	case err != nil:
		return Change{}, err
	case d.Version != row.AssumedVersion:
		moved = fmt.Sprintf("the deployed version of %s is v%d now, not v%d", c.Integration, d.Version, row.AssumedVersion)
	case string(d.Desired) != row.AssumedDesired:
		moved = fmt.Sprintf("%s is set to %s now, not %s", c.Integration, d.Desired, row.AssumedDesired)
	}
	if moved != "" {
		decided, err := s.decide(ctx, c, StatusStale, "Not executed: "+moved+".")
		if err != nil {
			return Change{}, err
		}
		return Change{}, &ConflictError{Title: "The change request is stale", Detail: moved + "; the change was not executed", Change: decided}
	}
	status, outcome := StatusExecuted, ""
	switch c.Kind {
	case KindDeploy:
		_, err = s.cfg.Design.Deploy(ctx, c.Integration, c.Version)
		outcome = fmt.Sprintf("Deployed %s v%d (replaced v%d).", c.Integration, c.Version, row.AssumedVersion)
	case KindPlay:
		_, err = s.cfg.Fleet.Play(ctx, c.Integration)
		outcome = fmt.Sprintf("Started %s.", c.Integration)
	case KindStop:
		_, err = s.cfg.Fleet.Stop(ctx, c.Integration)
		outcome = fmt.Sprintf("Stopped %s.", c.Integration)
	default:
		err = fmt.Errorf("no kind %q", c.Kind)
	}
	if err != nil {
		status, outcome = StatusFailed, "Approved, but it could not be executed: "+failure(err)
		s.log.Warn("an approved change request failed", "change", c.ID, "error", err)
	}
	return s.decide(ctx, c, status, outcome)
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
	default:
		return orchestrator.OneLine(err.Error())
	}
}

// Reject rejects a pending change request. A request that is decided is a
// *ConflictError.
func (s *Service) Reject(ctx context.Context, id, reason string) (Change, error) {
	s.deciding.Lock()
	defer s.deciding.Unlock()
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
	if err := s.cfg.Store.DecideChange(ctx, c.ID, status, outcome, at); err != nil {
		if errors.Is(err, store.ErrDecided) {
			return Change{}, &ConflictError{Title: "The change request is decided", Detail: "it was decided meanwhile", Change: c}
		}
		return Change{}, err
	}
	c.Status, c.Outcome, c.DecidedAt = status, outcome, at
	s.log.Info("audit", "kind", "decision", "change", c.ID, "integration", c.Integration, "change_kind", c.Kind,
		"outcome", status, "session", c.SessionID)
	if err := s.cfg.Store.Audit(ctx, store.AuditEntry{At: at, Kind: "decision", SessionID: c.SessionID, ChangeID: c.ID, Outcome: status}); err != nil {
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
