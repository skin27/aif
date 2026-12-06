//go:build cluster

// Package cluster is the acceptance test of slice 4: its demo, played against
// a real Kubernetes cluster with the Factory in it (scripts/cluster-up).
//
//	AIF_CLUSTER_URL=http://127.0.0.1:18080 go test -tags cluster -count=1 -v -timeout 30m ./e2e/cluster/
//
// It needs:
//   - AIF_CLUSTER_URL: the Factory, port-forwarded. The forward must survive
//     the Factory's pod being replaced, as the one cluster-up starts does.
//     Without it the test is skipped.
//   - kubectl on the PATH, with a kubeconfig (KUBECONFIG, or the default
//     one) that has the context AIF_CLUSTER_CONTEXT (default kind-aif). The
//     context is never taken from the kubeconfig's current one: the test
//     deletes pods.
//   - AIF_NAMESPACE: the Factory's namespace (default aif).
//
// It creates the demo integrations when they are missing (as
// scripts/cluster-seed does), and leaves them running. It talks to the
// cluster through kubectl only, with no client library: go.mod is not this
// test's to change.
package cluster

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The demo integrations: what scripts/cluster-seed creates.
var seeds = []struct{ id, name, file string }{
	{"ticker", "Ticker", "deploy/seed/ticker.dil"},
	{"receiver", "Document receiver", "deploy/seed/receiver.dil"},
	{"orders", "Orders", "examples/orders.dil"},
}

// The receiver's AS2 listener, as deploy/seed/receiver.dil has it.
const (
	receiverPort = 9002
	receiverPath = "/receive"
	monitorPort  = 9090
)

type env struct {
	t       *testing.T
	base    string
	context string
	ns      string
	root    string
	client  *http.Client
}

func setup(t *testing.T) *env {
	base := strings.TrimRight(os.Getenv("AIF_CLUSTER_URL"), "/")
	if base == "" {
		t.Skip("AIF_CLUSTER_URL is not set: start the cluster with scripts/cluster-up and set it to the Factory's forward, such as http://127.0.0.1:18080")
	}
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Fatal("kubectl is not on the PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		t:       t,
		base:    base,
		context: envOr("AIF_CLUSTER_CONTEXT", "kind-aif"),
		ns:      envOr("AIF_NAMESPACE", "aif"),
		root:    root,
		client:  &http.Client{Timeout: 90 * time.Second},
	}
	t.Logf("Factory %s; kubectl context %s, namespace %s", e.base, e.context, e.ns)
	return e
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// ---- The API ----

type counters struct {
	Processed int64 `json:"processed"`
	Failed    int64 `json:"failed"`
	InFlight  int64 `json:"inFlight"`
}

type rollout struct {
	FromVersion int    `json:"fromVersion"`
	ToVersion   int    `json:"toVersion"`
	Phase       string `json:"phase"`
	Reason      string `json:"reason"`
	Updated     int    `json:"updated"` // instances that run toVersion now
	Ready       int    `json:"ready"`   // of those, the ready ones
}

type summary struct {
	ID            string `json:"id"`
	DesiredState  string `json:"desiredState"`
	State         string `json:"state"`
	Reason        string `json:"reason"`
	Version       int    `json:"version"`
	LatestVersion int    `json:"latestVersion"`
	Replicas      struct {
		Desired int `json:"desired"` // should run now; 0 when stopped
		Wanted  int `json:"wanted"`  // runs when it runs; what scale sets
		Ready   int `json:"ready"`
	} `json:"replicas"`
	Scaling struct {
		Class       string `json:"class"`
		Reason      string `json:"reason"`
		MinReplicas int    `json:"minReplicas"`
		MaxReplicas int    `json:"maxReplicas"`
	} `json:"scaling"`
	Rollout  *rollout `json:"rollout"`
	Counters counters `json:"counters"`
}

type instance struct {
	ID       string `json:"id"`
	Version  int    `json:"version"`
	Node     string `json:"node"`
	State    string `json:"state"`
	Restarts int    `json:"restarts"`
}

type detail struct {
	summary
	Instances []instance `json:"instances"`
}

type problem struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// try sends a request and returns the status and the body, or an error when
// the Factory cannot be reached.
func (e *env) try(method, path string, body any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.base+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

// do sends a request, checks the status and decodes the answer into out.
func (e *env) do(method, path string, body any, want int, out any) {
	e.t.Helper()
	status, raw, err := e.try(method, path, body)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	if status != want {
		e.t.Fatalf("%s %s: %d, want %d: %s", method, path, status, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
}

// healthy tells whether the Factory answers /api/health within 2 seconds.
func (e *env) healthy() bool {
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(e.base + "/api/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

func (e *env) get(id string) detail {
	e.t.Helper()
	var d detail
	e.do(http.MethodGet, "/api/integrations/"+id, nil, http.StatusOK, &d)
	return d
}

// list returns the fleet, or an error while the Factory is away.
func (e *env) list() ([]summary, error) {
	status, raw, err := e.try(http.MethodGet, "/api/integrations", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("list: %d %s", status, raw)
	}
	var l struct {
		Integrations []summary `json:"integrations"`
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, err
	}
	return l.Integrations, nil
}

// await polls until check says done, and fails the test with the last
// observation when it does not happen in time.
func (e *env) await(what string, timeout time.Duration, check func() (bool, string)) {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		done, seen := check()
		if done {
			return
		}
		if seen != last {
			e.t.Logf("waiting for %s: %s", what, seen)
			last = seen
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out after %v waiting for %s; last seen: %s", timeout, what, seen)
		}
		time.Sleep(time.Second)
	}
}

// awaitSummary waits until the summary of id satisfies ok and returns it.
// While the Factory is away it keeps trying.
func (e *env) awaitSummary(id, what string, timeout time.Duration, ok func(detail) bool) detail {
	e.t.Helper()
	var got detail
	e.await(id+": "+what, timeout, func() (bool, string) {
		status, raw, err := e.try(http.MethodGet, "/api/integrations/"+id, nil)
		if err != nil {
			return false, err.Error()
		}
		if status != http.StatusOK {
			return false, fmt.Sprintf("%d %s", status, raw)
		}
		var d detail
		if err := json.Unmarshal(raw, &d); err != nil {
			return false, err.Error()
		}
		got = d
		return ok(d), describe(d)
	})
	return got
}

func describe(d detail) string {
	s := fmt.Sprintf("state %s, version %d, replicas %d/%d (wanted %d), processed %d, class %s",
		d.State, d.Version, d.Replicas.Ready, d.Replicas.Desired, d.Replicas.Wanted, d.Counters.Processed, d.Scaling.Class)
	if d.Reason != "" {
		s += ", reason " + strconv.Quote(d.Reason)
	}
	if r := d.Rollout; r != nil {
		s += fmt.Sprintf(", rollout %d->%d %s (updated %d, ready %d) %q", r.FromVersion, r.ToVersion, r.Phase, r.Updated, r.Ready, r.Reason)
	}
	return s
}

// ensure creates an integration from its seed file when it does not exist,
// and plays it when it is stopped.
func (e *env) ensure(id, name, file string) {
	e.t.Helper()
	status, raw, err := e.try(http.MethodGet, "/api/integrations/"+id, nil)
	if err != nil {
		e.t.Fatalf("the Factory does not answer at %s: %v", e.base, err)
	}
	var s summary
	switch status {
	case http.StatusNotFound:
		source, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(file)))
		if err != nil {
			e.t.Fatal(err)
		}
		e.do(http.MethodPost, "/api/integrations", map[string]string{"id": id, "name": name, "source": string(source)}, http.StatusCreated, &s)
		e.t.Logf("created %s from %s", id, file)
	case http.StatusOK:
		if err := json.Unmarshal(raw, &s); err != nil {
			e.t.Fatal(err)
		}
	default:
		e.t.Fatalf("GET %s: %d %s", id, status, raw)
	}
	if s.DesiredState != "running" {
		e.do(http.MethodPost, "/api/integrations/"+id+"/play", nil, http.StatusAccepted, nil)
		e.t.Logf("played %s", id)
	}
}

// ---- The event stream ----

// stream follows /api/events across reconnects (the Factory's pod is
// replaced during the test) and records every count that went down.
type stream struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	latest    map[string]summary
	snapshots int
	backward  []string
}

func (e *env) events() *stream {
	ctx, cancel := context.WithCancel(context.Background())
	s := &stream{cancel: cancel, done: make(chan struct{}), latest: map[string]summary{}}
	go func() {
		defer close(s.done)
		for ctx.Err() == nil {
			s.follow(ctx, e.base)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}()
	e.t.Cleanup(s.close)
	return s
}

func (s *stream) close() {
	s.cancel()
	<-s.done
}

// follow reads one connection of the stream until it ends.
func (s *stream) follow(ctx context.Context, base string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/events", nil)
	if err != nil {
		return
	}
	resp, err := http.DefaultClient.Do(req) // no timeout: one long answer
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	event := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			s.take(event, []byte(strings.TrimPrefix(line, "data: ")))
		}
	}
}

func (s *stream) take(event string, data []byte) {
	var msg struct {
		Integrations []summary `json:"integrations"`
		Changed      []summary `json:"changed"`
	}
	if event != "fleet.snapshot" && event != "fleet.delta" {
		return
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := msg.Changed
	if event == "fleet.snapshot" {
		s.snapshots++
		list = msg.Integrations
	}
	for _, sum := range list {
		if old, ok := s.latest[sum.ID]; ok {
			if sum.Counters.Processed < old.Counters.Processed {
				s.backward = append(s.backward, fmt.Sprintf("%s: processed %d after %d (%s)", sum.ID, sum.Counters.Processed, old.Counters.Processed, event))
			}
			if sum.Counters.Failed < old.Counters.Failed {
				s.backward = append(s.backward, fmt.Sprintf("%s: failed %d after %d (%s)", sum.ID, sum.Counters.Failed, old.Counters.Failed, event))
			}
		}
		s.latest[sum.ID] = sum
	}
}

// check fails the test for every count that went down on the stream.
func (s *stream) check(t *testing.T, minSnapshots int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshots < minSnapshots {
		t.Errorf("the stream began %d times with a snapshot, want at least %d (it reconnects after the Factory returns)", s.snapshots, minSnapshots)
	}
	for _, b := range s.backward {
		t.Errorf("a count went down on the event stream: %s", b)
	}
}

// ---- kubectl ----

func (e *env) kubectl(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	full := append([]string{"--context", e.context, "-n", e.ns}, args...)
	cmd := exec.CommandContext(ctx, "kubectl", full...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("kubectl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (e *env) mustKubectl(args ...string) []byte {
	e.t.Helper()
	out, err := e.kubectl(args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

type objectMeta struct {
	Name              string            `json:"name"`
	UID               string            `json:"uid"`
	Labels            map[string]string `json:"labels"`
	DeletionTimestamp *string           `json:"deletionTimestamp"`
}

type pod struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		NodeName string `json:"nodeName"`
	} `json:"spec"`
	Status struct {
		Phase             string `json:"phase"`
		ContainerStatuses []struct {
			Ready        bool `json:"ready"`
			RestartCount int  `json:"restartCount"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

func (p pod) ready() bool {
	if p.Metadata.DeletionTimestamp != nil || p.Status.Phase != "Running" || len(p.Status.ContainerStatuses) == 0 {
		return false
	}
	for _, c := range p.Status.ContainerStatuses {
		if !c.Ready {
			return false
		}
	}
	return true
}

func (p pod) restarts() int {
	n := 0
	for _, c := range p.Status.ContainerStatuses {
		n += c.RestartCount
	}
	return n
}

// pods lists the pods that match a label selector, terminating ones included.
func (e *env) pods(selector string) ([]pod, error) {
	out, err := e.kubectl("get", "pods", "-l", selector, "-o", "json")
	if err != nil {
		return nil, err
	}
	var l struct {
		Items []pod `json:"items"`
	}
	if err := json.Unmarshal(out, &l); err != nil {
		return nil, err
	}
	sort.Slice(l.Items, func(i, j int) bool { return l.Items[i].Metadata.Name < l.Items[j].Metadata.Name })
	return l.Items, nil
}

// readyPods returns the ready pods of an integration and a description of
// all of them.
func (e *env) readyPods(id string) ([]pod, string) {
	all, err := e.pods("aif.dev/integration=" + id)
	if err != nil {
		return nil, err.Error()
	}
	var ready []pod
	var seen []string
	for _, p := range all {
		state := p.Status.Phase
		if p.Metadata.DeletionTimestamp != nil {
			state = "Terminating"
		} else if p.ready() {
			state = "Ready"
			ready = append(ready, p)
		}
		seen = append(seen, fmt.Sprintf("%s v%s %s on %s", p.Metadata.Name, p.Metadata.Labels["aif.dev/version"], state, p.Spec.NodeName))
	}
	return ready, strings.Join(seen, "; ")
}

func names(pods []pod) []string {
	var out []string
	for _, p := range pods {
		out = append(out, p.Metadata.Name)
	}
	sort.Strings(out)
	return out
}

// ---- Runtime pods, reached through a port-forward ----

var forwarding = regexp.MustCompile(`Forwarding from 127\.0\.0\.1:(\d+) ->`)

// forward port-forwards a port of a pod to a free local port and returns its
// address. A port-forward goes through the kubelet, so the integrations'
// NetworkPolicies, which admit the Factory only, do not stop it.
func (e *env) forward(podName string, port int) string {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "kubectl", "--context", e.context, "-n", e.ns,
		"port-forward", "pod/"+podName, fmt.Sprintf(":%d", port), "--address", "127.0.0.1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		cancel()
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	found := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		sent := false
		for scanner.Scan() { // read to the end, so that kubectl never blocks on its output
			if m := forwarding.FindStringSubmatch(scanner.Text()); m != nil && !sent {
				found <- "127.0.0.1:" + m[1]
				sent = true
			}
		}
	}()
	select {
	case addr := <-found:
		return addr
	case <-time.After(30 * time.Second):
		e.t.Fatalf("port-forward to %s:%d did not start: %s", podName, port, stderr.String())
		return ""
	}
}

// completed is what the runtime at a monitor address counted for a flow
// since it started, from its own /status.
func completed(addr, flow string) (int64, error) {
	resp, err := http.Get("http://" + addr + "/status")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var status struct {
		Flows []struct {
			ID        string `json:"ID"`
			Completed int64  `json:"Completed"`
		} `json:"flows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return 0, err
	}
	for _, f := range status.Flows {
		if f.ID == flow {
			return f.Completed, nil
		}
	}
	return 0, fmt.Errorf("no flow %s in /status", flow)
}

// sendDocument posts one plain AS2 message to the receiver at addr, asking
// for a receipt (MDN), which the runtime writes once the flow has processed
// the message: its disposition says "processed", or "processed/Error: ...".
func sendDocument(addr string, n int) error {
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+receiverPath, strings.NewReader(fmt.Sprintf("document %d", n)))
	if err != nil {
		return err
	}
	req.Header.Set("AS2-From", "aif-acceptance")
	req.Header.Set("AS2-To", "aif-receiver")
	req.Header.Set("Message-ID", fmt.Sprintf("<%d.%d@aif-acceptance>", time.Now().UnixNano(), n))
	req.Header.Set("Disposition-Notification-To", "aif-acceptance")
	req.Header.Set("Content-Type", "text/plain")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	lower := bytes.ToLower(raw)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(lower, []byte("; processed")) || bytes.Contains(lower, []byte("processed/error")) {
		return fmt.Errorf("%d: %.400s", resp.StatusCode, raw)
	}
	return nil
}

// awaitCompleted waits until the runtime at a monitor address counted want
// for a flow; the receipt can reach the sender a moment before the count.
func awaitCompleted(addr, flow string, want int64) (int64, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := completed(addr, flow)
		if err == nil && got >= want || time.Now().After(deadline) {
			return got, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ---- The demo ----

// TestClusterDemo is the demo of slice 4 against a real cluster.
func TestClusterDemo(t *testing.T) {
	e := setup(t)
	e.do(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
	ev := e.events()

	// 0. The demo integrations exist and run; the receiver starts from one
	// replica.
	for _, s := range seeds {
		e.ensure(s.id, s.name, s.file)
	}
	for _, s := range seeds {
		e.awaitSummary(s.id, "running with every instance ready", 4*time.Minute, func(d detail) bool {
			return d.State == "running" && d.Replicas.Ready == d.Replicas.Desired
		})
	}
	if d := e.get("receiver"); d.Replicas.Wanted != 1 {
		e.do(http.MethodPost, "/api/integrations/receiver/scale", map[string]int{"replicas": 1}, http.StatusAccepted, nil)
		e.awaitSummary("receiver", "one replica", 3*time.Minute, func(d detail) bool {
			return d.State == "running" && d.Replicas.Wanted == 1 && d.Replicas.Desired == 1 && d.Replicas.Ready == 1
		})
	}
	// Whatever happens below, the receiver is left at one replica.
	t.Cleanup(func() {
		if status, raw, err := e.try(http.MethodPost, "/api/integrations/receiver/scale", map[string]int{"replicas": 1}); err != nil || status != http.StatusAccepted {
			t.Logf("cleanup: scaling the receiver back to 1: %d %s %v", status, raw, err)
		}
	})

	// 1. Three integrations are three Deployments, with what the contract
	// puts beside each.
	t.Log("1. three integrations, three Deployments")
	threeDeployments(e)

	// 2. Scale the scalable one to three pods.
	t.Log("2. the receiver scaled to three pods")
	e.do(http.MethodPost, "/api/integrations/receiver/scale", map[string]int{"replicas": 3}, http.StatusAccepted, nil)
	receivers := e.awaitThreeReceivers("", 4*time.Minute)
	nodes := map[string]bool{}
	for _, p := range receivers {
		nodes[p.Spec.NodeName] = true
	}
	t.Logf("receiver pods %v on %d node(s)", names(receivers), len(nodes))

	// 3. Its tile sums the pods: messages sent to each pod directly add up
	// to exactly the rise of the tile's count.
	t.Log("3. the tile sums the pods")
	before := e.get("receiver").Counters.Processed
	var sent int64
	for i, p := range receivers {
		n := i + 2 // a different number to each pod: 2, 3, 4
		listener := e.forward(p.Metadata.Name, receiverPort)
		monitor := e.forward(p.Metadata.Name, monitorPort)
		start, err := completed(monitor, "receiver")
		if err != nil {
			t.Fatalf("%s: %v", p.Metadata.Name, err)
		}
		for j := range n {
			if err := sendDocument(listener, j); err != nil {
				t.Fatalf("send to %s: %v", p.Metadata.Name, err)
			}
		}
		sent += int64(n)
		if got, err := awaitCompleted(monitor, "receiver", start+int64(n)); err != nil || got != start+int64(n) {
			t.Errorf("%s counted %d after %d messages from %d (%v)", p.Metadata.Name, got, n, start, err)
		}
	}
	want := before + sent
	got := e.awaitSummary("receiver", fmt.Sprintf("processed %d", want), time.Minute, func(d detail) bool {
		return d.Counters.Processed >= want
	})
	time.Sleep(5 * time.Second) // a few more polls: nothing is counted twice
	if got = e.get("receiver"); got.Counters.Processed != want {
		t.Errorf("the tile counts %d; the three pods processed %d more than the %d before", got.Counters.Processed, sent, before)
	}

	// 4. Delete one pod: a new one takes its place, and no count goes
	// backwards (the stream checks every summary; this checks the total).
	t.Log("4. a receiver pod deleted")
	victim := receivers[0].Metadata.Name
	e.mustKubectl("delete", "pod", victim, "--wait=false")
	e.awaitThreeReceivers(victim, 3*time.Minute)
	e.awaitSummary("receiver", "three ready instances without "+victim, 2*time.Minute, func(d detail) bool {
		if d.Replicas.Ready != 3 || len(d.Instances) != 3 {
			return false
		}
		for _, in := range d.Instances {
			if in.ID == victim {
				return false
			}
		}
		return true
	})
	if after := e.get("receiver"); after.Counters.Processed != want {
		t.Errorf("after the pod was replaced the tile counts %d, want %d", after.Counters.Processed, want)
	}

	// 5. A version that cannot start is reverted, with the reason.
	t.Log("5. a version that cannot start")
	brokenDeploy(e)

	// 6. The Factory's pod deleted: the runtimes count on without it, and
	// it returns with the same fleet and totals.
	t.Log("6. the Factory's pod deleted")
	factoryRestart(e)

	// 7. The timer integration refuses a second replica.
	t.Log("7. the singleton refuses a second replica")
	status, raw, err := e.try(http.MethodPost, "/api/integrations/ticker/scale", map[string]int{"replicas": 2})
	if err != nil {
		t.Fatal(err)
	}
	var p problem
	_ = json.Unmarshal(raw, &p)
	if status != http.StatusConflict || p.Code != "singleton" || p.Detail == "" {
		t.Errorf("scale of the ticker to 2: %d %s, want 409 with code singleton and a detail naming the source", status, raw)
	}
	if pods, _ := e.readyPods("ticker"); len(pods) != 1 {
		t.Errorf("ticker pods: %v, want one", names(pods))
	}

	ev.check(t, 2)
}

// threeDeployments checks that each demo integration is a Deployment with
// its Secret and NetworkPolicy, labelled as the contract says, and no
// Service.
func threeDeployments(e *env) {
	t := e.t
	t.Helper()
	out := e.mustKubectl("get", "deployments", "-l", "aif.dev/managed-by=aif", "-o", "json")
	var deps struct {
		Items []struct {
			Metadata objectMeta `json:"metadata"`
			Spec     struct {
				Strategy struct {
					Type string `json:"type"`
				} `json:"strategy"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out, &deps); err != nil {
		t.Fatal(err)
	}
	byName := map[string]objectMeta{}
	strategy := map[string]string{}
	for _, d := range deps.Items {
		byName[d.Metadata.Name] = d.Metadata
		strategy[d.Metadata.Name] = d.Spec.Strategy.Type
	}
	wantClass := map[string]string{"ticker": "singleton", "receiver": "scalable", "orders": "singleton"}
	wantStrategy := map[string]string{"singleton": "Recreate", "scalable": "RollingUpdate"}
	for _, s := range seeds {
		d := e.get(s.id)
		name := "aif-" + s.id
		meta, ok := byName[name]
		if !ok {
			t.Errorf("no Deployment %s among %d managed by aif", name, len(byName))
			continue
		}
		version := strconv.Itoa(d.Version)
		if meta.Labels["aif.dev/integration"] != s.id || meta.Labels["aif.dev/version"] != version {
			t.Errorf("Deployment %s labels %v, want integration %s, version %s", name, meta.Labels, s.id, version)
		}
		if d.Scaling.Class != wantClass[s.id] {
			t.Errorf("%s: class %q, want %s", s.id, d.Scaling.Class, wantClass[s.id])
		}
		if got := strategy[name]; got != wantStrategy[d.Scaling.Class] {
			t.Errorf("Deployment %s: strategy %s for a %s integration", name, got, d.Scaling.Class)
		}
		secret := fmt.Sprintf("aif-%s-v%d", s.id, d.Version)
		raw, err := e.kubectl("get", "secret", secret, "-o", "jsonpath={.immutable}")
		if err != nil {
			t.Errorf("Secret of %s v%d: %v", s.id, d.Version, err)
		} else if string(raw) != "true" {
			t.Errorf("Secret %s is not immutable", secret)
		}
		if _, err := e.kubectl("get", "networkpolicy", name); err != nil {
			t.Errorf("NetworkPolicy of %s: %v", s.id, err)
		}
	}
	if raw, err := e.kubectl("get", "services", "-l", "aif.dev/managed-by=aif", "-o", "name"); err != nil {
		t.Error(err)
	} else if s := strings.TrimSpace(string(raw)); s != "" {
		t.Errorf("Services for integrations, which this slice does not make: %s", s)
	}
}

// awaitThreeReceivers waits for three ready receiver pods (none of them
// named not), and for the tile to count three ready instances that are
// those pods.
func (e *env) awaitThreeReceivers(not string, timeout time.Duration) []pod {
	e.t.Helper()
	var ready []pod
	e.await("three ready receiver pods", timeout, func() (bool, string) {
		var seen string
		ready, seen = e.readyPods("receiver")
		if len(ready) != 3 || slices.Contains(names(ready), not) {
			return false, seen
		}
		all, err := e.pods("aif.dev/integration=receiver")
		if err != nil || len(all) != 3 {
			return false, seen // one is still terminating
		}
		return true, seen
	})
	want := names(ready)
	e.awaitSummary("receiver", fmt.Sprintf("instances %v", want), 2*time.Minute, func(d detail) bool {
		var ids []string
		for _, in := range d.Instances {
			ids = append(ids, in.ID)
		}
		sort.Strings(ids)
		return d.Replicas.Wanted == 3 && d.Replicas.Desired == 3 && d.Replicas.Ready == 3 && slices.Equal(ids, want)
	})
	return ready
}

// brokenDeploy deploys a version of the ticker that cannot start: it
// validates, but its https listener has no server identity, so the runtime
// exits at startup. The Factory deploys the version before it again.
func brokenDeploy(e *env) {
	t := e.t
	t.Helper()
	good := e.get("ticker").Version
	seed, err := os.ReadFile(filepath.Join(e.root, "deploy", "seed", "ticker.dil"))
	if err != nil {
		t.Fatal(err)
	}
	// A path of its own each run, so that the draft always differs from the
	// latest version.
	broken := fmt.Sprintf("%s\n# Validates, but cannot start: an https source needs a server identity,\n"+
		"# which a runtime pod does not have.\nflow broken(name: \"Cannot start\") {\n"+
		"  https://0.0.0.0:9443/broken-%d as listen\n"+
		"    -> log(showBody: false, showHeaders: false) as done\n}\n", seed, time.Now().Unix())
	var d struct {
		Validation struct {
			Valid bool `json:"valid"`
		} `json:"validation"`
	}
	// A draft left from before would keep its base version, which may no
	// longer be the latest, and save would refuse it. Without one, the new
	// draft is based on the latest version.
	e.do(http.MethodDelete, "/api/integrations/ticker/draft", nil, http.StatusNoContent, nil)
	e.do(http.MethodPut, "/api/integrations/ticker/draft", map[string]string{"source": broken}, http.StatusOK, &d)
	if !d.Validation.Valid {
		t.Fatalf("the broken version does not validate; it must, to be deployable")
	}
	var v struct {
		Number int `json:"number"`
	}
	e.do(http.MethodPost, "/api/integrations/ticker/draft/save", map[string]string{"message": "cannot start"}, http.StatusCreated, &v)
	t.Logf("ticker: deploying version %d, which cannot start, over version %d", v.Number, good)
	e.do(http.MethodPost, "/api/integrations/ticker/deploy", map[string]int{"version": v.Number}, http.StatusAccepted, nil)
	// Should the revert never come, the good version is deployed again, so
	// that the demo is not left on a version that cannot start.
	t.Cleanup(func() {
		status, raw, err := e.try(http.MethodGet, "/api/integrations/ticker", nil)
		var s summary
		if err != nil || status != http.StatusOK || json.Unmarshal(raw, &s) != nil || s.Version == good {
			return
		}
		if status, raw, err := e.try(http.MethodPost, "/api/integrations/ticker/deploy", map[string]int{"version": good}); err != nil || status != http.StatusAccepted {
			t.Logf("cleanup: deploying ticker version %d again: %d %s %v", good, status, raw, err)
		}
	})

	// The rollout deadline is 2 minutes by default; three restarts end it
	// sooner. No instance of the new version may be ready at any time.
	wait, err := time.ParseDuration(envOr("AIF_CLUSTER_ROLLOUT_WAIT", "5m"))
	if err != nil {
		t.Fatal(err)
	}
	everReady := 0
	reverted := e.awaitSummary("ticker", "the rollout reverted", wait, func(d detail) bool {
		if d.Rollout != nil && d.Rollout.ToVersion == v.Number {
			everReady = max(everReady, d.Rollout.Ready)
		}
		return d.Rollout != nil && d.Rollout.ToVersion == v.Number && (d.Rollout.Phase == "reverted" || d.Rollout.Phase == "failed")
	})
	if reverted.Rollout.Phase != "reverted" || reverted.Rollout.FromVersion != good || reverted.Rollout.Reason == "" {
		t.Fatalf("rollout %+v, want reverted from version %d with a reason", *reverted.Rollout, good)
	}
	if everReady > 0 {
		t.Errorf("the rollout counted %d ready instances of version %d, which cannot start", everReady, v.Number)
	}
	t.Logf("reverted: %s", reverted.Rollout.Reason)
	e.awaitSummary("ticker", fmt.Sprintf("running version %d again", good), 3*time.Minute, func(d detail) bool {
		return d.State == "running" && d.Version == good
	})
	e.await(fmt.Sprintf("one ready ticker pod of version %d", good), 2*time.Minute, func() (bool, string) {
		all, err := e.pods("aif.dev/integration=ticker")
		if err != nil {
			return false, err.Error()
		}
		_, seen := e.readyPods("ticker")
		return len(all) == 1 && all[0].ready() && all[0].Metadata.Labels["aif.dev/version"] == strconv.Itoa(good), seen
	})
	// The summary keeps the last rollout until the next deploy: reverted, with
	// no instance left on the version that could not start.
	e.awaitSummary("ticker", fmt.Sprintf("the reverted rollout with no instance of version %d", v.Number), time.Minute, func(d detail) bool {
		r := d.Rollout
		return r != nil && r.ToVersion == v.Number && r.Phase == "reverted" && r.Updated == 0 && r.Ready == 0
	})
}

// factoryRestart deletes the Factory's pod and checks that the runtime pods
// go on counting without it, and that it returns with the same fleet.
func factoryRestart(e *env) {
	t := e.t
	t.Helper()
	fleet, err := e.list()
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]summary{}
	for _, s := range fleet {
		before[s.ID] = s
	}
	runtimes, err := e.pods("aif.dev/managed-by=aif")
	if err != nil {
		t.Fatal(err)
	}
	type identity struct {
		uid      string
		restarts int
	}
	runBefore := map[string]identity{}
	for _, p := range runtimes {
		runBefore[p.Metadata.Name] = identity{p.Metadata.UID, p.restarts()}
	}
	factories, err := e.pods("app.kubernetes.io/name=aif-factory")
	if err != nil || len(factories) != 1 {
		t.Fatalf("the Factory's pods: %v %v", names(factories), err)
	}
	old := factories[0].Metadata.Name
	tickerPods, _ := e.readyPods("ticker")
	if len(tickerPods) != 1 {
		t.Fatalf("ticker pods: %v", names(tickerPods))
	}
	monitor := e.forward(tickerPods[0].Metadata.Name, monitorPort)

	e.mustKubectl("delete", "pod", old, "--wait=false")
	t.Logf("deleted the Factory's pod %s", old)

	// First the Factory is away: it no longer answers through the forward.
	e.await("the Factory to be away", 2*time.Minute, func() (bool, string) {
		return !e.healthy(), "it still answers"
	})
	t.Log("the Factory is away")
	// Without it, the ticker's pod counts on: two samples of its own count,
	// both taken while the Factory is away, the second higher. Once back, the
	// Factory stays back, so a sample followed by a failed health check was
	// taken while it was away.
	first := int64(-1)
	deadline := time.Now().Add(30 * time.Second)
	for {
		n, err := completed(monitor, "ticker")
		if err != nil {
			t.Fatal(err)
		}
		if e.healthy() {
			t.Fatalf("the Factory was back before the ticker's count was seen to rise without it (first sample %d, last %d)", first, n)
		}
		if first < 0 {
			first = n
		} else if n > first {
			t.Logf("the ticker counted %d, then %d, while the Factory was away", first, n)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the ticker's count stayed at %d for 30 s while the Factory was away", n)
		}
		time.Sleep(time.Second)
	}

	// The Factory returns: a new pod, ready, answering through the forward.
	e.await("a new Factory pod, ready", 5*time.Minute, func() (bool, string) {
		ps, err := e.pods("app.kubernetes.io/name=aif-factory")
		if err != nil {
			return false, err.Error()
		}
		for _, p := range ps {
			if p.Metadata.Name != old && p.ready() {
				return true, p.Metadata.Name
			}
		}
		return false, strings.Join(names(ps), ", ")
	})
	e.await("the Factory answering at "+e.base, 3*time.Minute, func() (bool, string) {
		status, _, err := e.try(http.MethodGet, "/api/health", nil)
		if err != nil {
			return false, err.Error()
		}
		return status == http.StatusOK, strconv.Itoa(status)
	})

	// The same fleet, with no total lower than before.
	fleet, err = e.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet) != len(before) {
		t.Errorf("the Factory returned with %d integrations, had %d", len(fleet), len(before))
	}
	for _, s := range fleet {
		b, ok := before[s.ID]
		switch {
		case !ok:
			t.Errorf("%s is new after the Factory returned", s.ID)
		case s.Version != b.Version || s.DesiredState != b.DesiredState || s.Replicas.Wanted != b.Replicas.Wanted:
			t.Errorf("%s returned as version %d %s wanting %d replicas, was version %d %s wanting %d",
				s.ID, s.Version, s.DesiredState, s.Replicas.Wanted, b.Version, b.DesiredState, b.Replicas.Wanted)
		case s.Counters.Processed < b.Counters.Processed || s.Counters.Failed < b.Counters.Failed:
			t.Errorf("%s returned with processed %d, failed %d; was %d, %d",
				s.ID, s.Counters.Processed, s.Counters.Failed, b.Counters.Processed, b.Counters.Failed)
		}
	}
	// And their counts keep rising.
	for _, id := range []string{"ticker", "orders"} {
		was := before[id].Counters.Processed
		e.awaitSummary(id, fmt.Sprintf("processed above %d", was), 2*time.Minute, func(d detail) bool {
			return d.State == "running" && d.Counters.Processed > was
		})
	}

	// The Factory's return replaced no runtime pod.
	runtimes, err = e.pods("aif.dev/managed-by=aif")
	if err != nil {
		t.Fatal(err)
	}
	if len(runtimes) != len(runBefore) {
		t.Errorf("runtime pods after the Factory returned: %v, before: %d", names(runtimes), len(runBefore))
	}
	for _, p := range runtimes {
		b, ok := runBefore[p.Metadata.Name]
		if !ok || b.uid != p.Metadata.UID {
			t.Errorf("runtime pod %s is new since the Factory's pod was deleted", p.Metadata.Name)
		} else if p.restarts() != b.restarts {
			t.Errorf("runtime pod %s restarted (%d, was %d) while the Factory was away", p.Metadata.Name, p.restarts(), b.restarts)
		}
	}
}
