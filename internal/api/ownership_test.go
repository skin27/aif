package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent/agenttest"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/design"
)

func idsOf(m map[string]any, key string) []string {
	var out []string
	for _, v := range m[key].([]any) {
		out = append(out, v.(map[string]any)["id"].(string))
	}
	return out
}

func TestConversationsBelongToTheirOwner(t *testing.T) {
	env := newAccessEnv(t)
	alice := env.signIn(t, "alice", auth.Operator)
	bob := env.signIn(t, "bob", auth.Operator)
	admin := env.signIn(t, "root", auth.Admin)
	viewer := env.signIn(t, "vic", auth.Viewer)

	aliceStream := env.stream(t, alice.Client, "")
	bobStream := env.stream(t, bob.Client, "")
	adminStream := env.stream(t, admin.Client, "")

	a := env.call(t, alice.Client, "", http.MethodPost, "/api/chat/sessions", "").want(t, http.StatusCreated)
	owner := a["owner"].(map[string]any)
	if a["kind"] != "user" || owner["id"] != "alice" || owner["name"] != "Name of alice" {
		t.Errorf("alice's conversation = %v", a)
	}
	aliceID := a["id"].(string)
	// chat.updated goes to the owner and to admins, not to another user.
	if got := aliceStream.next(t, "chat.updated"); got["id"] != aliceID {
		t.Errorf("alice hears %v", got)
	}
	if got := adminStream.next(t, "chat.updated"); got["id"] != aliceID {
		t.Errorf("the admin hears %v", got)
	}
	bobID := env.call(t, bob.Client, "", http.MethodPost, "/api/chat/sessions", "").want(t, http.StatusCreated)["id"].(string)
	if got := bobStream.next(t, "chat.updated"); got["id"] != bobID {
		t.Errorf("bob hears %v first, not his own %s", got["id"], bobID)
	}
	aliceStream.none(t, "chat.updated", 200*time.Millisecond)

	// Each lists their own.
	if got := idsOf(env.call(t, alice.Client, "", http.MethodGet, "/api/chat/sessions", "").want(t, http.StatusOK), "sessions"); len(got) != 1 || got[0] != aliceID {
		t.Errorf("alice lists %v", got)
	}
	if got := idsOf(env.call(t, bob.Client, "", http.MethodGet, "/api/chat/sessions?user=bob", "").want(t, http.StatusOK), "sessions"); len(got) != 1 || got[0] != bobID {
		t.Errorf("bob lists %v", got)
	}
	env.call(t, bob.Client, "", http.MethodGet, "/api/chat/sessions?user=alice", "").wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, viewer.Client, "", http.MethodGet, "/api/chat/sessions?user=*", "").wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, alice.Client, "", http.MethodGet, "/api/chat/sessions?kind=robot", "").want(t, http.StatusBadRequest)
	if got := env.call(t, viewer.Client, "", http.MethodGet, "/api/chat/sessions?kind=sentinel&user=alice", "").want(t, http.StatusOK); len(got["sessions"].([]any)) != 0 {
		t.Errorf("sentinel runs = %v", got)
	}

	// Another user's conversation is not there, for anyone but an admin.
	path := "/api/chat/sessions/" + aliceID
	env.call(t, bob.Client, "", http.MethodGet, path, "").wantProblem(t, http.StatusNotFound, "")
	env.call(t, bob.Client, "", http.MethodDelete, path, "").wantProblem(t, http.StatusNotFound, "")
	env.call(t, bob.Client, "", http.MethodPost, path+"/messages", `{"text":"hi"}`).wantProblem(t, http.StatusNotFound, "")

	// An admin reads everyone's, and never writes to them.
	if got := env.call(t, admin.Client, "", http.MethodGet, path, "").want(t, http.StatusOK); got["owner"].(map[string]any)["id"] != "alice" {
		t.Errorf("the admin reads %v", got)
	}
	if got := idsOf(env.call(t, admin.Client, "", http.MethodGet, "/api/chat/sessions?user=*", "").want(t, http.StatusOK), "sessions"); len(got) != 2 {
		t.Errorf("the admin lists everyone's: %v", got)
	}
	if got := idsOf(env.call(t, admin.Client, "", http.MethodGet, "/api/chat/sessions?user=alice", "").want(t, http.StatusOK), "sessions"); len(got) != 1 || got[0] != aliceID {
		t.Errorf("the admin lists alice's: %v", got)
	}
	if got := env.call(t, admin.Client, "", http.MethodGet, "/api/chat/sessions", "").want(t, http.StatusOK); len(got["sessions"].([]any)) != 0 {
		t.Errorf("the admin's own = %v", got)
	}
	p := env.call(t, admin.Client, "", http.MethodPost, path+"/messages", `{"text":"hi"}`).wantProblem(t, http.StatusForbidden, "forbidden")
	if !strings.Contains(p["detail"].(string), "owner") {
		t.Errorf("an admin writing = %v", p)
	}
	env.call(t, admin.Client, "", http.MethodDelete, path, "").wantProblem(t, http.StatusForbidden, "forbidden")

	// The owner deletes it; whoever may read it hears that.
	env.call(t, alice.Client, "", http.MethodDelete, path, "").want(t, http.StatusNoContent)
	if got := aliceStream.next(t, "chat.updated"); got["id"] != aliceID || got["deleted"] != true {
		t.Errorf("alice hears %v", got)
	}
	bobStream.none(t, "chat.updated", 200*time.Millisecond)
}

func TestAnOperatorWithdrawsTheirOwnProposals(t *testing.T) {
	env := newAccessEnv(t)
	alice := env.signIn(t, "alice", auth.Operator)
	bob := env.signIn(t, "bob", auth.Operator)
	approver := env.signIn(t, "ann", auth.Approver)
	env.rig.SeedOrders(true)
	env.rig.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{
			{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "quiet"}},
			{Name: "propose_scale", Input: map[string]any{"integration": "orders", "replicas": 1, "rationale": "x"}},
		}},
		agenttest.Step{Text: "Proposed."},
	)
	id := env.call(t, alice.Client, "", http.MethodPost, "/api/chat/sessions", "").want(t, http.StatusCreated)["id"].(string)
	turn := env.call(t, alice.Client, "", http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"stop it"}`)
	if turn.status != http.StatusOK || !strings.Contains(string(turn.body), "event: turn.end") {
		t.Fatalf("turn: %d %s", turn.status, turn.body)
	}
	pending := env.call(t, alice.Client, "", http.MethodGet, "/api/changes?status=pending", "").want(t, http.StatusOK)["changes"].([]any)
	if len(pending) != 1 {
		t.Fatalf("pending = %v", pending)
	}
	c := pending[0].(map[string]any)
	by := c["requestedBy"].(map[string]any)
	if by["kind"] != "assistant" || by["user"].(map[string]any)["id"] != "alice" || c["sessionId"] != id || c["decidedBy"] != nil {
		t.Errorf("the proposal = %v", c)
	}
	path := "/api/changes/" + c["id"].(string)

	// Another operator may not reject it; the approval is an approver's.
	p := env.call(t, bob.Client, "", http.MethodPost, path+"/reject", "").wantProblem(t, http.StatusForbidden, "forbidden")
	if !strings.Contains(p["detail"].(string), "approver") {
		t.Errorf("bob's reject = %v", p)
	}
	env.call(t, alice.Client, "", http.MethodPost, path+"/approve", `{"payloadHash":"`+c["payloadHash"].(string)+`"}`).wantProblem(t, http.StatusForbidden, "forbidden")
	// Its own operator withdraws it.
	got := env.call(t, alice.Client, "", http.MethodPost, path+"/reject", `{"reason":"not now"}`).want(t, http.StatusOK)
	if got["status"] != "rejected" || got["decidedBy"].(map[string]any)["id"] != "alice" {
		t.Errorf("withdrawn = %v", got)
	}

	// An approver approves anyone's, and is recorded.
	env.rig.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "quiet"}}}},
		agenttest.Step{Text: "Proposed."},
	)
	if a := env.call(t, alice.Client, "", http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"again"}`); a.status != http.StatusOK {
		t.Fatalf("turn: %d", a.status)
	}
	c = env.call(t, alice.Client, "", http.MethodGet, "/api/changes?status=pending", "").want(t, http.StatusOK)["changes"].([]any)[0].(map[string]any)
	got = env.call(t, approver.Client, "", http.MethodPost, "/api/changes/"+c["id"].(string)+"/approve", `{"payloadHash":"`+c["payloadHash"].(string)+`"}`).want(t, http.StatusOK)
	if got["status"] != "executed" || got["decidedBy"].(map[string]any)["id"] != "ann" || got["decidedBy"].(map[string]any)["name"] != "Name of ann" {
		t.Errorf("approved = %v", got)
	}
}

func TestNotesAndVersionsSayOnWhoseBehalf(t *testing.T) {
	env := newAccessEnv(t)
	alice := env.signIn(t, "alice", auth.Operator)
	env.rig.SeedOrders(false)

	// A person's note, and the assistant's tool that would replace it.
	note := env.call(t, alice.Client, "", http.MethodPut, "/api/integrations/orders/notes", `{"target":{"flow":"intake"},"markdown":"mine"}`).want(t, http.StatusOK)
	if note["author"] != "human" || note["by"] != "Name of alice" {
		t.Errorf("alice's note = %v", note)
	}
	env.rig.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{
			{Name: "set_note", Input: map[string]any{"integration": "orders", "flow": "intake", "markdown": "the assistant's"}},
			{Name: "set_note", Input: map[string]any{"integration": "orders", "markdown": "about orders"}},
		}},
		agenttest.Step{Text: "Done."},
	)
	id := env.call(t, alice.Client, "", http.MethodPost, "/api/chat/sessions", "").want(t, http.StatusCreated)["id"].(string)
	turn := env.call(t, alice.Client, "", http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"note it"}`)
	if !strings.Contains(string(turn.body), "written by a person") {
		t.Errorf("the turn does not say the note is a person's: %s", turn.body)
	}
	notes := env.call(t, alice.Client, "", http.MethodGet, "/api/integrations/orders/notes", "").want(t, http.StatusOK)["notes"].([]any)
	if len(notes) != 2 {
		t.Fatalf("notes = %v", notes)
	}
	for _, n := range notes {
		n := n.(map[string]any)
		target := n["target"].(map[string]any)
		switch {
		case target["flow"] == "intake":
			if n["markdown"] != "mine" || n["author"] != "human" || n["by"] != "Name of alice" {
				t.Errorf("the person's note changed: %v", n)
			}
		default:
			if n["markdown"] != "about orders" || n["author"] != "ai" || n["by"] != "Name of alice" {
				t.Errorf("the assistant's note = %v", n)
			}
		}
	}
	// A person replaces any note.
	bob := env.signIn(t, "bob", auth.Operator)
	if n := env.call(t, bob.Client, "", http.MethodPut, "/api/integrations/orders/notes", `{"target":{},"markdown":"bob's"}`).want(t, http.StatusOK); n["by"] != "Name of bob" || n["author"] != "human" {
		t.Errorf("bob's note = %v", n)
	}

	// A version made through the API is by its user; one made before slice
	// 6 (here: by the rig, without a user) by local.
	v2 := env.rig.TeachV2(nil)
	env.call(t, alice.Client, "", http.MethodPut, "/api/integrations/orders/draft", `{"source":`+quote(v2.Text)+`}`).want(t, http.StatusOK)
	saved := env.call(t, alice.Client, "", http.MethodPost, "/api/integrations/orders/draft/save", `{}`).want(t, http.StatusCreated)
	if by := saved["by"].(map[string]any); saved["author"] != "human" || by["id"] != "alice" || by["name"] != "Name of alice" {
		t.Errorf("version 2 = %v", saved["by"])
	}
	v1 := env.call(t, alice.Client, "", http.MethodGet, "/api/integrations/orders/versions/1", "").want(t, http.StatusOK)
	if by := v1["by"].(map[string]any); by["id"] != "local" || by["name"] != "local" {
		t.Errorf("version 1 = %v", v1["by"])
	}
	// The design service itself, called by the sentinel: its own notes only.
	ctx := auth.WithActor(context.Background(), auth.Sentinel)
	if _, err := env.rig.Design.PutAgentNote(ctx, "orders", "", "", "x", "sentinel"); err == nil {
		t.Error("the sentinel wrote over a note of bob")
	}
	if n, err := env.rig.Design.PutAgentNote(ctx, "orders", "fulfil", "", "x", "sentinel"); err != nil || n.By != "sentinel" || n.Author != design.AuthorAI {
		t.Errorf("the sentinel's note = %+v, %v", n, err)
	}
	if _, err := env.rig.Design.PutAgentNote(ctx, "orders", "fulfil", "", "y", "sentinel"); err != nil {
		t.Errorf("the sentinel over its own note: %v", err)
	}
}

func quote(s string) string {
	b := strings.Builder{}
	b.WriteString(`"`)
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString(`"`)
	return b.String()
}

func TestTheStreamEndsWithItsSessionOrToken(t *testing.T) {
	env := newAccessEnv(t)
	alice := env.signIn(t, "alice", auth.Viewer)
	tokenID, token := env.token(t, alice, `["viewer"]`, 1)

	bySession := env.stream(t, alice.Client, "")
	byToken := env.stream(t, nil, token)
	bySession.next(t, "fleet.snapshot")
	byToken.next(t, "fleet.snapshot")

	env.call(t, alice.Client, "", http.MethodDelete, "/api/tokens/"+tokenID, "").want(t, http.StatusNoContent)
	if !byToken.ended(5 * time.Second) {
		t.Error("the stream of a deleted token goes on")
	}
	if bySession.ended(100 * time.Millisecond) {
		t.Fatal("the session's stream ended with the token")
	}
	env.call(t, alice.Client, "", http.MethodPost, "/auth/logout", "").want(t, http.StatusNoContent)
	if !bySession.ended(5 * time.Second) {
		t.Error("the stream of a session that ended goes on")
	}
	// The reconnect gets 401.
	env.call(t, alice.Client, "", http.MethodGet, "/api/events", "").wantProblem(t, http.StatusUnauthorized, "unauthenticated")
}
