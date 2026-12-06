package design

import (
	"context"
	"errors"
	"strconv"

	"github.com/skin27/aif/internal/dil"
)

// revision is one side of a diff.
type revision struct {
	text  string
	graph *dil.Graph // nil when it does not parse
}

// revisionOf reads a revision: a version number, or RevisionDraft.
func (s *Service) revisionOf(ctx context.Context, id, rev string) (revision, error) {
	if rev == RevisionDraft {
		d, err := s.draft(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return revision{}, notFound("integration %s has no draft", id)
		}
		if err != nil {
			return revision{}, err
		}
		g, err := graphOf(d.Derived)
		if err != nil {
			return revision{}, err
		}
		text := d.Derived.CanonicalText
		if !d.Derived.Parsed {
			// It has no canonical text: the diff is of what was written.
			text = d.Source
		}
		return revision{text: text, graph: g}, nil
	}
	number, err := strconv.Atoi(rev)
	if err != nil || number < 1 {
		return revision{}, notFound("there is no revision %s", strconv.Quote(rev))
	}
	v, err := s.version(ctx, id, number)
	if err != nil {
		return revision{}, err
	}
	derived, g, err := s.derive(ctx, id, &v)
	if err != nil {
		return revision{}, err
	}
	text := derived.CanonicalText
	if !derived.Parsed {
		text = v.Source
	}
	return revision{text: text, graph: g}, nil
}

// Diff returns the line diff of the canonical texts of two revisions and
// what changed in their structure.
func (s *Service) Diff(ctx context.Context, id, from, to string) (Diff, error) {
	if _, err := s.integration(id); err != nil {
		return Diff{}, err
	}
	a, err := s.revisionOf(ctx, id, from)
	if err != nil {
		return Diff{}, err
	}
	b, err := s.revisionOf(ctx, id, to)
	if err != nil {
		return Diff{}, err
	}
	lines := dil.Diff(a.text, b.text, dil.DiffBound{})
	out := Diff{From: from, To: to, Lines: lines.Lines, Added: lines.Added, Removed: lines.Removed}
	if a.graph != nil && b.graph != nil {
		c := dil.Compare(a.graph, b.graph)
		out.Changes = &c
	}
	return out, nil
}
