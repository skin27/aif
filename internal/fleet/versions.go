package fleet

import (
	"context"
	"fmt"
	"slices"

	"github.com/skin27/aif/internal/store"
)

// SetEntryFlows records the entry flows of a version of an integration,
// once its structure is known, and reports whether all its flows count all
// the same: they do when the version counted before its entry flows were
// known, so that what it counted does not go down. The caller keeps that
// with the version.
func (f *Fleet) SetEntryFlows(id string, version int, flows []string) (countsAll bool) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return false
	}
	c := e.entries[version]
	c.entry = slices.Clone(flows)
	e.entries[version] = c
	f.refresh(e, now)
	return c.all
}

// VersionAdded records that an integration has a new latest version, saved
// from its draft, which is gone: the summary is published.
func (f *Fleet) VersionAdded(id string, latest int, flows []string) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return
	}
	if flows != nil {
		e.entries[latest] = counting{entry: slices.Clone(flows)}
	}
	e.in.Latest = max(e.in.Latest, latest)
	e.in.HasDraft = false
	f.refresh(e, now)
}

// DraftChanged records whether an integration has a draft, and publishes
// its summary when that changed.
func (f *Fleet) DraftChanged(id string, has bool) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return
	}
	e.in.HasDraft = has
	f.refresh(e, now)
}

// Deploy makes a version the deployed one and returns the summary as it is
// then. When the integration should run, its instances are replaced as its
// scaling class says, and the summary carries a rollout that progresses:
// when the new version is not ready within the rollout deadline, or keeps
// failing, the fleet deploys the version before it again (see
// checkRollouts). Deploying the deployed version changes nothing. The
// caller has checked that the version exists and may run.
func (f *Fleet) Deploy(ctx context.Context, id string, version int) (Summary, error) {
	return f.DeployIf(ctx, id, version, nil)
}

// DeployIf is Deploy when the integration is as expected (nil expects
// nothing), else a *MovedError.
func (f *Fleet) DeployIf(ctx context.Context, id string, version int, expect *Expect) (Summary, error) {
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
	if e.in.Version == version {
		summary := e.summary
		f.mu.Unlock()
		return summary, nil
	}
	if err := e.refuseUngrantable(version); err != nil {
		f.mu.Unlock()
		return Summary{}, err
	}
	// While it runs, the deploy is a rollout that the fleet follows, from
	// the version that was ready last (a deploy during a rollout keeps the
	// version that rollout would go back to). While it is stopped, only the
	// deployed version changes; its rollout comes at the next Play.
	rollout := e.rollout
	if e.in.Desired == store.DesiredRunning {
		rollout = Rollout{From: e.fromVersion(), To: version, Phase: RolloutProgressing, StartedAt: f.now()}
	}
	f.mu.Unlock()

	if err := f.deploy(ctx, e, id, version, rollout); err != nil {
		return Summary{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return e.summary, nil
}
