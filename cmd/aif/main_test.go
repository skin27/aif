package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

// TestMain turns this test binary into the fake runtime when serve starts
// it as its "dif".
func TestMain(m *testing.M) {
	if os.Getenv(runtimetest.Env) != "" {
		os.Exit(runtimetest.Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func TestParseServe(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		env     map[string]string
		check   func(t *testing.T, o options)
		wantErr string
	}{
		{name: "defaults", check: func(t *testing.T, o options) {
			if o.addr != "127.0.0.1:8080" || o.dataDir != "./data" || o.pollInterval != 2*time.Second || o.difBin != "" || o.webDir != "" || o.allowRemote {
				t.Errorf("options: %+v", o)
			}
		}},
		{name: "environment", env: map[string]string{
			"AIF_ADDR": "127.0.0.1:9000", "AIF_DATA_DIR": "/d", "AIF_DIF_BIN": "/bin/dif", "AIF_WEB_DIR": "/w",
		}, check: func(t *testing.T, o options) {
			if o.addr != "127.0.0.1:9000" || o.dataDir != "/d" || o.difBin != "/bin/dif" || o.webDir != "/w" {
				t.Errorf("options: %+v", o)
			}
		}},
		{name: "flags win over the environment",
			args: []string{"--addr", "localhost:1", "--data", "x", "--dif-bin", "y", "--web-dir", "z", "--poll-interval", "500ms"},
			env:  map[string]string{"AIF_ADDR": "127.0.0.1:9000", "AIF_DATA_DIR": "/d", "AIF_DIF_BIN": "/bin/dif", "AIF_WEB_DIR": "/w"},
			check: func(t *testing.T, o options) {
				if o.addr != "localhost:1" || o.dataDir != "x" || o.difBin != "y" || o.webDir != "z" || o.pollInterval != 500*time.Millisecond {
					t.Errorf("options: %+v", o)
				}
			}},
		{name: "seeds", args: []string{"--seed", "orders=a.dil", "--seed", "billing=b=c.json"}, check: func(t *testing.T, o options) {
			if len(o.seeds) != 2 || o.seeds[0] != (seed{"orders", "a.dil"}) || o.seeds[1] != (seed{"billing", "b=c.json"}) {
				t.Errorf("seeds: %+v", o.seeds)
			}
		}},
		// Slice 6: remote access needs an issuer.
		{name: "a remote address with --allow-remote", args: []string{"--addr", "0.0.0.0:8080", "--allow-remote",
			"--oidc-issuer", "https://id.example", "--oidc-client-id", "aif", "--public-url", "https://aif.example"}, check: func(t *testing.T, o options) {
			if !o.allowRemote {
				t.Error("allowRemote not set")
			}
		}},
		{name: "--allow-remote without an issuer", args: []string{"--addr", "0.0.0.0:8080", "--allow-remote"}, wantErr: "--allow-remote needs --oidc-issuer"},
		{name: "oidc from flags and the environment",
			args: []string{"--oidc-issuer", "https://id.example/realms/x", "--oidc-client-id", "aif", "--public-url", "https://aif.example/",
				"--oidc-role", "viewer=staff", "--oidc-role", "approver=leads", "--oidc-role", "viewer=guests", "--oidc-roles-claim", "roles"},
			env: map[string]string{"AIF_OIDC_CLIENT_SECRET": "s3cret"},
			check: func(t *testing.T, o options) {
				if o.oidcIssuer != "https://id.example/realms/x" || o.oidcClientID != "aif" || o.publicURL != "https://aif.example" ||
					o.oidcClientSecret != "s3cret" || o.oidcRolesClaim != "roles" || len(o.oidcRoles["viewer"]) != 2 || o.oidcRoles["approver"][0] != "leads" {
					t.Errorf("options: %+v", o)
				}
			}},
		{name: "oidc's defaults", env: map[string]string{"AIF_OIDC_ISSUER": "http://127.0.0.1:9", "AIF_OIDC_CLIENT_ID": "c", "AIF_PUBLIC_URL": "http://127.0.0.1:8080"},
			check: func(t *testing.T, o options) {
				if o.oidcRolesClaim != "groups" || o.oidcClientSecret != "" || len(o.oidcRoles) != 0 {
					t.Errorf("options: %+v", o)
				}
			}},
		{name: "an issuer without a client", args: []string{"--oidc-issuer", "https://id.example", "--public-url", "https://aif.example"}, wantErr: "--oidc-client-id"},
		{name: "an issuer without a public URL", args: []string{"--oidc-issuer", "https://id.example", "--oidc-client-id", "c"}, wantErr: "--public-url"},
		{name: "a public URL with a path", args: []string{"--oidc-issuer", "https://id.example", "--oidc-client-id", "c", "--public-url", "https://aif.example/x"}, wantErr: "--public-url"},
		{name: "an issuer that is not a URL", args: []string{"--oidc-issuer", "id.example", "--oidc-client-id", "c", "--public-url", "https://aif.example"}, wantErr: "--oidc-issuer"},
		{name: "a role mapping without an issuer", args: []string{"--oidc-role", "viewer=staff"}, wantErr: "--oidc-role needs --oidc-issuer"},
		{name: "a role mapping of no role", args: []string{"--oidc-role", "owner=staff"}, wantErr: "bad arguments"},
		// Slice 5: access to payloads, from a group of the roles claim.
		{name: "a payload group from the flag", args: []string{"--oidc-issuer", "https://id.example", "--oidc-client-id", "c",
			"--public-url", "https://aif.example", "--oidc-payload-group", "payload-readers"},
			check: func(t *testing.T, o options) {
				if o.oidcPayloadGroup != "payload-readers" {
					t.Errorf("payload group = %q", o.oidcPayloadGroup)
				}
			}},
		{name: "a payload group from the environment", env: map[string]string{"AIF_OIDC_ISSUER": "https://id.example", "AIF_OIDC_CLIENT_ID": "c",
			"AIF_PUBLIC_URL": "https://aif.example", "AIF_OIDC_PAYLOAD_GROUP": "readers"},
			check: func(t *testing.T, o options) {
				if o.oidcPayloadGroup != "readers" {
					t.Errorf("payload group = %q", o.oidcPayloadGroup)
				}
			}},
		{name: "a payload group without an issuer", args: []string{"--oidc-payload-group", "readers"}, wantErr: "--oidc-payload-group needs --oidc-issuer"},
		{name: "IPv6 loopback", args: []string{"--addr", "[::1]:8080"}},
		{name: "a remote address", args: []string{"--addr", "0.0.0.0:8080"}, wantErr: "not a loopback address"},
		{name: "every interface", args: []string{"--addr", ":8080"}, wantErr: "not a loopback address"},
		{name: "a remote address from the environment", env: map[string]string{"AIF_ADDR": "192.168.1.5:80"}, wantErr: "not a loopback address"},
		{name: "an address without a port", args: []string{"--addr", "127.0.0.1"}, wantErr: "--addr"},
		{name: "a seed without a path", args: []string{"--seed", "orders"}, wantErr: "bad arguments"},
		{name: "a seed with a bad id", args: []string{"--seed", "Orders=x"}, wantErr: "bad arguments"},
		{name: "a seed twice", args: []string{"--seed", "a=x", "--seed", "a=y"}, wantErr: "bad arguments"},
		{name: "an unknown flag", args: []string{"--nope"}, wantErr: "bad arguments"},
		{name: "an argument", args: []string{"extra"}, wantErr: "unexpected argument"},
		{name: "a poll interval too short", args: []string{"--poll-interval", "10ms"}, wantErr: "--poll-interval"},
		{name: "an empty data directory", args: []string{"--data", ""}, wantErr: "--data"},
		{name: "the assistant's defaults", check: func(t *testing.T, o options) {
			if o.agentModel != "claude-opus-5-5" || o.agentEffort != "medium" || o.agentBudget != 2_000_000 || o.agentScript != "" {
				t.Errorf("options: %+v", o)
			}
		}},
		{name: "the assistant from the environment",
			env: map[string]string{"AIF_AGENT_MODEL": "claude-sonnet-5-5", "AIF_AGENT_EFFORT": "high", "AIF_AGENT_SESSION_BUDGET": "50000"},
			check: func(t *testing.T, o options) {
				if o.agentModel != "claude-sonnet-5-5" || o.agentEffort != "high" || o.agentBudget != 50000 {
					t.Errorf("options: %+v", o)
				}
			}},
		{name: "the assistant's flags", args: []string{"--agent-model", "m", "--agent-effort", "low", "--agent-session-budget", "9000"},
			env: map[string]string{"AIF_AGENT_EFFORT": "high"},
			check: func(t *testing.T, o options) {
				if o.agentModel != "m" || o.agentEffort != "low" || o.agentBudget != 9000 {
					t.Errorf("options: %+v", o)
				}
			}},
		{name: "an unknown effort", args: []string{"--agent-effort", "extreme"}, wantErr: "--agent-effort"},
		{name: "a tiny budget", args: []string{"--agent-session-budget", "10"}, wantErr: "--agent-session-budget"},
		{name: "a budget that is not a number", env: map[string]string{"AIF_AGENT_SESSION_BUDGET": "lots"}, wantErr: "AIF_AGENT_SESSION_BUDGET"},
		{name: "the orchestrator's defaults", check: func(t *testing.T, o options) {
			if o.orchestrator != "process" || o.namespace != "aif" || o.kubeconfig != "" || o.runtimeImage != "dif:dev" ||
				o.monitorAccess != "direct" || o.rolloutDeadline != 2*time.Minute || o.workbenchURL != "" || !o.needsDif() {
				t.Errorf("options: %+v", o)
			}
		}},
		{name: "kubernetes from the environment", env: map[string]string{
			"AIF_ORCHESTRATOR": "kubernetes", "AIF_NAMESPACE": "factory", "KUBECONFIG": "/home/me/.kube/config",
			"AIF_RUNTIME_IMAGE": "dif:1.2", "AIF_ROLLOUT_DEADLINE": "90s",
			"AIF_WORKBENCH_URL": "http://127.0.0.1:8090/mcp", "AIF_WORKBENCH_TOKEN": "secret",
		}, check: func(t *testing.T, o options) {
			if o.orchestrator != "kubernetes" || o.namespace != "factory" || o.kubeconfig != "/home/me/.kube/config" || o.runtimeImage != "dif:1.2" ||
				o.monitorAccess != "proxy" || o.rolloutDeadline != 90*time.Second || o.workbenchURL != "http://127.0.0.1:8090/mcp" ||
				o.workbenchToken != "secret" || o.needsDif() {
				t.Errorf("options: %+v", o)
			}
		}},
		{name: "kubernetes flags", args: []string{"--orchestrator", "kubernetes", "--namespace", "n1", "--kubeconfig", "k", "--monitor-access", "direct",
			"--runtime-image", "r", "--rollout-deadline", "30s"}, env: map[string]string{"AIF_NAMESPACE": "other"},
			check: func(t *testing.T, o options) {
				if o.namespace != "n1" || o.kubeconfig != "k" || o.monitorAccess != "direct" || o.runtimeImage != "r" || o.rolloutDeadline != 30*time.Second || !o.needsDif() {
					t.Errorf("options: %+v", o)
				}
			}},
		{name: "an unknown orchestrator", args: []string{"--orchestrator", "nomad"}, wantErr: "--orchestrator"},
		{name: "a bad namespace", args: []string{"--namespace", "Not_A_Name"}, wantErr: "--namespace"},
		{name: "an unknown monitor access", args: []string{"--monitor-access", "tunnel"}, wantErr: "--monitor-access"},
		{name: "a rollout deadline too short", args: []string{"--rollout-deadline", "1s"}, wantErr: "--rollout-deadline"},
		{name: "a rollout deadline that is not a duration", env: map[string]string{"AIF_ROLLOUT_DEADLINE": "soon"}, wantErr: "AIF_ROLLOUT_DEADLINE"},
		{name: "a workbench URL without a token", args: []string{"--workbench-url", "http://127.0.0.1:8090/mcp"}, wantErr: "AIF_WORKBENCH_TOKEN"},
		{name: "a workbench URL that is not one", args: []string{"--workbench-url", "127.0.0.1:8090"}, env: map[string]string{"AIF_WORKBENCH_TOKEN": "t"}, wantErr: "--workbench-url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, err := parseServe(tt.args, env(tt.env), io.Discard)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.check != nil {
				tt.check(t, o)
			}
		})
	}
	if _, err := parseServe([]string{"--help"}, env(nil), io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("--help: %v", err)
	}
}

// In a pod, the namespace is the pod's own; the workbench's token may come
// from a file.
func TestParseServeInAPod(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "namespace"), []byte("integrations\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("from-a-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := serviceAccountDir
	serviceAccountDir = dir
	t.Cleanup(func() { serviceAccountDir = saved })
	o, err := parseServe([]string{"--orchestrator", "kubernetes"}, env(map[string]string{
		"AIF_WORKBENCH_URL": "http://127.0.0.1:8090/mcp", "AIF_WORKBENCH_TOKEN_FILE": token,
	}), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.namespace != "integrations" || o.monitorAccess != "direct" || o.workbenchToken != "from-a-file" || o.needsDif() {
		t.Errorf("options in a pod: %+v", o)
	}
	if _, err := parseServe(nil, env(map[string]string{"AIF_WORKBENCH_URL": "http://x/mcp", "AIF_WORKBENCH_TOKEN_FILE": filepath.Join(dir, "nope")}), io.Discard); err == nil ||
		!strings.Contains(err.Error(), "AIF_WORKBENCH_TOKEN_FILE") {
		t.Errorf("a token file that is missing: %v", err)
	}
}

// With Kubernetes, a cluster that cannot be reached stops the start, and
// says so.
func TestServeWithAnUnreachableCluster(t *testing.T) {
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	config := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster:\n    server: https://127.0.0.1:1\n" +
		"contexts:\n- name: c\n  context:\n    cluster: c\n    user: u\ncurrent-context: c\nusers:\n- name: u\n  user:\n    token: t\n"
	if err := os.WriteFile(kubeconfig, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"serve", "--data", dir, "--orchestrator", "kubernetes", "--kubeconfig", kubeconfig,
		"--workbench-url", "http://127.0.0.1:1/mcp"}, env(map[string]string{"AIF_WORKBENCH_TOKEN": "t"}), io.Discard, &stderr)
	if code != exitFailure || !strings.Contains(stderr.String(), "kubernetes at https://127.0.0.1:1") || !strings.Contains(stderr.String(), "reachable") {
		t.Errorf("exit code %d, stderr:\n%s", code, stderr.String())
	}
	// Without a kubeconfig, outside a pod.
	stderr.Reset()
	code = run(context.Background(), []string{"serve", "--data", dir, "--orchestrator", "kubernetes",
		"--workbench-url", "http://127.0.0.1:1/mcp"}, env(map[string]string{"AIF_WORKBENCH_TOKEN": "t"}), io.Discard, &stderr)
	if code != exitFailure || !strings.Contains(stderr.String(), "not in a pod") {
		t.Errorf("exit code %d, stderr:\n%s", code, stderr.String())
	}
}

// TestNoScriptInANormalBuild checks that only a test build takes a script
// for the assistant.
func TestNoScriptInANormalBuild(t *testing.T) {
	if testModel != nil {
		t.Skip("a build with the tag aifscripted")
	}
	if _, err := parseServe([]string{"--agent-script", "x.json"}, env(nil), io.Discard); err == nil {
		t.Error("a normal build took --agent-script")
	}
	if m, c, err := newModel(options{agentModel: "claude-opus-5-5", agentEffort: "medium", agentScript: "x.json"}); err != nil || m == nil || c == nil {
		t.Errorf("a script set in a normal build: %T %T %v", m, c, err)
	}
}

func TestExitCodes(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		args []string
		env  map[string]string
		want int
	}{
		{"no command", nil, nil, exitUsage},
		{"an unknown command", []string{"frobnicate"}, nil, exitUsage},
		{"version", []string{"version"}, nil, exitOK},
		{"help", []string{"help"}, nil, exitOK},
		{"serve --help", []string{"serve", "--help"}, nil, exitOK},
		{"a bad flag", []string{"serve", "--nope"}, nil, exitUsage},
		{"a remote address", []string{"serve", "--addr", "0.0.0.0:1"}, nil, exitUsage},
		{"no dif binary", []string{"serve", "--data", dir}, nil, exitFailure},
		{"a dif binary that is missing", []string{"serve", "--data", dir, "--dif-bin", filepath.Join(dir, "nope")}, nil, exitFailure},
		{"a dif binary that is a directory", []string{"serve", "--data", dir}, map[string]string{"AIF_DIF_BIN": dir}, exitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(context.Background(), tt.args, env(tt.env), &stdout, &stderr); got != tt.want {
				t.Errorf("exit code %d, want %d; stderr:\n%s", got, tt.want, stderr.String())
			}
		})
	}
	var stdout bytes.Buffer
	run(context.Background(), []string{"version"}, env(nil), &stdout, io.Discard)
	if !strings.HasPrefix(stdout.String(), "aif "+version) {
		t.Errorf("version printed %q", stdout.String())
	}
	var stderr bytes.Buffer
	run(context.Background(), []string{"serve", "--data", dir}, env(nil), io.Discard, &stderr)
	if !strings.Contains(stderr.String(), "AIF_DIF_BIN") {
		t.Errorf("a missing dif binary is not explained: %q", stderr.String())
	}
}

// syncBuffer is a buffer that serve writes its log to while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var listening = regexp.MustCompile(`msg="factory listening" addr=(\S+)`)

// TestServeStopsInOrder runs serve with a seeded integration on the fake
// runtime, holds an event stream open, and stops it: serve returns nil, the
// stream ends, the runtime process is gone, no goroutine is left and the
// counts are kept for the next start.
func TestServeStopsInOrder(t *testing.T) {
	testutil.CheckGoroutines(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimetest.Env, "1")
	t.Setenv(runtimetest.FixturesEnv, fixturesDir(t))
	data := t.TempDir()
	seedFile := filepath.Join(t.TempDir(), "ticker.json")
	if err := os.WriteFile(seedFile, []byte(runtimetest.Script{}.Source()), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := options{
		addr:         "127.0.0.1:0",
		dataDir:      data,
		difBin:       self,
		pollInterval: 100 * time.Millisecond,
		seeds:        []seed{{id: "ticker", path: seedFile}},
	}
	client := &http.Client{Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()

	start := func() (base string, stop func() error) {
		t.Helper()
		var log syncBuffer
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- serve(ctx, opts, &log) }()
		deadline := time.Now().Add(15 * time.Second)
		for {
			if m := listening.FindStringSubmatch(log.String()); m != nil {
				base = "http://" + m[1]
				break
			}
			select {
			case err := <-done:
				cancel()
				t.Fatalf("serve returned at once: %v\n%s", err, log.String())
			default:
			}
			if time.Now().After(deadline) {
				cancel()
				t.Fatalf("serve did not listen:\n%s", log.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
		return base, func() error {
			cancel()
			select {
			case err := <-done:
				return err
			case <-time.After(30 * time.Second):
				t.Fatalf("serve did not return:\n%s", log.String())
				return nil
			}
		}
	}

	summary := func(base string) map[string]any {
		t.Helper()
		resp, err := client.Get(base + "/api/integrations/ticker")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var s map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	processed := func(s map[string]any) int64 {
		return int64(s["counters"].(map[string]any)["processed"].(float64))
	}

	base, stop := start()
	deadline := time.Now().Add(15 * time.Second)
	var seen int64
	for s := summary(base); s["state"] != "running" || processed(s) < 3; s = summary(base) {
		if time.Now().After(deadline) {
			t.Fatalf("the seeded integration did not run: %v", s)
		}
		time.Sleep(50 * time.Millisecond)
	}
	seen = processed(summary(base))
	raw, err := os.ReadFile(filepath.Join(data, "runtimes", "i-ticker", "work", runtimetest.PIDFile))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil || !testutil.Alive(pid) {
		t.Fatalf("runtime pid %q: %v", raw, err)
	}

	resp, err := client.Get(base + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	stream := bufio.NewReader(resp.Body)
	if line, err := stream.ReadString('\n'); err != nil || line != "event: fleet.snapshot\n" {
		t.Fatalf("first line of the stream: %q, %v", line, err)
	}

	raw, err = os.ReadFile(filepath.Join(data, "workbench", "work", runtimetest.PIDFile))
	if err != nil {
		t.Fatal(err)
	}
	workbenchPID, err := strconv.Atoi(string(raw))
	if err != nil || !testutil.Alive(workbenchPID) {
		t.Fatalf("workbench pid %q: %v", raw, err)
	}

	if err := stop(); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		t.Errorf("the stream did not end cleanly: %v", err)
	}
	if testutil.Alive(pid) {
		t.Errorf("runtime process %d outlived serve", pid)
	}
	if testutil.Alive(workbenchPID) {
		t.Errorf("workbench process %d outlived serve", workbenchPID)
	}

	// Started again on the same data, the integration is not seeded twice and
	// its counts go on.
	base, stop = start()
	s := summary(base)
	if got := processed(s); got < seen {
		t.Errorf("processed after a restart = %d, below the %d seen before", got, seen)
	}
	if err := stop(); err != nil {
		t.Fatalf("serve: %v", err)
	}
}
