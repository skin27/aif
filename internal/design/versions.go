package design

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// integration returns the detail of an integration, or a NotFoundError.
func (s *Service) integration(id string) (fleet.Detail, error) {
	d, err := s.cfg.Fleet.Get(id)
	if errors.Is(err, fleet.ErrNotFound) {
		return fleet.Detail{}, notFound("there is no integration %s", strconv.Quote(id))
	}
	return d, err
}

// version reads a version, or a NotFoundError.
func (s *Service) version(ctx context.Context, id string, number int) (store.Version, error) {
	v, err := s.cfg.Store.Version(ctx, id, number)
	if errors.Is(err, store.ErrNotFound) {
		return store.Version{}, notFound("integration %s has no version %d", id, number)
	}
	return v, err
}

// derive returns what the workbench makes of a version, from the store when
// it was made before. A version of slice 1 has only its source: the first
// time it is needed, the workbench fills in the rest.
func (s *Service) derive(ctx context.Context, id string, v *store.Version) (store.Derived, *dil.Graph, error) {
	if v.Derived != nil {
		g, err := graphOf(*v.Derived)
		if err == nil && v.Derived.Parsed && v.Derived.Scaling == "" {
			// Derived before its scaling class was kept: the graph says.
			err = s.fillScaling(ctx, id, v, g)
		}
		return *v.Derived, g, err
	}
	return s.deriveNow(ctx, id, v, false)
}

// fillScaling keeps the scaling class of a version derived before the class
// was kept, and tells the fleet.
func (s *Service) fillScaling(ctx context.Context, id string, v *store.Version, g *dil.Graph) error {
	scaling, reason := scalingOf(g)
	if err := s.cfg.Store.SetScaling(ctx, id, v.Number, scaling, reason); err != nil {
		return err
	}
	v.Derived.Scaling, v.Derived.ScalingReason = scaling, reason
	s.cfg.Fleet.SetScaling(id, v.Number, scaling, reason)
	return nil
}

// deriveNow asks the workbench for what a version is made of and keeps it.
// counted says that the version has counted already (what Prime reads in
// the store, before the fleet knows it): then all its flows go on counting,
// as they did, and so does a version the fleet says has counted.
func (s *Service) deriveNow(ctx context.Context, id string, v *store.Version, counted bool) (store.Derived, *dil.Graph, error) {
	a, err := s.analyse(ctx, v.Source)
	if err != nil {
		return store.Derived{}, nil, err
	}
	if a.derived.Parsed {
		// The fleet decides first, so that it never counts by one rule
		// and the store keeps another.
		countsAll := s.cfg.Fleet.SetEntryFlows(id, v.Number, a.derived.EntryFlows)
		a.derived.CountsAll = countsAll || counted
		s.cfg.Fleet.SetScaling(id, v.Number, a.derived.Scaling, a.derived.ScalingReason)
	} else {
		s.log.Warn("a version does not parse: it has no structure", "integration", id, "version", v.Number)
	}
	if err := s.cfg.Store.SetDerived(ctx, id, v.Number, a.derived); err != nil {
		return store.Derived{}, nil, err
	}
	s.cfg.Fleet.SetCapabilities(id, v.Number, a.derived.Capabilities)
	v.Derived = &a.derived
	v.IsDerived, v.Parsed, v.FlowCount = true, a.derived.Parsed, a.derived.FlowCount
	return a.derived, a.graph, nil
}

// Prime derives, through the workbench, the versions the fleet counts by
// before it loads: the deployed version of every integration and every
// version that has counts. A version that counted before (a version of
// slice 1) goes on counting all its flows, so that its counts do not go
// down. What cannot be derived now is derived when it is first needed.
func (s *Service) Prime(ctx context.Context) error {
	integrations, err := s.cfg.Store.Integrations(ctx)
	if err != nil {
		return fmt.Errorf("prime: %w", err)
	}
	totals, err := s.cfg.Store.FlowTotals(ctx)
	if err != nil {
		return fmt.Errorf("prime: %w", err)
	}
	type key struct {
		id      string
		version int
	}
	need := make(map[key]bool)
	counted := make(map[key]bool)
	var order []key
	add := func(k key) {
		if !need[k] {
			need[k] = true
			order = append(order, k)
		}
	}
	for _, in := range integrations {
		add(key{in.ID, in.Version})
	}
	for _, t := range totals {
		add(key{t.IntegrationID, t.Version})
		counted[key{t.IntegrationID, t.Version}] = true
	}
	for _, k := range order {
		v, err := s.cfg.Store.Version(ctx, k.id, k.version)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("prime: %w", err)
		}
		if v.Derived != nil {
			// Its scaling class may not be known yet.
			if _, _, err := s.derive(ctx, k.id, &v); err != nil {
				s.log.Warn("scaling class of a version not kept", "integration", k.id, "version", k.version, "error", err)
			}
			// Nor its manifest, which grants its runtimes what they may
			// touch: a version of before slice 6 that runs needs it now.
			if _, err := s.manifest(ctx, k.id, &v); err != nil {
				s.log.Warn("manifest of a version not derived; it runs granted nothing until it is, which is tried again", "integration", k.id, "version", k.version, "error", err)
				s.retryLater(k.id, k.version)
			}
			continue
		}
		if _, _, err := s.deriveNow(ctx, k.id, &v, counted[k]); err != nil {
			s.log.Warn("version not derived, it is tried again", "integration", k.id, "version", k.version, "error", err)
			s.retryLater(k.id, k.version)
		}
	}
	return nil
}

// Versions returns the versions of an integration, newest first.
func (s *Service) Versions(ctx context.Context, id string) ([]Version, error) {
	d, err := s.integration(id)
	if err != nil {
		return nil, err
	}
	heads, err := s.cfg.Store.Versions(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound("there is no integration %s", strconv.Quote(id))
	}
	if err != nil {
		return nil, err
	}
	out := make([]Version, 0, len(heads))
	for _, h := range heads {
		if !h.IsDerived {
			// Its number of flows is not known yet.
			if v, err := s.cfg.Store.Version(ctx, id, h.Number); err == nil {
				if derived, _, err := s.derive(ctx, id, &v); err == nil {
					h.FlowCount = derived.FlowCount
				} else {
					s.log.Warn("version not derived", "integration", id, "version", h.Number, "error", err)
				}
			}
		}
		out = append(out, versionOf(h, d.Version))
	}
	return out, nil
}

func versionOf(h store.VersionHead, deployed int) Version {
	return Version{
		Number: h.Number, CreatedAt: h.CreatedAt, Author: h.Author, Message: h.Message,
		FlowCount: h.FlowCount, SHA256: h.SHA256, Deployed: h.Number == deployed,
		ByID: byID(h.ByID), ByName: byName(cmp.Or(h.ByName, h.ByID)),
	}
}

// byID is who a version was made for: as kept, local when nothing was.
func byID(id string) string {
	if id == "" {
		return auth.Local.ID
	}
	return id
}

// Version returns one version with its source, canonical text and graph.
func (s *Service) Version(ctx context.Context, id string, number int) (Version, error) {
	d, err := s.integration(id)
	if err != nil {
		return Version{}, err
	}
	v, err := s.version(ctx, id, number)
	if err != nil {
		return Version{}, err
	}
	derived, g, err := s.derive(ctx, id, &v)
	if err != nil {
		return Version{}, err
	}
	// A version of before slice 6 has its manifest derived now, which can
	// fail as deriving its canonical forms can.
	caps, err := s.manifest(ctx, id, &v)
	if err != nil {
		return Version{}, err
	}
	out := versionOf(v.VersionHead, d.Version)
	out.FlowCount = derived.FlowCount
	out.Source, out.Canonical, out.Graph = v.Source, derived.CanonicalText, g
	if out.Graph == nil {
		out.Graph = &dil.Graph{Flows: []dil.Flow{}, Links: []dil.FlowLink{}}
	}
	out.Capabilities = designCaps(caps)
	out.Ungrantable = Ungrantable(out.Capabilities)
	return out, nil
}

// Create validates a document and creates an integration with it as
// version 1. A document that does not pass is an *InvalidError.
func (s *Service) Create(ctx context.Context, n NewIntegration) (fleet.Detail, error) {
	if _, err := s.cfg.Fleet.Get(n.ID); err == nil {
		return fleet.Detail{}, fmt.Errorf("integration %q: %w", n.ID, fleet.ErrExists)
	}
	a, err := s.analyse(ctx, n.Source)
	if err != nil {
		return fleet.Detail{}, err
	}
	if !a.validation.Valid {
		return fleet.Detail{}, &InvalidError{Validation: a.validation}
	}
	desired := store.DesiredStopped
	if n.Running {
		desired = store.DesiredRunning
	}
	author := n.Author
	if author == "" {
		author = AuthorHuman
	}
	by := auth.Actor(ctx)
	return s.cfg.Fleet.Create(ctx, fleet.NewIntegration{
		ID: n.ID, Name: n.Name, Desired: desired,
		Version: store.NewVersion{Source: n.Source, Author: author, Derived: &a.derived, ByID: by.ID, ByName: by.Name},
	})
}

// Deploy validates a version again and makes it the deployed one. A version
// that does not pass is an *InvalidError. Deploying the deployed version
// changes nothing.
func (s *Service) Deploy(ctx context.Context, id string, number int) (fleet.Summary, error) {
	return s.DeployIf(ctx, id, number, nil)
}

// DeployIf is Deploy when the integration has the deployed version and
// desired state it expects (nil expects nothing), checked under the lock
// every change of the integration takes; else a *fleet.MovedError.
func (s *Service) DeployIf(ctx context.Context, id string, number int, expect *fleet.Expect) (fleet.Summary, error) {
	unlock, err := s.lock(ctx, id)
	if err != nil {
		return fleet.Summary{}, err
	}
	defer unlock()
	d, err := s.integration(id)
	if err != nil {
		return fleet.Summary{}, err
	}
	if expect != nil && (d.Version != expect.Version || d.Desired != expect.Desired) {
		// Moved on already: the fleet says how, without the workbench.
		return s.cfg.Fleet.DeployIf(ctx, id, number, expect)
	}
	if d.Version == number {
		return d.Summary, nil
	}
	v, err := s.version(ctx, id, number)
	if err != nil {
		return fleet.Summary{}, err
	}
	a, err := s.analyse(ctx, v.Source)
	if err != nil {
		return fleet.Summary{}, err
	}
	if !a.validation.Valid {
		return fleet.Summary{}, &InvalidError{Validation: a.validation}
	}
	// The fleet counts by the entry flows of what it runs.
	if _, _, err := s.derive(ctx, id, &v); err != nil {
		return fleet.Summary{}, err
	}
	// Its runtimes are granted its manifest; what cannot be granted is not
	// deployed.
	caps, err := s.manifest(ctx, id, &v)
	if err != nil {
		return fleet.Summary{}, err
	}
	if err := refuseUngrantable(id, number, caps); err != nil {
		return fleet.Summary{}, err
	}
	return s.cfg.Fleet.DeployIf(ctx, id, number, expect)
}
