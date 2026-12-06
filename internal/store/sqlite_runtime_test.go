package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestCapabilitiesOfVersionsAndDrafts(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	create(t, s, "orders", "Orders") // version 1, derived before manifests were kept
	caps := []Capability{{Flow: "f", Step: "get", Kind: "net.connect", Target: "${header.host}:443", Dynamic: true}}
	v2 := NewVersion{Source: "v2", Derived: &Derived{Parsed: true, Capabilities: caps, HasCapabilities: true}}
	if _, err := s.AddVersion(ctx, "orders", 1, v2); err != nil {
		t.Fatal(err)
	}
	v, err := s.Version(ctx, "orders", 1)
	if err != nil {
		t.Fatal(err)
	}
	if v.Derived != nil && v.Derived.HasCapabilities {
		t.Errorf("version 1 has a manifest: %+v", v.Derived)
	}
	if err := s.SetCapabilities(ctx, "orders", 1, nil); err != nil {
		t.Fatal(err)
	}
	// Once known, it does not change.
	if err := s.SetCapabilities(ctx, "orders", 1, caps); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCapabilities(ctx, "orders", 9, caps); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetCapabilities of a version that does not exist: %v", err)
	}
	s = reopen(t, s, path)
	all, err := s.VersionCapabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []VersionCapabilities{
		{IntegrationID: "orders", Version: 1, Capabilities: []Capability{}},
		{IntegrationID: "orders", Version: 2, Capabilities: caps},
	}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("manifests = %+v", all)
	}
	got, err := s.Version(ctx, "orders", 2)
	if err != nil || !got.Derived.HasCapabilities || !reflect.DeepEqual(got.Derived.Capabilities, caps) {
		t.Errorf("version 2 = %+v, %v", got.Derived, err)
	}

	d := Draft{IntegrationID: "orders", BaseVersion: 2, Source: "v3", Validation: "{}", UpdatedAt: t0,
		Derived: Derived{Parsed: true, Capabilities: caps, HasCapabilities: true}}
	if err := s.PutDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Draft(ctx, "orders"); err != nil || !got.Derived.HasCapabilities || !reflect.DeepEqual(got.Derived.Capabilities, caps) {
		t.Errorf("draft = %+v, %v", got.Derived, err)
	}
	d.Derived = Derived{Parsed: true}
	if err := s.PutDraft(ctx, d); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Draft(ctx, "orders"); got.Derived.HasCapabilities {
		t.Errorf("a draft without a manifest has one: %+v", got.Derived)
	}
}

func TestAutoscaleState(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	create(t, s, "orders", "Orders")
	all, err := s.Autoscales(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all["orders"] != DefaultAutoscale() {
		t.Errorf("autoscaling of a new integration = %+v", all["orders"])
	}
	a := AutoscaleState{Enabled: false, TargetInFlight: 20, CooldownSeconds: 90, DisabledAt: t0, DisabledCause: AutoscaleOffScale,
		DisabledByID: "u1", DisabledByName: "Ann"}
	if err := s.SetAutoscale(ctx, "orders", a); err != nil {
		t.Fatal(err)
	}
	step := a
	step.Enabled, step.DisabledAt, step.DisabledCause, step.DisabledByID, step.DisabledByName = true, time.Time{}, "", "", ""
	step.StepAt, step.StepFrom, step.StepTo, step.StepReason = t0.Add(time.Minute), 1, 3, "in flight 25 over 1 ready instance, target 10"
	if err := s.AutoscaleStep(ctx, "orders", 3, step, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoscale(ctx, "nope", a); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAutoscale of an unknown integration: %v", err)
	}
	s = reopen(t, s, path)
	all, err = s.Autoscales(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all["orders"] != step {
		t.Errorf("autoscaling = %+v, want %+v", all["orders"], step)
	}
	list, _ := s.Integrations(ctx)
	if list[0].Replicas != 3 || !list[0].UpdatedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("integration after a step = %+v", list[0])
	}
}

func TestSentinelRuns(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	set, err := s.SentinelSettings(ctx)
	if err != nil || set != (SentinelSettings{IntervalMinutes: 15}) {
		t.Errorf("default settings = %+v, %v", set, err)
	}
	if err := s.SetSentinelSettings(ctx, SentinelSettings{Enabled: true, IntervalMinutes: 5, NextRunAt: t0}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LastSentinelRun(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("last run before any: %v", err)
	}
	for i, at := range []time.Time{t0, t0.Add(24 * time.Hour)} {
		id := []string{"sr-old", "sr-new"}[i]
		sess := "cs-" + id
		if err := s.CreateSession(ctx, Session{ID: sess, Title: "Sentinel", CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutSentinelRun(ctx, SentinelRun{ID: id, StartedAt: at, SessionID: sess}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateSession(ctx, Session{ID: "cs-user", CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	done := SentinelRun{ID: "sr-new", StartedAt: t0.Add(24 * time.Hour), EndedAt: t0.Add(25 * time.Hour), SessionID: "cs-sr-new",
		Result: "triaged", Integrations: []string{"orders"}, Notes: 1, Changes: []string{"cr-1"}}
	if err := s.PutSentinelRun(ctx, done); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, path)
	if set, _ := s.SentinelSettings(ctx); set != (SentinelSettings{Enabled: true, IntervalMinutes: 5, NextRunAt: t0}) {
		t.Errorf("settings after reopen = %+v", set)
	}
	last, err := s.LastSentinelRun(ctx)
	if err != nil || !reflect.DeepEqual(last, done) {
		t.Errorf("last run = %+v, %v", last, err)
	}
	users, _ := s.Sessions(ctx, 10)
	if len(users) != 1 || users[0].ID != "cs-user" || users[0].Kind == SessionSentinel {
		t.Errorf("conversations of people = %+v", users)
	}
	runs, _ := s.SentinelSessions(ctx, 10)
	if len(runs) != 2 || runs[0].ID != "cs-sr-new" || runs[0].Kind != SessionSentinel {
		t.Errorf("sentinel conversations = %+v", runs)
	}
	if one, _ := s.Session(ctx, "cs-sr-old"); one.Kind != SessionSentinel {
		t.Error("a sentinel run does not read as one")
	}

	// After 7 days the old run's conversation goes; the last run stays.
	deleted, err := s.ExpireSentinelRuns(ctx, t0.Add(7*24*time.Hour))
	if err != nil || !reflect.DeepEqual(deleted, []string{"cs-sr-new", "cs-sr-old"}) {
		t.Errorf("expired = %v, %v", deleted, err)
	}
	if _, err := s.Session(ctx, "cs-sr-old"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired conversation: %v", err)
	}
	if last, err := s.LastSentinelRun(ctx); err != nil || last.ID != "sr-new" {
		t.Errorf("the last run after expiry = %+v, %v", last, err)
	}
	if id, err := s.LastSentinelSession(ctx); err != nil || id != "" {
		t.Errorf("last sentinel conversation after expiry = %q, %v", id, err)
	}
	if _, err := s.Session(ctx, "cs-user"); err != nil {
		t.Errorf("a person's conversation expired: %v", err)
	}
}

func TestSentinelNotes(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	create(t, s, "orders", "Orders")
	if ok, err := s.SentinelWrote(ctx, "orders", "", "", t0); err != nil || ok {
		t.Errorf("wrote before = %v, %v", ok, err)
	}
	if err := s.MarkSentinelNote(ctx, "orders", "intake", "", t0); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.SentinelWrote(ctx, "orders", "intake", "", t0); !ok {
		t.Error("the sentinel's note does not read as its own")
	}
	if ok, _ := s.SentinelWrote(ctx, "orders", "intake", "", t0.Add(time.Second)); ok {
		t.Error("a note written later reads as the sentinel's")
	}
}
