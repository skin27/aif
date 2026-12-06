//go:build e2e

package e2e

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRolloutDemo is the part of the demo of slice 4 that runs without a
// cluster, on the process orchestrator and a real dif: a timer integration
// is a singleton and refuses a second instance; a version that validates
// but whose runtime cannot start (a listener without its keystore) is
// reverted, and the tile says why; version 1 runs again and counts on.
func TestRolloutDemo(t *testing.T) {
	orders, err := filepath.Abs(filepath.Join("..", "examples", "orders.dil"))
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	f := startFactory(t, data, "--seed", "orders="+orders, "--rollout-deadline", "90s")
	ev := f.events()
	running := ev.await("orders", "running", 30*time.Second, func(s summary) bool {
		return s.State == "running" && s.Rollout != nil && s.Rollout.Phase == "complete"
	})
	if running.Scaling.Class != "singleton" || running.Scaling.MaxReplicas != 1 || !strings.Contains(running.Scaling.Reason, "(timer)") {
		t.Errorf("scaling of a timer: %+v", running.Scaling)
	}
	if running.Replicas.Wanted != 1 || running.Rollout.ToVersion != 1 || running.Rollout.Updated != 1 || running.Rollout.Ready != 1 {
		t.Errorf("the first rollout: %+v, replicas %+v", running.Rollout, running.Replicas)
	}

	// A timer refuses a second instance.
	var problem struct {
		Code   string `json:"code"`
		Field  string `json:"field"`
		Detail string `json:"detail"`
	}
	f.do(http.MethodPost, "/api/integrations/orders/scale", map[string]any{"replicas": 2}, http.StatusConflict, &problem)
	if problem.Code != "singleton" || problem.Field != "replicas" || !strings.Contains(problem.Detail, "(timer)") {
		t.Errorf("a second instance of a timer: %+v", problem)
	}

	// Version 2 adds a REST listener, which needs a server identity the
	// runtime does not have: it validates, and cannot start.
	source, err := os.ReadFile(orders)
	if err != nil {
		t.Fatal(err)
	}
	// The listener names its port, one that is free now: port 0, any free
	// one, is no target the sandbox can grant (DIF refuses a grant of it).
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	broken := string(source) + "\nflow api {\n  rest(method: \"post\", path: \"/orders\", address: \"" + addr + "\") as in\n    -> log as done\n}\n"
	var d draft
	f.do(http.MethodPut, "/api/integrations/orders/draft", map[string]any{"source": broken}, http.StatusOK, &d)
	if !d.Validation.Valid {
		t.Fatalf("the broken version does not validate: %+v", d.Validation)
	}
	f.do(http.MethodPost, "/api/integrations/orders/draft/save", map[string]any{"message": "a listener"}, http.StatusCreated, nil)
	before := f.get("orders")
	var s summary
	f.do(http.MethodPost, "/api/integrations/orders/deploy", map[string]any{"version": 2}, http.StatusAccepted, &s)
	if s.Version != 2 || s.Rollout == nil || s.Rollout.Phase != "progressing" || s.Rollout.FromVersion != 1 || s.Rollout.ToVersion != 2 {
		t.Errorf("deploy answered %+v, rollout %+v", s, s.Rollout)
	}

	// The runtime of version 2 exits at once, three times: reverted.
	reverted := ev.await("orders", "the revert", 90*time.Second, func(s summary) bool { return s.Rollout != nil && s.Rollout.Phase == "reverted" })
	t.Logf("reverted: %s", reverted.Rollout.Reason)
	if reverted.Version != 1 || reverted.Rollout.FromVersion != 1 || reverted.Rollout.ToVersion != 2 || reverted.Rollout.EndedAt == "" ||
		!strings.Contains(reverted.Rollout.Reason, "version 2 kept failing") || !strings.Contains(reverted.Rollout.Reason, "server identity") {
		t.Errorf("reverted: %+v, rollout %+v", reverted, reverted.Rollout)
	}
	again := ev.await("orders", "version 1 running again", 30*time.Second, func(s summary) bool { return s.State == "running" && s.Version == 1 })
	if again.Rollout == nil || again.Rollout.Phase != "reverted" {
		t.Errorf("the reverted rollout is not shown any more: %+v", again.Rollout)
	}
	ev.await("orders", "counting on", 15*time.Second, func(s summary) bool { return s.Counters.Processed > before.Counters.Processed+2 })
	if pids := f.runtimes(); len(pids) != 1 {
		t.Errorf("runtime processes after the revert: %v, want one", pids)
	}
	ev.check()
	f.stop()
}
