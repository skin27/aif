package fleet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/skin27/aif/internal/store"
)

// The defaults of the autoscaler, as api/openapi.yaml's AutoscaleSettings
// describes it.
const (
	// DefaultAutoscaleInterval is how often the autoscaler looks.
	DefaultAutoscaleInterval = 15 * time.Second
	// DefaultAutoscaleWindow is how far back it takes the mean of the
	// messages in flight.
	DefaultAutoscaleWindow = 60 * time.Second
	// backlogMinutes is how many minutes of the most messages in flight
	// per ready instance the fleet keeps, for the sentinel.
	backlogMinutes = 10
)

// The bounds of AutoscaleSettings.
const (
	MinTargetInFlight  = 1
	MaxTargetInFlight  = 10000
	MinCooldownSeconds = 30
	MaxCooldownSeconds = 3600
)

// Actor is who asked for a change: a user, as api/openapi.yaml's UserRef.
type Actor struct {
	ID   string
	Name string
}

// LocalActor is the user of the open mode, and of every request that names
// none.
var LocalActor = Actor{ID: "local", Name: "local"}

type actorKey struct{}

// WithActor returns a context that names who asks for what is done with it:
// a scale by a person that turns autoscaling off records them.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns who a context names, LocalActor when none.
func ActorFrom(ctx context.Context) Actor {
	if a, ok := ctx.Value(actorKey{}).(Actor); ok && a.ID != "" {
		return a
	}
	return LocalActor
}

// AutoscaleSettings are what a person sets of autoscaling.
type AutoscaleSettings struct {
	Enabled         bool
	TargetInFlight  int
	CooldownSeconds int
}

// ErrInvalidAutoscale is wrapped by the error of ConfigureScaling for
// settings outside their bounds.
var ErrInvalidAutoscale = errors.New("the autoscaling settings are out of bounds")

// sample is one look at the messages in flight of an integration.
type sample struct {
	at       time.Time
	inFlight int64
}

// autoState is the autoscaling of an integration, and what the autoscaler
// saw of it. It is guarded by the fleet's lock.
type autoState struct {
	settings store.AutoscaleState
	// samples are the messages in flight at each poll of the last window.
	samples []sample
	// perReady is, by the start of a minute (Unix seconds), the most
	// messages in flight per ready instance seen in it.
	perReady map[int64]float64
	// wantedAt is when replicas.wanted last changed, whoever changed it;
	// zero when not since the Factory started.
	wantedAt time.Time
	// belowSince is since when fewer instances than wanted would do; zero
	// when not.
	belowSince time.Time
}

func (a *autoState) view() Autoscale {
	s := a.settings
	out := Autoscale{
		Enabled: s.Enabled, TargetInFlight: s.TargetInFlight, CooldownSeconds: s.CooldownSeconds,
		Last: AutoscaleStep{At: s.StepAt, From: s.StepFrom, To: s.StepTo, Reason: s.StepReason},
	}
	if s.DisabledCause != "" {
		out.DisabledAt, out.DisabledCause = s.DisabledAt, s.DisabledCause
		if s.DisabledByID != "" {
			out.DisabledBy = Actor{ID: s.DisabledByID, Name: s.DisabledByName}
		}
	}
	return out
}

// observe records the messages in flight of the integration now, over its
// ready instances.
func (a *autoState) observe(now time.Time, inFlight int64, ready int, window time.Duration) {
	a.samples = append(a.samples, sample{at: now, inFlight: inFlight})
	cut := 0
	for cut < len(a.samples) && now.Sub(a.samples[cut].at) > window {
		cut++
	}
	a.samples = a.samples[cut:]
	if a.perReady == nil {
		a.perReady = make(map[int64]float64)
	}
	minute := minuteStart(now).Unix()
	if per := float64(inFlight) / float64(max(ready, 1)); per > a.perReady[minute] || a.perReady[minute] == 0 {
		a.perReady[minute] = max(per, a.perReady[minute])
	}
	for m := range a.perReady {
		if m < minute-backlogMinutes*60 {
			delete(a.perReady, m)
		}
	}
}

// mean is the mean of the messages in flight over the last window, and how
// many looks it is of.
func (a *autoState) mean(now time.Time, window time.Duration) (float64, int) {
	var sum int64
	n := 0
	for _, s := range a.samples {
		if now.Sub(s.at) <= window {
			sum += s.inFlight
			n++
		}
	}
	if n == 0 {
		return 0, 0
	}
	return float64(sum) / float64(n), n
}

// Backlog returns, for each of the last minutes complete minutes, oldest
// first, the most messages in flight per ready instance that the fleet saw
// in the integration: 0 for a minute it saw nothing in. Kept in memory for
// at most 10 minutes; a Factory that just started has seen nothing.
func (f *Fleet) Backlog(id string, minutes int) ([]float64, error) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return nil, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	current := minuteStart(now).Unix()
	out := make([]float64, 0, minutes)
	for i := minutes; i >= 1; i-- {
		out = append(out, e.auto.perReady[current-int64(i)*60])
	}
	return out, nil
}

// readyCount is how many instances answered ready at their last poll.
func (e *entry) readyCount() int {
	n := 0
	for _, in := range e.instances {
		if in.probe.ready {
			n++
		}
	}
	return n
}

// autoscaleLoop takes a step where one is due, every AutoscaleInterval,
// until ctx is done.
func (f *Fleet) autoscaleLoop(ctx context.Context) {
	ticker := time.NewTicker(f.cfg.AutoscaleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.Autoscale(ctx)
		}
	}
}

// Autoscale looks at every integration whose autoscaling is on, and takes
// the step that is due, as api/openapi.yaml's AutoscaleSettings describes:
// while it is enabled, the integration runs and no rollout progresses, the
// instances needed are the mean of the messages in flight over the last
// window divided by the target, rounded up, within the bounds. More than
// replicas.wanted: up to them at once; fewer, for a whole cooldown: down to
// them; at most one step per cooldown, counted from the last change of
// wanted. The autoscaler's loop calls it; a test calls it with its clock.
func (f *Fleet) Autoscale(ctx context.Context) {
	now := f.now()
	type step struct {
		id       string
		to       int
		from     int
		reason   string
		settings store.AutoscaleState
	}
	var steps []step
	f.mu.Lock()
	for id, e := range f.entries {
		a := &e.auto
		s := e.scalingOf(e.in.Version)
		if !a.settings.Enabled || e.in.Desired != store.DesiredRunning || e.summary.State != StateRunning ||
			e.rollout.Phase == RolloutProgressing || s.Class != ClassScalable {
			a.belowSince = time.Time{}
			continue
		}
		mean, n := a.mean(now, f.cfg.AutoscaleWindow)
		if n == 0 {
			continue
		}
		target := max(a.settings.TargetInFlight, 1)
		needed := min(max(int(math.Ceil(mean/float64(target))), s.Min), s.Max)
		wanted := e.replicas()
		cooldown := time.Duration(max(a.settings.CooldownSeconds, 1)) * time.Second
		cooled := a.wantedAt.IsZero() || now.Sub(a.wantedAt) >= cooldown
		switch {
		case needed > wanted:
			a.belowSince = time.Time{}
			if !cooled {
				continue
			}
		case needed < wanted:
			if a.belowSince.IsZero() {
				a.belowSince = now
			}
			if now.Sub(a.belowSince) < cooldown || !cooled {
				continue
			}
		default:
			a.belowSince = time.Time{}
			continue
		}
		ready := e.readyCount()
		instances := "ready instances"
		if ready == 1 {
			instances = "ready instance"
		}
		steps = append(steps, step{id: id, from: wanted, to: needed, settings: a.settings,
			reason: fmt.Sprintf("in flight %d over %d %s, target %d", int64(math.Round(mean)), ready, instances, target)})
	}
	f.mu.Unlock()
	sort.Slice(steps, func(i, j int) bool { return steps[i].id < steps[j].id })
	for _, st := range steps {
		if ctx.Err() != nil {
			return
		}
		if err := f.autoscaleStep(ctx, st.id, st.from, st.to, st.reason); err != nil {
			f.log.Warn("autoscaling step not taken", "integration", st.id, "error", err)
		}
	}
}

// autoscaleStep sets replicas.wanted of an integration from one number to
// another, as a scale does and under the same lock, without turning
// autoscaling off, and records the step. Nothing happens when the
// integration changed meanwhile.
func (f *Fleet) autoscaleStep(ctx context.Context, id string, from, to int, reason string) error {
	f.commands.Lock()
	defer f.commands.Unlock()

	f.mu.Lock()
	e := f.entries[id]
	// What the step was decided on must still hold, under the lock every
	// change takes: a deploy, Stop or scale may have come in between.
	if e == nil || !e.auto.settings.Enabled || e.replicas() != from || e.in.Desired != store.DesiredRunning ||
		e.summary.State != StateRunning || e.rollout.Phase == RolloutProgressing || e.scalingOf(e.in.Version).Class != ClassScalable {
		f.mu.Unlock()
		return nil
	}
	if err := e.checkScale(to); err != nil {
		f.mu.Unlock()
		return err
	}
	now := f.now()
	a := e.auto.settings
	a.StepAt, a.StepFrom, a.StepTo, a.StepReason = now, from, to, reason
	f.mu.Unlock()

	if err := f.cfg.Runtime.AutoscaleStep(ctx, id, to, a, now); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	f.mu.Lock()
	e.in.Replicas = to
	e.auto.settings = a
	e.auto.wantedAt, e.auto.belowSince = now, time.Time{}
	f.refresh(e, now)
	f.mu.Unlock()
	f.log.Info("autoscaled", "integration", id, "from", from, "to", to, "reason", reason)
	f.apply(ctx, id)
	return nil
}

// turnOffAutoscale turns the autoscaling of an integration off, for a
// cause, and records it. The caller holds f.commands, not f.mu.
func (f *Fleet) turnOffAutoscale(ctx context.Context, e *entry, cause string, by Actor, now time.Time) error {
	f.mu.Lock()
	a := e.auto.settings
	f.mu.Unlock()
	if !a.Enabled {
		return nil
	}
	a.Enabled = false
	a.DisabledAt, a.DisabledCause = now, cause
	a.DisabledByID, a.DisabledByName = "", ""
	if cause == store.AutoscaleOffScale {
		a.DisabledByID, a.DisabledByName = by.ID, by.Name
	}
	if err := f.cfg.Runtime.SetAutoscale(ctx, e.in.ID, a); err != nil {
		return err
	}
	f.mu.Lock()
	e.auto.settings, e.auto.belowSince = a, time.Time{}
	f.refresh(e, now)
	f.mu.Unlock()
	f.log.Info("autoscaling turned off", "integration", e.in.ID, "cause", cause)
	return nil
}

// ConfigureScaling sets the bounds within which an integration may be
// scaled and, when autoscale is not nil, its autoscaling: SetBounds, and
// the settings, which a singleton cannot enable (*SingletonError).
// Enabling autoscaling clears why the Factory turned it off.
func (f *Fleet) ConfigureScaling(ctx context.Context, id string, minReplicas, maxReplicas int, autoscale *AutoscaleSettings) (Summary, error) {
	if autoscale != nil {
		if autoscale.TargetInFlight < MinTargetInFlight || autoscale.TargetInFlight > MaxTargetInFlight ||
			autoscale.CooldownSeconds < MinCooldownSeconds || autoscale.CooldownSeconds > MaxCooldownSeconds {
			return Summary{}, ErrInvalidAutoscale
		}
	}
	// The bounds and the autoscaling are set under one turn of the lock
	// every change takes: nothing comes in between.
	f.commands.Lock()
	defer f.commands.Unlock()
	if autoscale != nil {
		f.mu.Lock()
		e := f.entries[id]
		var single error
		if e != nil {
			if s := e.scalingOf(e.in.Version); s.Class == ClassSingleton && autoscale.Enabled {
				single = &SingletonError{Integration: id, Reason: s.Reason}
			}
		}
		f.mu.Unlock()
		if single != nil {
			return Summary{}, single
		}
	}
	summary, err := f.setBounds(ctx, id, minReplicas, maxReplicas)
	if err != nil || autoscale == nil {
		return summary, err
	}
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return Summary{}, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	a := e.auto.settings
	f.mu.Unlock()
	a.TargetInFlight, a.CooldownSeconds = autoscale.TargetInFlight, autoscale.CooldownSeconds
	if autoscale.Enabled {
		a.DisabledAt, a.DisabledCause, a.DisabledByID, a.DisabledByName = time.Time{}, "", "", ""
	}
	a.Enabled = autoscale.Enabled
	if err := f.cfg.Runtime.SetAutoscale(ctx, id, a); err != nil {
		return Summary{}, err
	}
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e.auto.settings = a
	if !a.Enabled {
		e.auto.belowSince = time.Time{}
	}
	f.refresh(e, now)
	f.log.Info("autoscaling set", "integration", id, "enabled", a.Enabled, "target", a.TargetInFlight, "cooldown_s", a.CooldownSeconds)
	return e.summary, nil
}

// nopRuntime keeps nothing of autoscaling: the fleet of a store without
// Runtime keeps it in memory only, and the replicas of a step as a scale
// does.
type nopRuntime struct {
	store.Runtime // nil: a method not below is never called
	st            store.Store
}

func (nopRuntime) SetAutoscale(context.Context, string, store.AutoscaleState) error { return nil }

func (n nopRuntime) AutoscaleStep(ctx context.Context, id string, replicas int, _ store.AutoscaleState, at time.Time) error {
	return n.st.SetReplicas(ctx, id, replicas, at)
}

func (nopRuntime) Autoscales(context.Context) (map[string]store.AutoscaleState, error) {
	return map[string]store.AutoscaleState{}, nil
}

func (nopRuntime) VersionCapabilities(context.Context) ([]store.VersionCapabilities, error) {
	return nil, nil
}

func (nopRuntime) TraceProfiles(context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

func (nopRuntime) SetTraceProfile(context.Context, string, string, time.Time) error { return nil }
