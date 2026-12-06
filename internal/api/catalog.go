package api

import "net/http"

func (s *server) listCatalog(w http.ResponseWriter, r *http.Request) {
	items, err := s.cfg.Design.Catalog(r.Context())
	if err != nil {
		s.designError(w, r, err)
		return
	}
	out := catalogList{Steps: make([]catalogItem, 0, len(items))}
	for _, it := range items {
		out.Steps = append(out.Steps, catalogItemView(it))
	}
	s.ok(w, http.StatusOK, out)
}

func (s *server) getCatalogEntry(w http.ResponseWriter, r *http.Request) {
	entry, err := s.cfg.Design.CatalogEntry(r.Context(), r.PathValue("name"))
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, catalogEntryView(entry))
}
