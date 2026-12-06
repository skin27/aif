package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/agent/agenttest"
	"github.com/skin27/aif/internal/webui"
)

// assistantEnv is the API on the assistant of a rig: real services, a fake
// workbench and a scripted model.
type assistantEnv struct {
	rig *agentrig.Rig
	hub *Hub
	h   http.Handler
}

func newAssistantEnv(t *testing.T, opts agentrig.Options) *assistantEnv {
	t.Helper()
	hub := NewHub(HubConfig{Logger: discard, Interval: 10 * time.Millisecond})
	opts.Publisher = hub
	opts.Sessions = hub
	rig := agentrig.New(t, opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); hub.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	ui, closeUI, err := webui.Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })
	h, err := NewHandler(Config{
		Fleet: rig.Fleet, Design: rig.Design, Hub: hub, Assistant: rig.Agent, Changes: rig.Changes, UI: ui,
		Version: "test", Logger: discard, PingInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &assistantEnv{rig: rig, hub: hub, h: h}
}

// sseEvent is one event of a stream.
type sseEvent struct {
	name string
	data map[string]any
}

func readEvents(t *testing.T, body io.Reader) []sseEvent {
	t.Helper()
	var out []sseEvent
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	name := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			var m map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err != nil {
				t.Fatalf("event %s: %v", name, err)
			}
			out = append(out, sseEvent{name, m})
		}
	}
	return out
}

func (e *assistantEnv) session(t *testing.T) string {
	t.Helper()
	m := wantJSON(t, do(t, e.h, http.MethodPost, "/api/chat/sessions", ""), http.StatusCreated)
	return m["id"].(string)
}

func TestTheAssistantRoutes(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	st := wantJSON(t, do(t, env.h, http.MethodGet, "/api/assistant", ""), http.StatusOK)
	wantKeys(t, "status", st, "available", "model")
	if st["available"] != true || st["model"] != "scripted" {
		t.Errorf("status = %v", st)
	}

	rec := do(t, env.h, http.MethodPost, "/api/chat/sessions", "")
	created := wantJSON(t, rec, http.StatusCreated)
	wantKeys(t, "session", created, "id", "kind", "owner", "title", "createdAt", "updatedAt", "running", "tokensUsed", "tokenBudget")
	id := created["id"].(string)
	if created["title"] != "" || created["running"] != false || created["tokenBudget"] != float64(agent.DefaultBudget) {
		t.Errorf("created = %v", created)
	}
	if rec.Header().Get("Location") != "/api/chat/sessions/"+id {
		t.Errorf("Location = %q", rec.Header().Get("Location"))
	}
	list := wantJSON(t, do(t, env.h, http.MethodGet, "/api/chat/sessions", ""), http.StatusOK)
	if sessions := list["sessions"].([]any); len(sessions) != 1 {
		t.Errorf("sessions = %v", list)
	}
	detail := wantJSON(t, do(t, env.h, http.MethodGet, "/api/chat/sessions/"+id, ""), http.StatusOK)
	if msgs := detail["messages"].([]any); len(msgs) != 0 {
		t.Errorf("messages = %v", msgs)
	}
	problemOf(t, do(t, env.h, http.MethodGet, "/api/chat/sessions/nope", ""), http.StatusNotFound)

	for _, body := range []string{
		`{}`, `{"text":""}`, `{"text":"hi","extra":1}`, `{"Text":"hi"}`,
		`{"text":"hi","context":{"integration":"Not An Id"}}`,
		`{"text":"hi","context":{"filter":{"states":["sleeping"]}}}`,
		`{"text":"hi","context":{"filter":{"Query":"x"}}}`,
		`{"text":"hi","context":{"page":"/"}}`,
		`{"text":"` + strings.Repeat("x", 20001) + `"}`,
	} {
		problemOf(t, do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", body), http.StatusBadRequest)
	}
	problemOf(t, do(t, env.h, http.MethodPost, "/api/chat/sessions/nope/messages", `{"text":"hi"}`), http.StatusNotFound)

	wantStatus(t, do(t, env.h, http.MethodDelete, "/api/chat/sessions/"+id, ""), http.StatusNoContent)
	problemOf(t, do(t, env.h, http.MethodDelete, "/api/chat/sessions/"+id, ""), http.StatusNotFound)
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
}

func TestATurnIsStreamedAsTheContractSays(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	env.rig.SeedOrders(true)
	v2 := env.rig.TeachV2(nil)
	env.rig.SaveV2(v2)
	env.rig.Script.Add(
		agenttest.Step{Text: "Looking.", Tools: []agenttest.ToolUse{
			{Name: "filter_tiles", Input: map[string]any{"query": "orders"}},
			{Name: "propose_deploy", Input: map[string]any{"integration": "orders", "version": 2, "rationale": "faster"}},
		}},
		agenttest.Step{Text: "Proposed."},
	)
	id := env.session(t)
	rec := do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages",
		`{"text":"deploy v2","context":{"route":"/i/orders","integration":"orders","filter":{"query":"ord","states":["running"]}}}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%d %s: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	events := readEvents(t, rec.Body)
	if events[0].name != "turn.start" || events[len(events)-1].name != "turn.end" {
		t.Fatalf("events = %v", events)
	}
	wantKeys(t, "turn.start", events[0].data, "at", "messageId")
	end := events[len(events)-1].data
	wantKeys(t, "turn.end", end, "at", "messageId", "stopReason", "usage")
	if end["stopReason"] != "end" || end["messageId"] != events[0].data["messageId"] {
		t.Errorf("turn.end = %v", end)
	}
	wantKeys(t, "usage", end["usage"].(map[string]any), "inputTokens", "outputTokens")
	seen := map[string]int{}
	for _, e := range events {
		seen[e.name]++
		switch e.name {
		case "text.delta":
			wantKeys(t, "text.delta", e.data, "at", "text")
		case "tool.start":
			wantKeys(t, "tool.start", e.data, "at", "tool")
			wantKeys(t, "tool of tool.start", e.data["tool"].(map[string]any), "id", "name", "tier", "summary")
		case "tool.end":
			tool := e.data["tool"].(map[string]any)
			if tool["name"] == "propose_deploy" {
				wantKeys(t, "tool of tool.end", tool, "id", "name", "tier", "summary", "ok", "durationMs", "changeId")
			} else {
				wantKeys(t, "tool of tool.end", tool, "id", "name", "tier", "summary", "ok", "durationMs")
			}
		case "ui.directive":
			d := e.data["directive"].(map[string]any)
			if d["action"] != "filterTiles" || d["filter"].(map[string]any)["query"] != "orders" {
				t.Errorf("directive = %v", d)
			}
		case "change.created":
			c := e.data["change"].(map[string]any)
			wantKeys(t, "change", c, "id", "integration", "kind", "version", "status", "title", "rationale", "payloadHash", "review", "sessionId", "requestedBy", "createdAt")
			review := c["review"].(map[string]any)
			wantKeys(t, "review", review, "state", "fromVersion", "toVersion", "diff", "validation", "tests", "capabilities", "capabilitiesAdded")
			wantKeys(t, "tests", review["tests"].(map[string]any), "total", "passed", "failed", "results")
		}
	}
	if seen["tool.start"] != 2 || seen["tool.end"] != 2 || seen["ui.directive"] != 1 || seen["change.created"] != 1 || seen["text.delta"] < 2 {
		t.Errorf("seen = %v", seen)
	}

	detail := wantJSON(t, do(t, env.h, http.MethodGet, "/api/chat/sessions/"+id, ""), http.StatusOK)
	if detail["title"] != "deploy v2" {
		t.Errorf("title = %v", detail["title"])
	}
	msgs := detail["messages"].([]any)
	user, assistant := msgs[0].(map[string]any), msgs[1].(map[string]any)
	wantKeys(t, "user message", user, "id", "role", "createdAt", "text", "context")
	if user["context"].(map[string]any)["filter"].(map[string]any)["states"].([]any)[0] != "running" {
		t.Errorf("context = %v", user["context"])
	}
	wantKeys(t, "assistant message", assistant, "id", "role", "createdAt", "text", "toolCalls", "stopReason")
	if assistant["id"] != events[0].data["messageId"] || assistant["text"] != "Looking.\n\nProposed." {
		t.Errorf("assistant = %v", assistant)
	}
}

func TestTheRefusalsOfASend(t *testing.T) {
	checker := &agentrig.Checker{}
	checker.Set(agent.Status{Available: true})
	env := newAssistantEnv(t, agentrig.Options{Checker: checker, Budget: 1000})
	id := env.session(t)

	checker.Set(agent.Status{Available: false, Reason: "The Factory has no credentials for the Claude API."})
	st := wantJSON(t, do(t, env.h, http.MethodGet, "/api/assistant", ""), http.StatusOK)
	wantKeys(t, "status", st, "available", "model", "reason")
	if st["available"] != false || !strings.Contains(st["reason"].(string), "no credentials") {
		t.Errorf("status = %v", st)
	}
	p := problemOf(t, do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"hi"}`), http.StatusServiceUnavailable)
	if !strings.Contains(p["detail"].(string), "no credentials") {
		t.Errorf("503 = %v", p)
	}
	checker.Set(agent.Status{Available: true})

	gate := make(chan struct{})
	env.rig.Script.Add(agenttest.Step{Text: "slow", Wait: gate, Usage: &agent.Usage{Input: 900, Output: 200}})
	turn, err := env.rig.Agent.Send(context.Background(), id, "first", nil)
	if err != nil {
		t.Fatal(err)
	}
	problemOf(t, do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"second"}`), http.StatusConflict)
	close(gate)
	turn.Wait(context.Background())
	problemOf(t, do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"over"}`), http.StatusTooManyRequests)
}

// TestAClientThatGoesDoesNotStopTheTurn disconnects in the middle of a turn:
// the turn completes and is stored.
func TestAClientThatGoesDoesNotStopTheTurn(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	srv := httptest.NewServer(env.h)
	t.Cleanup(srv.Close)
	gate := make(chan struct{})
	env.rig.Script.Add(agenttest.Step{Text: "A long answer.", Wait: gate})
	id := env.session(t)

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/chat/sessions/"+id+"/messages", strings.NewReader(`{"text":"tell me"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || line != "event: turn.start\n" {
		t.Fatalf("first line %q, %v", line, err)
	}
	// A ping comes while the turn waits.
	sawPing := false
	deadline := time.Now().Add(5 * time.Second)
	for !sawPing && time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		sawPing = line == "event: ping\n"
	}
	if !sawPing {
		t.Error("no ping while the turn ran")
	}
	cancel()
	_ = resp.Body.Close()
	close(gate)

	deadline = time.Now().Add(10 * time.Second)
	for {
		d, err := env.rig.Agent.Session(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !d.Running && len(d.Messages) == 2 {
			if a := d.Messages[1]; a.Text != "A long answer." || a.StopReason != "end" {
				t.Errorf("assistant = %+v", a)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the turn did not complete: %+v", d)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTheChangeRoutes(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	srv := httptest.NewServer(env.h)
	t.Cleanup(srv.Close)
	// Every open page hears of change requests.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan map[string]any, 10)
	go func() {
		defer stream.Body.Close()
		scanner := bufio.NewScanner(stream.Body)
		scanner.Buffer(make([]byte, 64<<10), 4<<20)
		name := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				name = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") && name == "change.updated" {
				var m map[string]any
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m)
				updates <- m
			}
		}
	}()
	await := func(status string) {
		t.Helper()
		select {
		case m := <-updates:
			if m["status"] != status {
				t.Errorf("change.updated = %v, want %s", m["status"], status)
			}
			if _, has := m["review"].(map[string]any)["diff"]; has {
				t.Error("change.updated carries the diff")
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no change.updated %s", status)
		}
	}

	env.rig.SeedOrders(true)
	env.rig.SaveV2(env.rig.TeachV2(nil))
	env.rig.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{
			{Name: "propose_deploy", Input: map[string]any{"integration": "orders", "version": 2, "rationale": "faster"}},
			{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "quiet"}},
		}},
		agenttest.Step{Text: "Proposed."},
	)
	id := env.session(t)
	do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"go"}`)
	await("pending")
	await("pending")

	list := wantJSON(t, do(t, env.h, http.MethodGet, "/api/changes?status=pending&integration=orders", ""), http.StatusOK)
	changes := list["changes"].([]any)
	if len(changes) != 2 {
		t.Fatalf("changes = %v", list)
	}
	var deploy, stop map[string]any
	for _, c := range changes {
		m := c.(map[string]any)
		if m["kind"] == "deploy" {
			deploy = m
		} else {
			stop = m
		}
	}
	wantKeys(t, "stop", stop, "id", "integration", "kind", "status", "title", "rationale", "payloadHash", "review", "sessionId", "requestedBy", "createdAt")
	wantKeys(t, "review of a stop", stop["review"].(map[string]any), "state", "capabilities", "capabilitiesAdded")
	for _, q := range []string{"?status=nope", "?integration=Not+An+Id", "?status=pending&status=failed"} {
		problemOf(t, do(t, env.h, http.MethodGet, "/api/changes"+q, ""), http.StatusBadRequest)
	}
	if executed := wantJSON(t, do(t, env.h, http.MethodGet, "/api/changes?status=executed", ""), http.StatusOK); len(executed["changes"].([]any)) != 0 {
		t.Errorf("executed = %v", executed)
	}
	got := wantJSON(t, do(t, env.h, http.MethodGet, "/api/changes/"+deploy["id"].(string), ""), http.StatusOK)
	if got["payloadHash"] != deploy["payloadHash"] {
		t.Errorf("get = %v", got)
	}
	// The diff is in the change request, not in the list.
	if _, has := deploy["review"].(map[string]any)["diff"]; has {
		t.Error("the list carries the diff")
	}
	diff, has := got["review"].(map[string]any)["diff"].(map[string]any)
	if !has || diff["added"] != float64(1) || len(diff["lines"].([]any)) != 6 {
		t.Errorf("the diff of the change request = %v", got["review"])
	}
	problemOf(t, do(t, env.h, http.MethodGet, "/api/changes/nope", ""), http.StatusNotFound)

	path := "/api/changes/" + deploy["id"].(string)
	problemOf(t, do(t, env.h, http.MethodPost, path+"/approve", `{}`), http.StatusBadRequest)
	p := problemOf(t, do(t, env.h, http.MethodPost, path+"/approve", `{"payloadHash":"0000"}`), http.StatusConflict)
	if p["title"] != "The payload hash does not match" {
		t.Errorf("wrong hash = %v", p)
	}
	approved := wantJSON(t, do(t, env.h, http.MethodPost, path+"/approve", `{"payloadHash":"`+deploy["payloadHash"].(string)+`"}`), http.StatusOK)
	if approved["status"] != "executed" || approved["outcome"] == "" || approved["decidedAt"] == nil {
		t.Errorf("approved = %v", approved)
	}
	await("executed")
	problemOf(t, do(t, env.h, http.MethodPost, path+"/approve", `{"payloadHash":"`+deploy["payloadHash"].(string)+`"}`), http.StatusConflict)
	problemOf(t, do(t, env.h, http.MethodPost, path+"/reject", ""), http.StatusConflict)

	// The stop assumed version 1: it is stale now.
	stopPath := "/api/changes/" + stop["id"].(string)
	p = problemOf(t, do(t, env.h, http.MethodPost, stopPath+"/approve", `{"payloadHash":"`+stop["payloadHash"].(string)+`"}`), http.StatusConflict)
	if p["title"] != "The change request is stale" {
		t.Errorf("stale = %v", p)
	}
	await("stale")
	if s := wantJSON(t, do(t, env.h, http.MethodGet, stopPath, ""), http.StatusOK); s["status"] != "stale" {
		t.Errorf("the stop is %v", s["status"])
	}
	if d := env.rig.Detail("orders"); d.Version != 2 || d.Desired != "running" {
		t.Errorf("orders = %+v", d.Summary)
	}
}

func TestRejectTakesNoBody(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	env.rig.SeedOrders(true)
	env.rig.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "quiet"}}}},
		agenttest.Step{Text: "Proposed."},
	)
	id := env.session(t)
	do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"stop it"}`)
	list := wantJSON(t, do(t, env.h, http.MethodGet, "/api/changes", ""), http.StatusOK)
	c := list["changes"].([]any)[0].(map[string]any)
	path := "/api/changes/" + c["id"].(string) + "/reject"
	problemOf(t, do(t, env.h, http.MethodPost, path, `{"reason":"`+strings.Repeat("x", 501)+`"}`), http.StatusBadRequest)
	problemOf(t, do(t, env.h, http.MethodPost, path, `{"why":"x"}`), http.StatusBadRequest)
	rejected := wantJSON(t, do(t, env.h, http.MethodPost, path, ""), http.StatusOK)
	if rejected["status"] != "rejected" || rejected["outcome"] != "Rejected by a human." {
		t.Errorf("rejected = %v", rejected)
	}
	if d := env.rig.Detail("orders"); d.Desired != "running" {
		t.Error("a rejected stop stopped orders")
	}
}

// events follows /api/events and gives its chat.updated and change.updated
// events, in order.
func (e *assistantEnv) events(t *testing.T) <-chan sseEvent {
	t.Helper()
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan sseEvent, 100)
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64<<10), 4<<20)
		name := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				name = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") && (name == "chat.updated" || name == "change.updated") {
				var m map[string]any
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m)
				out <- sseEvent{name, m}
			}
		}
	}()
	return out
}

func nextEvent(t *testing.T, events <-chan sseEvent, name string) map[string]any {
	t.Helper()
	select {
	case e := <-events:
		if e.name != name {
			t.Fatalf("event %s %v, want %s", e.name, e.data, name)
		}
		return e.data
	case <-time.After(5 * time.Second):
		t.Fatalf("no %s", name)
		return nil
	}
}

func TestChatUpdatedFollowsTheConversations(t *testing.T) {
	env := newAssistantEnv(t, agentrig.Options{})
	events := env.events(t)
	env.rig.SeedOrders(true)
	env.rig.Script.Add(
		agenttest.Step{Tools: []agenttest.ToolUse{{Name: "propose_stop", Input: map[string]any{"integration": "orders", "rationale": "quiet"}}}},
		agenttest.Step{Text: "Proposed."},
		agenttest.Step{Text: "Half", Error: "the Claude API failed (overloaded_error)"},
	)
	id := env.session(t)
	created := nextEvent(t, events, "chat.updated")
	wantKeys(t, "chat.updated", created, "id", "kind", "owner", "title", "createdAt", "updatedAt", "running", "tokensUsed", "tokenBudget")
	if created["id"] != id || created["running"] != false {
		t.Errorf("created = %v", created)
	}

	do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"stop orders"}`)
	if started := nextEvent(t, events, "chat.updated"); started["running"] != true || started["title"] != "stop orders" {
		t.Errorf("started = %v", started)
	}
	nextEvent(t, events, "change.updated")
	if ended := nextEvent(t, events, "chat.updated"); ended["running"] != false || ended["tokensUsed"] == float64(0) {
		t.Errorf("ended = %v", ended)
	}

	list := wantJSON(t, do(t, env.h, http.MethodGet, "/api/changes", ""), http.StatusOK)
	c := list["changes"].([]any)[0].(map[string]any)
	wantJSON(t, do(t, env.h, http.MethodPost, "/api/changes/"+c["id"].(string)+"/reject", ""), http.StatusOK)
	// The note is in the conversation before the decision is sent.
	nextEvent(t, events, "chat.updated")
	if decided := nextEvent(t, events, "change.updated"); decided["status"] != "rejected" {
		t.Errorf("decided = %v", decided)
	}

	// A turn that fails keeps what failed.
	do(t, env.h, http.MethodPost, "/api/chat/sessions/"+id+"/messages", `{"text":"again"}`)
	nextEvent(t, events, "chat.updated")
	nextEvent(t, events, "chat.updated")
	detail := wantJSON(t, do(t, env.h, http.MethodGet, "/api/chat/sessions/"+id, ""), http.StatusOK)
	msgs := detail["messages"].([]any)
	failed := msgs[len(msgs)-1].(map[string]any)
	wantKeys(t, "failed message", failed, "id", "role", "createdAt", "text", "stopReason", "error")
	if failed["error"] != "the Claude API failed (overloaded_error)" || failed["stopReason"] != "error" {
		t.Errorf("failed = %v", failed)
	}
	if note := msgs[2].(map[string]any); note["role"] != "note" {
		t.Errorf("note = %v", note)
	}

	wantStatus(t, do(t, env.h, http.MethodDelete, "/api/chat/sessions/"+id, ""), http.StatusNoContent)
	if deleted := nextEvent(t, events, "chat.updated"); deleted["deleted"] != true || deleted["id"] != id {
		t.Errorf("deleted = %v", deleted)
	}
}
