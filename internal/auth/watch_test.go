package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/skin27/aif/internal/store"
)

func oidcFor(t *testing.T, access store.Access) *Service {
	t.Helper()
	s, err := New(Config{Store: access, OIDC: &OIDC{Issuer: "http://127.0.0.1:1", ClientID: "c", PublicURL: "http://127.0.0.1:2"}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	case <-time.After(100 * time.Millisecond):
		return false
	}
}

// A logout or a deleted token that lands after a request was authenticated
// and before its stream watches for it still ends the stream.
func TestARevokeBeforeTheWatchEndsTheStream(t *testing.T) {
	ctx := context.Background()
	db := openStore(t)
	s := oidcFor(t, db)
	now := time.Now().UTC()
	if err := db.PutUser(ctx, store.User{ID: "u1", Name: "U", Role: string(Viewer)}); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"one", "two"} {
		if err := db.CreateAuthSession(ctx, store.AuthSession{IDHash: hash(value), UserID: "u1", Role: string(Viewer), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	bySession := func(value string) Identity {
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: value})
		return s.Authenticate(req)
	}
	gone, kept := bySession("one"), bySession("two")
	if gone.Via != ViaSession || kept.Via != ViaSession {
		t.Fatalf("identities = %+v, %+v", gone, kept)
	}
	// The session ends now: no stream watches it yet.
	if err := s.endSession(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	ended, stop := s.Watch(gone)
	defer stop()
	if !closed(ended) {
		t.Error("the stream of a session that ended before its watch goes on")
	}
	still, stopKept := s.Watch(kept)
	defer stopKept()
	if closed(still) {
		t.Error("the stream of a session that goes on ended")
	}

	tok, value, err := s.CreateToken(ctx, kept, "t", []Role{Viewer}, 1)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+value)
	byToken := s.Authenticate(req)
	if err := s.DeleteToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	ended, stopToken := s.Watch(byToken)
	defer stopToken()
	if !closed(ended) {
		t.Error("the stream of a token deleted before its watch goes on")
	}
}

// failingDelete is a store that cannot forget a session.
type failingDelete struct{ *store.SQLite }

func (failingDelete) DeleteAuthSession(context.Context, string) error {
	return errors.New("disk full")
}

func TestALogoutThatFailsSaysSo(t *testing.T) {
	ctx := context.Background()
	db := openStore(t)
	s := oidcFor(t, failingDelete{db})
	now := time.Now().UTC()
	if err := db.CreateAuthSession(ctx, store.AuthSession{IDHash: hash("v"), UserID: "u1", Role: string(Viewer), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: "v"})
	id := s.Authenticate(req)
	ended, stop := s.Watch(id)
	defer stop()
	clear, err := s.Logout(req)
	if err == nil || clear {
		t.Errorf("a logout the store refused: clear %v, err %v", clear, err)
	}
	if closed(ended) {
		t.Error("the stream ended although the session still counts")
	}
	if again := s.Authenticate(req); again.Via != ViaSession {
		t.Errorf("the session after a failed logout = %+v", again)
	}
}

func TestReservedSubjects(t *testing.T) {
	for sub, want := range map[string]bool{"": false, " ": false, "local": false, "sentinel": false, "*": false, "u-1": true, "Local": true} {
		if got := validSubject(sub); got != want {
			t.Errorf("validSubject(%q) = %v", sub, got)
		}
	}
}
