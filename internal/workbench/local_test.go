package workbench

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator/process"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

// TestMain turns this test binary into the fake runtime when a Local under
// test starts it as its "dif".
func TestMain(m *testing.M) {
	if os.Getenv(runtimetest.Env) != "" {
		os.Exit(runtimetest.Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// startFake runs a Local on this test binary as the fake workbench, with
// the script, and stops it when the test ends.
func startFake(t *testing.T, script runtimetest.WorkbenchScript) (*Local, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimetest.Env, "1")
	t.Setenv(runtimetest.FixturesEnv, abs)
	name, value, _ := strings.Cut(script.Env(), "=")
	t.Setenv(name, value)

	dir := filepath.Join(t.TempDir(), "workbench")
	l, err := NewLocal(LocalConfig{
		DifBin:        self,
		Dir:           dir,
		CallTimeout:   5 * time.Second,
		BackoffMin:    50 * time.Millisecond,
		BackoffMax:    200 * time.Millisecond,
		ProbeInterval: 20 * time.Millisecond,
		StopTimeout:   3 * time.Second,
		Logger:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the workbench did not stop")
		}
	})
	return l, dir
}

func pidOf(t *testing.T, dir string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "work", runtimetest.PIDFile))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func waitReady(t *testing.T, l *Local) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := l.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestLocalServesAndStops(t *testing.T) {
	testutil.CheckGoroutines(t)
	var pid int
	t.Run("serve", func(t *testing.T) {
		l, dir := startFake(t, runtimetest.WorkbenchScript{})
		waitReady(t, l)
		v, err := l.Validate(context.Background(), ordersSource(t))
		if err != nil || !v.Valid {
			t.Fatalf("validate: %+v, %v", v, err)
		}
		if st := l.State(); st.Phase != process.DaemonReady || st.Run != 1 || st.Port == 0 {
			t.Errorf("state: %+v", st)
		}
		pid = pidOf(t, dir)
		if !testutil.Alive(pid) {
			t.Fatal("the workbench process does not run")
		}
		if _, err := os.Stat(filepath.Join(dir, "runtime.log")); err != nil {
			t.Errorf("no log: %v", err)
		}
	})
	// The subtest's cleanup stopped it.
	if testutil.Alive(pid) {
		t.Errorf("the workbench process %d outlived Run", pid)
	}
}

func TestLocalRestartsAfterAnExit(t *testing.T) {
	testutil.CheckGoroutines(t)
	l, dir := startFake(t, runtimetest.WorkbenchScript{ExitRuns: 1, ExitAfterMs: 1500})
	waitReady(t, l)
	first := pidOf(t, dir)
	endpoint := func() endpoint {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.pending
	}
	firstEndpoint, firstPort := endpoint(), l.State().Port
	// The catalog is read from the first run, and kept.
	if _, err := l.CatalogList(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.MCP.mu.Lock()
	cached, firstGen := l.MCP.list != nil, l.MCP.gen
	l.MCP.mu.Unlock()
	if !cached {
		t.Fatal("the catalog was not kept")
	}

	// The first run exits; meanwhile nothing serves, then the second run
	// does, on another port with another token.
	deadline := time.Now().Add(20 * time.Second)
	sawDown := false
	for {
		st := l.State()
		if st.Phase != process.DaemonReady {
			sawDown = true
		}
		if st.Phase == process.DaemonReady && st.Run == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no second run; state %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawDown {
		t.Log("the gap between the runs was too short to see")
	}
	if pidOf(t, dir) == first {
		t.Error("the second run has the pid of the first")
	}
	second := endpoint()
	if second.token == firstEndpoint.token || len(second.token) != 64 {
		t.Errorf("the second run has the token of the first, or not 32 bytes of hex: %q", second.token)
	}
	if port := l.State().Port; port == firstPort || second.url == firstEndpoint.url {
		t.Errorf("the second run listens where the first did: port %d, %s", port, second.url)
	}
	// What the first run said of the catalog is forgotten.
	l.MCP.mu.Lock()
	cached, gen := l.MCP.list != nil, l.MCP.gen
	l.MCP.mu.Unlock()
	if cached || gen <= firstGen {
		t.Errorf("the catalog of the first run is kept (cached %v, generation %d after %d)", cached, gen, firstGen)
	}
	if _, err := l.CatalogList(context.Background()); err != nil {
		t.Errorf("after the restart: %v", err)
	}
}

func TestLocalLosesItsPort(t *testing.T) {
	testutil.CheckGoroutines(t)
	l, _ := startFake(t, runtimetest.WorkbenchScript{LosePort: 2})
	waitReady(t, l)
	if st := l.State(); st.Run != 1 || st.Restarts != 0 {
		t.Errorf("a lost port counted as a failure: %+v", st)
	}
}

func TestLocalUnavailableUntilItServes(t *testing.T) {
	testutil.CheckGoroutines(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal(LocalConfig{DifBin: self, Dir: t.TempDir(), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Validate(context.Background(), "flow x {}"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("before Run: err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := l.WaitReady(ctx); err == nil {
		t.Error("WaitReady without Run succeeded")
	}
}

func TestNewLocalRefuses(t *testing.T) {
	if _, err := NewLocal(LocalConfig{DifBin: filepath.Join(t.TempDir(), "nosuch"), Dir: t.TempDir()}); err == nil {
		t.Error("a missing binary was taken")
	}
	self, _ := os.Executable()
	if _, err := NewLocal(LocalConfig{DifBin: self}); err == nil {
		t.Error("no directory was taken")
	}
}
