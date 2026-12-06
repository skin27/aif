package process

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

var update = flag.Bool("update", false, "write the golden files")

// goldenFile compares got with testdata/name, or writes it there with
// -update.
func goldenFile(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run the test with -update to write it)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), got) {
		t.Errorf("%s differs:\n got %s\nwant %s", name, got, want)
	}
}

// TestRenderChannels: the service.json of each trace profile, against its
// golden file: the instance's own directory, and the history as the profile
// says (none for off).
func TestRenderChannels(t *testing.T) {
	for _, profile := range []string{orchestrator.TraceAll, orchestrator.TraceMarked, orchestrator.TraceOff} {
		t.Run(profile, func(t *testing.T) {
			channels := orchestrator.Channels("/data/runtimes/i-orders/channels", profile)
			raw, err := renderConfig("/data/runtimes/i-orders/v3/integration.dil", fixtureGrants(t), &channels)
			if err != nil {
				t.Fatal(err)
			}
			goldenFile(t, "service-"+profile+".json", raw)
		})
	}
	// An integration made before there were profiles records all.
	if got, want := orchestrator.Channels("/d", ""), orchestrator.Channels("/d", orchestrator.TraceAll); got.History == nil || *got.History != *want.History {
		t.Errorf("no profile = %+v, want all", got.History)
	}
}

// readJSON waits for a file the fake runtime writes and decodes it.
func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil && json.Unmarshal(raw, v) == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestTokensAndChannelsReachTheRuntime: the runtime gets the integration's
// tokens in its environment, the same that RuntimeTokens gives the Factory,
// 32 bytes or more each; and its channels directory in its service.json.
// Another integration has tokens of its own.
func TestTokensAndChannelsReachTheRuntime(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	// A token of DIF's in the Factory's own environment does not reach the
	// runtime.
	t.Setenv(orchestrator.InspectTokenEnv+"_FILE", "/somewhere/else")
	h := newHarness(t, cfg)
	h.apply("orders", 1, runtimetest.Script{}.Source())
	h.await("orders", "a running instance", phase(orchestrator.PhaseRunning))

	work := filepath.Join(cfg.Dir, "i-orders", "work")
	var got map[string]string
	readJSON(t, filepath.Join(work, runtimetest.TokensFile), &got)
	want, err := h.o.RuntimeTokens(context.Background(), "orders")
	if err != nil {
		t.Fatal(err)
	}
	if got["inspect"] != want.Inspect || got["replay"] != want.Replay || !want.Valid() || want.Inspect == want.Replay {
		t.Errorf("the runtime holds %d and %d bytes of tokens, not those of RuntimeTokens", len(got["inspect"]), len(got["replay"]))
	}
	other, _ := h.o.RuntimeTokens(context.Background(), "billing")
	if other.Inspect == want.Inspect || other.Replay == want.Replay {
		t.Error("two integrations share a token")
	}
	if s := want.String(); strings.Contains(s, want.Inspect) {
		t.Error("String shows the token")
	}

	var channels orchestrator.ChannelsConfig
	readJSON(t, filepath.Join(work, runtimetest.ChannelsFile), &channels)
	dir, _ := filepath.Abs(filepath.Join(cfg.Dir, "i-orders", "channels"))
	if channels.Directory != dir || channels.History == nil || channels.History.Record != "all" ||
		channels.History.MaxBytes != orchestrator.HistoryMaxBytes || channels.History.Retention != 86400000 ||
		channels.History.MaxValueBytes != 262144 {
		t.Errorf("channels = %+v", channels)
	}
	// The log of the runtime never holds a token.
	if log, _ := os.ReadFile(filepath.Join(cfg.Dir, "i-orders", "runtime.log")); strings.Contains(string(log), want.Inspect) {
		t.Error("the runtime's log holds its token")
	}
}

// TestProfileChangeRestarts: a change of the trace profile restarts the
// runtime, as a change of grants does, with the new history; applying the
// same profile again restarts nothing. Stopping the integration removes the
// instance's channels, its history with them.
func TestProfileChangeRestarts(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	h := newHarness(t, cfg)
	spec := orchestrator.Spec{IntegrationID: "orders", Version: 1, Source: runtimetest.Script{}.Source(), Replicas: 1}
	if err := h.o.Apply(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	first := h.await("orders", "a running instance", phase(orchestrator.PhaseRunning))[0]
	h.awaitReady(first.MonitorURL)
	pid := h.pid("orders")
	history := filepath.Join(cfg.Dir, "i-orders", "channels", "history")
	if err := os.MkdirAll(history, 0o750); err != nil {
		t.Fatal(err)
	}

	// The same spec again: nothing restarts.
	if err := h.o.Apply(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if h.pid("orders") != pid {
		t.Fatal("the same profile restarted the runtime")
	}

	spec.Tracing = orchestrator.TraceOff
	if err := h.o.Apply(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	h.await("orders", "a new run", func(in []orchestrator.Instance) bool {
		return len(in) == 1 && in[0].Phase == orchestrator.PhaseRunning && !in[0].StartedAt.Equal(first.StartedAt)
	})
	if h.pid("orders") == pid {
		t.Fatal("the change of profile did not restart the runtime")
	}
	awaitDead(t, pid)
	var channels orchestrator.ChannelsConfig
	work := filepath.Join(cfg.Dir, "i-orders", "work")
	deadline := time.Now().Add(10 * time.Second)
	for {
		channels = orchestrator.ChannelsConfig{}
		readJSON(t, filepath.Join(work, runtimetest.ChannelsFile), &channels)
		if channels.History == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if channels.History != nil || channels.Directory == "" {
		t.Errorf("channels with profile off = %+v, want a directory and no history", channels)
	}
	if fileExists(history) {
		t.Error("the history of before stayed with profile off")
	}

	h.apply("orders", 0, spec.Source)
	h.await("orders", "no instance", none)
	if fileExists(filepath.Join(cfg.Dir, "i-orders", "channels")) {
		t.Error("the channels of a stopped instance stayed")
	}
}
