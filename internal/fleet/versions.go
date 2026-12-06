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
// then. When the integration should run, its runtime is replaced: the
// orchestrator drains the old one and starts the new one, and the state
// reads starting until that is ready. Deploying the deployed version changes
// nothing. The caller has checked that the version exists and may run.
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
	running := e.in.Desired == store.DesiredRunning
	f.mu.Unlock()

	now := f.now()
	if err := f.cfg.Store.Deploy(ctx, id, version, now); err != nil {
		return Summary{}, err
	}
	// Stored: the rest happens whether or not the caller still waits.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	if running {
		// One more look at the old runtime before it goes, so that what it
		// completed since the last poll is counted for its version.
		pollCtx, cancelPoll := context.WithTimeout(ctx, f.cfg.PollTimeout)
		f.poll(pollCtx, f.targets(id), true)
		cancelPoll()
	}
	f.mu.Lock()
	e.in.Version = version
	e.in.UpdatedAt = now
	// The new version has not been ready yet.
	e.ran, e.failure = false, ""
	f.refresh(e, now)
	f.mu.Unlock()
	f.log.Info("version deployed", "integration", id, "version", version)

	f.apply(ctx, id)

	f.mu.Lock()
	defer f.mu.Unlock()
	return e.summary, nil
}
