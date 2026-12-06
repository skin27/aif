package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/skin27/aif/internal/orchestrator"
)

var update = flag.Bool("update", false, "write the golden files")

const ns = "aif"

const timerSource = "integration ticker {\n  flow tick {\n    from timer:tick?period=5000\n    to log\n  }\n}\n"

func spec(id string, version, replicas int, singleton bool) orchestrator.Spec {
	return orchestrator.Spec{IntegrationID: id, Version: version, Source: timerSource, Replicas: replicas, Singleton: singleton}
}

// golden compares v, as indented JSON, with testdata/name, or writes it
// there with -update.
func golden(t *testing.T, name string, v any) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o640); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run the test with -update to write it)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), got) {
		t.Errorf("%s differs from what is rendered now:\n%s", name, got)
	}
}

func TestRenderGolden(t *testing.T) {
	for _, tt := range []struct {
		name      string
		spec      orchestrator.Spec
		singleton bool
	}{
		{"singleton", orchestrator.Spec{IntegrationID: "ticker", Version: 3, Source: timerSource, Replicas: 1, Singleton: true}, true},
		{"scalable", orchestrator.Spec{IntegrationID: "orders", Version: 7, Source: `{"dil":{}}`, Replicas: 3, Grants: []orchestrator.Grant{
			{Kind: "fs.write", Target: "out/rates"},
			{Kind: "net.connect", Target: "api.example.com:443"},
			{Kind: "net.connect", Target: "db.example.com:5432"},
			{Kind: "net.listen", Target: "0.0.0.0:9002"},
		}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			secret, err := RenderSecret(ns, tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			// The Secret's data as text, so that the golden file can be read.
			readable := map[string]string{}
			for k, v := range secret.Data {
				readable[k] = string(v)
			}
			secret.Data = nil
			golden(t, tt.name+"/secret.json", map[string]any{"secret": secret, "data": readable})
			d, err := RenderDeployment(ns, "dif:dev", tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tt.name+"/deployment.json", d)
			golden(t, tt.name+"/networkpolicy.json", RenderNetworkPolicy(ns, tt.spec))
			golden(t, tt.name+"/egress.json", RenderEgressPolicy(ns, tt.spec.IntegrationID, tt.spec.Version, orchestrator.ConnectPorts(tt.spec.Grants)))
		})
	}
}

func TestRenderedNames(t *testing.T) {
	s := orchestrator.Spec{IntegrationID: "orders", Version: 7, Source: "{}", Replicas: 1}
	secret, err := RenderSecret(ns, s)
	if err != nil {
		t.Fatal(err)
	}
	if secret.Name != "aif-orders-v7" || !*secret.Immutable || secret.Labels[LabelVersion] != "7" ||
		secret.Labels[LabelIntegration] != "orders" || secret.Labels[LabelManagedBy] != "aif" {
		t.Errorf("secret = %+v", secret.ObjectMeta)
	}
	var config serviceConfig
	if err := json.Unmarshal(secret.Data["service.json"], &config); err != nil {
		t.Fatal(err)
	}
	if config.Files[0] != "/etc/dif/integration.json" || config.MonitorAddress != "0.0.0.0:9090" || config.ShutdownTimeout != "25s" {
		t.Errorf("service.json = %+v", config)
	}
	if _, ok := secret.Data["integration.json"]; !ok {
		t.Errorf("no document: %v", secret.Data)
	}
}

// fixture is an orchestrator on a fake clientset, and what it reported.
type fixture struct {
	t      *testing.T
	client *fake.Clientset
	o      *Orchestrator

	mu     sync.Mutex
	latest map[string][]orchestrator.Instance
	done   chan struct{}
}

func newFixture(t *testing.T, cfg Config, objects ...runtime.Object) *fixture {
	t.Helper()
	f := &fixture{t: t, client: fake.NewClientset(objects...), latest: make(map[string][]orchestrator.Instance), done: make(chan struct{})}
	cfg.Client = f.client
	if cfg.Namespace == "" {
		cfg.Namespace = ns
	}
	if cfg.Image == "" {
		cfg.Image = "dif:dev"
	}
	cfg.Logger = slog.New(slog.DiscardHandler)
	o, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.o = o
	go func() {
		defer close(f.done)
		for ev := range o.Events() {
			f.mu.Lock()
			f.latest[ev.IntegrationID] = ev.Instances
			f.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		if err := o.Close(context.Background()); err != nil {
			t.Error(err)
		}
		<-f.done
	})
	return f
}

func (f *fixture) apply(s orchestrator.Spec) {
	f.t.Helper()
	if err := f.o.Apply(context.Background(), s); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) deployment(id string) *appsv1.Deployment {
	f.t.Helper()
	d, err := f.client.AppsV1().Deployments(ns).Get(context.Background(), DeploymentName(id), metav1.GetOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

// waitFor waits until cond holds, polling.
func (f *fixture) waitFor(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// instances waits until the orchestrator reports instances of id for which
// cond holds, and returns them.
func (f *fixture) instances(id string, cond func([]orchestrator.Instance) bool) []orchestrator.Instance {
	f.t.Helper()
	var got []orchestrator.Instance
	f.waitFor("instances of "+id, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		got = f.latest[id]
		return cond(got)
	})
	return got
}

// actions counts the actions of a verb on a resource.
func (f *fixture) actions(verb, resource string) int {
	n := 0
	for _, a := range f.client.Actions() {
		if a.GetVerb() == verb && a.GetResource().Resource == resource {
			n++
		}
	}
	return n
}

func TestApplyScaleAndUpdate(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()

	// Zero replicas of an integration that has nothing in the cluster is
	// nothing to do.
	f.apply(spec("orders", 1, 0, false))
	if n := f.actions("patch", "deployments") + f.actions("create", "secrets"); n != 0 {
		t.Errorf("%d actions for a stopped integration without a deployment", n)
	}

	f.apply(spec("orders", 1, 1, false))
	d := f.deployment("orders")
	if *d.Spec.Replicas != 1 || d.Spec.Template.Spec.Volumes[0].Secret.SecretName != "aif-orders-v1" ||
		d.Spec.Strategy.Type != appsv1.RollingUpdateDeploymentStrategyType || d.Labels[LabelVersion] != "1" ||
		d.Spec.Template.Labels[LabelVersion] != "1" || d.Spec.Selector.MatchLabels[LabelVersion] != "" {
		t.Errorf("deployment = %+v", d.Spec)
	}
	if _, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-v1", metav1.GetOptions{}); err != nil {
		t.Errorf("secret: %v", err)
	}
	np, err := f.client.NetworkingV1().NetworkPolicies(ns).Get(ctx, "aif-orders", metav1.GetOptions{})
	if err != nil || np.Spec.Ingress[0].From[0].PodSelector.MatchLabels[FactoryLabel] != FactoryName {
		t.Errorf("network policy = %+v, %v", np, err)
	}
	managed := false
	for _, m := range d.ManagedFields {
		managed = managed || (m.Manager == FieldManager && m.Operation == metav1.ManagedFieldsOperationApply)
	}
	if !managed {
		t.Errorf("not applied by %s with server-side apply: %+v", FieldManager, d.ManagedFields)
	}

	// The same spec again is not applied again, once the informer has it.
	f.waitFor("the deployment in the cache", func() bool {
		_, err := f.o.deploys.Deployments(ns).Get("aif-orders")
		return err == nil
	})
	patches := f.actions("patch", "deployments")
	f.apply(spec("orders", 1, 1, false))
	if n := f.actions("patch", "deployments"); n != patches {
		t.Errorf("the same spec was applied again: %d patches, then %d", patches, n)
	}

	// Scale.
	f.apply(spec("orders", 1, 3, false))
	if d := f.deployment("orders"); *d.Spec.Replicas != 3 {
		t.Errorf("replicas = %d", *d.Spec.Replicas)
	}

	// A new version: its own Secret, the template points at it, the labels
	// follow.
	f.apply(spec("orders", 2, 3, false))
	d = f.deployment("orders")
	if d.Spec.Template.Spec.Volumes[0].Secret.SecretName != "aif-orders-v2" || d.Spec.Template.Labels[LabelVersion] != "2" || *d.Spec.Replicas != 3 {
		t.Errorf("after the update: %+v", d.Spec.Template)
	}
	if np, _ := f.client.NetworkingV1().NetworkPolicies(ns).Get(ctx, "aif-orders", metav1.GetOptions{}); np.Labels[LabelVersion] != "2" {
		t.Errorf("network policy labels = %v", np.Labels)
	}
	// The ingress policy and the egress policy follow the version's label.
	if f.actions("update", "networkpolicies") != 2 {
		t.Errorf("network policy updates = %d", f.actions("update", "networkpolicies"))
	}

	// A singleton is replaced by stopping the old pod first.
	f.apply(spec("orders", 3, 1, true))
	if d := f.deployment("orders"); d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType || d.Spec.Strategy.RollingUpdate != nil {
		t.Errorf("strategy = %+v", d.Spec.Strategy)
	}

	// Stop: zero replicas, the Deployment stays.
	f.apply(spec("orders", 3, 0, true))
	if d := f.deployment("orders"); *d.Spec.Replicas != 0 {
		t.Errorf("replicas after stop = %d", *d.Spec.Replicas)
	}
}

func TestApplyRefuses(t *testing.T) {
	f := newFixture(t, Config{})
	for _, s := range []orchestrator.Spec{
		{IntegrationID: "Orders", Version: 1, Source: "x", Replicas: 1},
		{IntegrationID: "a/b", Version: 1, Source: "x", Replicas: 1},
		{IntegrationID: strings.Repeat("a", 41), Version: 1, Source: "x", Replicas: 1},
		{IntegrationID: "orders", Version: 0, Source: "x", Replicas: 1},
		{IntegrationID: "orders", Version: 1, Source: "", Replicas: 1},
	} {
		if err := f.o.Apply(context.Background(), s); !errors.Is(err, orchestrator.ErrRefused) {
			t.Errorf("Apply(%+v) = %v, want a refusal", s, err)
		}
	}
	if err := f.o.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.o.Apply(context.Background(), spec("orders", 1, 1, false)); !errors.Is(err, orchestrator.ErrClosed) {
		t.Errorf("Apply after Close = %v", err)
	}
}

var t0 = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

// pod is a runtime pod of an integration as the Deployment controller and
// the kubelet would make it.
func pod(id, name string, version int) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: ns, Labels: labels(id, version),
			CreationTimestamp: metav1.NewTime(t0),
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
}

func runningPod(id, name string, version int, ip string, started time.Time, restarts int32) *corev1.Pod {
	p := pod(id, name, version)
	p.Status = corev1.PodStatus{
		Phase: corev1.PodRunning, PodIP: ip,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name: containerName, RestartCount: restarts,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(started)}},
		}},
	}
	return p
}

func crashingPod(id, name string, version int, restarts int32, message string) *corev1.Pod {
	p := pod(id, name, version)
	p.Status = corev1.PodStatus{
		Phase: corev1.PodRunning, PodIP: "10.0.0.9",
		ContainerStatuses: []corev1.ContainerStatus{{
			Name: containerName, RestartCount: restarts,
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off 40s"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				ExitCode: 1, Reason: "Error", Message: message, StartedAt: metav1.NewTime(t0.Add(time.Minute)),
			}},
		}},
	}
	return p
}

func TestPodsToInstances(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	pods := f.client.CoreV1().Pods(ns)

	if _, err := pods.Create(ctx, pod("orders", "aif-orders-a", 1), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	got := f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 })
	if in := got[0]; in.ID != "aif-orders-a" || in.Phase != orchestrator.PhasePending || in.Version != 1 || in.Node != "node-1" || in.MonitorURL != "" {
		t.Errorf("pending pod = %+v", in)
	}

	// It runs: a monitor URL at its IP.
	if _, err := pods.UpdateStatus(ctx, runningPod("orders", "aif-orders-a", 1, "10.0.0.7", t0, 0), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got = f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 && in[0].Phase == orchestrator.PhaseRunning })
	if in := got[0]; in.MonitorURL != "http://10.0.0.7:9090" || !in.StartedAt.Equal(t0) || in.Restarts != 0 {
		t.Errorf("running pod = %+v", in)
	}

	// Its runtime crashes: exited, with the error it logged, the run it was.
	msg := `{"time":"2026-12-06T10:01:00Z","level":"INFO","msg":"starting"}` + "\n" +
		`{"time":"2026-12-06T10:01:01Z","level":"ERROR","msg":"start flows","error":"listen tcp :8443: bind: address already in use"}` + "\n"
	if _, err := pods.UpdateStatus(ctx, crashingPod("orders", "aif-orders-a", 1, 1, msg), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got = f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 && in[0].Phase == orchestrator.PhaseExited })
	if in := got[0]; in.Reason != "start flows: listen tcp :8443: bind: address already in use" || in.Restarts != 1 || in.MonitorURL != "" ||
		!in.StartedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("crashed pod = %+v", in)
	}

	// Restarted: a new run, from a new start.
	restarted := t0.Add(2 * time.Minute)
	if _, err := pods.UpdateStatus(ctx, runningPod("orders", "aif-orders-a", 1, "10.0.0.7", restarted, 2), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got = f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 && in[0].Restarts == 2 })
	if in := got[0]; in.Phase != orchestrator.PhaseRunning || !in.StartedAt.Equal(restarted) {
		t.Errorf("restarted pod = %+v", in)
	}

	// Replaced by a new pod: the old one stops, the new one is another
	// instance.
	old := runningPod("orders", "aif-orders-a", 1, "10.0.0.7", restarted, 2)
	now := metav1.NewTime(t0.Add(3 * time.Minute))
	old.DeletionTimestamp = &now
	if _, err := pods.Update(ctx, old, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pods.Create(ctx, runningPod("orders", "aif-orders-b", 2, "10.0.0.8", t0.Add(3*time.Minute), 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	got = f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 2 })
	if got[0].ID != "aif-orders-a" || got[0].Phase != orchestrator.PhaseStopping || got[0].MonitorURL != "http://10.0.0.7:9090" {
		t.Errorf("old pod = %+v", got[0])
	}
	if got[1].ID != "aif-orders-b" || got[1].Phase != orchestrator.PhaseRunning || got[1].Version != 2 {
		t.Errorf("new pod = %+v", got[1])
	}
	if err := pods.Delete(ctx, "aif-orders-a", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	got = f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 })
	if got[0].ID != "aif-orders-b" {
		t.Errorf("after the old pod is gone: %+v", got)
	}

	// A pod of something the Factory does not manage is not seen.
	stranger := runningPod("orders", "other", 1, "10.0.0.10", t0, 0)
	stranger.Labels = map[string]string{LabelIntegration: "orders"}
	if _, err := pods.Create(ctx, stranger, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := f.o.instances("orders"); len(got) != 1 {
		t.Errorf("a pod without the managed-by label is an instance: %+v", got)
	}
}

func TestInstanceStates(t *testing.T) {
	o := &Orchestrator{cfg: Config{MonitorAccess: AccessDirect}}
	unpullable := pod("orders", "p", 1)
	unpullable.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name:  containerName,
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "dif:nope not found"}},
	}}
	creating := pod("orders", "p", 1)
	creating.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: containerName, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}},
	}}
	unschedulable := pod("orders", "p", 1)
	unschedulable.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "0/1 nodes are available"}}
	evicted := pod("orders", "p", 1)
	evicted.Status.Phase, evicted.Status.Reason, evicted.Status.Message = corev1.PodFailed, "Evicted", "ephemeral storage"
	oom := pod("orders", "p", 1)
	oom.Status.Phase = corev1.PodRunning
	oom.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: containerName, RestartCount: 4,
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, Reason: "OOMKilled", StartedAt: metav1.NewTime(t0)}},
	}}
	textLog := crashingPod("orders", "p", 1, 1, "time=2026-12-06T10:00:00Z level=INFO msg=starting\n"+
		`time=2026-12-06T10:00:01Z level=ERROR msg="start flows" error="open /data/in: permission denied"`)
	gaveUp := crashingPod("orders", "p", 1, 1, "Error: flow intake: step tick: unknown option \"perod\"\n")
	for _, tt := range []struct {
		name   string
		pod    *corev1.Pod
		phase  orchestrator.Phase
		reason string
	}{
		{"an image that cannot be pulled", unpullable, orchestrator.PhaseExited, "the runtime could not be started: ImagePullBackOff: dif:nope not found"},
		{"being created", creating, orchestrator.PhasePending, ""},
		{"not scheduled", unschedulable, orchestrator.PhasePending, "not scheduled: 0/1 nodes are available"},
		{"evicted", evicted, orchestrator.PhaseExited, "the pod ended: Evicted: ephemeral storage"},
		{"killed for its memory", oom, orchestrator.PhaseExited, "the runtime exited with code 137 (OOMKilled)"},
		{"a text log", textLog, orchestrator.PhaseExited, "start flows: open /data/in: permission denied"},
		{"dif gave up", gaveUp, orchestrator.PhaseExited, `flow intake: step tick: unknown option "perod"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := o.instanceOf(tt.pod)
			if in.Phase != tt.phase || in.Reason != tt.reason {
				t.Errorf("instance = %+v, want %s %q", in, tt.phase, tt.reason)
			}
		})
	}
}

func TestMonitorAccess(t *testing.T) {
	direct := newFixture(t, Config{})
	if direct.o.MonitorTransport() != nil {
		t.Error("direct access has a transport of its own")
	}
	if url := direct.o.monitorURL(runningPod("orders", "aif-orders-x1", 1, "10.1.2.3", t0, 0)); url != "http://10.1.2.3:9090" {
		t.Errorf("direct URL = %s", url)
	}
	transport := http.DefaultTransport
	proxy := newFixture(t, Config{MonitorAccess: AccessProxy, ProxyBase: "https://127.0.0.1:6443/", Transport: transport})
	if proxy.o.MonitorTransport() != transport {
		t.Error("proxy access does not use the client's transport")
	}
	p := runningPod("orders", "aif-orders-x1", 1, "10.1.2.3", t0, 0)
	if url := proxy.o.monitorURL(p); url != "https://127.0.0.1:6443/api/v1/namespaces/aif/pods/aif-orders-x1:9090/proxy" {
		t.Errorf("proxy URL = %s", url)
	}
	if _, err := New(context.Background(), Config{Client: fake.NewClientset(), Namespace: ns, Image: "x", MonitorAccess: AccessProxy}); err == nil {
		t.Error("proxy access without the API server's URL was taken")
	}
	if _, err := New(context.Background(), Config{Client: fake.NewClientset(), Namespace: ns, Image: "x", MonitorAccess: "tunnel"}); err == nil {
		t.Error("an unknown monitor access was taken")
	}
}

func secretNames(t *testing.T, f *fixture) []string {
	t.Helper()
	list, err := f.client.CoreV1().Secrets(ns).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range list.Items {
		out = append(out, s.Name)
	}
	return out
}

func TestSecretCleanup(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	// Version 1 runs on a pod that is still there (a rollout that has not
	// replaced it yet).
	if _, err := f.client.CoreV1().Pods(ns).Create(ctx, runningPod("orders", "aif-orders-old", 1, "10.0.0.1", t0, 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 })
	for v := 1; v <= 5; v++ {
		f.apply(spec("orders", v, 1, false))
	}
	// A Secret the Factory did not make stays.
	other := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "orders-tls", Namespace: ns, Labels: map[string]string{LabelIntegration: "orders", LabelManagedBy: ManagedBy, LabelVersion: "1"}}}
	if _, err := f.client.CoreV1().Secrets(ns).Create(ctx, other, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.o.cleaner.mark("orders")
	want := "aif-orders-tokens aif-orders-v1 aif-orders-v4 aif-orders-v5 orders-tls"
	f.waitFor("old secrets deleted", func() bool { return strings.Join(secretNames(t, f), " ") == want })

	// When the old pod is gone, its version's Secret goes too.
	if err := f.client.CoreV1().Pods(ns).Delete(ctx, "aif-orders-old", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	want = "aif-orders-tokens aif-orders-v4 aif-orders-v5 orders-tls"
	f.waitFor("the secret of the replaced version deleted", func() bool { return strings.Join(secretNames(t, f), " ") == want })

	// Going back to version 2 makes its Secret again.
	f.apply(spec("orders", 2, 1, false))
	if _, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-v2", metav1.GetOptions{}); err != nil {
		t.Errorf("the secret of a version deployed again: %v", err)
	}
}

func TestDeleteLeavesNothing(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	f.apply(spec("orders", 1, 2, false))
	f.apply(spec("orders", 2, 2, false))
	f.apply(spec("billing", 1, 1, true))
	if err := f.o.Delete(ctx, "orders"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.AppsV1().Deployments(ns).Get(ctx, "aif-orders", metav1.GetOptions{}); err == nil {
		t.Error("the deployment is still there")
	}
	if _, err := f.client.NetworkingV1().NetworkPolicies(ns).Get(ctx, "aif-orders", metav1.GetOptions{}); err == nil {
		t.Error("the network policy is still there")
	}
	if got := strings.Join(secretNames(t, f), " "); got != "aif-billing-tokens aif-billing-v1" {
		t.Errorf("secrets after delete = %s", got)
	}
	// Deleting what is gone is no error, and applying again makes it anew.
	if err := f.o.Delete(ctx, "orders"); err != nil {
		t.Errorf("delete again: %v", err)
	}
	f.apply(spec("orders", 2, 1, false))
	if _, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-v2", metav1.GetOptions{}); err != nil {
		t.Errorf("secret after deleting and applying again: %v", err)
	}
}

func TestCloseLeavesRuntimesRunning(t *testing.T) {
	f := newFixture(t, Config{})
	f.apply(spec("orders", 1, 2, false))
	if err := f.o.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"delete", "deletecollection"} {
		for _, res := range []string{"deployments", "pods", "secrets", "networkpolicies"} {
			if n := f.actions(verb, res); n != 0 {
				t.Errorf("%d %s of %s on close", n, verb, res)
			}
		}
	}
	if d := f.deployment("orders"); *d.Spec.Replicas != 2 {
		t.Errorf("replicas after close = %d", *d.Spec.Replicas)
	}
}

// A Factory that starts again finds the pods that run by their labels.
func TestNewFindsWhatRuns(t *testing.T) {
	f := newFixture(t, Config{}, runningPod("orders", "aif-orders-a", 3, "10.0.0.7", t0, 0), runningPod("billing", "aif-billing-a", 1, "10.0.0.8", t0, 0))
	f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 && in[0].Version == 3 })
	f.instances("billing", func(in []orchestrator.Instance) bool { return len(in) == 1 })
}

func TestCheckAccess(t *testing.T) {
	client := fake.NewClientset()
	var asked []string
	client.PrependReactor("create", "selfsubjectaccessreviews", func(a k8stesting.Action) (bool, runtime.Object, error) {
		review := a.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		attrs := review.Spec.ResourceAttributes
		asked = append(asked, attrs.Namespace+" "+attrs.Verb+" "+attrs.Resource+"/"+attrs.Subresource)
		// The role lacks patching deployments and deleting secrets.
		review.Status.Allowed = !(attrs.Resource == "deployments" && attrs.Verb == "patch") && !(attrs.Resource == "secrets" && attrs.Verb == "delete")
		return true, review, nil
	})
	err := CheckAccess(context.Background(), client, ns, Needed(true))
	if err == nil || !strings.Contains(err.Error(), "patch deployments.apps, delete secrets") || !strings.Contains(err.Error(), "namespace aif") {
		t.Errorf("CheckAccess = %v", err)
	}
	if len(asked) != len(Needed(true)) || !strings.HasPrefix(asked[0], "aif ") {
		t.Errorf("asked %v", asked)
	}
	if !strings.Contains(strings.Join(asked, ","), "get pods/proxy") {
		t.Errorf("proxy access was not checked: %v", asked)
	}
	if strings.Contains(strings.Join(func() []string {
		var s []string
		for _, p := range Needed(false) {
			s = append(s, p.String())
		}
		return s
	}(), ","), "proxy") {
		t.Error("direct access needs the pod proxy")
	}

	client.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		review := &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true}}
		return true, review, nil
	})
	if err := CheckAccess(context.Background(), client, ns, Needed(false)); err != nil {
		t.Errorf("all allowed: %v", err)
	}
}

func TestLastError(t *testing.T) {
	for _, tt := range []struct{ log, want string }{
		{"", ""},
		{"plain output\nmore\n", ""},
		{`{"level":"ERROR","msg":"a"}` + "\n" + `{"level":"ERROR","msg":"b","error":"c"}`, "b: c"},
		{`{"level":"ERROR","msg":"a"}` + "\n" + `{"level":"INFO","msg":"shutting down"}`, "a"},
		{`level=ERROR msg="quoted \"msg\"" error=bare`, `quoted "msg": bare`},
		{"Error: gave up\n", "gave up"},
		{"truncated line {\"level\":\"ERR", ""},
	} {
		if got := lastError(tt.log); got != tt.want {
			t.Errorf("lastError(%q) = %q, want %q", tt.log, got, tt.want)
		}
	}
}
