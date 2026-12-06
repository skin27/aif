package fleet

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/skin27/aif/internal/orchestrator/kube"
	"github.com/skin27/aif/internal/orchestrator/process"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/store"
)

// TestMain turns this test binary into the fake runtime when the process
// orchestrator under test starts it as its "dif".
func TestMain(m *testing.M) {
	if os.Getenv(runtimetest.Env) != "" {
		os.Exit(runtimetest.Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// running runs the fleet of a rig on the real clock until the test ends.
func (r *rig) run() {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.f.Run(ctx) }()
	r.t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			r.t.Errorf("fleet: %v", err)
		}
	})
}

// await waits until the summary of an integration satisfies ok.
func (r *rig) await(id, what string, ok func(Summary) bool) Summary {
	r.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		s := r.summary(id)
		if ok(s) {
			return s
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s: %+v", what, s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// addSource saves version n of an integration with a source and a class.
func (r *rig) addSource(id string, n int, source, scaling string) {
	r.t.Helper()
	got, err := r.db.AddVersion(context.Background(), id, n-1, store.NewVersion{Source: source, Derived: &store.Derived{
		Parsed: true, Graph: "{}", EntryFlows: []string{"ticker"}, Scaling: scaling,
	}})
	if err != nil || got != n {
		r.t.Fatalf("add version %d: %d, %v", n, got, err)
	}
	r.f.VersionAdded(id, n, []string{"ticker"})
	r.f.SetScaling(id, n, scaling, "")
}

func (r *rig) createSource(id, source, scaling string) {
	r.t.Helper()
	v := store.NewVersion{Source: source, Derived: &store.Derived{Parsed: true, Graph: "{}", EntryFlows: []string{"ticker"}, Scaling: scaling}}
	if _, err := r.f.Create(context.Background(), NewIntegration{ID: id, Name: id, Desired: store.DesiredRunning, Version: v}); err != nil {
		r.t.Fatal(err)
	}
}

func noRollout(s Summary) bool { return s.Rollout.Phase == RolloutComplete && s.State == StateRunning }

// Rollouts with the process orchestrator, running this test binary as a
// fake dif: one completes, one reverts on restarts, one on the deadline,
// and a first version that never starts fails.
func TestRolloutsWithTheProcessOrchestrator(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimetest.Env, "1")
	client := runtime.NewClient(time.Second)
	t.Cleanup(client.Close)
	orch, err := process.New(process.Config{
		DifBin: self, Dir: filepath.Join(t.TempDir(), "runtimes"),
		StopTimeout: 3 * time.Second, KillGrace: 200 * time.Millisecond,
		BackoffMin: 50 * time.Millisecond, BackoffMax: 200 * time.Millisecond, ProbeInterval: 50 * time.Millisecond,
		Ready: client.Ready, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := orch.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), orchestrator: orch}
	r.configure = func(c *Config) {
		c.Now = time.Now
		c.PollInterval, c.PollTimeout = 100*time.Millisecond, 75*time.Millisecond
		c.RolloutDeadline = 3 * time.Second
	}
	r.open()
	r.run()
	ctx := context.Background()

	r.createSource("orders", runtimetest.Script{}.Source(), store.ScalingScalable)
	r.await("orders", "the first version complete", noRollout)

	// A version whose runtime cannot start: reverted after three restarts.
	failure := "start flows: listen tcp :8443: bind: address already in use"
	r.addSource("orders", 2, runtimetest.Script{Fail: failure}.Source(), store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "orders", 2); err != nil {
		t.Fatal(err)
	}
	s := r.await("orders", "the revert", func(s Summary) bool { return s.Rollout.Phase == RolloutReverted })
	if s.Version != 1 || s.Rollout.From != 1 || s.Rollout.To != 2 || s.Rollout.Reason != "version 2 kept failing (3 restarts): "+failure {
		t.Errorf("reverted: %+v", s)
	}
	r.await("orders", "version 1 running again", func(s Summary) bool { return s.State == StateRunning && s.Version == 1 })

	// A version that never becomes ready: reverted on the deadline.
	r.addSource("orders", 3, runtimetest.Script{ReadyAfterMs: 60_000}.Source(), store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "orders", 3); err != nil {
		t.Fatal(err)
	}
	s = r.await("orders", "the revert on the deadline", func(s Summary) bool { return s.Rollout.Phase == RolloutReverted && s.Rollout.To == 3 })
	if s.Version != 1 || !strings.HasPrefix(s.Rollout.Reason, "version 3 was not ready within 3s") {
		t.Errorf("reverted on the deadline: %+v", s)
	}
	r.await("orders", "version 1 running after the second revert", func(s Summary) bool { return s.State == StateRunning && s.Version == 1 })

	// A version that starts: complete.
	r.addSource("orders", 4, runtimetest.Script{}.Source(), store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "orders", 4); err != nil {
		t.Fatal(err)
	}
	s = r.await("orders", "version 4 complete", func(s Summary) bool { return noRollout(s) && s.Version == 4 })
	if d := r.detail("orders"); len(d.Instances) != 1 || d.Instances[0].Version != 4 {
		t.Errorf("instances = %+v", d.Instances)
	}

	// A first version that never starts: failed, nothing to go back to.
	r.createSource("broken", runtimetest.Script{LogError: "open /in: no such file or directory"}.Source(), store.ScalingSingleton)
	s = r.await("broken", "the first version failed", func(s Summary) bool { return s.Rollout.Phase == RolloutFailed })
	if s.Version != 1 || s.State != StateFailed || !strings.Contains(s.Rollout.Reason, "open /in: no such file or directory") {
		t.Errorf("a first version that fails: %+v", s)
	}
}

// Rollouts with the Kubernetes orchestrator on a fake clientset, with the
// pods driven to the states a cluster would give them.
func TestRolloutsWithTheKubernetesOrchestrator(t *testing.T) {
	cs := fake.NewClientset()
	orch, err := kube.New(context.Background(), kube.Config{Client: cs, Namespace: "aif", Image: "dif:dev", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = orch.Close(context.Background()) })
	client := newReadyClient()
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), orchestrator: orch, status: client}
	r.configure = func(c *Config) {
		c.Now = time.Now
		c.PollInterval, c.PollTimeout = 100*time.Millisecond, 75*time.Millisecond
		c.RolloutDeadline = 2 * time.Second
	}
	r.open()
	r.run()
	ctx := context.Background()
	pods := cs.CoreV1().Pods("aif")
	template := func(id string) string {
		d, err := cs.AppsV1().Deployments("aif").Get(ctx, kube.DeploymentName(id), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return d.Spec.Template.Labels[kube.LabelVersion] + " " + d.Spec.Template.Spec.Volumes[0].Secret.SecretName + " " + string(d.Spec.Strategy.Type)
	}
	// The summary is published before the revert reaches the orchestrator.
	waitTemplate := func(id, want string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for got := template(id); got != want; got = template(id) {
			if time.Now().After(deadline) {
				t.Fatalf("deployment of %s = %s, want %s", id, got, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	newPod := func(id, name string, version int) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "aif", CreationTimestamp: metav1.Now(), Labels: map[string]string{
			kube.LabelIntegration: id, kube.LabelVersion: strconv.Itoa(version), kube.LabelManagedBy: kube.ManagedBy,
		}}, Spec: corev1.PodSpec{NodeName: "kind-worker"}}
	}
	runPod := func(id, name string, version int, ip string) {
		t.Helper()
		p := newPod(id, name, version)
		p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: ip, ContainerStatuses: []corev1.ContainerStatus{{
			Name: "dif", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
		}}}
		client.set("http://"+ip+":9090", true)
		if _, err := pods.Create(ctx, p, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	crashPod := func(id, name string, version int, restarts int32, log string) {
		t.Helper()
		p := newPod(id, name, version)
		p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.9.9", ContainerStatuses: []corev1.ContainerStatus{{
			Name: "dif", RestartCount: restarts,
			State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Message: log, StartedAt: metav1.Now()}},
		}}}
		if _, err := pods.Create(ctx, p, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	r.createSource("orders", "integration orders {}", store.ScalingScalable)
	if got := template("orders"); got != "1 aif-orders-v1 RollingUpdate" {
		t.Errorf("deployment of version 1 = %s", got)
	}
	runPod("orders", "aif-orders-1a", 1, "10.0.0.1")
	s := r.await("orders", "version 1 complete", noRollout)
	if d := r.detail("orders"); d.Instances[0].ID != "aif-orders-1a" || d.Instances[0].Node != "kind-worker" || d.Instances[0].Version != 1 {
		t.Errorf("instances = %+v (summary %+v)", d.Instances, s)
	}

	// Version 2 crashes on start: the new pod restarts three times, and the
	// Deployment is pointed at version 1 again.
	r.addSource("orders", 2, "integration orders { v2 }", store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "orders", 2); err != nil {
		t.Fatal(err)
	}
	if got := template("orders"); got != "2 aif-orders-v2 RollingUpdate" {
		t.Errorf("deployment of version 2 = %s", got)
	}
	crashPod("orders", "aif-orders-2a", 2, 3, `{"level":"ERROR","msg":"start flows","error":"listen tcp :8443: bind: address already in use"}`)
	s = r.await("orders", "the revert", func(s Summary) bool { return s.Rollout.Phase == RolloutReverted })
	if s.Version != 1 || s.Rollout.Reason != "version 2 kept failing (3 restarts): start flows: listen tcp :8443: bind: address already in use" {
		t.Errorf("reverted: %+v", s)
	}
	waitTemplate("orders", "1 aif-orders-v1 RollingUpdate")
	if err := pods.Delete(ctx, "aif-orders-2a", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}

	// Version 3 never gets ready: reverted on the deadline.
	r.addSource("orders", 3, "integration orders { v3 }", store.ScalingScalable)
	if _, err := r.f.Deploy(ctx, "orders", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := pods.Create(ctx, newPod("orders", "aif-orders-3a", 3), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	s = r.await("orders", "the revert on the deadline", func(s Summary) bool { return s.Rollout.Phase == RolloutReverted && s.Rollout.To == 3 })
	if s.Version != 1 || !strings.HasPrefix(s.Rollout.Reason, "version 3 was not ready within 2s") {
		t.Errorf("reverted on the deadline: %+v", s)
	}
	waitTemplate("orders", "1 aif-orders-v1 RollingUpdate")

	// A first version that never starts: failed; the Deployment stays.
	r.createSource("tick", "integration tick {}", store.ScalingSingleton)
	if got := template("tick"); got != "1 aif-tick-v1 Recreate" {
		t.Errorf("deployment of a singleton = %s", got)
	}
	crashPod("tick", "aif-tick-1a", 1, 3, "Error: flow tick: open /in: no such file or directory\n")
	s = r.await("tick", "the first version failed", func(s Summary) bool { return s.Rollout.Phase == RolloutFailed })
	if s.Rollout.Reason != "version 1 kept failing (3 restarts): flow tick: open /in: no such file or directory" || s.State != StateFailed {
		t.Errorf("a first version that fails: %+v", s)
	}
	d, err := cs.AppsV1().Deployments("aif").Get(ctx, "aif-tick", metav1.GetOptions{})
	if err != nil || d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType || *d.Spec.Replicas != 1 {
		t.Errorf("the deployment of the failed first version: %+v, %v", d, err)
	}
}
