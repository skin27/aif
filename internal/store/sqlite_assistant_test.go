package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestConversationsRoundTrip(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	at := t0
	for _, id := range []string{"a", "b"} {
		if err := s.CreateSession(ctx, Session{ID: id, CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Second)
	}
	if err := s.StartTurn(ctx, TurnStart{
		SessionID: "a", Title: "Show me what fails",
		Message: ChatMessage{ID: "m1", Role: RoleUser, CreatedAt: at, Text: "Show me what fails", Context: `{"route":"/"}`, Delivered: true},
		Entry:   TranscriptEntry{Role: RoleUser, Content: `[{"type":"text","text":"Show me what fails"}]`, Prompt: "p1", CreatedAt: at},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendTranscript(ctx, "a", 1234, TranscriptEntry{Role: RoleAssistant, Content: `[{"type":"text","text":"ok"}]`, Prompt: "p1", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMessage(ctx, "a", ChatMessage{ID: "m2", Role: RoleAssistant, CreatedAt: at, Text: "ok", ToolCalls: `[]`, StopReason: "end", Delivered: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMessage(ctx, "a", ChatMessage{ID: "n1", Role: RoleNote, CreatedAt: at.Add(time.Second), Text: "approved"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMessage(ctx, "nope", ChatMessage{ID: "x", Role: RoleNote, CreatedAt: at}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a message of no conversation: %v", err)
	}

	s = reopen(t, s, path)
	sessions, err := s.Sessions(ctx, 100)
	if err != nil || len(sessions) != 2 || sessions[0].ID != "a" {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	if a := sessions[0]; a.Title != "Show me what fails" || a.TokensUsed != 1234 || !a.UpdatedAt.Equal(at.Add(time.Second)) {
		t.Errorf("session a = %+v", a)
	}
	notes, err := s.PendingNotes(ctx, "a")
	if err != nil || len(notes) != 1 || notes[0].ID != "n1" {
		t.Fatalf("pending notes = %+v, %v", notes, err)
	}
	// The next turn delivers the note; a title is set once.
	if err := s.StartTurn(ctx, TurnStart{
		SessionID: "a", Title: "another title", Delivered: []string{"n1"},
		Message: ChatMessage{ID: "m3", Role: RoleUser, CreatedAt: at.Add(2 * time.Second), Text: "next", Delivered: true},
		Entry:   TranscriptEntry{Role: RoleUser, Content: `[]`, Prompt: "p1", CreatedAt: at.Add(2 * time.Second)},
	}); err != nil {
		t.Fatal(err)
	}
	if notes, _ := s.PendingNotes(ctx, "a"); len(notes) != 0 {
		t.Errorf("notes after delivery = %+v", notes)
	}
	msgs, err := s.Messages(ctx, "a")
	if err != nil || len(msgs) != 4 || msgs[0].ID != "m1" || msgs[3].ID != "m3" || msgs[1].StopReason != "end" || msgs[0].Context != `{"route":"/"}` {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
	tr, err := s.Transcript(ctx, "a")
	if err != nil || len(tr) != 3 || tr[1].Role != RoleAssistant || tr[1].Content != `[{"type":"text","text":"ok"}]` || tr[0].Prompt != "p1" {
		t.Fatalf("transcript = %+v, %v", tr, err)
	}
	if sess, _ := s.Session(ctx, "a"); sess.Title != "Show me what fails" {
		t.Errorf("title = %q", sess.Title)
	}

	if err := s.CreateChange(ctx, Change{ID: "c1", IntegrationID: "orders", Kind: "deploy", Version: 2, Status: "pending",
		Title: "Deploy orders v2", Review: `{}`, SessionID: "a", CreatedAt: at, AssumedVersion: 1, AssumedDesired: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted session: %v", err)
	}
	if tr, _ := s.Transcript(ctx, "a"); len(tr) != 0 {
		t.Error("the transcript outlived its session")
	}
	if err := s.DeleteSession(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
	c, err := s.Change(ctx, "c1")
	if err != nil || c.SessionID != "a" {
		t.Fatalf("the change request after its session went: %+v, %v", c, err)
	}
}

func TestChangeRequestsAreDecidedOnce(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for i, id := range []string{"c1", "c2", "c3"} {
		integration := "orders"
		if i == 2 {
			integration = "billing"
		}
		if err := s.CreateChange(ctx, Change{ID: id, IntegrationID: integration, Kind: "play", Status: "pending", Title: id,
			Review: `{}`, CreatedAt: t0.Add(time.Duration(i) * time.Second), AssumedDesired: "stopped"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DecideChange(ctx, "c1", "executed", "Started orders", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideChange(ctx, "c1", "rejected", "", t0.Add(time.Minute)); !errors.Is(err, ErrDecided) {
		t.Errorf("decided twice: %v", err)
	}
	if err := s.DecideChange(ctx, "nope", "rejected", "", t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	c, _ := s.Change(ctx, "c1")
	if c.Status != "executed" || c.Outcome != "Started orders" || !c.DecidedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("c1 = %+v", c)
	}
	all, _ := s.Changes(ctx, ChangeFilter{})
	if len(all) != 3 || all[0].ID != "c3" {
		t.Errorf("all = %+v", all)
	}
	pending, _ := s.Changes(ctx, ChangeFilter{Status: "pending", IntegrationID: "orders"})
	if len(pending) != 1 || pending[0].ID != "c2" {
		t.Errorf("pending of orders = %+v", pending)
	}
	if limited, _ := s.Changes(ctx, ChangeFilter{Limit: 1}); len(limited) != 1 {
		t.Errorf("limit = %+v", limited)
	}

	if err := s.Audit(ctx, AuditEntry{At: t0, Kind: "tool", SessionID: "a", Tool: "get_errors", Tier: "read", Outcome: "ok", DurationMs: 12}); err != nil {
		t.Fatal(err)
	}
	if err := s.Audit(ctx, AuditEntry{At: t0, Kind: "decision", ChangeID: "c1", Outcome: "executed"}); err != nil {
		t.Fatal(err)
	}
	log, err := s.AuditLog(ctx, 10)
	if err != nil || len(log) != 2 || log[0].Kind != "decision" || log[1].DurationMs != 12 {
		t.Errorf("audit log = %+v, %v", log, err)
	}
}
