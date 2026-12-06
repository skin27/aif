//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// demoScript is what the scripted assistant answers in the demo of slice 3:
// it reads orders, makes its intake tick twice as fast in a draft, saves it
// as version 2 and proposes to deploy it.
const demoScript = `{"steps": [
  {"text": "Let me look at orders.", "tools": [{"name": "get_integration", "input": {"integration": "orders"}}]},
  {"tools": [{"name": "edit_draft", "input": {"integration": "orders", "edits": [{"op": "setOption", "flow": "intake", "step": "tick", "option": "period", "value": 500}]}}]},
  {"tools": [{"name": "save_draft", "input": {"integration": "orders", "message": "tick twice as fast"}}]},
  {"tools": [{"name": "propose_deploy", "input": {"integration": "orders", "version": 2, "rationale": "intake ticks every 500 ms instead of every second."}}]},
  {"text": "I proposed to deploy version 2. A human decides."}
]}`

type chatEvent struct {
	name string
	data struct {
		MessageID  string `json:"messageId"`
		StopReason string `json:"stopReason"`
		Error      string `json:"error"`
		Tool       *struct {
			Name     string `json:"name"`
			Tier     string `json:"tier"`
			OK       *bool  `json:"ok"`
			Error    string `json:"error"`
			ChangeID string `json:"changeId"`
		} `json:"tool"`
		Change *struct {
			ID          string `json:"id"`
			Status      string `json:"status"`
			Version     int    `json:"version"`
			PayloadHash string `json:"payloadHash"`
			Review      struct {
				FromVersion int `json:"fromVersion"`
				ToVersion   int `json:"toVersion"`
				Diff        *struct {
					Added   int `json:"added"`
					Removed int `json:"removed"`
				} `json:"diff"`
				Validation struct {
					Valid bool `json:"valid"`
				} `json:"validation"`
				Tests *struct {
					Total int `json:"total"`
				} `json:"tests"`
			} `json:"review"`
		} `json:"change"`
	}
}

// TestAssistantDemo is the demo of slice 3 with a scripted model: the
// assistant proposes to deploy version 2 of orders; nothing changes until a
// human approves it through the REST API; then the runtime runs version 2.
func TestAssistantDemo(t *testing.T) {
	orders, err := filepath.Abs(filepath.Join("..", "examples", "orders.dil"))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "script.json")
	if err := os.WriteFile(script, []byte(demoScript), 0o600); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	f := startBinary(t, aifScriptedBin, data, "--seed", "orders="+orders, "--agent-script", script)
	ev := f.events()
	ev.await("orders", "running", 20*time.Second, func(s summary) bool { return s.State == "running" && s.Version == 1 })

	var status struct {
		Available bool   `json:"available"`
		Model     string `json:"model"`
	}
	f.do(http.MethodGet, "/api/assistant", nil, http.StatusOK, &status)
	if !status.Available {
		t.Fatalf("assistant: %+v", status)
	}
	var session struct {
		ID string `json:"id"`
	}
	f.do(http.MethodPost, "/api/chat/sessions", nil, http.StatusCreated, &session)

	events := f.chat(session.ID, "Make intake of orders tick twice as fast and deploy it.")
	var change *chatEvent
	for i, e := range events {
		if e.name == "tool.end" && (e.data.Tool.OK == nil || !*e.data.Tool.OK) {
			t.Errorf("%s failed: %s", e.data.Tool.Name, e.data.Tool.Error)
		}
		if e.name == "change.created" {
			change = &events[i]
		}
	}
	end := events[len(events)-1]
	if end.name != "turn.end" || end.data.StopReason != "end" {
		t.Fatalf("the turn ended with %+v", end)
	}
	if change == nil {
		t.Fatal("no change request was proposed")
	}
	c := change.data.Change
	if c.Status != "pending" || c.Version != 2 || c.Review.FromVersion != 1 || c.Review.ToVersion != 2 ||
		c.Review.Diff == nil || c.Review.Diff.Added != 1 || c.Review.Diff.Removed != 1 || !c.Review.Validation.Valid || c.Review.Tests == nil {
		t.Errorf("change request: %+v", c)
	}

	// Proposed, not done: orders still runs version 1.
	time.Sleep(time.Second)
	if s := f.get("orders"); s.Version != 1 || s.LatestVersion != 2 || s.State != "running" {
		t.Fatalf("before the approval: %+v", s)
	}
	var pending struct {
		Changes []struct {
			ID string `json:"id"`
		} `json:"changes"`
	}
	f.do(http.MethodGet, "/api/changes?status=pending", nil, http.StatusOK, &pending)
	if len(pending.Changes) != 1 || pending.Changes[0].ID != c.ID {
		t.Fatalf("pending: %+v", pending)
	}

	// A human approves: version 2 is deployed and runs.
	f.do(http.MethodPost, "/api/changes/"+c.ID+"/approve", map[string]string{"payloadHash": "wrong"}, http.StatusConflict, nil)
	var approved struct {
		Status  string `json:"status"`
		Outcome string `json:"outcome"`
	}
	f.do(http.MethodPost, "/api/changes/"+c.ID+"/approve", map[string]string{"payloadHash": c.PayloadHash}, http.StatusOK, &approved)
	if approved.Status != "executed" {
		t.Fatalf("approved: %+v", approved)
	}
	ev.await("orders", "running version 2", 30*time.Second, func(s summary) bool { return s.State == "running" && s.Version == 2 })
	raw, err := os.ReadFile(filepath.Join(data, "runtimes", "i-orders", "v2", "integration.dil"))
	if err != nil || !strings.Contains(string(raw), "period: 500") {
		t.Errorf("the runtime's file of version 2: %v", err)
	}
	if pids := f.runtimes(); len(pids) != 1 {
		t.Errorf("runtime processes: %v, want one", pids)
	}

	// The conversation is told.
	var detail struct {
		Messages []struct {
			Role string `json:"role"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	f.do(http.MethodGet, "/api/chat/sessions/"+session.ID, nil, http.StatusOK, &detail)
	if n := len(detail.Messages); n != 3 || detail.Messages[2].Role != "note" || !strings.Contains(detail.Messages[2].Text, "executed") {
		t.Errorf("messages: %+v", detail.Messages)
	}
	ev.check()
	f.stop()
}

// chat sends a message and reads the turn's events to its end.
func (f *factory) chat(session, text string) []chatEvent {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequest(http.MethodPost, f.base+"/api/chat/sessions/"+session+"/messages", bytes.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("send: %d", resp.StatusCode)
	}
	var out []chatEvent
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	name := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && name != "ping":
			e := chatEvent{name: name}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e.data); err != nil {
				f.t.Fatalf("%s: %v", name, err)
			}
			out = append(out, e)
		}
	}
	if err := scanner.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}
