package trace

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
)

// recording is a transport that records the requests it carries and
// whether they held an Authorization header, as the API server's pod proxy
// would receive them.
type recording struct {
	mu       sync.Mutex
	requests []string
	bearers  int
}

func (rt *recording) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	rt.requests = append(rt.requests, req.Method+" "+req.URL.Path)
	if req.Header.Get("Authorization") != "" {
		rt.bearers++
	}
	rt.mu.Unlock()
	return http.DefaultTransport.RoundTrip(req)
}

// TestNoTokenThroughTheProxy: a Factory that reaches its runtimes through
// the API server's pod proxy never sends a runtime token there: a trace, a
// state and a replay answer 503 instance-unavailable, saying why, and ask
// nothing; a list and a stream, which carry no token, work.
func TestNoTokenThroughTheProxy(t *testing.T) {
	proxy := &recording{}
	reason := "the Factory reaches its runtimes through the Kubernetes API server's pod proxy"
	e := newEnv(t, Config{Transport: proxy, NoTokens: reason})
	r := newFakeRuntime(t)
	r.add(execution("1.10.0", "m1", "intake", "failed", t0)...)
	e.fleet.set("orders", fleet.Monitor{Instance: "pod", URL: r.srv.URL})
	id := ID{Integration: "orders", Instance: "pod", Exec: "1.10.0", MessageID: "m1"}.String()
	ctx := context.Background()

	_, err := e.svc.Get(ctx, "orders", id, false)
	if te := wantError(t, err, http.StatusServiceUnavailable, CodeInstanceUnavailable); !strings.Contains(te.Detail, "pod proxy") {
		t.Errorf("detail = %q", te.Detail)
	}
	_, err = e.svc.State(ctx, "orders", id, "1.10.1", true, PurposeRead)
	wantError(t, err, http.StatusServiceUnavailable, CodeInstanceUnavailable)
	_, err = e.svc.Replay(ctx, "orders", id, ReplayRequest{State: "1.10.1", DryRun: true})
	wantError(t, err, http.StatusServiceUnavailable, CodeInstanceUnavailable)
	_, err = e.svc.Execute(ctx, "orders", id, ReplayRequest{State: "1.10.1"})
	wantError(t, err, http.StatusServiceUnavailable, CodeInstanceUnavailable)

	list, err := e.svc.List(ctx, "orders", Filter{})
	if err != nil || len(list.Traces) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	sub, err := e.svc.Subscribe("orders", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	waitFor(t, "the stream's look", func() bool { return strings.Contains(strings.Join(r.asked(), " "), "after=end") })

	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	if proxy.bearers != 0 {
		t.Errorf("%d requests through the proxy carried a token", proxy.bearers)
	}
	for _, q := range proxy.requests {
		if strings.Contains(q, "/inspect/") || strings.Contains(q, "/replay") {
			t.Errorf("asked through the proxy: %s", q)
		}
	}
}

// TestADryRunIsUsedOnce: two replays with the hash of one dry run at once:
// exactly one reaches the runtime, the other is 409.
func TestADryRunIsUsedOnce(t *testing.T) {
	e := newReplayEnv(t)
	gate := make(chan struct{})
	inner := e.rt.replay
	e.rt.set(func(f *fakeRuntime) {
		f.replay = func(req difReplayRequest) (int, any) {
			if !req.DryRun {
				<-gate
			}
			return inner(req)
		}
	})
	dry, err := e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "1.10.1", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	real := ReplayRequest{State: "1.10.1", DryRunHash: dry.Hash}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.svc.Replay(as("ann"), "orders", e.id, real)
			errs <- err
		}()
	}
	first := <-errs // the one that did not wait for the runtime
	wantError(t, first, http.StatusConflict, CodeNoDryRun)
	close(gate)
	if err := <-errs; err != nil {
		t.Errorf("the replay: %v", err)
	}
	reached := 0
	for _, q := range e.rt.sent() {
		if !q.DryRun {
			reached++
		}
	}
	if reached != 1 {
		t.Errorf("%d replays reached the runtime", reached)
	}
}

// TestADryRunStaysWhenNothingWasSent: a replay that never reached the
// runtime (its instance went) leaves the dry run for a try again.
func TestADryRunStaysWhenNothingWasSent(t *testing.T) {
	e := newReplayEnv(t)
	dry, err := e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "1.10.1", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	monitors, _ := e.fleet.Monitors("orders")
	e.fleet.set("orders")
	_, err = e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "1.10.1", DryRunHash: dry.Hash})
	wantError(t, err, http.StatusGone, CodeInstanceGone)
	e.fleet.set("orders", monitors...)
	if _, err := e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "1.10.1", DryRunHash: dry.Hash}); err != nil {
		t.Errorf("the replay after the instance came back: %v", err)
	}
}

// TestStateIDsHaveDIFsShape: a state id is DIF's segment.offset.depth in
// hexadecimal; anything else, such as . and .., is refused before a URL is
// made of it.
func TestStateIDsHaveDIFsShape(t *testing.T) {
	for _, ok := range []string{"1.3f20.0", "a.0.1f", "0.0.0"} {
		if !ValidState(ok) {
			t.Errorf("%q is refused", ok)
		}
	}
	for _, bad := range []string{".", "..", "../x", "1.2", "1.2.3.4", "1.2.g", "x.1-s", "1..2", "", "1.2.3/"} {
		if ValidState(bad) {
			t.Errorf("%q is a state id", bad)
		}
	}
	e := newReplayEnv(t)
	for _, bad := range []string{".", ".."} {
		_, err := e.svc.State(context.Background(), "orders", e.id, bad, false, PurposeRead)
		wantError(t, err, http.StatusNotFound, "")
		_, err = e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: bad, DryRun: true})
		wantError(t, err, http.StatusBadRequest, "")
		_, err = e.svc.Replay(as("ann"), "orders", e.id, ReplayRequest{State: "1.10.1", From: bad, DryRun: true})
		wantError(t, err, http.StatusBadRequest, "")
	}
}

// TestATraceIDWithoutItsMessage: a trace id too long to carry its message
// id still binds a replay to its message, read from its timeline.
func TestATraceIDWithoutItsMessage(t *testing.T) {
	e := newReplayEnv(t)
	id := ID{Integration: "orders", Instance: "pod", Exec: "1.10.0"}.String()
	if _, err := e.svc.Plan(as("ann"), "orders", id, ReplayRequest{State: "1.10.1"}); err != nil {
		t.Fatal(err)
	}
	if sent := e.rt.sent(); len(sent) != 1 || sent[0].MessageID != "m1" {
		t.Errorf("DIF was asked %+v", sent)
	}
	lines := e.audit.list()
	if l := lines[len(lines)-1]; l.TraceID != id || l.Kind != "dry-run" {
		t.Errorf("audit = %+v", l)
	}
	_ = time.Second
}

// TestAParentThatCannotBeRead: DIF's read error of a parent is not-found
// in the contract's words; expired stays.
func TestAParentThatCannotBeRead(t *testing.T) {
	for in, want := range map[string]string{"": "", "expired": "expired", "not-found": "not-found", "read": "not-found"} {
		if got := sideError(in); got != want {
			t.Errorf("sideError(%q) = %q, want %q", in, got, want)
		}
	}
}
