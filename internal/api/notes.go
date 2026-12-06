package api

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"

	"github.com/skin27/aif/internal/design"
)

func (s *server) listNotes(w http.ResponseWriter, r *http.Request) {
	notes, err := s.cfg.Design.Notes(r.Context(), r.PathValue("id"))
	if err != nil {
		s.designError(w, r, err)
		return
	}
	out := noteList{Notes: make([]note, 0, len(notes))}
	for _, n := range notes {
		out.Notes = append(out.Notes, noteView(n))
	}
	s.ok(w, http.StatusOK, out)
}

// targetOf checks a target: a step needs its flow, and what is given is
// not empty.
func targetOf(flow, step *string) (f, st string, detail string) {
	if flow != nil {
		if *flow == "" {
			return "", "", "flow must not be empty"
		}
		f = *flow
	}
	if step != nil {
		if *step == "" {
			return "", "", "step must not be empty"
		}
		if f == "" {
			return "", "", "a step needs its flow"
		}
		st = *step
	}
	return f, st, ""
}

func (s *server) putNote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target   json.RawMessage `json:"target"`
		Markdown *string         `json:"markdown"`
	}
	if status, detail := decodeBody(w, r, &req, "target", "markdown"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	if req.Target == nil {
		s.problem(w, http.StatusBadRequest, "target is required")
		return
	}
	var t target
	if status, detail := decodeExact(req.Target, "target", &t, "flow", "step"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	flow, step, detail := targetOf(t.Flow, t.Step)
	if detail != "" {
		s.problem(w, http.StatusBadRequest, detail)
		return
	}
	switch {
	case req.Markdown == nil || *req.Markdown == "":
		s.problem(w, http.StatusBadRequest, "markdown is required")
		return
	case utf8.RuneCountInString(*req.Markdown) > design.MaxNoteRunes:
		s.problem(w, http.StatusBadRequest, "markdown is longer than 65536 characters")
		return
	}
	n, err := s.cfg.Design.PutNote(r.Context(), r.PathValue("id"), flow, step, *req.Markdown)
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, noteView(n))
}

func (s *server) deleteNote(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var flow, step *string
	for _, p := range []struct {
		name string
		dst  **string
	}{{"flow", &flow}, {"step", &step}} {
		values, given := query[p.name]
		if !given {
			continue
		}
		if len(values) > 1 {
			s.problem(w, http.StatusBadRequest, p.name+" is given more than once")
			return
		}
		*p.dst = &values[0]
	}
	f, st, detail := targetOf(flow, step)
	if detail != "" {
		s.problem(w, http.StatusBadRequest, detail)
		return
	}
	if err := s.cfg.Design.DeleteNote(r.Context(), r.PathValue("id"), f, st); err != nil {
		s.designError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
