package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/skin27/aif/internal/store"
)

func TestRolesAreCumulative(t *testing.T) {
	if got := Approver.Strings(); !reflect.DeepEqual(got, []string{"viewer", "operator", "approver"}) {
		t.Errorf("approver = %v", got)
	}
	if got := None.List(); got == nil || len(got) != 0 {
		t.Errorf("none = %#v", got)
	}
	for _, tc := range []struct {
		have, want Role
		ok         bool
	}{
		{Admin, Viewer, true}, {Operator, Operator, true}, {Operator, Approver, false}, {None, Viewer, false}, {None, None, true},
		{Role("owner"), Viewer, false},
	} {
		if got := tc.have.Includes(tc.want); got != tc.ok {
			t.Errorf("%q includes %q: %v", tc.have, tc.want, got)
		}
	}
	if Highest(Viewer, Role("x"), Approver, Operator) != Approver || Highest() != None {
		t.Error("Highest")
	}
	if Lowest(Admin, Operator) != Operator || Lowest(None, Admin) != None {
		t.Error("Lowest")
	}
}

func TestTheActorOfAContext(t *testing.T) {
	ctx := context.Background()
	if Actor(ctx) != Local {
		t.Errorf("no identity acts as %v", Actor(ctx))
	}
	if Actor(WithIdentity(ctx, Identity{BadToken: true})) != Local {
		t.Error("an identity that is not authenticated is not local")
	}
	alice := User{ID: "a", Name: "Alice"}
	ctx = WithIdentity(ctx, Identity{User: alice, Role: Operator, Via: ViaToken, TokenID: "tok-1"})
	if Actor(ctx) != alice {
		t.Errorf("actor = %v", Actor(ctx))
	}
	id, _ := FromContext(WithActor(ctx, alice))
	if id.TokenID != "tok-1" || id.Via != ViaInternal || id.Role != None {
		t.Errorf("WithActor keeps the token of the same user: %+v", id)
	}
	id, _ = FromContext(WithActor(ctx, Sentinel))
	if id.TokenID != "" || id.User != Sentinel {
		t.Errorf("WithActor for another user: %+v", id)
	}
}

func TestRequireAnswersTheContractsProblems(t *testing.T) {
	h := Require(Operator, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for _, tc := range []struct {
		id      *Identity
		status  int
		code    string
		header  string
		detail  string
		comment string
	}{
		{nil, http.StatusUnauthorized, CodeUnauthenticated, `Bearer realm="aif"`, "", "no identity"},
		{&Identity{BadToken: true}, http.StatusUnauthorized, CodeUnauthenticated, `Bearer realm="aif", error="invalid_token"`, "", "a bad token"},
		{&Identity{User: Local, Role: Viewer, Via: ViaSession}, http.StatusForbidden, CodeForbidden, "", "needs the role operator", "a viewer"},
		{&Identity{User: Local, Role: Operator, Via: ViaToken}, http.StatusTeapot, "", "", "", "an operator"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.id != nil {
			req = req.WithContext(WithIdentity(req.Context(), *tc.id))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var p map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		code, _ := p["code"].(string)
		detail, _ := p["detail"].(string)
		if rec.Code != tc.status || code != tc.code || rec.Header().Get("WWW-Authenticate") != tc.header || (tc.detail != "" && detail != tc.detail) {
			t.Errorf("%s: %d %v %s", tc.comment, rec.Code, rec.Header(), rec.Body)
		}
	}
}

func openStore(t *testing.T) *store.SQLite {
	t.Helper()
	db, err := store.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "aif.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestClaimsMapToRoles(t *testing.T) {
	db := openStore(t)
	s, err := New(Config{Store: db, OIDC: &OIDC{Issuer: "http://i", ClientID: "c", PublicURL: "http://p",
		Groups: map[Role][]string{Viewer: {"staff"}, Approver: {"leads", "staff-leads"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]Role{
		`["staff"]`: Viewer, `["staff","leads"]`: Approver, `"leads"`: Approver, `["other"]`: None, `null`: None, `42`: None, ``: None,
	} {
		if got := s.roleOf(json.RawMessage(raw)); got != want {
			t.Errorf("%s gives %q, want %q", raw, got, want)
		}
	}
	claims := map[string]json.RawMessage{"preferred_username": json.RawMessage(`"al"`), "email": json.RawMessage(`"al@x"`)}
	if u := userOf("sub-1", claims); u != (User{ID: "sub-1", Name: "al", Email: "al@x"}) {
		t.Errorf("user = %+v", u)
	}
	if u := userOf("sub-1", nil); u.Name != "sub-1" {
		t.Errorf("a user without claims = %+v", u)
	}
	if _, err := New(Config{OIDC: &OIDC{Issuer: "http://i", ClientID: "c", PublicURL: "http://p"}}); err == nil {
		t.Error("oidc mode without a store")
	}
	if _, err := New(Config{Store: db, OIDC: &OIDC{Issuer: "http://i", ClientID: "c", PublicURL: "p"}}); err == nil {
		t.Error("a public URL that is not one")
	}
}
