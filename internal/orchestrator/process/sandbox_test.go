package process

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

// fixtureGrants are the grants of reach.dil, from the recording of DIF's
// validation of it: one per kind and target, as the fleet makes them.
func fixtureGrants(t *testing.T) []orchestrator.Grant {
	t.Helper()
	raw, err := runtimetest.Structured(filepath.Join("..", "..", "..", "api", "fixtures"), "validate-capabilities.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Capabilities []struct{ Flow, Step, Kind, Target string } `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	var grants []orchestrator.Grant
	for _, c := range v.Capabilities {
		grants = append(grants, orchestrator.Grant{Kind: c.Kind, Target: c.Target})
	}
	return orchestrator.SortGrants(grants)
}

// wantPermissions are the permissions of reach.dil's grants.
var wantPermissions = map[string][]string{
	"env":         {"DIF_TRUSTSTORE_PASSWORD"},
	"fs.read":     {"security/outbound-truststore.p12"},
	"fs.write":    {"out/rates"},
	"net.connect": {"api.example.com:443"},
}

func TestRenderConfig(t *testing.T) {
	raw, err := renderConfig("/data/v3/integration.dil", fixtureGrants(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got serviceConfig
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Permissions, wantPermissions) || !reflect.DeepEqual(got.Files, []string{"/data/v3/integration.dil"}) {
		t.Errorf("service.json = %s", raw)
	}

	// Nothing granted is a sandbox that grants nothing, never no policy.
	raw, err = renderConfig("/d/integration.dil", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"permissions": {}`) {
		t.Errorf("service.json without grants = %s, want empty permissions", raw)
	}
}

// TestSandboxedRuntime runs the fake runtime and reads the permissions it was
// started with: those of the spec, through service.json and --sandbox.
func TestSandboxedRuntime(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	h := newHarness(t, cfg)
	spec := orchestrator.Spec{IntegrationID: "reach", Version: 2, Source: runtimetest.Script{}.Source(), Replicas: 1, Grants: fixtureGrants(t)}
	if err := h.o.Apply(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	h.await("reach", "a running instance", phase(orchestrator.PhaseRunning))
	path := filepath.Join(cfg.Dir, "i-reach", "work", runtimetest.PermissionsFile)
	var got map[string][]string
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil && json.Unmarshal(raw, &got) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the runtime wrote no permissions: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !reflect.DeepEqual(got, wantPermissions) {
		t.Errorf("permissions = %v, want %v", got, wantPermissions)
	}
	if _, err := os.Stat(filepath.Join(cfg.Dir, "i-reach", "v2", "service.json")); err != nil {
		t.Errorf("service.json of the version: %v", err)
	}
}

// TestRealSandbox runs a flow that writes files on a real dif: granted its
// capability it runs and writes; granted nothing, dif refuses to start it.
func TestRealSandbox(t *testing.T) {
	bin := os.Getenv("AIF_DIF_BIN")
	if bin == "" {
		t.Skip("AIF_DIF_BIN is not set")
	}
	source, err := os.ReadFile(filepath.Join("testdata", "writer.dil"))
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

	granted := orchestrator.Spec{IntegrationID: "writer", Version: 1, Source: string(source), Replicas: 1,
		Grants: []orchestrator.Grant{{Kind: orchestrator.KindFSWrite, Target: "out"}}}
	if err := h.o.Apply(context.Background(), granted); err != nil {
		t.Fatal(err)
	}
	in := h.await("writer", "a running instance", phase(orchestrator.PhaseRunning))[0]
	h.awaitReady(in.MonitorURL)
	out := filepath.Join(cfg.Dir, "i-writer", "work", "out")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if entries, err := os.ReadDir(out); err == nil && len(entries) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the granted flow wrote no file")
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The same document, granted nothing: dif refuses what it may not do.
	denied := granted
	denied.IntegrationID, denied.Grants = "denied", nil
	if err := h.o.Apply(context.Background(), denied); err != nil {
		t.Fatal(err)
	}
	exited := h.await("denied", "the refusal", phase(orchestrator.PhaseExited))[0]
	if !strings.Contains(exited.Reason, "not permit") && !strings.Contains(exited.Reason, "not granted") {
		t.Errorf("reason = %q, want DIF's refusal of fs.write out", exited.Reason)
	}
	if _, err := os.Stat(filepath.Join(cfg.Dir, "i-denied", "work", "out")); err == nil {
		t.Error("the flow that was granted nothing wrote files")
	}
}
