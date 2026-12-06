package trace

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/fleet"
)

// replayEnv is a router with one runtime whose replay plans and replays
// the failed execution 1.10.0 of message m1, starting 1.20.0.
type replayEnv struct {
	*env
	rt *fakeRuntime
	id string
}

func newReplayEnv(t *testing.T) *replayEnv {
	t.Helper()
	e := newEnv(t, Config{})
	rt := newFakeRuntime(t)
	rt.add(execution("1.10.0", "m1", "intake", "failed", t0)...)
	rt.replay = func(req difReplayRequest) (int, any) {
		item := difReplayItem{MessageID: "m1", Flow: "intake", Step: "charge", State: req.State}
		switch {
		case req.State == "3.1.0":
			item.Error = "state lacking lacks values the history did not store (body): the message cannot be put together"
		case req.State == "3.2.0":
			return http.StatusBadRequest, "state gone: it is older than the history that is kept"
		case !req.DryRun:
			item.Outcome, item.NewState, item.Steps = "completed", "1.20.2", 2
			rt.add(difTransition{ID: "1.20.0", Exec: "1.20.0", MessageID: "m1", Flow: "intake", Status: "replayed", Time: t0.Add(time.Minute)})
		}
		return http.StatusOK, difReplayReport{DryRun: req.DryRun, Items: []difReplayItem{item}}
	}
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: rt.srv.URL})
	return &replayEnv{env: e, rt: rt, id: ID{Integration: "orders", Instance: "pod", Exec: "1.10.0", MessageID: "m1"}.String()}
}

func as(user string) context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{User: auth.User{ID: user, Name: user}, Role: auth.Operator, Via: auth.ViaSession, Payloads: true})
}

// TestReplayNeedsItsDryRun: a replay without a dry run, with the hash of
// another request, of another user's dry run, or of one older than 10
// minutes is 409 no-dry-run; with the hash of the user's own dry run it
// replays, once, on the instance of the trace, and finds the new trace.
func TestReplayNeedsItsDryRun(t *testing.T) {
	e := newReplayEnv(t)
	req := ReplayRequest{State: "1.10.1", Set: map[string]string{"amount": "42"}}
	real := req
	real.DryRun = false

	_, err := e.svc.Replay(as("ann"), "orders", e.id, real)
	wantError(t, err, http.StatusConflict, CodeNoDryRun)

	dry := req
	dry.DryRun = true
	report, err := e.svc.Replay(as("ann"), "orders", e.id, dry)
	if err != nil {
		t.Fatal(err)
	}
	if !report.DryRun || report.Hash != Hash("orders", e.id, req) || report.Item.State != "1.10.1" || report.Item.Outcome != "" {
		t.Fatalf("dry run = %+v", report)
	}
	sent := e.rt.sent()[0]
	if !sent.DryRun || sent.MessageID != "m1" || sent.State != "1.10.1" || sent.Set["amount"] != "42" || sent.Status != "handled" || sent.TimeoutMS != 30000 {
		t.Errorf("DIF was asked %+v", sent)
	}

	// Another request's hash, another user, no hash.
	other := real
	other.DryRunHash = Hash("orders", e.id, ReplayRequest{State: "1.10.1", Set: map[string]string{"amount": "43"}})
	_, err = e.svc.Replay(as("ann"), "orders", e.id, other)
	wantError(t, err, http.StatusConflict, CodeNoDryRun)
	mismatch := real
	mismatch.DryRunHash = report.Hash
	mismatch.Set = map[string]string{"amount": "43"}
	_, err = e.svc.Replay(as("ann"), "orders", e.id, mismatch)
	wantError(t, err, http.StatusConflict, CodeNoDryRun)
	real.DryRunHash = report.Hash
	_, err = e.svc.Replay(as("bob"), "orders", e.id, real)
	wantError(t, err, http.StatusConflict, CodeNoDryRun)

	report, err = e.svc.Replay(as("ann"), "orders", e.id, real)
	if err != nil {
		t.Fatal(err)
	}
	if report.DryRun || report.Item.Outcome != "completed" || report.Item.Steps != 2 {
		t.Errorf("replay = %+v", report)
	}
	if id, err := ParseID(report.Item.TraceID); err != nil || id.Exec != "1.20.0" || id.Instance != "pod" || id.Integration != "orders" {
		t.Errorf("the new trace = %q (%+v, %v)", report.Item.TraceID, id, err)
	}
	// The dry run is used up.
	_, err = e.svc.Replay(as("ann"), "orders", e.id, real)
	wantError(t, err, http.StatusConflict, CodeNoDryRun)
}

// TestDryRunExpires: a dry run counts for 10 minutes.
func TestDryRunExpires(t *testing.T) {
	e := newReplayEnv(t)
	dry := ReplayRequest{State: "1.10.1", DryRun: true}
	report, err := e.svc.Replay(as("ann"), "orders", e.id, dry)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Add(10*time.Minute + time.Second)
	_, err = e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "1.10.1", DryRunHash: report.Hash})
	wantError(t, err, http.StatusConflict, CodeNoDryRun)
}

// TestReplayIncomplete: a state whose message is not whole is planned with
// the error, and its replay is refused with 422 incomplete, without asking
// the runtime to replay.
func TestReplayIncomplete(t *testing.T) {
	e := newReplayEnv(t)
	report, err := e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "3.1.0", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.Item.Error, "did not store") {
		t.Fatalf("dry run = %+v", report.Item)
	}
	_, err = e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "3.1.0", DryRunHash: report.Hash})
	wantError(t, err, http.StatusUnprocessableEntity, CodeIncomplete)
	if len(e.rt.sent()) != 1 {
		t.Errorf("the runtime was asked %d times", len(e.rt.sent()))
	}
	// Executed without a dry run of its own (an approved change request):
	// DIF's refusal is 422 too.
	_, err = e.svc.Execute(as("ann"), "orders", e.id, ReplayRequest{State: "3.1.0"})
	wantError(t, err, http.StatusUnprocessableEntity, CodeIncomplete)
	// A state the history dropped.
	_, err = e.svc.Plan(as("ann"), "orders", e.id, ReplayRequest{State: "3.2.0"})
	wantError(t, err, http.StatusGone, CodeExpired)
}

// TestReplayBounds: what the contract bounds is refused before the runtime
// is asked; *** is never sent back.
func TestReplayBounds(t *testing.T) {
	e := newReplayEnv(t)
	many := map[string]string{}
	for i := range 51 {
		many["h"+itoa(i)] = "v"
	}
	big := strings.Repeat("b", MaxReplayBodyBytes+1)
	for name, r := range map[string]ReplayRequest{
		"no state":      {DryRun: true},
		"too many set":  {State: "1.10.1", Set: many, DryRun: true},
		"masked":        {State: "1.10.1", Set: map[string]string{"Authorization": "***"}, DryRun: true},
		"message id":    {State: "1.10.1", Set: map[string]string{"Message-Id": "x"}, DryRun: true},
		"set and unset": {State: "1.10.1", Set: map[string]string{"a": "1"}, Unset: []string{"a"}, DryRun: true},
		"body":          {State: "1.10.1", Body: &big, DryRun: true},
		"timeout":       {State: "1.10.1", TimeoutMs: 999, DryRun: true},
		"after alone":   {State: "1.10.1", After: true, DryRun: true},
	} {
		_, err := e.svc.Replay(as("ann"), "orders", e.id, r)
		if te := wantError(t, err, http.StatusBadRequest, ""); te.Field == "" {
			t.Errorf("%s: no field", name)
		}
	}
	if len(e.rt.sent()) != 0 {
		t.Errorf("the runtime was asked %d times", len(e.rt.sent()))
	}
}

// TestReplayAudit: every dry run and replay is audited, with who and what,
// never a correction's value, in the store and in the log.
func TestReplayAudit(t *testing.T) {
	e := newReplayEnv(t)
	secret := "tok-secret-value-123"
	body := "a body nobody logs"
	dry := ReplayRequest{State: "1.10.1", Set: map[string]string{"X-Key": secret}, Body: &body, DryRun: true}
	report, err := e.svc.Replay(as("ann"), "orders", e.id, dry)
	if err != nil {
		t.Fatal(err)
	}
	real := dry
	real.DryRun, real.DryRunHash = false, report.Hash
	if _, err := e.svc.Replay(as("ann"), "orders", e.id, real); err != nil {
		t.Fatal(err)
	}
	lines := e.audit.list()
	if len(lines) != 2 || lines[0].Kind != "dry-run" || lines[0].Outcome != "planned" || lines[1].Kind != "replay" || lines[1].Outcome != "completed" {
		t.Fatalf("audit = %+v", lines)
	}
	for _, l := range lines {
		if l.UserID != "ann" || l.IntegrationID != "orders" || l.TraceID != e.id || l.StateID != "1.10.1" {
			t.Errorf("audit line = %+v", l)
		}
	}
	if log := e.log.String(); strings.Contains(log, secret) || strings.Contains(log, body) || strings.Contains(log, testTokens.Replay) {
		t.Error("the log holds a correction or a token")
	}
}
