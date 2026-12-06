package design

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// draft reads the draft of an integration, or a NotFoundError.
func (s *Service) draft(ctx context.Context, id string) (store.Draft, error) {
	d, err := s.cfg.Store.Draft(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Draft{}, &NotFoundError{What: "integration " + id + " has no draft", Code: CodeNoDraft}
	}
	return d, err
}

// view renders a stored draft: its graph, and what changed against its base
// version.
func (s *Service) view(ctx context.Context, id string, d store.Draft) (Draft, error) {
	out := Draft{BaseVersion: d.BaseVersion, Source: d.Source, UpdatedAt: d.UpdatedAt}
	if err := json.Unmarshal([]byte(d.Validation), &out.Validation); err != nil {
		return Draft{}, fmt.Errorf("read the stored validation: %w", err)
	}
	if out.Validation.Diagnostics == nil {
		out.Validation.Diagnostics = []Diagnostic{}
	}
	if out.Validation.Valid {
		caps := d.Derived.Capabilities
		if !d.Derived.HasCapabilities {
			// A draft kept before manifests were: the workbench says.
			v, err := s.cfg.Workbench.Validate(ctx, d.Source)
			if err != nil {
				return Draft{}, fmt.Errorf("validate: %w", err)
			}
			caps = storeCaps(v.Capabilities)
			// Kept, so that the next read needs no workbench; only on the
			// draft as it was read.
			if rt := s.runtime(); rt != nil {
				if err := rt.SetDraftCapabilities(ctx, id, d.UpdatedAt, caps); err != nil {
					return Draft{}, err
				}
			}
		}
		out.Capabilities = designCaps(caps)
		out.Ungrantable = Ungrantable(out.Capabilities)
	}
	g, err := graphOf(d.Derived)
	if err != nil || g == nil {
		return out, err
	}
	out.Graph = g
	base, err := s.version(ctx, id, d.BaseVersion)
	if err != nil {
		return Draft{}, err
	}
	// A base of slice 1 is derived now, which needs the workbench.
	_, baseGraph, err := s.derive(ctx, id, &base)
	if err != nil {
		return Draft{}, err
	}
	if baseGraph != nil {
		c := dil.Compare(baseGraph, g)
		out.Changes = &c
	}
	return out, nil
}

// Draft returns the draft of an integration.
func (s *Service) Draft(ctx context.Context, id string) (Draft, error) {
	if _, err := s.integration(id); err != nil {
		return Draft{}, err
	}
	d, err := s.draft(ctx, id)
	if err != nil {
		return Draft{}, err
	}
	return s.view(ctx, id, d)
}

// baseFor returns the version a new draft is based on: the one asked for,
// or else the latest.
func (s *Service) baseFor(ctx context.Context, id string, asked *int) (store.Version, error) {
	number := 0
	if asked != nil {
		number = *asked
	} else {
		heads, err := s.cfg.Store.Versions(ctx, id)
		if err != nil {
			return store.Version{}, err
		}
		if len(heads) == 0 {
			return store.Version{}, notFound("integration %s has no version", id)
		}
		number = heads[0].Number
	}
	return s.version(ctx, id, number)
}

// PutDraft replaces the source of the draft, making the draft when there is
// none (based on base, or the latest version), and validates it. A source
// that does not pass is kept all the same.
func (s *Service) PutDraft(ctx context.Context, id, source string, base *int) (Draft, error) {
	unlock, err := s.lock(ctx, id)
	if err != nil {
		return Draft{}, err
	}
	defer unlock()
	if _, err := s.integration(id); err != nil {
		return Draft{}, err
	}
	baseVersion := 0
	if existing, err := s.draft(ctx, id); err == nil {
		baseVersion = existing.BaseVersion
	} else if !errors.Is(err, ErrNotFound) {
		return Draft{}, err
	} else {
		v, err := s.baseFor(ctx, id, base)
		if err != nil {
			return Draft{}, err
		}
		baseVersion = v.Number
	}
	a, err := s.analyse(ctx, source)
	if err != nil {
		return Draft{}, err
	}
	return s.store(ctx, id, baseVersion, source, a)
}

// store keeps a draft and tells the fleet it is there.
func (s *Service) store(ctx context.Context, id string, base int, source string, a analysis) (Draft, error) {
	d, err := s.draftOf(id, base, source, a)
	if err != nil {
		return Draft{}, err
	}
	if err := s.cfg.Store.PutDraft(ctx, d); err != nil {
		return Draft{}, err
	}
	s.cfg.Fleet.DraftChanged(id, true)
	return s.view(ctx, id, d)
}

// draftOf is the draft a document would make, as the store keeps it.
func (s *Service) draftOf(id string, base int, source string, a analysis) (store.Draft, error) {
	validation, err := json.Marshal(a.validation)
	if err != nil {
		return store.Draft{}, fmt.Errorf("encode the validation: %w", err)
	}
	return store.Draft{
		IntegrationID: id, BaseVersion: base, Source: source,
		Derived: a.derived, Validation: string(validation), UpdatedAt: s.now(),
	}, nil
}

// EditDraft applies edits to the canonical form of the draft, all or none,
// prints it as the draft's source and validates it. Without a draft, one is
// made from base, or the latest version. An edit that names a flow or step
// the document does not have is a *RefusedError; a draft that does not
// parse a *ConflictError. Edits that change nothing make no draft: without
// one, the answer is the draft the base version would make, and nothing is
// kept.
func (s *Service) EditDraft(ctx context.Context, id string, base *int, edits []dil.Edit) (Draft, error) {
	unlock, err := s.lock(ctx, id)
	if err != nil {
		return Draft{}, err
	}
	defer unlock()
	if _, err := s.integration(id); err != nil {
		return Draft{}, err
	}
	var canonical string
	baseVersion := 0
	fresh := false // no draft exists
	if existing, err := s.draft(ctx, id); err == nil {
		if !existing.Derived.Parsed {
			return Draft{}, &ConflictError{Title: TitleUnparsed, Detail: "the draft does not parse, so it has no structure to edit: fix its source, or discard it"}
		}
		canonical, baseVersion = existing.Derived.CanonicalJSON, existing.BaseVersion
	} else if !errors.Is(err, ErrNotFound) {
		return Draft{}, err
	} else {
		v, err := s.baseFor(ctx, id, base)
		if err != nil {
			return Draft{}, err
		}
		derived, _, err := s.derive(ctx, id, &v)
		if err != nil {
			return Draft{}, err
		}
		if !derived.Parsed {
			return Draft{}, &ConflictError{Title: TitleUnparsed, Detail: fmt.Sprintf("version %d does not parse, so it has no structure to edit", v.Number)}
		}
		canonical, baseVersion, fresh = derived.CanonicalJSON, v.Number, true
	}

	var doc *dil.Node
	if canonical != "" {
		if doc, err = dil.Decode([]byte(canonical)); err != nil {
			return Draft{}, fmt.Errorf("read the canonical JSON: %w", err)
		}
	}
	edited, err := dil.Apply(doc, edits)
	if errors.Is(err, dil.ErrTarget) {
		return Draft{}, &RefusedError{Op: "an edit names what the draft does not have", Detail: err.Error()}
	}
	if err != nil {
		return Draft{}, fmt.Errorf("apply the edits: %w", err)
	}
	canonicalJSON := string(dil.Encode(edited))
	text, err := s.cfg.Workbench.Convert(ctx, canonicalJSON, "dil")
	var te *runtime.ToolError
	if errors.As(err, &te) {
		return Draft{}, &RefusedError{Op: "the workbench cannot print the edited document", Detail: te.Message}
	}
	if err != nil {
		return Draft{}, fmt.Errorf("print the edited document: %w", err)
	}
	c, err := s.check(ctx, text)
	if err != nil {
		return Draft{}, err
	}
	a, err := s.finish(ctx, text, canonicalJSON, edited, validationOf(c.validation, true, s.now()), c.links, c.validation.Capabilities)
	if err != nil {
		return Draft{}, err
	}
	if fresh && canonicalJSON == canonical {
		d, err := s.draftOf(id, baseVersion, text, a)
		if err != nil {
			return Draft{}, err
		}
		return s.view(ctx, id, d)
	}
	return s.store(ctx, id, baseVersion, text, a)
}

// DiscardDraft discards the draft of an integration, if it has one.
func (s *Service) DiscardDraft(ctx context.Context, id string) error {
	unlock, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := s.integration(id); err != nil {
		return err
	}
	had, err := s.cfg.Store.DeleteDraft(ctx, id)
	if err != nil {
		return err
	}
	if had {
		s.cfg.Fleet.DraftChanged(id, false)
	}
	return nil
}

// SaveDraft validates the draft again and saves it as the next version,
// which discards it. It is a *ConflictError when the draft is not based on
// the latest version or does not differ from it, and an *InvalidError when
// it does not pass.
func (s *Service) SaveDraft(ctx context.Context, id, message string) (Version, error) {
	return s.SaveDraftBy(ctx, id, message, AuthorHuman)
}

// SaveDraftBy is SaveDraft by an author: AuthorHuman or AuthorAI.
func (s *Service) SaveDraftBy(ctx context.Context, id, message, author string) (Version, error) {
	unlock, err := s.lock(ctx, id)
	if err != nil {
		return Version{}, err
	}
	defer unlock()
	detail, err := s.integration(id)
	if err != nil {
		return Version{}, err
	}
	d, err := s.draft(ctx, id)
	if err != nil {
		return Version{}, err
	}
	if detail.LatestVersion != d.BaseVersion {
		return Version{}, &ConflictError{Title: TitleStale, Code: CodeStale, Detail: fmt.Sprintf("the draft is based on version %d; version %d was saved since", d.BaseVersion, detail.LatestVersion)}
	}
	a, err := s.analyse(ctx, d.Source)
	if err != nil {
		return Version{}, err
	}
	if !a.validation.Valid {
		return Version{}, &InvalidError{Validation: a.validation}
	}
	base, err := s.version(ctx, id, d.BaseVersion)
	if err != nil {
		return Version{}, err
	}
	baseDerived, _, err := s.derive(ctx, id, &base)
	if err != nil {
		return Version{}, err
	}
	if base.Source == d.Source || (baseDerived.Parsed && baseDerived.CanonicalText == a.derived.CanonicalText) {
		return Version{}, &ConflictError{Title: TitleUnchanged, Code: CodeNoChange, Detail: fmt.Sprintf("the draft reads as version %d does", d.BaseVersion)}
	}
	number, err := s.cfg.Store.AddVersion(ctx, id, d.BaseVersion, store.NewVersion{
		Source: d.Source, Author: author, Message: message, CreatedAt: s.now(), Derived: &a.derived,
		ByID: auth.Actor(ctx).ID, ByName: auth.Actor(ctx).Name,
	})
	if errors.Is(err, store.ErrStale) {
		return Version{}, &ConflictError{Title: TitleStale, Code: CodeStale, Detail: "another version was saved since the draft was made"}
	}
	if err != nil {
		return Version{}, err
	}
	s.cfg.Fleet.VersionAdded(id, number, a.derived.EntryFlows)
	s.cfg.Fleet.SetScaling(id, number, a.derived.Scaling, a.derived.ScalingReason)
	s.cfg.Fleet.SetCapabilities(id, number, a.derived.Capabilities)
	s.log.Info("version saved", "integration", id, "version", number)
	v, err := s.version(ctx, id, number)
	if err != nil {
		return Version{}, err
	}
	out := versionOf(v.VersionHead, detail.Version)
	out.Source, out.Canonical, out.Graph = v.Source, a.derived.CanonicalText, a.graph
	out.Capabilities = designCaps(a.derived.Capabilities)
	out.Ungrantable = Ungrantable(out.Capabilities)
	return out, nil
}
