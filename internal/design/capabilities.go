package design

import (
	"context"
	"fmt"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

// storeCaps is a manifest as the workbench reports it, as the store keeps
// it: whole, since the grants of a runtime are made of it. A step that
// declares no capabilities (DIF reports it without kind and target) is kept
// with * for both: nothing of what it touches is known, so the sandbox
// cannot grant it, and DIF refuses it under a policy.
func storeCaps(caps []workbench.Capability) []store.Capability {
	out := make([]store.Capability, 0, len(caps))
	for _, c := range caps {
		if c.Undeclared || c.Kind == "" {
			out = append(out, store.Capability{Flow: c.Flow, Step: c.Step, Kind: "*", Target: "*", Undeclared: true})
			continue
		}
		out = append(out, store.Capability{Flow: c.Flow, Step: c.Step, Kind: c.Kind, Target: c.Target, Dynamic: c.Dynamic})
	}
	return out
}

// designCaps is a manifest as the store keeps it, as the Design mode gives
// it.
func designCaps(caps []store.Capability) []Capability {
	out := make([]Capability, 0, len(caps))
	for _, c := range caps {
		out = append(out, Capability{Flow: c.Flow, Step: c.Step, Kind: c.Kind, Target: c.Target, Dynamic: c.Dynamic, Undeclared: c.Undeclared})
	}
	return out
}

// Ungrantable returns the capabilities of a manifest that DIF's sandbox
// cannot grant on its own terms: a target known only per message.
func Ungrantable(caps []Capability) []Capability {
	out := []Capability{}
	for _, c := range caps {
		if c.Undeclared || !orchestrator.Grantable(c.Kind, c.Target, c.Dynamic) {
			out = append(out, c)
		}
	}
	return out
}

// runtime is where the manifests of versions are kept; nil when the store
// does not keep them.
func (s *Service) runtime() store.Runtime {
	if s.cfg.Runtime != nil {
		return s.cfg.Runtime
	}
	if rt, ok := s.cfg.Store.(store.Runtime); ok {
		return rt
	}
	return nil
}

// manifest returns the manifest of a version: from the store, or, for a
// version derived before manifests were kept, from the workbench's
// validation of its source, which it then keeps and tells the fleet. That
// fails as the workbench does (ErrUnavailable).
func (s *Service) manifest(ctx context.Context, id string, v *store.Version) ([]store.Capability, error) {
	if v.Derived != nil && v.Derived.HasCapabilities {
		return v.Derived.Capabilities, nil
	}
	if len(v.Source) > MaxSourceBytes {
		return nil, fmt.Errorf("%w: the document is larger than 512 KiB", ErrTooLarge)
	}
	val, err := s.cfg.Workbench.Validate(ctx, v.Source)
	if err != nil {
		return nil, fmt.Errorf("validate: %w", err)
	}
	caps := storeCaps(val.Capabilities)
	if rt := s.runtime(); rt != nil {
		if err := rt.SetCapabilities(ctx, id, v.Number, caps); err != nil {
			return nil, err
		}
	}
	s.cfg.Fleet.SetCapabilities(id, v.Number, caps)
	if v.Derived != nil {
		v.Derived.Capabilities, v.Derived.HasCapabilities = caps, true
	}
	return caps, nil
}

// refuseUngrantable returns a *fleet.UngrantableError for a version whose
// manifest needs what the sandbox cannot grant.
func refuseUngrantable(id string, number int, caps []store.Capability) error {
	if bad := fleet.Ungrantable(caps); len(bad) > 0 {
		return &fleet.UngrantableError{Integration: id, Version: number, Capabilities: bad}
	}
	return nil
}
