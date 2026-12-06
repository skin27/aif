package api

import (
	"context"
	"sync"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

// fakeDesign is a Design that creates in a fakeFleet, and otherwise answers
// err, when set, or zero values. It records the calls it gets.
type fakeDesign struct {
	fleet *fakeFleet

	mu    sync.Mutex
	err   error
	calls []string
	edits []dil.Edit
	base  *int
}

func (d *fakeDesign) record(call string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, call)
	return d.err
}

func (d *fakeDesign) called() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.calls...)
}

func (d *fakeDesign) Create(ctx context.Context, n design.NewIntegration) (fleet.Detail, error) {
	if err := d.record("create"); err != nil {
		return fleet.Detail{}, err
	}
	return d.fleet.Create(ctx, fleet.NewIntegration{ID: n.ID, Name: n.Name, Desired: store.DesiredStopped, Version: store.NewVersion{Source: n.Source}})
}

func (d *fakeDesign) Versions(context.Context, string) ([]design.Version, error) {
	return nil, d.record("versions")
}

func (d *fakeDesign) Version(context.Context, string, int) (design.Version, error) {
	return design.Version{}, d.record("version")
}

func (d *fakeDesign) Draft(context.Context, string) (design.Draft, error) {
	return design.Draft{}, d.record("draft")
}

func (d *fakeDesign) PutDraft(_ context.Context, _, _ string, base *int) (design.Draft, error) {
	d.mu.Lock()
	d.base = base
	d.mu.Unlock()
	return design.Draft{}, d.record("putDraft")
}

func (d *fakeDesign) EditDraft(_ context.Context, _ string, base *int, edits []dil.Edit) (design.Draft, error) {
	d.mu.Lock()
	d.base, d.edits = base, edits
	d.mu.Unlock()
	return design.Draft{}, d.record("editDraft")
}

func (d *fakeDesign) DiscardDraft(context.Context, string) error { return d.record("discardDraft") }

func (d *fakeDesign) SaveDraft(context.Context, string, string) (design.Version, error) {
	return design.Version{Number: 2}, d.record("saveDraft")
}

func (d *fakeDesign) Deploy(context.Context, string, int) (fleet.Summary, error) {
	return fleet.Summary{}, d.record("deploy")
}

func (d *fakeDesign) Diff(_ context.Context, _, from, to string) (design.Diff, error) {
	return design.Diff{From: from, To: to}, d.record("diff")
}

func (d *fakeDesign) Notes(context.Context, string) ([]design.Note, error) {
	return nil, d.record("notes")
}

func (d *fakeDesign) PutNote(_ context.Context, _, flow, step, markdown string) (design.Note, error) {
	return design.Note{Flow: flow, Step: step, Markdown: markdown, Author: "human"}, d.record("putNote")
}

func (d *fakeDesign) DeleteNote(context.Context, string, string, string) error {
	return d.record("deleteNote")
}

func (d *fakeDesign) Catalog(context.Context) ([]workbench.CatalogItem, error) {
	return nil, d.record("catalog")
}

func (d *fakeDesign) CatalogEntry(context.Context, string) (workbench.CatalogEntry, error) {
	return workbench.CatalogEntry{}, d.record("catalogEntry")
}
