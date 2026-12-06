package design

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/skin27/aif/internal/workbench"
)

// tierOf is the tier of a step: as the catalog says, extended when it says
// nothing.
func tierOf(t string) string {
	if t == "" {
		return "extended"
	}
	return t
}

// Catalog returns every step of the catalog, one entry per name and kind,
// sorted by name then kind.
func (s *Service) Catalog(ctx context.Context) ([]workbench.CatalogItem, error) {
	items, err := s.cfg.Workbench.CatalogList(ctx)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(items)
	for i := range out {
		out[i].Tier = tierOf(out[i].Tier)
	}
	slices.SortStableFunc(out, func(a, b workbench.CatalogItem) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return out, nil
}

// CatalogEntry returns a step of the catalog with every kind it has.
func (s *Service) CatalogEntry(ctx context.Context, name string) (workbench.CatalogEntry, error) {
	entry, err := s.cfg.Workbench.CatalogGet(ctx, name)
	if errors.Is(err, workbench.ErrUnknownStep) {
		return workbench.CatalogEntry{}, notFound("the catalog has no step %s", strconv.Quote(name))
	}
	if err != nil {
		return workbench.CatalogEntry{}, err
	}
	steps := slices.Clone(entry.Steps)
	for i := range steps {
		steps[i].Tier = tierOf(steps[i].Tier)
	}
	entry.Steps = steps
	return entry, nil
}
