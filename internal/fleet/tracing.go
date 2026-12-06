package fleet

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/skin27/aif/internal/store"
)

// tracingView is the trace profile and the message history of each
// instance that answered with one. The caller holds f.mu.
func (e *entry) tracingView() Tracing {
	out := Tracing{Profile: e.tracing, Instances: []TracingInstance{}}
	for _, in := range e.sortedInstances() {
		h := in.history
		if h == nil {
			continue
		}
		out.Instances = append(out.Instances, TracingInstance{Instance: in.orch.ID, Oldest: h.Oldest.UTC(), Bytes: h.Bytes, Failed: h.Failed})
	}
	slices.SortFunc(out.Instances, func(a, b TracingInstance) int { return strings.Compare(a.Instance, b.Instance) })
	return out
}

// TraceProfile returns the trace profile of an integration, or ErrNotFound.
func (f *Fleet) TraceProfile(id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return "", fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	return e.tracing, nil
}

// SetTracing sets the trace profile of an integration and returns its
// tracing as it is then. The runtimes that run are restarted with it, as a
// change of their grants restarts them: by the process orchestrator, and in
// Kubernetes as a rollout of the version onto itself, which the fleet
// follows. Setting the profile it has changes nothing.
func (f *Fleet) SetTracing(ctx context.Context, id, profile string) (Tracing, error) {
	if !store.ValidTraceProfile(profile) {
		return Tracing{}, fmt.Errorf("%q is not a trace profile", profile)
	}
	f.commands.Lock()
	defer f.commands.Unlock()
	f.mu.Lock()
	e := f.entries[id]
	if e == nil {
		f.mu.Unlock()
		return Tracing{}, fmt.Errorf("integration %q: %w", id, ErrNotFound)
	}
	if e.tracing == profile {
		out := e.tracingView()
		f.mu.Unlock()
		return out, nil
	}
	f.mu.Unlock()
	now := f.now()
	if err := f.cfg.Runtime.SetTraceProfile(ctx, id, profile, now); err != nil {
		return Tracing{}, err
	}
	// Stored: the rest happens whether or not the caller still waits.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	f.mu.Lock()
	e.tracing = profile
	f.mu.Unlock()
	f.log.Info("trace profile changed", "integration", id, "profile", profile)
	f.apply(ctx, id)
	f.mu.Lock()
	defer f.mu.Unlock()
	return e.tracingView(), nil
}
