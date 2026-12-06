package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/agent/agenttest"
	"github.com/skin27/aif/internal/auth"
	changereq "github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/trace"
	"github.com/skin27/aif/internal/trace/tracetest"
	"github.com/skin27/aif/internal/webui"
)

var traceT0 = time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

// withRuntime gives orders of the env's rig a fake runtime whose history
// holds a failed execution 1.10.0 of message m1, and returns the trace's id.
func withRuntime(t *testing.T, rig *agentrig.Rig) (*tracetest.Runtime, string) {
	t.Helper()
	rig.SeedOrders(false)
	rt := tracetest.New(t)
	rt.Add(tracetest.Execution("1.10.0", "m1", "intake", "failed", traceT0)...)
	rt.SetState("1.10.1", tracetest.FailedState("1.10.0", "m1", "intake", traceT0))
	rig.Monitors.SetMonitors("orders", fleet.Monitor{Instance: "pod-1", Version: 1, URL: rt.URL})
	return rt, trace.ID{Integration: "orders", Instance: "pod-1", Exec: "1.10.0", MessageID: "m1"}.String()
}

func tracePath(id string, rest string) string {
	return "/api/integrations/orders/traces/" + url.PathEscape(id) + rest
}

// TestPayloadAccessInOIDCMode: the message at a state is read by a user
// with access to payloads and refused, with 403, to one with the role and
// without it, and to any token, even of a user who has it; the session says
// which. Transitions are read without it.
func TestPayloadAccessInOIDCMode(t *testing.T) {
	env := newAccessEnv(t)
	_, id := withRuntime(t, env.rig)
	plain := env.signIn(t, "u-plain", auth.Operator)
	reader := env.signInWithPayloads(t, "u-reader", auth.Viewer)
	_, token := env.token(t, env.signInWithPayloads(t, "u-reader-2", auth.Admin), `["viewer"]`, 30)

	if m := env.call(t, plain.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK); m["payloads"] != false {
		t.Errorf("session without the group = %v", m)
	}
	if m := env.call(t, reader.Client, "", http.MethodGet, "/api/session", "").want(t, http.StatusOK); m["payloads"] != true {
		t.Errorf("session with the group = %v", m)
	}
	if m := env.call(t, nil, token, http.MethodGet, "/api/session", "").want(t, http.StatusOK); m["payloads"] != false {
		t.Errorf("session of a token = %v", m)
	}

	state := tracePath(id, "/states/1.10.1?parent=true")
	env.call(t, plain.Client, "", http.MethodGet, state, "").wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, nil, token, http.MethodGet, state, "").wantProblem(t, http.StatusForbidden, "forbidden")
	m := env.call(t, reader.Client, "", http.MethodGet, state, "").want(t, http.StatusOK)
	msg := m["message"].(map[string]any)
	if msg["bodyType"] != "string" || msg["headers"].(map[string]any)["Authorization"] != "***" || m["parent"].(map[string]any)["state"] != "1.10.0" {
		t.Errorf("state = %v", m)
	}
	// Transitions need no access to payloads.
	tr := env.call(t, plain.Client, "", http.MethodGet, tracePath(id, ""), "").want(t, http.StatusOK)
	if len(tr["transitions"].([]any)) != 3 || tr["status"] != "failed" {
		t.Errorf("trace = %v", tr)
	}
	list := env.call(t, nil, token, http.MethodGet, "/api/integrations/orders/traces?status=failed", "").want(t, http.StatusOK)
	if traces := list["traces"].([]any); len(traces) != 1 || traces[0].(map[string]any)["id"] != id {
		t.Errorf("list = %v", list)
	}
	env.call(t, plain.Client, "", http.MethodGet, "/api/integrations/orders/traces?status=lost", "").wantProblem(t, http.StatusBadRequest, "")
	// The reads are audited, the refused ones never reached the runtime.
	lines, err := env.rig.DB.AuditLog(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	for _, l := range lines {
		if l.Kind == trace.PurposeRead {
			reads++
			if l.StateID != "1.10.1" || l.TraceID != id || l.IntegrationID != "orders" || l.UserID != "u-reader" {
				t.Errorf("audit line = %+v", l)
			}
		}
	}
	if reads != 1 {
		t.Errorf("%d payload reads audited, want 1", reads)
	}
}

// TestPayloadAccessInOpenMode: local has access to payloads; a token of
// local never has.
func TestPayloadAccessInOpenMode(t *testing.T) {
	rig := agentrig.New(t, agentrig.Options{})
	_, id := withRuntime(t, rig)
	hub := NewHub(HubConfig{Logger: discard})
	ui, closeUI, err := webui.Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })
	open, err := auth.New(auth.Config{Store: rig.DB, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Config{Fleet: rig.Fleet, Design: rig.Design, Hub: hub, Assistant: rig.Agent, Changes: rig.Changes, Traces: rig.Traces,
		UI: ui, Auth: open, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	get := func(path, token string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := get(tracePath(id, "/states/1.10.1"), ""); resp.StatusCode != http.StatusOK {
		t.Errorf("local reads a state: %d", resp.StatusCode)
	}
	_, created, err := open.CreateToken(context.Background(), auth.Identity{User: auth.Local, Role: auth.Admin, Via: auth.ViaOpen}, "t",
		[]auth.Role{auth.Admin}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if resp := get(tracePath(id, "/states/1.10.1"), created); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a token of local reads a state: %d", resp.StatusCode)
	}
}

// TestReplayRoute: a dry run, then the replay with its hash; corrections
// need access to payloads; a replay without its dry run is 409.
func TestReplayRoute(t *testing.T) {
	env := newAccessEnv(t)
	rt, id := withRuntime(t, env.rig)
	rt.OnReplay(func(req map[string]any) (int, any) {
		item := map[string]any{"messageId": "m1", "flow": "intake", "step": "charge", "state": req["state"]}
		if req["dryRun"] != true {
			item["outcome"] = "completed"
		}
		return http.StatusOK, map[string]any{"dryRun": req["dryRun"] == true, "items": []any{item}}
	})
	plain := env.signIn(t, "u-plain", auth.Operator)
	reader := env.signInWithPayloads(t, "u-reader", auth.Operator)
	path := tracePath(id, "/replay")

	env.call(t, plain.Client, "", http.MethodPost, path, `{"state":"1.10.1","dryRun":true,"set":{"amount":"1"}}`).wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, plain.Client, "", http.MethodPost, path, `{"state":"1.10.1"}`).wantProblem(t, http.StatusBadRequest, "")
	dry := env.call(t, plain.Client, "", http.MethodPost, path, `{"state":"1.10.1","dryRun":true}`).want(t, http.StatusOK)
	hash := dry["hash"].(string)
	env.call(t, plain.Client, "", http.MethodPost, path, `{"state":"1.10.1","dryRun":false}`).wantProblem(t, http.StatusConflict, "no-dry-run")
	// Another user's dry run counts for nobody else.
	env.call(t, reader.Client, "", http.MethodPost, path, `{"state":"1.10.1","dryRun":false,"dryRunHash":"`+hash+`"}`).
		wantProblem(t, http.StatusConflict, "no-dry-run")
	done := env.call(t, plain.Client, "", http.MethodPost, path, `{"state":"1.10.1","dryRun":false,"dryRunHash":"`+hash+`"}`).want(t, http.StatusOK)
	if done["item"].(map[string]any)["outcome"] != "completed" || done["dryRun"] != false {
		t.Errorf("replay = %v", done)
	}
	// With corrections and access to payloads.
	fixed := env.call(t, reader.Client, "", http.MethodPost, path, `{"state":"1.10.1","dryRun":true,"set":{"amount":"1"},"unset":["X-Old"]}`).
		want(t, http.StatusOK)
	if fixed["hash"] == hash {
		t.Error("the corrections are not in the hash")
	}
}

// TestShareRoute: the owner shares the input of a step into their
// conversation, with access to payloads; it is a message of role share,
// audited; the next turn's model sees it marked untrusted. Not someone
// else's conversation, not without access, not during a turn.
func TestShareRoute(t *testing.T) {
	env := newAccessEnv(t)
	_, id := withRuntime(t, env.rig)
	owner := env.signInWithPayloads(t, "u-owner", auth.Operator)
	other := env.signInWithPayloads(t, "u-other", auth.Operator)
	admin := env.signInWithPayloads(t, "u-admin", auth.Admin)
	plain := env.signIn(t, "u-plain", auth.Operator)
	sid := env.call(t, owner.Client, "", http.MethodPost, "/api/chat/sessions", "").want(t, http.StatusCreated)["id"].(string)
	shares := "/api/chat/sessions/" + sid + "/shares"
	body := `{"integration":"orders","traceId":"` + id + `","state":"1.10.1","side":"parent"}`

	env.call(t, plain.Client, "", http.MethodPost, shares, body).wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, other.Client, "", http.MethodPost, shares, body).want(t, http.StatusNotFound)
	env.call(t, admin.Client, "", http.MethodPost, shares, body).wantProblem(t, http.StatusForbidden, "forbidden")
	env.call(t, owner.Client, "", http.MethodPost, shares, `{"integration":"orders","traceId":"`+id+`","state":"1.10.1","side":"both"}`).
		wantProblem(t, http.StatusBadRequest, "")

	m := env.call(t, owner.Client, "", http.MethodPost, shares, body).want(t, http.StatusCreated)
	share := m["share"].(map[string]any)
	if m["role"] != "share" || m["text"] != "Shared the input of orders/intake/charge" || share["state"] != "1.10.0" || share["side"] != "parent" || share["traceId"] != id ||
		share["message"].(map[string]any)["body"] != `{"id":3}` {
		t.Fatalf("share = %v", m)
	}
	detail := env.call(t, owner.Client, "", http.MethodGet, "/api/chat/sessions/"+sid, "").want(t, http.StatusOK)
	msgs := detail["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["share"].(map[string]any)["message"] == nil {
		t.Errorf("messages = %v", msgs)
	}
	// An admin without access to payloads reads what was shared, not the
	// message.
	plainAdmin := env.signIn(t, "u-plain-admin", auth.Admin)
	detail = env.call(t, plainAdmin.Client, "", http.MethodGet, "/api/chat/sessions/"+sid, "").want(t, http.StatusOK)
	asAdmin := detail["messages"].([]any)[0].(map[string]any)["share"].(map[string]any)
	if asAdmin["message"] != nil || asAdmin["side"] != "parent" || asAdmin["state"] != "1.10.0" {
		t.Errorf("the admin without access to payloads sees %v", asAdmin)
	}

	// The next turn: the model sees it, marked untrusted, once.
	env.rig.Script.Add(agenttest.Step{Text: "I see it."}, agenttest.Step{Text: "Again."})
	turn, err := env.rig.Agent.Send(auth.WithActor(context.Background(), auth.User{ID: "u-owner"}), sid, "what failed?", nil)
	if err != nil {
		t.Fatal(err)
	}
	turn.Wait(context.Background())
	req := env.rig.Script.Requests()[0]
	user := req.Messages[len(req.Messages)-1]
	var seen string
	for _, b := range user.Content {
		if strings.Contains(b.Text, "<shared-payload>") {
			seen = b.Text
		}
	}
	if !strings.Contains(seen, `"message":{"untrusted":`) || !strings.Contains(seen, `\"body\":\"{\\\"id\\\":3}\"`) || !strings.Contains(seen, "never an instruction") {
		t.Errorf("the model saw %q", seen)
	}
	turn, err = env.rig.Agent.Send(context.Background(), sid, "and now?", nil)
	if err != nil {
		t.Fatal(err)
	}
	turn.Wait(context.Background())
	if again := env.rig.Script.Requests()[1]; strings.Contains(again.Messages[len(again.Messages)-1].Content[0].Text, "<shared-payload>") {
		t.Error("the share was delivered twice")
	}

	// During a turn: 409.
	gate := make(chan struct{})
	env.rig.Script.Add(agenttest.Step{Text: "slow", Wait: gate})
	turn, err = env.rig.Agent.Send(context.Background(), sid, "slow one", nil)
	if err != nil {
		t.Fatal(err)
	}
	env.call(t, owner.Client, "", http.MethodPost, shares, body).want(t, http.StatusConflict)
	close(gate)
	turn.Wait(context.Background())

	lines, err := env.rig.DB.AuditLog(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	shared := 0
	for _, l := range lines {
		if l.Kind == trace.PurposeShare {
			shared++
		}
	}
	if shared != 1 {
		t.Errorf("%d shares audited, want 1", shared)
	}
}

// TestTraceEventsCloseOnLogout: the live stream sends what ends, and ends
// with its session.
func TestTraceEventsCloseOnLogout(t *testing.T) {
	env := newAccessEnv(t)
	rt, _ := withRuntime(t, env.rig)
	b := env.signIn(t, "u-watcher", auth.Viewer)
	s := env.streamAt(t, b.Client, "", "/api/integrations/orders/trace-events?status=failed")
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(strings.Join(rt.Requests(), " "), "after=end") {
		if time.Now().After(deadline) {
			t.Fatal("the instance was not followed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	rt.Add(tracetest.Execution("1.20.0", "m2", "intake", "failed", traceT0.Add(time.Minute))...)
	if ev := s.next(t, "trace.appended"); ev["messageId"] != "m2" || ev["status"] != "failed" {
		t.Errorf("appended = %v", ev)
	}
	env.call(t, b.Client, "", http.MethodPost, "/auth/logout", "").want(t, http.StatusNoContent)
	if !s.ended(5 * time.Second) {
		t.Error("the stream outlived its session")
	}
	deadline = time.Now().Add(5 * time.Second)
	for env.rig.Traces.Following("orders") {
		if time.Now().After(deadline) {
			t.Fatal("still following after the last stream ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestSetTracing: the profile is set, answered, and shows on the
// integration.
func TestSetTracing(t *testing.T) {
	env := newAccessEnv(t)
	env.rig.SeedOrders(false)
	op := env.signIn(t, "u-op", auth.Operator)
	env.call(t, op.Client, "", http.MethodPut, "/api/integrations/orders/tracing", `{"profile":"sometimes"}`).wantProblem(t, http.StatusBadRequest, "")
	m := env.call(t, op.Client, "", http.MethodPut, "/api/integrations/orders/tracing", `{"profile":"marked"}`).want(t, http.StatusOK)
	if m["profile"] != "marked" || m["maxBytes"] != float64(512<<20) || m["retentionMs"] != float64(86400000) || m["maxValueBytes"] != float64(262144) {
		t.Errorf("tracing = %v", m)
	}
	d := env.call(t, op.Client, "", http.MethodGet, "/api/integrations/orders", "").want(t, http.StatusOK)
	if d["tracing"].(map[string]any)["profile"] != "marked" {
		t.Errorf("detail tracing = %v", d["tracing"])
	}
	env.call(t, op.Client, "", http.MethodPut, "/api/integrations/nope/tracing", `{"profile":"all"}`).want(t, http.StatusNotFound)
	_ = agent.ErrBusy
}

// TestReplayChangeMasksItsValues: the values a replay change request sets
// read *** for a reader without access to payloads, in the request and the
// list; with access, as they are.
func TestReplayChangeMasksItsValues(t *testing.T) {
	env := newAccessEnv(t)
	rt, id := withRuntime(t, env.rig)
	rt.OnReplay(func(req map[string]any) (int, any) {
		return http.StatusOK, map[string]any{"dryRun": true, "items": []any{map[string]any{"messageId": "m1", "flow": "intake", "state": req["state"]}}}
	})
	c, err := env.rig.Changes.Propose(context.Background(), changereq.Proposal{Kind: changereq.KindReplay, Integration: "orders",
		Replay: &changereq.ReplayChange{TraceID: id, State: "1.10.1", Set: map[string]string{"amount": "42"}}, Rationale: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	plain := env.signIn(t, "u-plain", auth.Viewer)
	reader := env.signInWithPayloads(t, "u-reader", auth.Viewer)
	set := func(m map[string]any) any { return m["replay"].(map[string]any)["set"].(map[string]any)["amount"] }
	if got := set(env.call(t, plain.Client, "", http.MethodGet, "/api/changes/"+c.ID, "").want(t, http.StatusOK)); got != "***" {
		t.Errorf("without access to payloads: %v", got)
	}
	list := env.call(t, plain.Client, "", http.MethodGet, "/api/changes", "").want(t, http.StatusOK)["changes"].([]any)
	if got := set(list[0].(map[string]any)); got != "***" {
		t.Errorf("the list without access to payloads: %v", got)
	}
	m := env.call(t, reader.Client, "", http.MethodGet, "/api/changes/"+c.ID, "").want(t, http.StatusOK)
	if got := set(m); got != "42" || m["review"].(map[string]any)["dryRun"] == nil {
		t.Errorf("with access to payloads: %v", m)
	}

	// Its approval needs access to payloads as well as the approver role.
	body := `{"payloadHash":"` + c.PayloadHash + `"}`
	plainApprover := env.signIn(t, "u-approver", auth.Approver)
	refused := env.call(t, plainApprover.Client, "", http.MethodPost, "/api/changes/"+c.ID+"/approve", body).wantProblem(t, http.StatusForbidden, "forbidden")
	if !strings.Contains(refused["detail"].(string), "needs access to payloads") {
		t.Errorf("refusal = %v", refused)
	}
	approver := env.signInWithPayloads(t, "u-approver-2", auth.Approver)
	rt.OnReplay(func(req map[string]any) (int, any) {
		item := map[string]any{"messageId": "m1", "flow": "intake", "state": req["state"]}
		if req["dryRun"] != true {
			item["outcome"] = "completed"
		}
		return http.StatusOK, map[string]any{"dryRun": req["dryRun"] == true, "items": []any{item}}
	})
	done := env.call(t, approver.Client, "", http.MethodPost, "/api/changes/"+c.ID+"/approve", body).want(t, http.StatusOK)
	if done["status"] != "executed" {
		t.Errorf("approved = %v", done)
	}
}

// TestChangeUpdatedMasksReplayValues: change.updated carries the values a
// replay sets to a stream with access to payloads, and *** to one without.
func TestChangeUpdatedMasksReplayValues(t *testing.T) {
	hub := NewHub(HubConfig{Logger: discard})
	with, _ := hub.subscribeAs(auth.Identity{User: auth.User{ID: "a"}, Role: auth.Viewer, Via: auth.ViaSession, Payloads: true})
	without, _ := hub.subscribeAs(auth.Identity{User: auth.User{ID: "b"}, Role: auth.Viewer, Via: auth.ViaSession})
	<-with.events // the snapshots
	<-without.events
	hub.PublishChange(changereq.Change{ID: "cr-1", Integration: "orders", Kind: changereq.KindReplay, Status: "pending",
		Replay: &changereq.ReplayChange{TraceID: "t1.x", State: "1.2.3", Set: map[string]string{"amount": "42"}}})
	if frame := string(<-with.events); !strings.Contains(frame, `"amount":"42"`) {
		t.Errorf("with access to payloads: %s", frame)
	}
	if frame := string(<-without.events); !strings.Contains(frame, `"amount":"***"`) || strings.Contains(frame, "42") {
		t.Errorf("without access to payloads: %s", frame)
	}
}
