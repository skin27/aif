// Package sentinel is the sentinel of the Factory: a scheduled run of the
// assistant that triages the fleet. A run first looks, without the model,
// for the integrations that need a look (failing, degraded, backed up); when
// there are none it ends there. Otherwise it is a conversation of its own in
// which the assistant, with the read tools, set_note and the mutate tools,
// looks closer, leaves notes and proposes changes that a human decides. It
// acts as {id: sentinel, name: sentinel} and approves nothing.
package sentinel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// The defaults and bounds of the sentinel, as api/openapi.yaml describes it.
const (
	DefaultInterval = store.DefaultSentinelInterval // minutes
	MinInterval     = 5
	MaxInterval     = 1440
	// Retention is how long the conversation of a run is kept.
	Retention = 7 * 24 * time.Hour
	// BackedUpMinutes is how many minutes in a row an integration must be
	// backed up to be found.
	BackedUpMinutes = 5
	// BackedUpThreshold is the most messages in flight per ready instance
	// that is not backed up, when autoscaling is off; with it on, twice its
	// target.
	BackedUpThreshold = 100
	// DefaultTick is how often the scheduler looks whether a run is due.
	DefaultTick = 15 * time.Second
)

// The results of an Outcome.
const (
	ResultTriaged     = "triaged"
	ResultIdle        = "idle"
	ResultUnavailable = "unavailable"
	ResultFailed      = "failed"
)

// Fleet is what the sentinel looks at.
type Fleet interface {
	List() []fleet.Summary
	Backlog(id string, minutes int) ([]float64, error)
}

// Assistant runs the sentinel's conversation.
type Assistant interface {
	Status(ctx context.Context) agent.Status
	RunSentinel(ctx context.Context, title string, findings []agent.Finding, mark func(ctx context.Context, sessionID string) error) (agent.SentinelOutcome, error)
	DeleteSession(ctx context.Context, id string) error
}

// Store keeps the sentinel's schedule and runs.
type Store interface {
	SentinelSettings(ctx context.Context) (store.SentinelSettings, error)
	SetSentinelSettings(ctx context.Context, s store.SentinelSettings) error
	PutSentinelRun(ctx context.Context, r store.SentinelRun) error
	LastSentinelRun(ctx context.Context) (store.SentinelRun, error)
	LastSentinelSession(ctx context.Context) (string, error)
	ExpireSentinelRuns(ctx context.Context, before time.Time) ([]string, error)
}

// Publisher is told of the sentinel whenever a run starts or ends, or its
// settings change. Publish must not block.
type Publisher interface {
	PublishSentinel(s Status)
}

// Config holds what a Sentinel is made of. Store, Fleet and Assistant are
// required.
type Config struct {
	Store     Store
	Fleet     Fleet
	Assistant Assistant
	Publisher Publisher // may be nil
	// Expired is told of the conversations of old runs that were deleted;
	// may be nil.
	Expired func(sessionIDs []string)
	// Tick is how often the scheduler looks whether a run is due. Default
	// 15s.
	Tick   time.Duration
	Logger *slog.Logger     // default slog.Default()
	Now    func() time.Time // default time.Now
}

// Outcome is what a run did; see SentinelOutcome in api/openapi.yaml.
type Outcome struct {
	Result       string
	Detail       string
	Integrations []string
	Notes        int
	Changes      []string
}

// Status is the sentinel's settings and what it did last; see
// SentinelStatus in api/openapi.yaml. A zero time means never.
type Status struct {
	Enabled         bool
	IntervalMinutes int
	Running         bool
	LastRunAt       time.Time
	NextRunAt       time.Time
	LastOutcome     *Outcome // nil before the first run that ended
	SessionID       string   // "" when no run has a conversation
}

// UnavailableError refuses a run now: the assistant cannot answer.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return "the assistant is not available: " + e.Reason }

// ErrInvalidInterval is wrapped by the error of Set for an interval out of
// bounds.
var ErrInvalidInterval = errors.New("the interval must be a whole number of minutes from 5 to 1440")

// Sentinel is the sentinel. Its methods are safe for concurrent use.
type Sentinel struct {
	cfg Config
	log *slog.Logger

	ctx    context.Context // the Factory's lifetime: runs run on it
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu          sync.Mutex
	settings    store.SentinelSettings
	running     bool
	lastRunAt   time.Time
	lastOutcome *Outcome
	closed      bool
}

// New returns the sentinel, with its schedule and last run as the store
// keeps them. A run that was running when the Factory stopped is recorded as
// failed.
func New(ctx context.Context, cfg Config) (*Sentinel, error) {
	if cfg.Store == nil || cfg.Fleet == nil || cfg.Assistant == nil {
		return nil, errors.New("sentinel: store, fleet and assistant are required")
	}
	if cfg.Tick <= 0 {
		cfg.Tick = DefaultTick
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	settings, err := cfg.Store.SentinelSettings(ctx)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(context.Background())
	s := &Sentinel{cfg: cfg, log: cfg.Logger.With("component", "sentinel"), ctx: runCtx, cancel: cancel, settings: settings}
	last, err := cfg.Store.LastSentinelRun(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		cancel()
		return nil, err
	default:
		s.lastRunAt = last.StartedAt
		if last.EndedAt.IsZero() {
			last.EndedAt, last.Result, last.Detail = s.now(), ResultFailed, "the Factory stopped during the run"
			if err := cfg.Store.PutSentinelRun(ctx, last); err != nil {
				cancel()
				return nil, err
			}
		}
		s.lastOutcome = outcomeOf(last)
	}
	return s, nil
}

func (s *Sentinel) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Millisecond) }

func outcomeOf(r store.SentinelRun) *Outcome {
	return &Outcome{Result: r.Result, Detail: r.Detail, Integrations: nonNil(r.Integrations), Notes: r.Notes, Changes: nonNil(r.Changes)}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

// Status returns the sentinel as it is now.
func (s *Sentinel) Status(ctx context.Context) (Status, error) {
	session, err := s.cfg.Store.LastSentinelSession(ctx)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(session), nil
}

func (s *Sentinel) statusLocked(session string) Status {
	st := Status{
		Enabled: s.settings.Enabled, IntervalMinutes: s.settings.IntervalMinutes, Running: s.running,
		LastRunAt: s.lastRunAt, SessionID: session,
	}
	if s.settings.Enabled {
		st.NextRunAt = s.settings.NextRunAt
	}
	if s.lastOutcome != nil {
		o := *s.lastOutcome
		o.Integrations, o.Changes = slices.Clone(o.Integrations), slices.Clone(o.Changes)
		st.LastOutcome = &o
	}
	return st
}

// publish tells the publisher of the sentinel as it is now.
func (s *Sentinel) publish() {
	if s.cfg.Publisher == nil {
		return
	}
	st, err := s.Status(context.Background())
	if err != nil {
		s.log.Warn("the sentinel's status was not read", "error", err)
		return
	}
	s.cfg.Publisher.PublishSentinel(st)
}

// Set turns the sentinel on or off and sets how often it runs. Turning it
// on, or changing the interval, schedules the next run one interval from
// now; turning it off cancels the next run, not one that runs.
func (s *Sentinel) Set(ctx context.Context, enabled bool, intervalMinutes int) (Status, error) {
	if intervalMinutes < MinInterval || intervalMinutes > MaxInterval {
		return Status{}, ErrInvalidInterval
	}
	now := s.now()
	s.mu.Lock()
	next := s.settings
	next.Enabled, next.IntervalMinutes = enabled, intervalMinutes
	switch {
	case !enabled:
		next.NextRunAt = time.Time{}
	case !s.settings.Enabled || s.settings.IntervalMinutes != intervalMinutes || s.settings.NextRunAt.IsZero():
		next.NextRunAt = now.Add(time.Duration(intervalMinutes) * time.Minute)
	}
	s.mu.Unlock()
	if err := s.cfg.Store.SetSentinelSettings(ctx, next); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	s.settings = next
	s.mu.Unlock()
	s.log.Info("sentinel set", "enabled", enabled, "interval_minutes", intervalMinutes)
	s.publish()
	return s.Status(ctx)
}

// RunNow starts a run now, also when the sentinel is off; the schedule does
// not change. When a run runs already, nothing more starts. Without a model
// that can answer it is refused with an *UnavailableError.
func (s *Sentinel) RunNow(ctx context.Context) (Status, error) {
	if st := s.cfg.Assistant.Status(ctx); !st.Available {
		return Status{}, &UnavailableError{Reason: st.Reason}
	}
	if _, err := s.start(); err != nil {
		return Status{}, err
	}
	return s.Status(ctx)
}

// start starts a run in the background, unless one runs; it reports
// whether it started one.
func (s *Sentinel) start() (bool, error) {
	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false, errors.New("the sentinel is stopping")
	}
	if s.running {
		s.mu.Unlock()
		return false, nil
	}
	s.running, s.lastRunAt = true, now
	s.wg.Add(1)
	s.mu.Unlock()
	run := store.SentinelRun{ID: newID(), StartedAt: now}
	if err := s.cfg.Store.PutSentinelRun(s.ctx, run); err != nil {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		s.wg.Done()
		return false, err
	}
	s.publish()
	go func() {
		defer s.wg.Done()
		s.run(run)
	}()
	return true, nil
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return "sr-" + hex.EncodeToString(b)
}

// run runs the sentinel once and records what it did.
func (s *Sentinel) run(r store.SentinelRun) {
	ctx := s.ctx
	findings := s.look()
	r.Integrations = make([]string, 0, len(findings))
	for _, f := range findings {
		r.Integrations = append(r.Integrations, f.Integration)
	}
	log := s.log.With("run", r.ID)
	if len(findings) == 0 {
		r.Result = ResultIdle
	} else {
		title := "Sentinel " + r.StartedAt.Format("2006-01-02 15:04") + " UTC"
		mark := func(ctx context.Context, sessionID string) error {
			r.SessionID = sessionID
			return s.cfg.Store.PutSentinelRun(ctx, r)
		}
		out, err := s.cfg.Assistant.RunSentinel(ctx, title, findings, mark)
		r.Notes, r.Changes = out.Notes, out.Changes
		switch {
		case err != nil:
			r.Result, r.Detail = ResultFailed, orchestrator.OneLine(err.Error())
		case out.Unavailable:
			r.Result, r.Detail = ResultUnavailable, orchestrator.OneLine(out.Reason)
			if r.Detail == "" {
				r.Detail = "the assistant cannot answer"
			}
			if out.SessionID != "" && out.Notes == 0 && len(out.Changes) == 0 {
				// Its API could not be reached: the run makes no
				// conversation, as one without credentials makes none.
				if err := s.cfg.Assistant.DeleteSession(context.WithoutCancel(ctx), out.SessionID); err != nil {
					log.Warn("the conversation of an unavailable run was not deleted", "error", err)
				}
				r.SessionID = ""
			}
		case out.StopReason == agent.StopError:
			r.Result, r.Detail = ResultFailed, orchestrator.OneLine(out.Error)
			if r.Detail == "" {
				r.Detail = "the turn ended with an error"
			}
		default:
			r.Result = ResultTriaged
		}
	}
	r.EndedAt = s.now()
	if err := s.cfg.Store.PutSentinelRun(context.WithoutCancel(ctx), r); err != nil {
		log.Error("the sentinel's run was not recorded", "error", err)
	}
	s.mu.Lock()
	s.running = false
	s.lastOutcome = outcomeOf(r)
	s.mu.Unlock()
	log.Info("sentinel run ended", "result", r.Result, "integrations", len(r.Integrations), "notes", r.Notes, "changes", len(r.Changes))
	s.publish()
}

// look finds, without the model, the integrations that need a look:
// failing, degraded, or backed up (in each of the last 5 minutes, the most
// messages in flight per ready instance was above twice the autoscaling
// target when autoscaling is on, 100 otherwise).
func (s *Sentinel) look() []agent.Finding {
	var out []agent.Finding
	for _, sum := range s.cfg.Fleet.List() {
		switch sum.State {
		case fleet.StateFailed:
			out = append(out, agent.Finding{Integration: sum.ID, What: "failing", Reason: sum.Reason})
			continue
		case fleet.StateDegraded:
			out = append(out, agent.Finding{Integration: sum.ID, What: "degraded", Reason: sum.Reason})
			continue
		}
		if sum.Desired != store.DesiredRunning {
			continue
		}
		threshold := float64(BackedUpThreshold)
		if a := sum.Scaling.Autoscale; a.Enabled {
			threshold = 2 * float64(a.TargetInFlight)
		}
		minutes, err := s.cfg.Fleet.Backlog(sum.ID, BackedUpMinutes)
		if err != nil || len(minutes) < BackedUpMinutes {
			continue
		}
		backedUp := true
		parts := make([]string, 0, len(minutes))
		for _, m := range minutes {
			backedUp = backedUp && m > threshold
			parts = append(parts, strconv.FormatFloat(m, 'f', -1, 64))
		}
		if backedUp {
			out = append(out, agent.Finding{Integration: sum.ID, What: "backed up", Reason: fmt.Sprintf(
				"the most messages in flight per ready instance in each of the last %d minutes: %s, above %s",
				BackedUpMinutes, strings.Join(parts, ", "), strconv.FormatFloat(threshold, 'f', -1, 64))})
		}
	}
	return out
}

// Run starts the runs that are due and deletes old ones, every Tick, until
// ctx is done. Close waits for a run that runs.
func (s *Sentinel) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Tick(ctx)
		}
	}
}

// Tick starts the run that is due, if one is, and deletes the conversations
// of runs older than Retention. The scheduler calls it; a test calls it with
// its clock.
func (s *Sentinel) Tick(ctx context.Context) {
	now := s.now()
	s.mu.Lock()
	due := s.settings.Enabled && !s.settings.NextRunAt.IsZero() && !now.Before(s.settings.NextRunAt)
	next := s.settings
	if due {
		next.NextRunAt = now.Add(time.Duration(s.settings.IntervalMinutes) * time.Minute)
	}
	s.mu.Unlock()
	if due {
		if err := s.cfg.Store.SetSentinelSettings(ctx, next); err != nil {
			s.log.Error("the sentinel's next run was not scheduled", "error", err)
		} else {
			s.mu.Lock()
			s.settings = next
			s.mu.Unlock()
			if started, err := s.start(); err != nil {
				s.log.Error("a scheduled run did not start", "error", err)
			} else if !started {
				s.log.Info("a scheduled run was skipped: one runs already")
				s.publish()
			}
		}
	}
	deleted, err := s.cfg.Store.ExpireSentinelRuns(ctx, now.Add(-Retention))
	if err != nil {
		s.log.Warn("old sentinel runs not deleted", "error", err)
		return
	}
	if len(deleted) > 0 {
		s.log.Info("old sentinel runs deleted", "conversations", len(deleted))
		if s.cfg.Expired != nil {
			s.cfg.Expired(deleted)
		}
	}
}

// Close stops starting runs and waits, until ctx is done, for the one that
// runs; the assistant's own Close ends its turn.
func (s *Sentinel) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("a sentinel run still runs: %w", ctx.Err())
	}
}
