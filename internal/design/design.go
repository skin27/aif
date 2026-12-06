// Package design is the Design mode of the Factory: the versions of an
// integration, its draft with validation and edits, the graph and the diff
// of documents, deployment of a version, notes, and the step catalog. It
// asks the workbench for everything that needs DIF, keeps what it learns in
// the store, and tells the fleet what changes a tile.
package design

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

// Fleet is what the service needs of the fleet.
type Fleet interface {
	Get(id string) (fleet.Detail, error)
	Create(ctx context.Context, n fleet.NewIntegration) (fleet.Detail, error)
	DeployIf(ctx context.Context, id string, version int, expect *fleet.Expect) (fleet.Summary, error)
	SetEntryFlows(id string, version int, flows []string) (countsAll bool)
	// SetScaling records the scaling class of a version, once it is known.
	SetScaling(id string, version int, scaling, reason string)
	// SetCapabilities records the manifest of a version, once it is known.
	SetCapabilities(id string, version int, caps []store.Capability)
	VersionAdded(id string, latest int, flows []string)
	DraftChanged(id string, has bool)
}

// Config holds what a Service is made of. Store, Workbench and Fleet are
// required.
type Config struct {
	Store     store.Store
	Workbench workbench.Workbench
	Fleet     Fleet
	// Runtime keeps the manifests of versions derived before they were
	// kept; default Store, when it is one.
	Runtime store.Runtime
	// RetryInterval is how often what Prime could not derive is tried
	// again (see Run). Default 30s.
	RetryInterval time.Duration
	Logger        *slog.Logger     // default slog.Default()
	Now           func() time.Time // default time.Now
}

// Service is the Design mode. Its methods are safe for concurrent use; the
// operations that change the draft or the deployed version of one
// integration run one at a time.
type Service struct {
	cfg Config
	log *slog.Logger

	mu    sync.Mutex
	locks map[string]chan struct{} // per integration; never removed, as integrations are not
	// retry are the versions the fleet runs by that Prime could not
	// derive; Run tries them again.
	retry map[versionKey]struct{}
}

// New returns a Service.
func New(cfg Config) (*Service, error) {
	if cfg.Store == nil || cfg.Workbench == nil || cfg.Fleet == nil {
		return nil, errors.New("design: store, workbench and fleet are required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.RetryInterval <= 0 {
		cfg.RetryInterval = DefaultRetryInterval
	}
	return &Service{cfg: cfg, log: cfg.Logger, locks: make(map[string]chan struct{})}, nil
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Millisecond) }

// lock takes the turn of an integration, waiting for it until ctx is done.
// It is a NotFoundError for an integration that does not exist, which gets
// no turn: the turns are kept for as long as the Service lives, and only
// integrations, which are never deleted, have one.
func (s *Service) lock(ctx context.Context, id string) (unlock func(), err error) {
	if _, err := s.integration(id); err != nil {
		return nil, err
	}
	s.mu.Lock()
	turn, ok := s.locks[id]
	if !ok {
		turn = make(chan struct{}, 1)
		s.locks[id] = turn
	}
	s.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another change of %s: %w", id, ctx.Err())
	}
}

// ErrNotFound is wrapped by every error for something that does not exist:
// an integration, a version, a draft, a step of the catalog.
var ErrNotFound = store.ErrNotFound

// ErrUnavailable is wrapped by the error of an operation that needs the
// workbench when it cannot be reached.
var ErrUnavailable = workbench.ErrUnavailable

// ErrTimeout is wrapped by the error of an operation the workbench did not
// finish in time.
var ErrTimeout = workbench.ErrTimeout

// ErrTooLarge is wrapped by the error for a document that is too large: over
// MaxSourceBytes, or more than the workbench takes.
var ErrTooLarge = workbench.ErrTooLarge

// NotFoundError says what does not exist, in words a client may read.
// Code tells a client which case it is, where one is defined (CodeNoDraft).
type NotFoundError struct {
	What string
	Code string
}

func (e *NotFoundError) Error() string { return e.What }

// Is makes a NotFoundError an ErrNotFound.
func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

func notFound(format string, a ...any) error { return &NotFoundError{What: fmt.Sprintf(format, a...)} }

// InvalidError is a document refused because it does not pass validation.
type InvalidError struct {
	Validation Validation
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("the document does not pass validation (%d diagnostics)", len(e.Validation.Diagnostics))
}

// ConflictError is a change refused because of the state it would change:
// Title says which, in words a client may read.
type ConflictError struct {
	Title  string
	Detail string
	Code   string // CodeStaleBase or CodeNoChange; "" for the rest
}

func (e *ConflictError) Error() string { return e.Title + ": " + e.Detail }

// The codes of api/openapi.yaml's Problem that the Design mode decides.
const (
	CodeNoDraft  = "no-draft"
	CodeStale    = "stale-base"
	CodeNoChange = "no-change"
)

// The titles of a ConflictError.
const (
	TitleStale     = "The draft is not based on the latest version"
	TitleUnchanged = "The draft does not differ from its base version"
	TitleUnparsed  = "The draft does not parse"
)

// RefusedError is a request that names something the document does not
// have, or that the workbench cannot do for it. Detail may quote the
// workbench, which is data for the client; Error leaves it out, so that it
// never reaches a log.
type RefusedError struct {
	Op     string
	Detail string
}

func (e *RefusedError) Error() string { return e.Op }
