package fleet

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// The default bounds of a scalable integration; a singleton's are 1 to 1.
const (
	defaultMinReplicas = 1
	defaultMaxReplicas = 5
)

// class is the scaling class of a version.
type class struct {
	singleton bool
	reason    string
}

// setClass records the class of a version as the store names it; "" is not
// known, and changes nothing.
func (e *entry) setClass(version int, scaling, reason string) {
	switch scaling {
	case store.ScalingSingleton:
		e.scaling[version] = class{singleton: true, reason: reason}
	case store.ScalingScalable:
		e.scaling[version] = class{}
	}
}

// scalingOf is how the integration may be scaled while it runs a version.
// A version whose structure is not known counts as a singleton: two
// instances of a program that fires by itself would each fire.
func (e *entry) scalingOf(version int) Scaling {
	c, known := e.scaling[version]
	if !known {
		c = class{singleton: true, reason: fmt.Sprintf("the structure of version %d is not known yet", version)}
	}
	if c.singleton {
		return Scaling{Class: ClassSingleton, Reason: c.reason, Min: 1, Max: 1}
	}
	s := Scaling{Class: ClassScalable, Min: e.in.MinReplicas, Max: e.in.MaxReplicas}
	if s.Min < 1 {
		s.Min = defaultMinReplicas
	}
	if s.Max < 1 {
		s.Max = max(defaultMaxReplicas, s.Min)
	}
	return s
}

// replicas is how many instances run while the integration runs: what was
// asked, brought within the bounds of the deployed version.
func (e *entry) replicas() int {
	s := e.scalingOf(e.in.Version)
	return min(max(e.in.Replicas, s.Min), s.Max)
}

// SingletonError refuses more than one instance of a singleton. Reason
// names the source that makes it one.
type SingletonError struct {
	Integration string
	Reason      string
}

func (e *SingletonError) Error() string {
	return fmt.Sprintf("%s may run only one instance: %s fires or polls by itself", e.Integration, e.Reason)
}

// BoundsError refuses a number of replicas outside the scaling bounds.
type BoundsError struct {
	Replicas int
	Min, Max int
}

func (e *BoundsError) Error() string {
	return fmt.Sprintf("%d replicas is outside the scaling bounds, %d to %d", e.Replicas, e.Min, e.Max)
}

// ErrInvalidBounds is wrapped by the error of SetBounds for bounds that are
// not 1 <= min <= max.
var ErrInvalidBounds = errors.New("the scaling bounds must be whole numbers with 1 <= min <= max")

// SetScaling records the scaling class of a version of an integration once
// it is known: store.ScalingSingleton with the reason, or
// store.ScalingScalable. The next apply runs by it.
func (f *Fleet) SetScaling(id string, version int, scaling, reason string) {
	now := f.now()
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return
	}
	e.setClass(version, scaling, reason)
	f.refresh(e, now)
	single := version == e.in.Version && e.scaling[version].singleton && e.auto.settings.Enabled
	f.mu.Unlock()
	if single {
		// The deployed version turned out a singleton, which does not
		// autoscale.
		f.commands.Lock()
		defer f.commands.Unlock()
		if err := f.turnOffAutoscale(context.Background(), e, store.AutoscaleOffSingleton, Actor{}, now); err != nil {
			f.log.Error("autoscaling of a singleton not turned off", "integration", id, "error", err)
		}
	}
}

// Scale sets how many instances of an integration run while it runs, within
// its bounds: a *SingletonError for more than one of a singleton, a
// *BoundsError outside the bounds. While it runs the change is applied now;
// while it is stopped it is kept for the next Play. Scaling to the number it
// has changes nothing.
func (f *Fleet) Scale(ctx context.Context, id string, replicas int) (Summary, error) {
	return f.scale(ctx, id, replicas, nil)
}

// ScaleIf is Scale when the integration is as expected, else a *MovedError.
func (f *Fleet) ScaleIf(ctx context.Context, id string, replicas int, expect Expect) (Summary, error) {
	return f.scale(ctx, id, replicas, &expect)
}

// CheckScale returns the error Scale would refuse replicas with now, or nil.
func (f *Fleet) CheckScale(id string, replicas int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	return e.checkScale(replicas)
}

func (e *entry) checkScale(replicas int) error {
	s := e.scalingOf(e.in.Version)
	if replicas > 1 && s.Class == ClassSingleton {
		return &SingletonError{Integration: e.in.ID, Reason: s.Reason}
	}
	if replicas < s.Min || replicas > s.Max {
		return &BoundsError{Replicas: replicas, Min: s.Min, Max: s.Max}
	}
	return nil
}

func (f *Fleet) scale(ctx context.Context, id string, replicas int, expect *Expect) (Summary, error) {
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
	if err := e.checkScale(replicas); err != nil {
		f.mu.Unlock()
		return Summary{}, err
	}
	// A scale by a person turns autoscaling off, also to the number it has,
	// so that the number stays.
	autoscaled := e.auto.settings.Enabled
	if e.in.Replicas == replicas && !autoscaled {
		summary := e.summary
		f.mu.Unlock()
		return summary, nil
	}
	running := e.in.Desired == store.DesiredRunning
	f.mu.Unlock()

	now := f.now()
	if autoscaled {
		if err := f.turnOffAutoscale(ctx, e, store.AutoscaleOffScale, ActorFrom(ctx), now); err != nil {
			return Summary{}, err
		}
		f.mu.Lock()
		same := e.in.Replicas == replicas
		summary := e.summary
		f.mu.Unlock()
		if same {
			return summary, nil
		}
	}
	if err := f.cfg.Store.SetReplicas(ctx, id, replicas, now); err != nil {
		return Summary{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	f.mu.Lock()
	e.in.Replicas = replicas
	e.auto.wantedAt = now
	f.refresh(e, now)
	f.mu.Unlock()
	f.log.Info("replicas changed", "integration", id, "replicas", replicas)
	if running {
		f.apply(ctx, id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return e.summary, nil
}

// SetBounds sets the bounds within which an integration may be scaled, and
// brings its replicas within them. Bounds that are not 1 <= min <= max wrap
// ErrInvalidBounds. A singleton runs 1 to 1: other bounds are a
// *SingletonError, and 1 to 1 changes nothing that is stored.
func (f *Fleet) SetBounds(ctx context.Context, id string, minReplicas, maxReplicas int) (Summary, error) {
	f.commands.Lock()
	defer f.commands.Unlock()
	return f.setBounds(ctx, id, minReplicas, maxReplicas)
}

// setBounds is SetBounds; the caller holds f.commands.
func (f *Fleet) setBounds(ctx context.Context, id string, minReplicas, maxReplicas int) (Summary, error) {
	if minReplicas < 1 || maxReplicas < minReplicas {
		return Summary{}, fmt.Errorf("%d to %d: %w", minReplicas, maxReplicas, ErrInvalidBounds)
	}
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return Summary{}, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	// A singleton's bounds are 1 to 1, whatever is stored: the bounds kept
	// for a later version that scales are not touched.
	if s := e.scalingOf(e.in.Version); s.Class == ClassSingleton {
		summary := e.summary
		f.mu.Unlock()
		if maxReplicas > 1 {
			return Summary{}, &SingletonError{Integration: id, Reason: s.Reason}
		}
		return summary, nil
	}
	before := e.replicas()
	replicas := min(max(e.in.Replicas, minReplicas), maxReplicas)
	running := e.in.Desired == store.DesiredRunning
	f.mu.Unlock()

	now := f.now()
	if err := f.cfg.Store.SetBounds(ctx, id, minReplicas, maxReplicas, replicas, now); err != nil {
		return Summary{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	f.mu.Lock()
	e.in.MinReplicas, e.in.MaxReplicas, e.in.Replicas = minReplicas, maxReplicas, replicas
	f.refresh(e, now)
	changed := e.replicas() != before
	if changed {
		e.auto.wantedAt = now
	}
	f.mu.Unlock()
	f.log.Info("scaling bounds changed", "integration", id, "min", minReplicas, "max", maxReplicas, "replicas", replicas)
	if running && changed {
		f.apply(ctx, id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return e.summary, nil
}

// maxInstances is how many instances of one integration the orchestrator
// runs at most.
func (f *Fleet) maxInstances() int {
	if l, ok := f.cfg.Orchestrator.(orchestrator.Limited); ok {
		return max(l.MaxInstances(), 1)
	}
	return math.MaxInt
}
