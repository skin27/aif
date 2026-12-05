package process

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/testutil"
)

// TestRealRuntime runs a ticker flow on a real dif: start, stop, start
// again, an exit by a kill and its restart, and no process after Close.
func TestRealRuntime(t *testing.T) {
	bin := os.Getenv("AIF_DIF_BIN")
	if bin == "" {
		t.Skip("AIF_DIF_BIN is not set")
	}
	source, err := os.ReadFile(filepath.Join("testdata", "ticker.json"))
	if err != nil {
		t.Fatal(err)
	}
	testutil.CheckGoroutines(t)
	cfg := Config{
		DifBin:      bin,
		Dir:         filepath.Join(t.TempDir(), "runtimes"),
		BackoffMin:  200 * time.Millisecond,
		BackoffMax:  time.Second,
		StopTimeout: 5 * time.Second,
		Logger:      slog.New(slog.DiscardHandler),
	}
	h := newHarness(t, cfg)

	completed := func(url string) int64 {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		st, err := h.client.Status(ctx, url)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		var sum int64
		for _, fl := range st.Flows {
			sum += fl.Completed
		}
		return sum
	}
	awaitCompleted := func(url string, atLeast int64) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for completed(url) < atLeast {
			if time.Now().After(deadline) {
				t.Fatalf("the runtime did not complete %d messages", atLeast)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	h.apply("ticker", 1, string(source))
	first := h.await("ticker", "a running instance", phase(orchestrator.PhaseRunning))[0]
	h.awaitReady(first.MonitorURL)
	if _, err := os.Stat(filepath.Join(cfg.Dir, "i-ticker", "v1", "integration.json")); err != nil {
		t.Errorf("document: %v", err)
	}
	awaitCompleted(first.MonitorURL, 2)
	pid := h.pid("ticker")

	h.apply("ticker", 0, "")
	h.await("ticker", "no instance", none)
	awaitDead(t, pid)
	if log := readLog(t, cfg, "ticker"); !strings.Contains(log, `"service stopped"`) {
		t.Error("dif was not stopped gracefully: its log has no \"service stopped\"")
	}

	h.apply("ticker", 1, string(source))
	second := h.await("ticker", "a running instance again", phase(orchestrator.PhaseRunning))[0]
	h.awaitReady(second.MonitorURL)
	awaitCompleted(second.MonitorURL, 1)
	pid = h.pid("ticker")

	// A runtime that dies is reported and started again.
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Kill(); err != nil {
		t.Fatal(err)
	}
	exited := h.await("ticker", "the exit", phase(orchestrator.PhaseExited))[0]
	if exited.Reason == "" {
		t.Error("an exit without a reason")
	}
	third := h.await("ticker", "the restart", func(in []orchestrator.Instance) bool {
		return len(in) == 1 && in[0].Phase == orchestrator.PhaseRunning && in[0].Restarts == 1
	})[0]
	h.awaitReady(third.MonitorURL)
	pid = h.pid("ticker")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := h.o.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	if testutil.Alive(pid) {
		t.Errorf("dif process %d outlived the orchestrator", pid)
	}
}
