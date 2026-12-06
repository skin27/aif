package api

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/auth"
)

func TestPersonalAccessTokens(t *testing.T) {
	env := newAccessEnv(t)
	ops := env.signIn(t, "u-ops", auth.Operator)

	// Made: the value is in this answer only.
	created := env.call(t, ops.Client, "", http.MethodPost, "/api/tokens", `{"name":"ci","roles":["operator"],"expiresInDays":30}`).want(t, http.StatusCreated)
	wantKeys(t, "created token", created, "id", "name", "user", "roles", "createdAt", "expiresAt", "token")
	value := created["token"].(string)
	if !strings.HasPrefix(value, "aif_pat_") || len(value) > len("aif_pat_")+64 || len(value) < len("aif_pat_")+43 {
		t.Errorf("token value %q", value)
	}
	if !reflect.DeepEqual(roles(created), []string{"viewer", "operator"}) || created["user"].(map[string]any)["id"] != "u-ops" ||
		created["user"].(map[string]any)["name"] != "Name of u-ops" || created["name"] != "ci" {
		t.Errorf("created = %v", created)
	}
	if want := env.clock.Now().Add(30 * 24 * time.Hour).Format(time.RFC3339); created["expiresAt"] != want {
		t.Errorf("expiresAt = %v, want %s", created["expiresAt"], want)
	}
	id := created["id"].(string)

	// Listed without the value, and never used yet.
	list := env.call(t, ops.Client, "", http.MethodGet, "/api/tokens", "").want(t, http.StatusOK)
	tokens := list["tokens"].([]any)
	if len(tokens) != 1 {
		t.Fatalf("tokens = %v", list)
	}
	wantKeys(t, "listed token", tokens[0].(map[string]any), "id", "name", "user", "roles", "createdAt", "expiresAt")

	// Used: it acts as its user with its roles, and its use is recorded to
	// the minute.
	info := env.call(t, nil, value, http.MethodGet, "/api/session", "").want(t, http.StatusOK)
	if info["authenticated"] != true || info["user"].(map[string]any)["id"] != "u-ops" || !reflect.DeepEqual(roles(info), []string{"viewer", "operator"}) ||
		info["expiresAt"] != created["expiresAt"] {
		t.Errorf("session of a token = %v", info)
	}
	env.call(t, nil, value, http.MethodGet, "/api/integrations", "").want(t, http.StatusOK)
	used := env.call(t, ops.Client, "", http.MethodGet, "/api/tokens", "").want(t, http.StatusOK)["tokens"].([]any)[0].(map[string]any)
	if want := env.clock.Now().Truncate(time.Minute).Format(time.RFC3339); used["lastUsedAt"] != want {
		t.Errorf("lastUsedAt = %v, want %s", used["lastUsedAt"], want)
	}
	// With a token, the header alone counts: a cookie beside a bad token is
	// not looked at.
	a := env.call(t, ops.Client, "aif_pat_wrong", http.MethodGet, "/api/integrations", "")
	a.wantProblem(t, http.StatusUnauthorized, "unauthenticated")
	if a.header.Get("WWW-Authenticate") != `Bearer realm="aif", error="invalid_token"` {
		t.Errorf("WWW-Authenticate = %q", a.header.Get("WWW-Authenticate"))
	}

	// A token never makes a token, approves or rejects.
	p := env.call(t, nil, value, http.MethodPost, "/api/tokens", `{"name":"x","roles":["viewer"],"expiresInDays":1}`).wantProblem(t, http.StatusForbidden, "forbidden")
	if !strings.Contains(p["detail"].(string), "session") {
		t.Errorf("a token making a token = %v", p)
	}
	approvers := env.signIn(t, "u-app", auth.Approver)
	_, approverToken := env.token(t, approvers, `["approver"]`, 1)
	for _, path := range []string{"/api/changes/cr-x/approve", "/api/changes/cr-x/reject"} {
		p := env.call(t, nil, approverToken, http.MethodPost, path, `{"payloadHash":"x"}`).wantProblem(t, http.StatusForbidden, "forbidden")
		if !strings.Contains(p["detail"].(string), "session") {
			t.Errorf("%s by a token = %v", path, p)
		}
	}
	env.call(t, nil, value, http.MethodPost, "/api/changes/cr-x/reject", ``).wantProblem(t, http.StatusForbidden, "forbidden")

	// Its roles are roles its maker has.
	p = env.call(t, ops.Client, "", http.MethodPost, "/api/tokens", `{"name":"x","roles":["approver"],"expiresInDays":1}`).wantProblem(t, http.StatusForbidden, "forbidden")
	if p["field"] != "roles" {
		t.Errorf("a role the maker lacks = %v", p)
	}
	// What is not a token is refused.
	for _, body := range []string{
		`{"name":"","roles":["viewer"],"expiresInDays":1}`,
		`{"name":"` + strings.Repeat("n", 101) + `","roles":["viewer"],"expiresInDays":1}`,
		`{"name":"x","roles":[],"expiresInDays":1}`,
		`{"name":"x","roles":["owner"],"expiresInDays":1}`,
		`{"name":"x","roles":["viewer","viewer"],"expiresInDays":1}`,
		`{"name":"x","roles":["viewer"],"expiresInDays":0}`,
		`{"name":"x","roles":["viewer"],"expiresInDays":366}`,
		`{"name":"x","roles":["viewer"]}`,
		`{"name":"x","roles":["viewer"],"expiresInDays":1,"scope":"all"}`,
	} {
		env.call(t, ops.Client, "", http.MethodPost, "/api/tokens", body).want(t, http.StatusBadRequest)
	}

	// Bounded by the roles its user had at their last sign-in.
	env.signIn(t, "u-ops", auth.Viewer)
	if got := roles(env.call(t, nil, value, http.MethodGet, "/api/session", "").want(t, http.StatusOK)); !reflect.DeepEqual(got, []string{"viewer"}) {
		t.Errorf("roles of a token whose user lost a role: %v", got)
	}
	env.call(t, nil, value, http.MethodPost, "/api/integrations/orders/stop", "").wantProblem(t, http.StatusForbidden, "forbidden")
	env.signIn(t, "u-ops", auth.Operator)

	// Deleted: a request that carries it gets 401 from then on.
	env.call(t, ops.Client, "", http.MethodDelete, "/api/tokens/"+id, "").want(t, http.StatusNoContent)
	env.call(t, nil, value, http.MethodGet, "/api/integrations", "").wantProblem(t, http.StatusUnauthorized, "unauthenticated")
	env.call(t, ops.Client, "", http.MethodDelete, "/api/tokens/"+id, "").wantProblem(t, http.StatusNotFound, "")
	// A token may delete itself.
	selfID, self := env.token(t, ops, `["viewer"]`, 1)
	env.call(t, nil, self, http.MethodDelete, "/api/tokens/"+selfID, "").want(t, http.StatusNoContent)
	env.call(t, nil, self, http.MethodGet, "/api/tokens", "").wantProblem(t, http.StatusUnauthorized, "unauthenticated")
}

func TestTokensOfOtherUsers(t *testing.T) {
	env := newAccessEnv(t)
	ops := env.signIn(t, "u-ops", auth.Operator)
	other := env.signIn(t, "u-other", auth.Viewer)
	admin := env.signIn(t, "u-admin", auth.Admin)
	opsID, opsToken := env.token(t, ops, `["viewer"]`, 5)
	env.token(t, other, `["viewer"]`, 5)

	// Each lists their own; another user's is 404 to anyone but an admin.
	if list := env.call(t, other.Client, "", http.MethodGet, "/api/tokens", "").want(t, http.StatusOK)["tokens"].([]any); len(list) != 1 ||
		list[0].(map[string]any)["user"].(map[string]any)["id"] != "u-other" {
		t.Errorf("tokens of u-other = %v", list)
	}
	env.call(t, other.Client, "", http.MethodGet, "/api/tokens?user=u-ops", "").wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, other.Client, "", http.MethodGet, "/api/tokens?user=*", "").wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, other.Client, "", http.MethodGet, "/api/tokens?user=u-other", "").want(t, http.StatusOK)
	env.call(t, other.Client, "", http.MethodDelete, "/api/tokens/"+opsID, "").wantProblem(t, http.StatusNotFound, "")

	// An admin lists everyone's and deletes the tokens of someone who left.
	if list := env.call(t, admin.Client, "", http.MethodGet, "/api/tokens?user=*", "").want(t, http.StatusOK)["tokens"].([]any); len(list) != 2 {
		t.Errorf("every token = %v", list)
	}
	if list := env.call(t, admin.Client, "", http.MethodGet, "/api/tokens?user=u-ops", "").want(t, http.StatusOK)["tokens"].([]any); len(list) != 1 {
		t.Errorf("tokens of u-ops = %v", list)
	}
	if list := env.call(t, admin.Client, "", http.MethodGet, "/api/tokens?user=nobody", "").want(t, http.StatusOK)["tokens"].([]any); len(list) != 0 {
		t.Errorf("tokens of nobody = %v", list)
	}
	env.call(t, admin.Client, "", http.MethodDelete, "/api/tokens/"+opsID, "").want(t, http.StatusNoContent)
	env.call(t, nil, opsToken, http.MethodGet, "/api/integrations", "").wantProblem(t, http.StatusUnauthorized, "unauthenticated")
}

func TestTokensExpireAndAreLimited(t *testing.T) {
	env := newAccessEnv(t)
	ops := env.signIn(t, "u-ops", auth.Operator)
	_, value := env.token(t, ops, `["viewer"]`, 1)
	env.clock.Add(24*time.Hour - time.Second)
	env.call(t, nil, value, http.MethodGet, "/api/integrations", "").want(t, http.StatusOK)
	env.clock.Add(time.Second)
	env.call(t, nil, value, http.MethodGet, "/api/integrations", "").wantProblem(t, http.StatusUnauthorized, "unauthenticated")

	// An expired token is listed for 30 days, and counts towards the 50.
	ops = env.signIn(t, "u-ops", auth.Operator) // the session of before has ended
	if list := env.call(t, ops.Client, "", http.MethodGet, "/api/tokens", "").want(t, http.StatusOK)["tokens"].([]any); len(list) != 1 {
		t.Fatalf("tokens = %v", list)
	}
	for i := 1; i < 50; i++ {
		env.token(t, ops, `["viewer"]`, 1)
	}
	env.call(t, ops.Client, "", http.MethodPost, "/api/tokens", `{"name":"x","roles":["viewer"],"expiresInDays":1}`).want(t, http.StatusConflict)
	// Forgotten 30 days after it expired, which makes room.
	env.clock.Add(30*24*time.Hour + time.Second)
	ops = env.signIn(t, "u-ops", auth.Operator)
	if list := env.call(t, ops.Client, "", http.MethodGet, "/api/tokens", "").want(t, http.StatusOK)["tokens"].([]any); len(list) != 49 {
		t.Errorf("tokens after 30 days = %d", len(list))
	}
	env.token(t, ops, `["viewer"]`, 1)
}

func TestTokensInOpenMode(t *testing.T) {
	env := newAccessEnv(t)
	open, err := auth.New(auth.Config{Store: env.rig.DB, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	ui := http.NotFoundHandler()
	h, err := NewHandler(Config{Fleet: env.rig.Fleet, Design: env.rig.Design, Hub: env.hub, Assistant: env.rig.Agent, Changes: env.rig.Changes,
		UI: ui, Auth: open, Version: "test", Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	m := wantJSON(t, do(t, h, http.MethodPost, "/api/tokens", `{"name":"x","roles":["operator"],"expiresInDays":7}`), http.StatusCreated)
	if m["user"].(map[string]any)["id"] != "local" {
		t.Errorf("a token in open mode = %v", m)
	}
	value := m["token"].(string)
	// A request with a token is the token's, with its roles.
	s := wantJSON(t, do(t, h, http.MethodGet, "/api/session", "", "Authorization", "Bearer "+value), http.StatusOK)
	if s["mode"] != "open" || !reflect.DeepEqual(roles(s), []string{"viewer", "operator"}) || s["expiresAt"] == nil {
		t.Errorf("session of a token in open mode = %v", s)
	}
	problemOf(t, do(t, h, http.MethodPost, "/api/changes/x/approve", `{"payloadHash":"x"}`, "Authorization", "Bearer "+value), http.StatusForbidden)
	// In oidc mode the token of local has no role: nobody signs in as local.
	env.call(t, nil, value, http.MethodGet, "/api/integrations", "").wantProblem(t, http.StatusForbidden, "forbidden")
}
