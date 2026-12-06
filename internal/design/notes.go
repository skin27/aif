package design

import (
	"context"
	"errors"
	"fmt"

	"github.com/skin27/aif/internal/store"
)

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
		out = append(out, Note{Flow: n.Flow, Step: n.Step, Markdown: n.Markdown, Author: n.Author, UpdatedAt: n.UpdatedAt})
	}
	return out, nil
}

// PutNote sets the note of a target, written by a person: the integration
// (flow and step empty), a flow (step empty) or a step.
func (s *Service) PutNote(ctx context.Context, id, flow, step, markdown string) (Note, error) {
	return s.PutNoteBy(ctx, id, flow, step, markdown, AuthorHuman)
}

// PutNoteBy is PutNote by an author: AuthorHuman or AuthorAI.
func (s *Service) PutNoteBy(ctx context.Context, id, flow, step, markdown, author string) (Note, error) {
	if author != AuthorHuman && author != AuthorAI {
		return Note{}, fmt.Errorf("a note's author is %s or %s, not %q", AuthorHuman, AuthorAI, author)
	}
	if step != "" && flow == "" {
		return Note{}, errors.New("a note on a step needs its flow")
	}
	if _, err := s.integration(id); err != nil {
		return Note{}, err
	}
	n := store.Note{IntegrationID: id, Flow: flow, Step: step, Markdown: markdown, Author: author, UpdatedAt: s.now()}
	if err := s.cfg.Store.PutNote(ctx, n); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Note{}, notFound("there is no integration %s", id)
		}
		return Note{}, err
	}
	return Note{Flow: flow, Step: step, Markdown: markdown, Author: n.Author, UpdatedAt: n.UpdatedAt}, nil
}

// DeleteNote deletes the note of a target, if there is one.
func (s *Service) DeleteNote(ctx context.Context, id, flow, step string) error {
	if _, err := s.integration(id); err != nil {
		return err
	}
	return s.cfg.Store.DeleteNote(ctx, id, flow, step)
}
