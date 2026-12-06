package design

import (
	"context"
	"errors"
	"fmt"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/store"
)

// ErrHumanNote is returned when an agent would replace a note written by a
// person, which no agent ever does.
var ErrHumanNote = errors.New("the note there was written by a person, and an agent never replaces it")

// ErrNotOwnNote is returned when an agent that writes over its own notes
// only, the sentinel, would replace a note of a person or of another.
var ErrNotOwnNote = errors.New("the note there is not this agent's own, and it is not replaced")

// Notes returns every note of an integration, sorted by flow and step.
func (s *Service) Notes(ctx context.Context, id string) ([]Note, error) {
	if _, err := s.integration(id); err != nil {
		return nil, err
	}
	notes, err := s.cfg.Store.Notes(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]Note, 0, len(notes))
	for _, n := range notes {
		out = append(out, Note{Flow: n.Flow, Step: n.Step, Markdown: n.Markdown, Author: n.Author, UpdatedAt: n.UpdatedAt, By: byName(n.By)})
	}
	return out, nil
}

// byName is who a note was written for: as kept, local when nothing was.
func byName(name string) string {
	if name == "" {
		return auth.Local.Name
	}
	return name
}

// PutNote sets the note of a target, written by a person: the integration
// (flow and step empty), a flow (step empty) or a step.
func (s *Service) PutNote(ctx context.Context, id, flow, step, markdown string) (Note, error) {
	return s.PutNoteBy(ctx, id, flow, step, markdown, AuthorHuman)
}

// PutNoteBy is PutNote by an author: AuthorHuman or AuthorAI. It is written
// for the user the context acts for. A note of AuthorAI never replaces one
// of a person: that is ErrHumanNote, and the note stays.
func (s *Service) PutNoteBy(ctx context.Context, id, flow, step, markdown, author string) (Note, error) {
	if author != AuthorHuman && author != AuthorAI {
		return Note{}, fmt.Errorf("a note's author is %s or %s, not %q", AuthorHuman, AuthorAI, author)
	}
	if author == AuthorAI {
		return s.PutAgentNote(ctx, id, flow, step, markdown, "")
	}
	return s.putNote(ctx, id, flow, step, markdown, author, "")
}

// PutAgentNote writes the note of a target for an agent (author ai, by the
// user the context acts for), unless the target has a note of a person
// (ErrHumanNote), or, when onlyBy (a user's id) is not empty, a note by
// anyone but onlyBy (ErrNotOwnNote): the sentinel writes over its own notes
// only.
func (s *Service) PutAgentNote(ctx context.Context, id, flow, step, markdown, onlyBy string) (Note, error) {
	return s.putNote(ctx, id, flow, step, markdown, AuthorAI, onlyBy)
}

func (s *Service) putNote(ctx context.Context, id, flow, step, markdown, author, onlyBy string) (Note, error) {
	if step != "" && flow == "" {
		return Note{}, errors.New("a note on a step needs its flow")
	}
	if _, err := s.integration(id); err != nil {
		return Note{}, err
	}
	actor := auth.Actor(ctx)
	n := store.Note{IntegrationID: id, Flow: flow, Step: step, Markdown: markdown, Author: author, UpdatedAt: s.now(), ByID: actor.ID, By: actor.Name}
	var err error
	if author == AuthorAI {
		err = s.cfg.Store.PutAgentNote(ctx, n, onlyBy)
	} else {
		err = s.cfg.Store.PutNote(ctx, n)
	}
	switch {
	case errors.Is(err, store.ErrNoteProtected) && onlyBy != "":
		return Note{}, ErrNotOwnNote
	case errors.Is(err, store.ErrNoteProtected):
		return Note{}, ErrHumanNote
	case errors.Is(err, store.ErrNotFound):
		return Note{}, notFound("there is no integration %s", id)
	case err != nil:
		return Note{}, err
	}
	return Note{Flow: flow, Step: step, Markdown: markdown, Author: n.Author, UpdatedAt: n.UpdatedAt, By: byName(n.By)}, nil
}

// DeleteNote deletes the note of a target, if there is one.
func (s *Service) DeleteNote(ctx context.Context, id, flow, step string) error {
	if _, err := s.integration(id); err != nil {
		return err
	}
	return s.cfg.Store.DeleteNote(ctx, id, flow, step)
}
