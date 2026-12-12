//go:build e2e

package e2e

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestBookExample keeps chapter 6.3 of Integration Language Design true
// (docs/book/part6): the order flow of examples/book on the process
// orchestrator and a real dif, in open mode. A rush order fails at the
// priority desk; its trace starts from a state of intake; a dry run, then a
// replay of approve with approved=yes completes it, and the related trace
// holds its fulfilment. Version 2 rolls out and back; version 3 is refused
// by the sandbox.
func TestBookExample(t *testing.T) {
	book := func(name string) string {
		t.Helper()
		path, err := filepath.Abs(filepath.Join("..", "examples", "book", name))
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	source := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(book(name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	f := startFactory(t, t.TempDir(), "--seed", "orders="+book("orders.dil"))
	ev := f.events()
	ev.await("orders", "running", 30*time.Second, func(s summary) bool { return s.State == "running" })

	// Every fifth order is a rush order, and fails at the priority desk.
	type traceSummary struct {
		ID       string `json:"id"`
		Flow     string `json:"flow"`
		FailedAt string `json:"failedAt"`
	}
	var list struct {
		Traces []traceSummary `json:"traces"`
	}
	var failed traceSummary
	deadline := time.Now().Add(60 * time.Second)
	for failed.ID == "" {
		f.do(http.MethodGet, "/api/integrations/orders/traces?status=failed", nil, http.StatusOK, &list)
		for _, x := range list.Traces {
			if x.Flow == "priority-desk" {
				failed = x
				break
			}
		}
		if failed.ID == "" && time.Now().After(deadline) {
			t.Fatalf("no failed trace of the priority desk: %+v\n%s", list, f.log.String())
		}
		time.Sleep(300 * time.Millisecond)
	}
	if failed.FailedAt != "priority-desk/approve" {
		t.Errorf("failed = %+v", failed)
	}

	// Its trace: received from a state of intake, then failed at approve.
	tracePath := "/api/integrations/orders/traces/" + url.PathEscape(failed.ID)
	type transition struct {
		State  string `json:"state"`
		Parent string `json:"parent"`
		Exec   string `json:"exec"`
		Flow   string `json:"flow"`
		Step   string `json:"step"`
		Status string `json:"status"`
	}
	var tr struct {
		Transitions []transition `json:"transitions"`
	}
	f.do(http.MethodGet, tracePath, nil, http.StatusOK, &tr)
	var received transition
	approveFailed := false
	for _, x := range tr.Transitions {
		if x.Step == "next" && x.Status == "received" {
			received = x
		}
		approveFailed = approveFailed || (x.Step == "approve" && x.Status == "failed")
	}
	if received.State == "" || received.Parent == "" || !approveFailed {
		t.Fatalf("trace = %+v", tr)
	}

	// A dry run, then approve again on its input with approved=yes.
	replayPath := tracePath + "/replay"
	correction := map[string]any{"state": received.State, "from": "approve", "set": map[string]string{"approved": "yes"}}
	f.do(http.MethodPost, replayPath, withDry(correction, false, ""), http.StatusConflict, nil)
	var dry struct {
		Hash string `json:"hash"`
	}
	f.do(http.MethodPost, replayPath, withDry(correction, true, ""), http.StatusOK, &dry)
	var done struct {
		Item struct {
			Outcome string `json:"outcome"`
		} `json:"item"`
	}
	f.do(http.MethodPost, replayPath, withDry(correction, false, dry.Hash), http.StatusOK, &done)
	if done.Item.Outcome != "completed" {
		t.Fatalf("replay = %+v", done)
	}
	// The related trace holds the replay and the fulfilment it led to.
	deadline = time.Now().Add(15 * time.Second)
	for {
		f.do(http.MethodGet, tracePath+"?related=true", nil, http.StatusOK, &tr)
		replayed, fulfilled := false, false
		for _, x := range tr.Transitions {
			replayed = replayed || (x.Step == "approve" && x.Status == "replayed")
			fulfilled = fulfilled || (x.Flow == "fulfil" && x.Step == "done" && x.Status == "completed")
		}
		if replayed && fulfilled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("related: replayed %v, fulfilled %v: %+v", replayed, fulfilled, tr)
		}
		time.Sleep(300 * time.Millisecond)
	}

	// Version 2 rolls out, and back.
	type rolled struct {
		Version int `json:"version"`
		Rollout struct {
			ToVersion int    `json:"toVersion"`
			Phase     string `json:"phase"`
		} `json:"rollout"`
	}
	rollTo := func(version int) {
		t.Helper()
		f.do(http.MethodPost, "/api/integrations/orders/deploy", map[string]any{"version": version}, http.StatusAccepted, nil)
		deadline := time.Now().Add(30 * time.Second)
		for {
			var r rolled
			f.do(http.MethodGet, "/api/integrations/orders", nil, http.StatusOK, &r)
			if r.Version == version && r.Rollout.ToVersion == version && r.Rollout.Phase == "complete" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("rollout to v%d: %+v", version, r)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	var draft struct {
		Validation struct {
			Valid bool `json:"valid"`
		} `json:"validation"`
		Changes struct {
			FlowsAdded []string `json:"flowsAdded"`
		} `json:"changes"`
	}
	f.do(http.MethodPut, "/api/integrations/orders/draft", map[string]any{"source": source("orders-v2.dil")}, http.StatusOK, &draft)
	if !draft.Validation.Valid || len(draft.Changes.FlowsAdded) != 1 || draft.Changes.FlowsAdded[0] != "review" {
		t.Fatalf("draft of v2 = %+v", draft)
	}
	f.do(http.MethodPost, "/api/integrations/orders/draft/save", map[string]any{"message": "Park unapproved rush orders for review"}, http.StatusCreated, nil)
	rollTo(2)
	rollTo(1)

	// Version 3 needs a host known only per message: the sandbox refuses it.
	f.do(http.MethodPut, "/api/integrations/orders/draft", map[string]any{"source": source("orders-v3.dil")}, http.StatusOK, nil)
	f.do(http.MethodPost, "/api/integrations/orders/draft/save", map[string]any{"message": "Call the customer back"}, http.StatusCreated, nil)
	var problem struct {
		Code         string           `json:"code"`
		Capabilities []capabilityView `json:"capabilities"`
	}
	f.do(http.MethodPost, "/api/integrations/orders/deploy", map[string]any{"version": 3}, http.StatusUnprocessableEntity, &problem)
	if problem.Code != "ungrantable" || len(problem.Capabilities) != 1 || problem.Capabilities[0].Target != "${header.callbackHost}:443" {
		t.Errorf("deploy of v3: %+v", problem)
	}
	if s := f.get("orders"); s.Version != 1 || s.State != "running" {
		t.Errorf("after the refused deploy: version %d, %s", s.Version, s.State)
	}
	ev.close()
	f.stop()
}
