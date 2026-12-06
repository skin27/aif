// Package fleet knows what every integration should do and what it does.
// It hands the desired state to an orchestrator, learns of runtime instances
// from the orchestrator's events, polls their monitor ports, adds what they
// counted to totals that survive them, and derives the state a tile shows.
//
// The fleet does not know how an instance is run: it sees what
// orchestrator.Instance holds, and a URL to poll.
package fleet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// commandTimeout bounds what a command does after the store took it.
const commandTimeout = 30 * time.Second

// ErrNotFound and ErrExists are the store's, so a caller of the fleet needs
// to know one pair of errors.
var (
	ErrNotFound = store.ErrNotFound
	ErrExists   = store.ErrExists
)

// StatusClient reads /status of a runtime's monitor port.
type StatusClient interface {
	Status(ctx context.Context, baseURL string) (runtime.Status, error)
}

// Config holds what a Fleet is made of. Store, Orchestrator, Client and Sink
// are required; a zero number selects its default.
type Config struct {
	Store        store.Store
	Orchestrator orchestrator.Orchestrator
	Client       StatusClient
	Sink         Sink
	Logger       *slog.Logger     // default slog.Default()
	Now          func() time.Time // default time.Now
	// Runtime keeps the manifests of versions and autoscaling; default
	// Store, when it is one. Without it autoscaling is kept in memory only.
	Runtime store.Runtime

	// AutoscaleInterval is how often the autoscaler looks. Default 15s.
	AutoscaleInterval time.Duration
	// AutoscaleWindow is how far back it takes the mean of the messages in
	// flight. Default 60s.
	AutoscaleWindow time.Duration

	// PollInterval is how often every instance is asked for its status.
	// Default 2s.
	PollInterval time.Duration
	// PollTimeout bounds one status request. It must be below PollInterval;
	// default three quarters of it.
	PollTimeout time.Duration
	// PollConcurrency is how many instances are polled at once. Default 32,
	// so that 300 instances that answer within 100ms are polled within one
	// interval of 2s.
	PollConcurrency int
	// FlushInterval is how often what was counted is written to the store.
	// Default 1s.
	FlushInterval time.Duration
	// UnreachableAfter is how many polls in a row an instance may leave
	// unanswered before it counts as unreachable. Default 2.
	UnreachableAfter int
	// StartupGrace is how long a new instance may take to answer its first
	// poll before it counts as unreachable. Default 60s.
	StartupGrace time.Duration
	// StatsRetention is how long per-minute rollups are kept. Default 48h.
	StatsRetention time.Duration
	// RolloutDeadline is how long a deployed version may take until as
	// many of its instances are ready as should run, before the fleet
	// deploys the version before it again. Default 2m.
	RolloutDeadline time.Duration
	// RolloutRestarts is how often an instance of a deployed version may
	// restart before the rollout is given up. Default 3.
	RolloutRestarts int
}

func (c Config) withDefaults() (Config, error) {
	if c.Store == nil || c.Orchestrator == nil || c.Client == nil || c.Sink == nil {
		return c, errors.New("fleet: store, orchestrator, client and sink are required")
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.PollInterval <= 0 {
		c.PollInterval = 2 * time.Second
	}
	if c.PollTimeout <= 0 {
		c.PollTimeout = c.PollInterval * 3 / 4
	}
	if c.PollTimeout >= c.PollInterval {
		return c, fmt.Errorf("fleet: poll timeout %v must be below the poll interval %v", c.PollTimeout, c.PollInterval)
	}
	if c.PollConcurrency <= 0 {
		c.PollConcurrency = 32
	}
	if c.RolloutDeadline <= 0 {
		c.RolloutDeadline = 2 * time.Minute
	}
	if c.RolloutRestarts <= 0 {
		c.RolloutRestarts = 3
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = time.Second
	}
	if c.UnreachableAfter <= 0 {
		c.UnreachableAfter = 2
	}
	if c.StartupGrace <= 0 {
		c.StartupGrace = 60 * time.Second
	}
	if c.StatsRetention <= 0 {
		c.StatsRetention = 48 * time.Hour
	}
	if c.AutoscaleInterval <= 0 {
		c.AutoscaleInterval = DefaultAutoscaleInterval
	}
	if c.AutoscaleWindow <= 0 {
		c.AutoscaleWindow = DefaultAutoscaleWindow
	}
	if c.Runtime == nil {
		if r, ok := c.Store.(store.Runtime); ok {
			c.Runtime = r
		} else {
			c.Runtime = nopRuntime{st: c.Store}
		}
	}
	return c, nil
}

// Fleet is the state of every integration. Its methods are safe for
// concurrent use. Load must be called once before anything else; Run does
// the work until its context is done.
type Fleet struct {
	cfg Config
	log *slog.Logger

	// commands serialises everything that changes a desired state, so that
	// the store and the orchestrator see changes of one integration in the
	// same order. It is taken before mu, never after.
	commands sync.Mutex

	// flushing serialises writes of what is pending. It is taken before
	// mu, never after.
	flushing sync.Mutex

	mu      sync.Mutex
	entries map[string]*entry
	pending *pending
	// draining is set by Drain: nothing is started any more.
	draining bool
	// saved holds the checkpoints read at Load until their instance shows
	// up: a runtime that outlived the Factory goes on from them.
	saved map[store.InstanceKey][]store.Checkpoint
}

// New returns a Fleet that knows nothing yet; see Load.
func New(cfg Config) (*Fleet, error) {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	return &Fleet{
		cfg:     cfg,
		log:     cfg.Logger,
		entries: make(map[string]*entry),
		pending: newPending(),
		saved:   make(map[store.InstanceKey][]store.Checkpoint),
	}, nil
}

// now is the Factory's clock as the fleet keeps time: UTC, to the
// millisecond.
func (f *Fleet) now() time.Time { return f.cfg.Now().UTC().Truncate(time.Millisecond) }

// Load reads the integrations and their counts from the store and publishes
// a summary of each. Nothing runs yet.
func (f *Fleet) Load(ctx context.Context) error {
	integrations, err := f.cfg.Store.Integrations(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	totals, err := f.cfg.Store.FlowTotals(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	checkpoints, err := f.cfg.Store.Checkpoints(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	entries, err := f.cfg.Store.VersionEntries(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	manifests, err := f.cfg.Runtime.VersionCapabilities(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	autoscales, err := f.cfg.Runtime.Autoscales(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	profiles, err := f.cfg.Runtime.TraceProfiles(ctx)
	if err != nil {
		return fmt.Errorf("load fleet: %w", err)
	}
	now := f.now()

	f.mu.Lock()
	defer f.mu.Unlock()
	for _, in := range integrations {
		e := newEntry(in)
		if a, ok := autoscales[in.ID]; ok {
			e.auto.settings = a
			// The cooldown counts from the last step, also across a restart.
			e.auto.wantedAt = a.StepAt
		}
		if p, ok := profiles[in.ID]; ok && store.ValidTraceProfile(p) {
			e.tracing = p
		}
		f.entries[in.ID] = e
	}
	for _, m := range manifests {
		if e := f.entries[m.IntegrationID]; e != nil {
			e.setManifest(m.Version, m.Capabilities)
		}
	}
	for _, t := range totals {
		if e := f.entries[t.IntegrationID]; e != nil {
			total := t
			e.totals[flowKey{t.Version, t.FlowID}] = &total
		}
	}
	for _, v := range entries {
		if e := f.entries[v.IntegrationID]; e != nil {
			e.entries[v.Version] = counting{entry: v.Flows, all: v.CountsAll}
			e.setClass(v.Version, v.Scaling, v.ScalingReason)
		}
	}
	// A version that counted and whose structure is not known counts all
	// its flows, as it did.
	for _, t := range totals {
		if e := f.entries[t.IntegrationID]; e != nil {
			e.decide(t.Version)
		}
	}
	for _, c := range checkpoints {
		k := store.InstanceKey{IntegrationID: c.IntegrationID, InstanceID: c.InstanceID}
		f.saved[k] = append(f.saved[k], c)
	}
	for _, e := range f.entries {
		// A stopped integration looks as it did before the Factory
		// restarted; one that should run is starting again, which is news.
		e.summary = f.summarize(e, now)
		e.summary.UpdatedAt = e.in.UpdatedAt
		if e.in.Desired == store.DesiredRunning || e.summary.UpdatedAt.IsZero() {
			e.summary.UpdatedAt = now
			f.pending.touch(e.in.ID, now)
		}
		f.cfg.Sink.Publish(e.summary)
	}
	return nil
}

// Run hands every desired state to the orchestrator and then observes the
// fleet until ctx is done. Before it returns it looks at every runtime once
// more and writes what is pending to the store.
func (f *Fleet) Run(ctx context.Context) error {
	f.applyAll(ctx)

	var loops sync.WaitGroup
	loops.Go(func() { f.consume(ctx) })
	loops.Go(func() { f.pollLoop(ctx) })
	loops.Go(func() { f.flushLoop(ctx) })
	loops.Go(func() { f.autoscaleLoop(ctx) })
	loops.Wait()

	// ctx is done; the last look and the last write get time of their own.
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), f.cfg.PollTimeout+5*time.Second)
	defer cancel()
	f.pollOnce(last)
	if err := f.flush(last); err != nil {
		return fmt.Errorf("last write of the fleet: %w", err)
	}
	return nil
}

// consume takes the orchestrator's events.
func (f *Fleet) consume(ctx context.Context) {
	events := f.cfg.Orchestrator.Events()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			f.applyEvent(ev)
		}
	}
}

// List returns the summary of every integration, sorted by name and, for
// equal names, by id.
func (f *Fleet) List() []Summary {
	f.mu.Lock()
	out := make([]Summary, 0, len(f.entries))
	for _, e := range f.entries {
		out = append(out, e.summary)
	}
	f.mu.Unlock()
	SortSummaries(out)
	return out
}

// SortSummaries sorts by name and, for equal names, by id.
func SortSummaries(s []Summary) {
	sort.Slice(s, func(i, j int) bool {
		if s[i].Name != s[j].Name {
			return s[i].Name < s[j].Name
		}
		return s[i].ID < s[j].ID
	})
}

// Get returns an integration with its flows and instances, or ErrNotFound.
func (f *Fleet) Get(id string) (Detail, error) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return Detail{}, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	return f.detail(e, now), nil
}

// Monitor is the monitor port of one runtime instance that runs now.
type Monitor struct {
	Instance string
	Version  int    // the version it runs
	URL      string // the base URL of its monitor port
	// StartedAt is when its current run started: another time is another
	// run, whose counts and in-memory state started again.
	StartedAt time.Time
}

// Monitors returns the monitor ports of the instances of an integration that
// run now, sorted by instance id, or ErrNotFound.
func (f *Fleet) Monitors(id string) ([]Monitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return nil, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	out := []Monitor{}
	for _, in := range e.sortedInstances() {
		if pollable(in.orch) {
			out = append(out, Monitor{Instance: in.orch.ID, Version: in.orch.Version, URL: in.orch.MonitorURL, StartedAt: in.orch.StartedAt})
		}
	}
	return out, nil
}

// rolledOut reports whether the deployed version reached the instances
// since it was deployed: its rollout completed, or it is the version a
// rollout went back to.
func (e *entry) rolledOut() bool {
	r := e.rollout
	return (r.Phase == RolloutComplete && r.To == e.in.Version) || (r.Phase == RolloutReverted && r.From == e.in.Version)
}

// LastRan returns the version of an integration that ran last: of the
// versions a runtime answered for, the one whose flows completed or failed
// a message last (the highest number when none did). ok is false when no
// version ran yet.
func (f *Fleet) LastRan(id string) (version int, ok bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return 0, false, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	version, ok = e.lastRan()
	return version, ok, nil
}

// NewIntegration is what Create needs.
type NewIntegration struct {
	ID      string
	Name    string
	Desired store.DesiredState
	// Version is version 1: its document, stored as it is, and what the
	// workbench made of it.
	Version store.NewVersion
}

// Create stores a new integration with version 1 of its document and, when
// it should run, starts it. It returns ErrExists when the id is taken.
func (f *Fleet) Create(ctx context.Context, n NewIntegration) (Detail, error) {
	f.commands.Lock()
	defer f.commands.Unlock()

	now := f.now()
	in := store.Integration{
		ID: n.ID, Name: n.Name, Desired: n.Desired, Replicas: 1, Version: 1,
		CreatedAt: now, UpdatedAt: now, Latest: 1,
	}
	if in.Desired == store.DesiredRunning {
		// A first version that runs is a rollout with nothing to go back to.
		in.Rollout = &store.Rollout{To: 1, Phase: store.RolloutProgressing, StartedAt: now}
	}
	version := n.Version
	version.CreatedAt = now
	if err := f.cfg.Store.CreateIntegration(ctx, in, version); err != nil {
		return Detail{}, err
	}
	// Stored: the rest happens whether or not the caller still waits.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	f.mu.Lock()
	e := newEntry(in)
	e.resumed = false // its rollout starts now
	if d := version.Derived; d != nil && d.Parsed {
		e.entries[in.Version] = counting{entry: d.EntryFlows, all: d.CountsAll}
		e.setClass(in.Version, d.Scaling, d.ScalingReason)
	}
	if d := version.Derived; d != nil && d.HasCapabilities {
		e.setManifest(in.Version, d.Capabilities)
	}
	f.entries[in.ID] = e
	e.summary = f.summarize(e, now)
	e.summary.UpdatedAt = now
	f.cfg.Sink.Publish(e.summary)
	f.mu.Unlock()
	f.log.Info("integration created", "integration", in.ID, "desired", string(in.Desired))

	if in.Desired == store.DesiredRunning {
		f.apply(ctx, in.ID)
	}
	return f.Get(in.ID)
}

// Play sets the desired state to running and returns the summary as it is
// then. On an integration that should already run it changes nothing.
func (f *Fleet) Play(ctx context.Context, id string) (Summary, error) {
	return f.setDesired(ctx, id, store.DesiredRunning, nil)
}

// Expect is what a change assumes of an integration: its deployed version,
// its desired state and the replicas it runs while it runs. A change made
// with an Expect is made only when they still hold, under the lock every
// change of the integration takes. A zero Version or Replicas is not
// checked.
type Expect struct {
	Version  int
	Desired  store.DesiredState
	Replicas int
}

// MovedError is a change refused because the integration is not what it
// expected any more. Reason says how, in words a person reads.
type MovedError struct{ Reason string }

func (e *MovedError) Error() string { return e.Reason }

// check returns a *MovedError when the integration is not as expected. The
// caller holds f.mu.
func (e *entry) check(expect *Expect) error {
	switch {
	case expect == nil:
		return nil
	case expect.Version != 0 && e.in.Version != expect.Version:
		return &MovedError{Reason: fmt.Sprintf("the deployed version of %s is v%d now, not v%d", e.in.ID, e.in.Version, expect.Version)}
	case e.in.Desired != expect.Desired:
		return &MovedError{Reason: fmt.Sprintf("%s is set to %s now, not %s", e.in.ID, e.in.Desired, expect.Desired)}
	case expect.Replicas != 0 && e.replicas() != expect.Replicas:
		return &MovedError{Reason: fmt.Sprintf("%s is set to %d replicas now, not %d", e.in.ID, e.replicas(), expect.Replicas)}
	}
	return nil
}

// PlayIf is Play when the integration is as expected, else a *MovedError.
func (f *Fleet) PlayIf(ctx context.Context, id string, expect Expect) (Summary, error) {
	return f.setDesired(ctx, id, store.DesiredRunning, &expect)
}

// StopIf is Stop when the integration is as expected, else a *MovedError.
func (f *Fleet) StopIf(ctx context.Context, id string, expect Expect) (Summary, error) {
	return f.setDesired(ctx, id, store.DesiredStopped, &expect)
}

// Stop sets the desired state to stopped and returns the summary as it is
// then. On a stopped integration it changes nothing.
func (f *Fleet) Stop(ctx context.Context, id string) (Summary, error) {
	return f.setDesired(ctx, id, store.DesiredStopped, nil)
}

func (f *Fleet) setDesired(ctx context.Context, id string, desired store.DesiredState, expect *Expect) (Summary, error) {
	f.commands.Lock()
	defer f.commands.Unlock()

	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return Summary{}, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	if err := e.check(expect); err != nil {
		f.mu.Unlock()
		return Summary{}, err
	}
	if desired == store.DesiredRunning {
		// What the sandbox cannot grant does not run.
		if err := e.refuseUngrantable(e.in.Version); err != nil {
			f.mu.Unlock()
			return Summary{}, err
		}
	}
	if e.in.Desired == desired {
		summary := e.summary
		f.mu.Unlock()
		return summary, nil
	}
	f.mu.Unlock()

	now := f.now()
	if err := f.cfg.Store.SetDesired(ctx, id, desired, now); err != nil {
		return Summary{}, err
	}
	// Stored: the rest happens whether or not the caller still waits, or the
	// orchestrator would not learn what the store says.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	f.mu.Lock()
	e.in.Desired = desired
	e.ran, e.failure = false, ""
	// A rollout that progresses waits while the integration is stopped,
	// and its deadline starts again at Play. A version that did not roll out
	// completely since it was deployed (deployed while stopped, never run,
	// reverted or failed before) gets its rollout at Play, from the version
	// that ran last.
	var rollout Rollout
	switch {
	case desired != store.DesiredRunning:
	case e.rollout.Phase == RolloutProgressing:
		rollout = e.rollout
		rollout.StartedAt = now
	case !e.rolledOut():
		rollout = Rollout{From: e.fromVersion(), To: e.in.Version, Phase: RolloutProgressing, StartedAt: now}
	}
	f.refresh(e, now)
	summary := e.summary
	f.mu.Unlock()
	if rollout.Active() {
		f.beginRollout(ctx, id, rollout)
	}
	f.log.Info("desired state changed", "integration", id, "desired", string(desired))

	if desired == store.DesiredStopped {
		// One more look before the runtime goes, so that what it completed
		// since the last poll is counted.
		pollCtx, cancel := context.WithTimeout(ctx, f.cfg.PollTimeout)
		f.poll(pollCtx, f.targets(id), true)
		cancel()
	}
	f.apply(ctx, id)

	f.mu.Lock()
	summary = e.summary
	f.mu.Unlock()
	return summary, nil
}

// Stats returns one bucket for each of the last minutes of an integration,
// or of one flow of it when flow is not empty, oldest first, the last being
// the minute that runs now. The buckets of the integration were counted as
// its counters are, minute by minute.
func (f *Fleet) Stats(ctx context.Context, id, flow string, minutes int) ([]store.Bucket, error) {
	f.mu.Lock()
	_, ok := f.entries[id]
	f.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	// What was counted and not written yet belongs in the answer.
	if err := f.flush(ctx); err != nil {
		return nil, err
	}
	to := minuteStart(f.now()).Add(time.Minute)
	from := to.Add(-time.Duration(minutes) * time.Minute)
	var rows []store.Bucket
	var err error
	if flow != "" {
		rows, err = f.cfg.Store.FlowStats(ctx, id, flow, from, to)
	} else {
		rows, err = f.cfg.Store.Stats(ctx, id, from, to)
	}
	if err != nil {
		return nil, err
	}
	return fillBuckets(rows, from, to), nil
}

// applyAll hands every integration's desired state to the orchestrator, one
// integration at a time: the lock of commands is taken for each, so that
// the fleet takes commands and shows what runs while it goes on.
func (f *Fleet) applyAll(ctx context.Context) {
	f.mu.Lock()
	ids := make([]string, 0, len(f.entries))
	for id := range f.entries {
		ids = append(ids, id)
	}
	f.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		f.commands.Lock()
		f.apply(ctx, id)
		f.commands.Unlock()
	}
}

// retryUnapplied tries again what the orchestrator did not take.
func (f *Fleet) retryUnapplied(ctx context.Context) {
	f.mu.Lock()
	var ids []string
	for id, e := range f.entries {
		if e.unapplied {
			ids = append(ids, id)
		}
	}
	f.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		f.commands.Lock()
		f.apply(ctx, id)
		f.commands.Unlock()
	}
}

// apply hands the desired state of one integration to the orchestrator. The
// caller holds f.commands. A failure is not returned: it shows as the state
// of the integration and is tried again on the next poll.
func (f *Fleet) apply(ctx context.Context, id string) {
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return
	}
	in := e.in
	run := in.Desired == store.DesiredRunning && !f.draining
	spec := orchestrator.Spec{IntegrationID: id, Version: in.Version, Singleton: e.scalingOf(in.Version).Class == ClassSingleton, Tracing: e.tracing}
	// The runtime is granted the capabilities of its version's manifest, and
	// a version that needs what cannot be granted does not run: one deployed
	// before the sandbox, or created so, reads failed with the reason.
	m, _ := e.manifestOf(in.Version)
	spec.Grants = m.grants
	ungrantable := ""
	if run && len(m.ungrantable) > 0 {
		ungrantable = orchestrator.OneLine(fmt.Sprintf("version %d is not started: it needs %s", in.Version, UngrantableText(m.ungrantable)))
		run = false
	}
	if run {
		spec.Replicas = e.replicas()
	}
	f.mu.Unlock()

	// Every apply has a deadline of its own, also on the poll loop's
	// context, which has none.
	ctx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	// The source goes along also when nothing should run: an orchestrator
	// that keeps what it ran (a Deployment at zero replicas) keeps it whole.
	source, err := f.cfg.Store.Source(ctx, id, in.Version)
	spec.Source = source
	if err == nil && run {
		f.rollAnew(ctx, id, spec)
	}
	if err == nil {
		err = f.cfg.Orchestrator.Apply(ctx, spec)
	}

	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	// A refusal is final: trying again changes nothing.
	e.unapplied = err != nil && !errors.Is(err, orchestrator.ErrRefused)
	if err == nil {
		if e.applyError != "" {
			f.log.Info("desired state applied", "integration", id)
		}
		e.applyError = ""
	} else {
		// Logged once per cause, not on every try.
		if text := err.Error(); text != e.applyError {
			f.log.Error("desired state not applied", "integration", id, "error", err, "retry", e.unapplied)
			e.applyError = text
		}
		if run {
			e.failure = orchestrator.OneLine("the runtime could not be started: " + err.Error())
		}
	}
	if ungrantable != "" {
		e.failure = ungrantable
	}
	f.refresh(e, now)
}

// applyTimeout bounds one apply of a desired state.
const applyTimeout = 20 * time.Second

// rollAnew records a rollout of the deployed version onto itself when the
// orchestrator will replace the instances of an integration that runs,
// though its spec did not change (a new runtime image), so that it is
// followed and judged as any other. The caller holds f.commands.
func (f *Fleet) rollAnew(ctx context.Context, id string, spec orchestrator.Spec) {
	r, ok := f.cfg.Orchestrator.(orchestrator.Restarting)
	if !ok {
		return
	}
	reason := r.Restarts(spec)
	if reason == "" {
		return
	}
	f.mu.Lock()
	e := f.entries[id]
	progressing := e == nil || e.rollout.Phase == RolloutProgressing
	f.mu.Unlock()
	if progressing {
		return
	}
	f.log.Info("the orchestrator replaces the instances", "integration", id, "version", spec.Version, "reason", reason)
	f.beginRollout(ctx, id, Rollout{From: spec.Version, To: spec.Version, Phase: RolloutProgressing, Reason: reason, StartedAt: f.now()})
	f.mu.Lock()
	e.replaceAll = true
	f.mu.Unlock()
}

// Drain stops every runtime and waits, until ctx is done, for the
// orchestrator to report that none is left, while the fleet goes on polling
// the runtimes that drain. Desired states are not changed: the next start of
// the Factory starts what should run. After Drain nothing is started again;
// it is for the end of the Factory, before Run's context is cancelled.
func (f *Fleet) Drain(ctx context.Context) error {
	// One more look first: what the runtimes completed since the last poll
	// is counted before they are told to stop.
	f.pollOnce(ctx)
	f.commands.Lock()
	f.mu.Lock()
	f.draining = true
	ids := make([]string, 0, len(f.entries))
	for id := range f.entries {
		ids = append(ids, id)
	}
	f.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		f.apply(ctx, id)
	}
	f.commands.Unlock()

	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if f.instanceCount() == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("runtimes still draining: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// instanceCount is how many instances the orchestrator reported, over all
// integrations.
func (f *Fleet) instanceCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, e := range f.entries {
		n += len(e.instances)
	}
	return n
}
