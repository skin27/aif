package process

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

// TestMain turns this test binary into the fake runtime when an orchestrator
// under test starts it as its "dif".
func TestMain(m *testing.M) {
	if os.Getenv(runtimetest.Env) != "" {
		os.Exit(runtimetest.Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// harness is an orchestrator under test and the latest instances it
// reported per integration.
type harness struct {
	t      *testing.T
	o      *Orchestrator
	client *runtime.Client
	latest map[string][]orchestrator.Instance
}

// fakeConfig is a configuration that runs this test binary as the runtime,
// with waits short enough for a test.
func fakeConfig(t *testing.T) Config {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimetest.Env, "1")
	return Config{
		DifBin:        self,
		Dir:           filepath.Join(t.TempDir(), "runtimes"),
		StopTimeout:   3 * time.Second,
		KillGrace:     200 * time.Millisecond,
		BackoffMin:    50 * time.Millisecond,
		BackoffMax:    400 * time.Millisecond,
		StableAfter:   10 * time.Second,
		ProbeInterval: 50 * time.Millisecond,
		Logger:        slog.New(slog.DiscardHandler),
	}
}

func newHarness(t *testing.T, cfg Config) *harness {
	t.Helper()
	client := runtime.NewClient(time.Second)
	t.Cleanup(client.Close)
	if cfg.Ready == nil {
		cfg.Ready = client.Ready
	}
	o, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := o.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return &harness{t: t, o: o, client: client, latest: make(map[string][]orchestrator.Instance)}
}

func (h *harness) apply(id string, replicas int, source string) {
	h.t.Helper()
	spec := orchestrator.Spec{IntegrationID: id, Version: 1, Source: source, Replicas: replicas}
	if err := h.o.Apply(context.Background(), spec); err != nil {
		h.t.Fatalf("apply: %v", err)
	}
}

// await takes events until the instances of the integration satisfy ok, and
// returns them.
func (h *harness) await(id, what string, ok func([]orchestrator.Instance) bool) []orchestrator.Instance {
	h.t.Helper()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	for {
		if ok(h.latest[id]) {
			return h.latest[id]
		}
		select {
		case ev, open := <-h.o.Events():
			if !open {
				h.t.Fatalf("events closed while waiting for %s", what)
			}
			h.latest[ev.IntegrationID] = ev.Instances
		case <-timeout.C:
			h.t.Fatalf("timed out waiting for %s; instances: %+v", what, h.latest[id])
		}
	}
}

func phase(p orchestrator.Phase) func([]orchestrator.Instance) bool {
	return func(in []orchestrator.Instance) bool { return len(in) == 1 && in[0].Phase == p }
}

func none(in []orchestrator.Instance) bool { return len(in) == 0 }

func (h *harness) pid(id string) int {
	h.t.Helper()
	h.o.mu.Lock()
	u := h.o.units[id]
	h.o.mu.Unlock()
	if u == nil {
		h.t.Fatalf("no unit for %s", id)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pid
}

func (h *harness) awaitReady(url string) {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		ok, _ := h.client.Ready(ctx, url)
		cancel()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("runtime at %s did not become ready", url)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// readyWithin reports whether the runtime at url becomes ready within d.
func (h *harness) readyWithin(url string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		ok, _ := h.client.Ready(ctx, url)
		cancel()
		if ok {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func awaitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for testutil.Alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func readLog(t *testing.T, cfg Config, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cfg.Dir, unitDir(id), "runtime.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStartStopAndStartAgain(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	h := newHarness(t, cfg)

	h.apply("orders", 1, runtimetest.Script{}.Source())
	in := h.await("orders", "a running instance", phase(orchestrator.PhaseRunning))[0]
	if in.ID != "orders-0" || in.IntegrationID != "orders" || in.Version != 1 || in.Restarts != 0 || in.StartedAt.IsZero() {
		t.Fatalf("instance: %+v", in)
	}
	h.awaitReady(in.MonitorURL)
	if got := filepath.Join(cfg.Dir, "i-orders", "v1", "integration.json"); !fileExists(got) {
		t.Errorf("document not written at %s", got)
	}
	first := h.pid("orders")
	if !testutil.Alive(first) {
		t.Fatalf("process %d does not run", first)
	}

	h.apply("orders", 0, runtimetest.Script{}.Source())
	h.await("orders", "no instance", none)
	awaitDead(t, first)
	if log := readLog(t, cfg, "orders"); !strings.Contains(log, "service stopped") {
		t.Errorf("the runtime was not stopped gracefully; its log:\n%s", log)
	}

	h.apply("orders", 1, runtimetest.Script{}.Source())
	again := h.await("orders", "a running instance again", phase(orchestrator.PhaseRunning))[0]
	if again.Restarts != 0 {
		t.Errorf("restarts after stop and start = %d, want 0", again.Restarts)
	}
	if !again.StartedAt.After(in.StartedAt) {
		t.Errorf("second run started at %v, not after the first at %v", again.StartedAt, in.StartedAt)
	}
	h.awaitReady(again.MonitorURL)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func TestExitIsReportedAndRestarted(t *testing.T) {
	testutil.CheckGoroutines(t)
	h := newHarness(t, fakeConfig(t))

	h.apply("flaky", 1, runtimetest.Script{ExitAfterMs: 150, ExitCode: 3}.Source())
	first := h.await("flaky", "a running instance", phase(orchestrator.PhaseRunning))[0]
	exited := h.await("flaky", "an exited instance", phase(orchestrator.PhaseExited))[0]
	if want := "the runtime exited: exit status 3"; exited.Reason != want {
		t.Errorf("reason = %q, want %q", exited.Reason, want)
	}
	second := h.await("flaky", "the restart", func(in []orchestrator.Instance) bool {
		return len(in) == 1 && in[0].Phase == orchestrator.PhaseRunning && in[0].Restarts >= 1
	})[0]
	if !second.StartedAt.After(first.StartedAt) {
		t.Errorf("restart started at %v, not after %v", second.StartedAt, first.StartedAt)
	}
	if second.ID != first.ID {
		t.Errorf("instance id changed across a restart: %q, then %q", first.ID, second.ID)
	}
}

func TestReasonOfAnExit(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"the line dif prints when it gives up", runtimetest.Script{Fail: "program contains no flows"}.Source(), "program contains no flows"},
		{"the last ERROR record", runtimetest.Script{LogError: "connection refused"}.Source(), "source stopped: connection refused"},
		{"the path of the document is shortened", "this is not a script", "static validation failed: integration.dil:1:1: not a fake runtime script"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.CheckGoroutines(t)
			h := newHarness(t, fakeConfig(t))
			h.apply("broken", 1, tt.source)
			got := h.await("broken", "an exited instance", phase(orchestrator.PhaseExited))[0]
			if got.Reason != tt.want {
				t.Errorf("reason = %q, want %q", got.Reason, tt.want)
			}
		})
	}
}

func TestStartFailureIsAnExitedInstance(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	// A file that exists and cannot be executed.
	cfg.DifBin = filepath.Join(t.TempDir(), "not-a-program")
	if err := os.WriteFile(cfg.DifBin, []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, cfg)
	h.apply("orders", 1, runtimetest.Script{}.Source())
	got := h.await("orders", "an exited instance", phase(orchestrator.PhaseExited))[0]
	if !strings.HasPrefix(got.Reason, "the runtime could not be started: ") {
		t.Errorf("reason = %q", got.Reason)
	}
	if got.MonitorURL != "" || !got.StartedAt.IsZero() {
		t.Errorf("an instance that never started has a run: %+v", got)
	}
	h.apply("orders", 0, "")
	h.await("orders", "no instance", none)
}

func TestKillWhenARuntimeIgnoresStop(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	cfg.StopTimeout = 300 * time.Millisecond
	cfg.KillGrace = 100 * time.Millisecond
	h := newHarness(t, cfg)

	h.apply("stubborn", 1, runtimetest.Script{IgnoreStop: true}.Source())
	in := h.await("stubborn", "a running instance", phase(orchestrator.PhaseRunning))[0]
	h.awaitReady(in.MonitorURL)
	pid := h.pid("stubborn")

	h.apply("stubborn", 0, "")
	h.await("stubborn", "the instance to stop", phase(orchestrator.PhaseStopping))
	h.await("stubborn", "no instance", none)
	awaitDead(t, pid)
}

func TestCloseLeavesNoProcess(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	h := newHarness(t, cfg)

	ids := []string{"one", "two", "three"}
	pids := make([]int, len(ids))
	for _, id := range ids {
		h.apply(id, 1, runtimetest.Script{}.Source())
	}
	for i, id := range ids {
		in := h.await(id, "a running instance", phase(orchestrator.PhaseRunning))[0]
		h.awaitReady(in.MonitorURL)
		pids[i] = h.pid(id)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := h.o.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	for _, pid := range pids {
		if testutil.Alive(pid) {
			t.Errorf("process %d outlived the orchestrator", pid)
		}
	}
	for range h.o.Events() {
		// drained: the channel must be closed
	}
	if err := h.o.Apply(context.Background(), orchestrator.Spec{IntegrationID: "late", Version: 1, Replicas: 1}); err != orchestrator.ErrClosed {
		t.Errorf("apply after close = %v, want ErrClosed", err)
	}
}

func TestCloseKillsWhenItCannotWait(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	cfg.StopTimeout = 30 * time.Second
	h := newHarness(t, cfg)

	h.apply("stubborn", 1, runtimetest.Script{IgnoreStop: true}.Source())
	in := h.await("stubborn", "a running instance", phase(orchestrator.PhaseRunning))[0]
	h.awaitReady(in.MonitorURL)
	pid := h.pid("stubborn")

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := h.o.Close(ctx); err == nil {
		t.Error("close reported no error though it had to kill")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("close took %v", took)
	}
	if testutil.Alive(pid) {
		t.Errorf("process %d outlived the orchestrator", pid)
	}
}

func TestApplyRefusesAnUnsafeID(t *testing.T) {
	h := newHarness(t, fakeConfig(t))
	for _, id := range []string{"", ".", "..", "a/b", `a\b`, "c:", "../up"} {
		err := h.o.Apply(context.Background(), orchestrator.Spec{IntegrationID: id, Version: 1, Replicas: 1})
		if !errors.Is(err, orchestrator.ErrRefused) {
			t.Errorf("apply with id %q: %v, want a refusal", id, err)
		}
	}
}

// TestReservedWindowsNamesRun runs integrations whose ids are names Windows
// reserves for devices: the contract allows them, so they must work.
func TestReservedWindowsNamesRun(t *testing.T) {
	testutil.CheckGoroutines(t)
	h := newHarness(t, fakeConfig(t))
	ids := []string{"con", "nul", "aux", "prn", "com1", "lpt9"}
	for _, id := range ids {
		h.apply(id, 1, runtimetest.Script{}.Source())
	}
	for _, id := range ids {
		in := h.await(id, "a running instance", phase(orchestrator.PhaseRunning))[0]
		h.awaitReady(in.MonitorURL)
	}
}

func TestNewRefusesAMissingBinary(t *testing.T) {
	dir := t.TempDir()
	tests := []struct{ name, bin string }{
		{"empty", ""},
		{"missing", filepath.Join(dir, "nope")},
		{"a directory", dir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(Config{DifBin: tt.bin, Dir: dir}); err == nil {
				t.Error("no error")
			}
		})
	}
}
