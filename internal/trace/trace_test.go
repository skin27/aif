package trace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// wantError checks that err is trace mode's error of a status and code.
func wantError(t *testing.T, err error, status int, code string) *Error {
	t.Helper()
	var te *Error
	if !errors.As(err, &te) {
		t.Fatalf("error %v, want %d %s", err, status, code)
	}
	if te.Status != status || te.Code != code {
		t.Fatalf("error %d %q (%s), want %d %q", te.Status, te.Code, te.Detail, status, code)
	}
	return te
}

func TestIDsAreOpaqueAndBounded(t *testing.T) {
	id := ID{Integration: "orders", Instance: "aif-orders-5d9f7c-abcde", Exec: "1.3f20.0", MessageID: "e2f56c1755bc9b1e5e78bcdbcd435d0e"}
	s := id.String()
	if len(s) > MaxIDLength || strings.ContainsAny(s, "/?#%+= ") {
		t.Errorf("id %q is not URL-safe and short", s)
	}
	back, err := ParseID(s)
	if err != nil || back != id {
		t.Errorf("ParseID = %+v, %v", back, err)
	}
	// A message id that does not fit is left out.
	long := id
	long.MessageID = strings.Repeat("m", 200)
	if s := long.String(); len(s) > MaxIDLength {
		t.Errorf("an id of %d characters", len(s))
	} else if back, err := ParseID(s); err != nil || back.MessageID != "" || back.Exec != id.Exec {
		t.Errorf("long id = %+v, %v", back, err)
	}
	for _, bad := range []string{"", "t1.", "t1.!!", "x" + s, s + "x", strings.Repeat("a", 201)} {
		if _, err := ParseID(bad); err == nil {
			t.Errorf("ParseID(%q) is no error", bad)
		}
	}
}

// TestListMergesByEndTime: every instance is asked, the executions are
// merged newest first by the time they ended, with what failed, and the
// list says every instance answered.
func TestListMergesByEndTime(t *testing.T) {
	e := newEnv(t, Config{})
	a, b := newFakeRuntime(t), newFakeRuntime(t)
	a.add(execution("1.a1.0", "m1", "intake", "completed", t0)...)
	a.add(execution("1.a2.0", "m2", "intake", "failed", t0.Add(2*time.Second))...)
	b.add(execution("1.b1.0", "m3", "fulfil", "handled", t0.Add(time.Second))...)
	b.add(execution("1.b2.0", "m4", "fulfil", "completed", t0.Add(3*time.Second))...)
	// b.2 was started by a replay.
	b.add(difTransition{ID: "1.b2.0", Exec: "1.b2.0", MessageID: "m4", Flow: "fulfil", Status: "replayed", Time: t0.Add(3 * time.Second)})
	e.fleet.set("orders", fleet.Monitor{Instance: "pod-a", Version: 3, URL: a.srv.URL}, fleet.Monitor{Instance: "pod-b", Version: 3, URL: b.srv.URL})

	list, err := e.svc.List(context.Background(), "orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range list.Traces {
		got = append(got, s.MessageID)
	}
	if strings.Join(got, " ") != "m4 m2 m3 m1" || !list.Complete || len(list.Instances) != 2 || !list.Instances[0].Answered {
		t.Fatalf("list = %v, %+v", got, list)
	}
	failed := list.Traces[1]
	if failed.Status != "failed" || failed.FailedAt != "intake/charge" || failed.Error != "validation failed: amount is 0" ||
		failed.Instance != "pod-a" || failed.Version != 3 || failed.StartedAt == nil || !failed.EndedAt.Equal(t0.Add(2*time.Second+5*time.Millisecond)) ||
		failed.DurationMs == nil || *failed.DurationMs != 5 {
		t.Errorf("failed = %+v", failed)
	}
	if !list.Traces[0].Replayed || list.Traces[1].Replayed {
		t.Errorf("replayed = %v, %v", list.Traces[0].Replayed, list.Traces[1].Replayed)
	}
	if id, err := ParseID(failed.ID); err != nil || id.Instance != "pod-a" || id.Exec != "1.a2.0" || id.Integration != "orders" {
		t.Errorf("id of the failure = %+v, %v", id, err)
	}
	// Filters go to the runtimes; the limit cuts the merge.
	list, err = e.svc.List(context.Background(), "orders", Filter{Status: "failed", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Traces) != 1 || list.Traces[0].MessageID != "m2" {
		t.Errorf("failed only = %+v", list.Traces)
	}
	if asked := strings.Join(a.asked(), "\n"); !strings.Contains(asked, "status=exchange.failed") {
		t.Errorf("the runtime was asked %s", asked)
	}
	// With a step: the executions that went through it.
	b.add(difTransition{ID: "1.b3.0", Exec: "1.b3.0", MessageID: "m5", Flow: "fulfil", Step: "ask-price", Status: "completed", Time: t0.Add(4 * time.Second)},
		difTransition{ID: "1.b3.2", Exec: "1.b3.0", MessageID: "m5", Flow: "fulfil", Status: "exchange.completed", Time: t0.Add(4 * time.Second)})
	list, err = e.svc.List(context.Background(), "orders", Filter{Step: "ask-price"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Traces) != 1 || list.Traces[0].MessageID != "m5" {
		t.Errorf("by step = %+v", list.Traces)
	}
	// Since is on when they ended.
	list, err = e.svc.List(context.Background(), "orders", Filter{Since: t0.Add(2500 * time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Traces) != 2 {
		t.Errorf("since = %+v", list.Traces)
	}
}

// TestListPartial: an instance that cannot be reached, one that keeps no
// history and one that does not answer in time are listed with why; the
// list holds what the others gave.
func TestListPartial(t *testing.T) {
	e := newEnv(t, Config{ListTimeout: 100 * time.Millisecond})
	ok, none, slow := newFakeRuntime(t), newFakeRuntime(t), newFakeRuntime(t)
	ok.add(execution("1.c1.0", "m1", "intake", "completed", t0)...)
	none.set(func(f *fakeRuntime) { f.noHistory = true })
	slow.set(func(f *fakeRuntime) { f.delay = time.Second })
	gone := newFakeRuntime(t)
	gone.srv.Close()
	e.fleet.set("orders",
		fleet.Monitor{Instance: "a", URL: ok.srv.URL}, fleet.Monitor{Instance: "b", URL: none.srv.URL},
		fleet.Monitor{Instance: "c", URL: slow.srv.URL}, fleet.Monitor{Instance: "d", URL: gone.srv.URL})
	began := time.Now()
	list, err := e.svc.List(context.Background(), "orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(began) > 800*time.Millisecond {
		t.Errorf("the list waited %v for an instance", time.Since(began))
	}
	want := []InstanceStatus{{"a", true, ""}, {"b", false, ReasonNoHistory}, {"c", false, ReasonTimeout}, {"d", false, ReasonUnreachable}}
	for i, w := range want {
		if list.Instances[i] != w {
			t.Errorf("instance %d = %+v, want %+v", i, list.Instances[i], w)
		}
	}
	if list.Complete || len(list.Traces) != 1 {
		t.Errorf("list = %+v", list)
	}
}

// TestListProfileOff: an integration that records nothing lists nothing,
// asks no instance, and says no-history for each.
func TestListProfileOff(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	e.fleet.set("orders", fleet.Monitor{Instance: "a", URL: r.srv.URL})
	e.fleet.mu.Lock()
	e.fleet.profiles["orders"] = store.TraceOff
	e.fleet.mu.Unlock()
	list, err := e.svc.List(context.Background(), "orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Traces) != 0 || !list.Complete || list.Instances[0].Reason != ReasonNoHistory || len(r.asked()) != 0 {
		t.Errorf("list = %+v, asked %v", list, r.asked())
	}
	if _, err := e.svc.List(context.Background(), "nope", Filter{}); err == nil {
		t.Error("a list of an integration that does not exist")
	} else {
		wantError(t, err, http.StatusNotFound, "")
	}
}

// TestTrace: one execution with every transition, mapped: the state ids,
// no step on the exchange, durations of completed and failed only, the
// link of a route, and the end's status; with related, every execution of
// the message.
func TestTrace(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	r.add(execution("1.10.0", "m1", "intake", "failed", t0)...)
	r.add(difTransition{ID: "1.10.3", Parent: "1.10.0", Exec: "1.10.0", MessageID: "m1", Flow: "intake", Step: "by-amount", Kind: "router",
		Status: "routed", Link: 1, Time: t0})
	r.add(execution("1.20.0", "m1", "intake", "completed", t0.Add(time.Minute))...)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: r.srv.URL})
	id := ID{Integration: "orders", Instance: "pod", Exec: "1.10.0", MessageID: "m1"}.String()

	tr, err := e.svc.Get(context.Background(), "orders", id, false)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Status != "failed" || tr.Exec != "1.10.0" || tr.MessageID != "m1" || tr.Instance != "pod" || len(tr.Transitions) != 4 || tr.Truncated || tr.ExpiredBefore {
		t.Fatalf("trace = %+v", tr)
	}
	step, end, routed := tr.Transitions[1], tr.Transitions[2], tr.Transitions[3]
	if step.State != "1.10.1" || step.Parent != "1.10.0" || step.Step != "charge" || step.DurationMs == nil || *step.DurationMs != 0.3 ||
		step.Error != "validation failed: amount is 0" {
		t.Errorf("step = %+v", step)
	}
	if end.Step != "" || end.Status != "exchange.failed" || end.DurationMs != nil || end.Error != "" {
		t.Errorf("end = %+v", end)
	}
	if routed.Link == nil || *routed.Link != 1 || routed.DurationMs != nil {
		t.Errorf("routed = %+v", routed)
	}
	if tr.Transitions[0].Link != nil {
		t.Error("a link on a transition that is not routed")
	}
	if asked := strings.Join(r.asked(), " "); !strings.Contains(asked, "exec=1.10.0") || !strings.Contains(asked, "limit=1000") {
		t.Errorf("asked %s", asked)
	}

	related, err := e.svc.Get(context.Background(), "orders", id, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(related.Transitions) != 7 || related.Status != "failed" {
		t.Errorf("related = %d transitions, status %s", len(related.Transitions), related.Status)
	}

	// The first states dropped: what is left, flagged.
	r.drop(1)
	tr, err = e.svc.Get(context.Background(), "orders", id, false)
	if err != nil {
		t.Fatal(err)
	}
	if !tr.ExpiredBefore || len(tr.Transitions) != 3 {
		t.Errorf("after expiry = %+v", tr)
	}
	// All of it dropped: expired.
	r.drop(len(r.log))
	_, err = e.svc.Get(context.Background(), "orders", id, false)
	wantError(t, err, http.StatusGone, CodeExpired)
}

// TestTraceCap: a trace is asked with the cap of 1,000 and answers that it
// was cut.
func TestTraceCap(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	var many []difTransition
	for i := range 1005 {
		many = append(many, difTransition{ID: "4." + strconv.FormatInt(int64(i), 16) + ".1", Exec: "1.f2.0", MessageID: "m", Flow: "f", Step: "loop", Status: "completed", Time: t0})
	}
	r.add(many...)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: r.srv.URL})
	tr, err := e.svc.Get(context.Background(), "orders", ID{Integration: "orders", Instance: "pod", Exec: "1.f2.0"}.String(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Truncated || len(tr.Transitions) != 1000 {
		t.Errorf("%d transitions, truncated %v", len(tr.Transitions), tr.Truncated)
	}
}

// TestForeignTraceRefused: a traceId never addresses an instance of another
// integration: one made for another integration is not found, and one that
// names another integration's instance under this one finds it gone. No
// runtime of the other integration is asked.
func TestForeignTraceRefused(t *testing.T) {
	e := newEnv(t, Config{})
	orders, billing := newFakeRuntime(t), newFakeRuntime(t)
	billing.add(execution("1.b1.0", "m1", "pay", "failed", t0)...)
	billing.set(func(f *fakeRuntime) { f.states["1.b1.1"] = difState{State: "1.b1.1", Transition: f.log[1]} })
	e.fleet.set("orders", fleet.Monitor{Instance: "orders-pod", URL: orders.srv.URL})
	e.fleet.set("billing", fleet.Monitor{Instance: "billing-pod", URL: billing.srv.URL})
	ctx := context.Background()

	ofBilling := ID{Integration: "billing", Instance: "billing-pod", Exec: "1.b1.0", MessageID: "m1"}.String()
	_, err := e.svc.Get(ctx, "orders", ofBilling, false)
	wantError(t, err, http.StatusNotFound, "")
	_, err = e.svc.State(ctx, "orders", ofBilling, "1.b1.1", true, PurposeRead)
	wantError(t, err, http.StatusNotFound, "")
	_, err = e.svc.Replay(ctx, "orders", ofBilling, ReplayRequest{State: "1.b1.1", DryRun: true})
	wantError(t, err, http.StatusNotFound, "")

	forged := ID{Integration: "orders", Instance: "billing-pod", Exec: "1.b1.0", MessageID: "m1"}.String()
	_, err = e.svc.Get(ctx, "orders", forged, false)
	wantError(t, err, http.StatusGone, CodeInstanceGone)
	_, err = e.svc.State(ctx, "orders", forged, "1.b1.1", false, PurposeRead)
	wantError(t, err, http.StatusGone, CodeInstanceGone)

	if asked := billing.asked(); len(asked) != 0 {
		t.Errorf("the runtime of billing was asked %v", asked)
	}
	_, err = e.svc.Get(ctx, "orders", "not-an-id", false)
	wantError(t, err, http.StatusNotFound, "")
}

// TestReadErrors: what DIF answers maps to the contract's codes: a gone
// instance, an expired state, a deadline, a busy instance (asked again,
// then 503), a runtime without inspect routes.
func TestReadErrors(t *testing.T) {
	e := newEnv(t, Config{ReadTimeout: 150 * time.Millisecond})
	r := newFakeRuntime(t)
	r.add(execution("1.10.0", "m1", "intake", "failed", t0)...)
	r.set(func(f *fakeRuntime) {
		f.states["1.10.1"] = difState{State: "1.10.1", Transition: f.log[1], Message: difMessage{BodyType: "none"}}
		f.states["2.1.0"] = difState{State: "expired"}
	})
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: r.srv.URL})
	id := ID{Integration: "orders", Instance: "pod", Exec: "1.10.0", MessageID: "m1"}.String()
	ctx := context.Background()

	_, err := e.svc.State(ctx, "orders", id, "2.1.0", false, PurposeRead)
	wantError(t, err, http.StatusGone, CodeExpired)
	_, err = e.svc.State(ctx, "orders", id, "2.2.0", false, PurposeRead)
	wantError(t, err, http.StatusNotFound, "")

	// Busy twice, then served: asked again.
	r.set(func(f *fakeRuntime) { f.busy = 2 })
	if _, err := e.svc.Get(ctx, "orders", id, false); err != nil {
		t.Errorf("busy twice: %v", err)
	}
	// Busy for good: 503.
	r.set(func(f *fakeRuntime) { f.busy = 100 })
	_, err = e.svc.Get(ctx, "orders", id, false)
	wantError(t, err, http.StatusServiceUnavailable, CodeInstanceUnavailable)
	r.set(func(f *fakeRuntime) { f.busy = 0 })

	r.set(func(f *fakeRuntime) { f.delay = time.Second })
	_, err = e.svc.Get(ctx, "orders", id, false)
	wantError(t, err, http.StatusServiceUnavailable, CodeTimeout)
	r.set(func(f *fakeRuntime) { f.delay = 0 })

	// The instance went.
	e.fleet.set("orders")
	_, err = e.svc.Get(ctx, "orders", id, false)
	wantError(t, err, http.StatusGone, CodeInstanceGone)

	// A runtime without the inspect routes.
	plain := httptest404(t)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: plain})
	_, err = e.svc.Get(ctx, "orders", id, false)
	wantError(t, err, http.StatusServiceUnavailable, CodeInstanceUnavailable)
}

// httptest404 is a server that knows no route.
func httptest404(t *testing.T) string {
	t.Helper()
	r := newFakeRuntime(t)
	r.srv.Config.Handler = http.NotFoundHandler()
	return r.srv.URL
}

// TestState: the message at a state and its parent, as DIF answers them;
// a state of another message is not of the trace; each read is audited
// with who and what, never a value, also in the log.
func TestState(t *testing.T) {
	e := newEnv(t, Config{})
	r := newFakeRuntime(t)
	r.add(execution("1.10.0", "m1", "intake", "failed", t0)...)
	r.add(execution("1.d1.0", "other", "intake", "failed", t0)...)
	secret := "Bearer sk-live-0123456789"
	r.mu.Lock()
	r.states["1.10.1"] = difState{
		State: "1.10.1", Transition: r.log[1],
		Message: difMessage{Headers: map[string]json.RawMessage{"Authorization": json.RawMessage(`"***"`), "orderId": json.RawMessage(`"order-3"`), "amount": json.RawMessage(`0`)},
			Body: json.RawMessage(`"order 3 for ` + secret + `"`), BodyType: "string", Masked: []string{"Authorization"}},
		Parent: &difSide{State: "1.10.0", Transition: &r.log[0], Message: &difMessage{Body: json.RawMessage(`{"id":3}`), BodyType: "json"}},
	}
	r.states["1.d1.1"] = difState{State: "1.d1.1", Transition: r.log[4]}
	r.mu.Unlock()
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: r.srv.URL})
	id := ID{Integration: "orders", Instance: "pod", Exec: "1.10.0", MessageID: "m1"}.String()
	ctx := auth.WithIdentity(context.Background(), auth.Identity{User: auth.User{ID: "ann", Name: "Ann"}, Role: auth.Operator, Via: auth.ViaSession, Payloads: true})

	st, err := e.svc.State(ctx, "orders", id, "1.10.1", true, PurposeRead)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "1.10.1" || st.Transition.Step != "charge" || st.Message.BodyType != "string" || string(st.Message.Headers["amount"]) != "0" ||
		st.Message.Masked[0] != "Authorization" || st.Message.Incomplete == nil || st.Message.Truncated == nil {
		t.Errorf("state = %+v", st)
	}
	if st.Parent == nil || st.Parent.State != "1.10.0" || st.Parent.Message == nil || string(st.Parent.Message.Body) != `{"id":3}` || st.Parent.Transition.Status != "received" {
		t.Errorf("parent = %+v", st.Parent)
	}
	raw, _ := json.Marshal(st)
	if !strings.Contains(string(raw), `"body":"order 3 for `) {
		t.Errorf("answer = %s", raw)
	}

	_, err = e.svc.State(ctx, "orders", id, "1.d1.1", false, PurposeRead)
	wantError(t, err, http.StatusNotFound, "")
	if _, err := e.svc.State(ctx, "orders", id, "../../replay", false, PurposeRead); err == nil {
		t.Error("a state id that is a path")
	}

	lines := e.audit.list()
	if len(lines) != 2 {
		t.Fatalf("audit = %+v", lines)
	}
	a := lines[0]
	if a.Kind != PurposeRead || a.UserID != "ann" || a.IntegrationID != "orders" || a.TraceID != id || a.StateID != "1.10.1" || a.Outcome != "ok" || a.At.IsZero() {
		t.Errorf("audit line = %+v", a)
	}
	if lines[1].Outcome != "ok" && lines[1].StateID != "1.d1.1" {
		t.Errorf("refused read = %+v", lines[1])
	}
	for _, l := range lines {
		if strings.Contains(l.Outcome+l.Tool+l.StateID+l.TraceID, "order") {
			t.Errorf("a value in the audit: %+v", l)
		}
	}
	if strings.Contains(e.log.String(), secret) || strings.Contains(e.log.String(), "order-3") || strings.Contains(e.log.String(), testTokens.Inspect) {
		t.Error("the log holds a value or a token")
	}
}
