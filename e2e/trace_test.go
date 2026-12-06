//go:build e2e

package e2e

import (
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/auth/authtest"
)

// TestTraceDemo is the demo of slice 5 on the process orchestrator and a
// real dif with its message history over HTTP: an order fails at a step;
// the list shows it; its trace lights its transitions; the failed step's
// input and output are read by a user with access to payloads, and refused
// to one without; a dry run, then a replay with a corrected header; the
// trace with related shows both executions.
//
// It needs a dif with DIF's trace slices (/inspect/timeline,
// /inspect/states, /history?after=); with an older one it skips once it
// sees that the runtime serves no /inspect routes.
func TestTraceDemo(t *testing.T) {
	issuer := authtest.NewIssuer(t, "aif", "e2e-client-secret")
	doc, err := filepath.Abs(filepath.Join("testdata", "trace.dil"))
	if err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	base := "http://" + addr
	t.Setenv("AIF_OIDC_CLIENT_SECRET", "e2e-client-secret")
	f := startFactory(t, t.TempDir(), "--addr", addr, "--seed", "trace="+doc,
		"--oidc-issuer", issuer.URL, "--oidc-client-id", "aif", "--public-url", base,
		"--oidc-role", "operator=ops", "--oidc-payload-group", "payload-readers")
	signIn := func(subject string, groups ...string) *user {
		t.Helper()
		issuer.SignInAs(authtest.Person{Subject: subject, Name: subject, Groups: groups})
		b := authtest.NewBrowser()
		where, err := b.SignIn(base, "/i/trace")
		if err != nil || where != "/i/trace" {
			t.Fatalf("sign-in of %s: %q, %v", subject, where, err)
		}
		return &user{t: t, base: base, b: b}
	}
	olga := signIn("olga", "ops")
	rita := signIn("rita", "ops", "payload-readers")
	var session struct {
		Payloads bool `json:"payloads"`
	}
	rita.do(http.MethodGet, "/api/session", nil, http.StatusOK, &session)
	if !session.Payloads {
		t.Fatal("rita has no access to payloads")
	}

	// The order fails at approve; the list shows it.
	type summary struct {
		ID        string `json:"id"`
		MessageID string `json:"messageId"`
		Flow      string `json:"flow"`
		Status    string `json:"status"`
		FailedAt  string `json:"failedAt"`
		Error     string `json:"error"`
		Replayed  bool   `json:"replayed"`
	}
	var list struct {
		Traces    []summary `json:"traces"`
		Complete  bool      `json:"complete"`
		Instances []struct {
			Answered bool   `json:"answered"`
			Reason   string `json:"reason"`
		} `json:"instances"`
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		olga.do(http.MethodGet, "/api/integrations/trace/traces?status=failed", nil, http.StatusOK, &list)
		if len(list.Traces) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no failed trace: %+v\n%s", list, f.log.String())
		}
		time.Sleep(300 * time.Millisecond)
	}
	failed := list.Traces[0]
	if failed.Flow != "trace-orders" || failed.Status != "failed" || failed.FailedAt != "trace-orders/approve" || !list.Complete {
		t.Errorf("failed = %+v, complete %v", failed, list.Complete)
	}

	// Its trace lights its transitions.
	tracePath := "/api/integrations/trace/traces/" + url.PathEscape(failed.ID)
	resp := olga.raw(http.MethodGet, tracePath)
	if resp.status == http.StatusServiceUnavailable && strings.Contains(resp.body, "inspect token") {
		t.Skip("the dif binary serves no /inspect routes: give AIF_DIF_BIN a dif built with DIF's trace slices (dif-trace)")
	}
	type transition struct {
		State  string `json:"state"`
		Exec   string `json:"exec"`
		Step   string `json:"step"`
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	var tr struct {
		Exec        string       `json:"exec"`
		Status      string       `json:"status"`
		Transitions []transition `json:"transitions"`
	}
	olga.do(http.MethodGet, tracePath, nil, http.StatusOK, &tr)
	steps := map[string]string{}
	var failedState string
	for _, x := range tr.Transitions {
		if x.Step != "" {
			steps[x.Step] = x.Status
		}
		if x.Step == "approve" && x.Status == "failed" {
			failedState = x.State
		}
	}
	if tr.Status != "failed" || tr.Exec == "" || steps["in"] != "received" || steps["key"] != "completed" || failedState == "" {
		t.Fatalf("trace = %+v", tr)
	}

	// The failed step's input and output: refused without access to
	// payloads, read with it.
	statePath := tracePath + "/states/" + url.PathEscape(failedState) + "?parent=true"
	olga.do(http.MethodGet, statePath, nil, http.StatusForbidden, nil)
	var state struct {
		Message struct {
			Headers map[string]any `json:"headers"`
		} `json:"message"`
		Parent struct {
			State   string `json:"state"`
			Message struct {
				Headers map[string]any `json:"headers"`
			} `json:"message"`
		} `json:"parent"`
	}
	rita.do(http.MethodGet, statePath, nil, http.StatusOK, &state)
	if state.Parent.Message.Headers["orderId"] != "order-1" || state.Message.Headers["approved"] != nil {
		t.Errorf("state = %+v", state)
	}

	// A dry run, then the replay with the header corrected.
	replayPath := tracePath + "/replay"
	correction := map[string]any{"state": failedState, "set": map[string]string{"approved": "yes"}}
	olga.do(http.MethodPost, replayPath, withDry(correction, true, ""), http.StatusForbidden, nil)
	var dry struct {
		Hash string `json:"hash"`
		Item struct {
			Error   string `json:"error"`
			Skipped string `json:"skipped"`
			Step    string `json:"step"`
		} `json:"item"`
	}
	rita.do(http.MethodPost, replayPath, withDry(correction, true, ""), http.StatusOK, &dry)
	if dry.Item.Error != "" || dry.Item.Skipped != "" || dry.Hash == "" {
		t.Fatalf("dry run = %+v", dry)
	}
	rita.do(http.MethodPost, replayPath, withDry(correction, false, ""), http.StatusConflict, nil)
	var done struct {
		Item struct {
			Outcome string `json:"outcome"`
			TraceID string `json:"traceId"`
		} `json:"item"`
	}
	rita.do(http.MethodPost, replayPath, withDry(correction, false, dry.Hash), http.StatusOK, &done)
	if done.Item.Outcome != "completed" || done.Item.TraceID == "" {
		t.Fatalf("replay = %+v", done)
	}

	// Related: both executions of the message, the second one replayed.
	olga.do(http.MethodGet, tracePath+"?related=true", nil, http.StatusOK, &tr)
	execs := map[string]bool{}
	replayed := false
	for _, x := range tr.Transitions {
		execs[x.Exec] = true
		replayed = replayed || x.Status == "replayed"
	}
	if len(execs) < 2 || !replayed || !execs[tr.Exec] {
		t.Errorf("related = %+v", tr)
	}
	olga.do(http.MethodGet, "/api/integrations/trace/traces", nil, http.StatusOK, &list)
	sawReplay := false
	for _, s := range list.Traces {
		sawReplay = sawReplay || (s.Replayed && s.Status == "completed")
	}
	if !sawReplay {
		t.Errorf("the list does not show the replay: %+v", list.Traces)
	}
	if strings.Contains(f.log.String(), "order-1") {
		t.Error("the log holds a value of the message")
	}
	f.stop()
}

// withDry is a replay request: the correction, dryRun and the hash.
func withDry(r map[string]any, dry bool, hash string) map[string]any {
	out := map[string]any{"dryRun": dry}
	for k, v := range r {
		out[k] = v
	}
	if hash != "" {
		out["dryRunHash"] = hash
	}
	return out
}

// rawAnswer is an answer read whole.
type rawAnswer struct {
	status int
	body   string
}

// raw sends a request and returns its answer, whatever the status.
func (u *user) raw(method, path string) rawAnswer {
	u.t.Helper()
	req, err := http.NewRequest(method, u.base+path, nil)
	if err != nil {
		u.t.Fatal(err)
	}
	resp, err := u.b.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return rawAnswer{status: resp.StatusCode, body: string(body)}
}
