package agent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/store"
)

// A turn in a run of the sentinel acts as the sentinel: its notes are by
// sentinel, over its own notes only, and its proposals are the sentinel's,
// for no user.
func TestATurnOfTheSentinelActsAsTheSentinel(t *testing.T) {
	r := agentrig.New(t, agentrig.Options{})
	r.SeedOrders(true)
	ctx := context.Background()
	alice := auth.WithActor(ctx, auth.User{ID: "alice", Name: "Alice"})
	if _, err := r.Design.PutNote(ctx, "orders", "intake", "", "a person's"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Design.PutNoteBy(alice, "orders", "fulfil", "", "alice's agent", design.AuthorAI); err != nil {
		t.Fatal(err)
	}
	r.Script.Add(
		step{Tools: []use{
			{Name: "set_note", Input: map[string]any{"integration": "orders", "markdown": "backed up"}},
			{Name: "set_note", Input: map[string]any{"integration": "orders", "flow": "intake", "markdown": "over the person's"}},
			{Name: "set_note", Input: map[string]any{"integration": "orders", "flow": "fulfil", "markdown": "over alice's agent"}},
			{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "it fails"}},
		}},
		step{Tools: []use{{Name: "set_note", Input: map[string]any{"integration": "orders", "markdown": "still backed up"}}}},
		step{Text: "Triaged."},
	)
	// A run of the sentinel is written to by no one: its turn is RunSentinel's.
	out, err := r.Agent.RunSentinel(ctx, "Sentinel", []agent.Finding{{Integration: "orders", What: "backed up"}},
		func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	sid := out.SessionID
	if _, err := r.Agent.Send(ctx, sid, "hello", nil); !errors.Is(err, agent.ErrSentinelRun) {
		t.Errorf("a message to a run of the sentinel: %v", err)
	}
	d, err := r.Agent.Session(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var errs []string
	var changeID string
	for _, m := range d.Messages {
		for _, tc := range m.ToolCalls {
			if !tc.OK {
				errs = append(errs, tc.Error)
			}
			if tc.ChangeID != "" {
				changeID = tc.ChangeID
			}
		}
	}
	if len(errs) != 2 || !strings.Contains(errs[0]+errs[1], "person") || !strings.Contains(errs[0]+errs[1], "own") {
		t.Errorf("tool errors = %v", errs)
	}
	notes, err := r.Design.Notes(ctx, "orders")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notes {
		switch n.Flow {
		case "":
			if n.By != "sentinel" || n.Author != design.AuthorAI || n.Markdown != "still backed up" {
				t.Errorf("the sentinel's note = %+v", n)
			}
		case "intake":
			if n.Markdown != "a person's" {
				t.Errorf("the person's note = %+v", n)
			}
		case "fulfil":
			if n.Markdown != "alice's agent" || n.By != "Alice" {
				t.Errorf("alice's agent's note = %+v", n)
			}
		}
	}
	c, err := r.Changes.Get(ctx, changeID)
	if err != nil {
		t.Fatal(err)
	}
	if c.RequestedBy.Kind != changes.BySentinel || c.RequestedBy.User != (auth.User{}) || c.SessionID != sid {
		t.Errorf("the sentinel's proposal = %+v", c.RequestedBy)
	}
	log, err := r.DB.AuditLog(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range log {
		if l.Kind == "tool" && l.UserID != auth.Sentinel.ID {
			t.Errorf("an audit line of the sentinel's turn is for %q", l.UserID)
		}
	}
	// The run is no one's.
	s, err := r.Agent.SessionInfo(ctx, sid)
	if err != nil || s.Kind != store.SessionSentinel || s.Owner != (auth.User{}) {
		t.Errorf("the sentinel's run = %+v, %v", s, err)
	}
}
