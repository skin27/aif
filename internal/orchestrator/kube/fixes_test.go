package kube

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"

	"github.com/skin27/aif/internal/orchestrator"
)

// A pod that ended for good (evicted, or shut down with its node) is no
// instance: its Deployment replaces it, and the cluster collects it later.
func TestEndedPodsAreGone(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	pods := f.client.CoreV1().Pods(ns)
	if _, err := pods.Create(ctx, runningPod("orders", "aif-orders-a", 1, "10.0.0.7", t0, 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 })
	evicted := runningPod("orders", "aif-orders-a", 1, "10.0.0.7", t0, 0)
	evicted.Status.Phase, evicted.Status.Reason = corev1.PodFailed, "Evicted"
	if _, err := pods.UpdateStatus(ctx, evicted, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	shutdown := runningPod("orders", "aif-orders-b", 1, "10.0.0.8", t0, 0)
	shutdown.Status.Phase = corev1.PodSucceeded
	if _, err := pods.Create(ctx, shutdown, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pods.Create(ctx, runningPod("orders", "aif-orders-c", 1, "10.0.0.9", t0, 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	got := f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 && in[0].ID == "aif-orders-c" })
	if got[0].Phase != orchestrator.PhaseRunning {
		t.Errorf("instances = %+v", got)
	}
}

// What exists when the Factory starts is read once: applying every
// integration then creates no Secret and reads no NetworkPolicy one by one.
func TestStartupReadsWhatExistsOnce(t *testing.T) {
	s := spec("orders", 3, 1, false)
	secret, err := RenderSecret(ns, s)
	if err != nil {
		t.Fatal(err)
	}
	tokens := RenderTokenSecret(ns, s.IntegrationID, orchestrator.NewTokens())
	f := newFixture(t, Config{}, secret, tokens, RenderNetworkPolicy(ns, s), RenderEgressPolicy(ns, s.IntegrationID, s.Version, nil))
	f.apply(s)
	if n := f.actions("create", "secrets") + f.actions("get", "networkpolicies") + f.actions("create", "networkpolicies"); n != 0 {
		t.Errorf("%d requests for what exists already", n)
	}
	if f.actions("list", "secrets") != 1 || f.actions("list", "networkpolicies") != 1 {
		t.Errorf("listed secrets %d times, network policies %d times", f.actions("list", "secrets"), f.actions("list", "networkpolicies"))
	}
}

// A full ResourceQuota is no refusal: the apply is tried again. A verb the
// role does not grant is.
func TestQuotaIsTransient(t *testing.T) {
	gr := schema.GroupResource{Group: "apps", Resource: "deployments"}
	quota := apierrors.NewForbidden(gr, "aif-orders", errors.New("exceeded quota: compute, requested: limits.cpu=1, used: limits.cpu=4, limited: limits.cpu=4"))
	if errors.Is(refusal(quota), orchestrator.ErrRefused) {
		t.Error("a full quota is a refusal")
	}
	rbac := apierrors.NewForbidden(gr, "aif-orders", errors.New(`User "system:serviceaccount:aif:aif-factory" cannot patch resource "deployments" in API group "apps" in the namespace "aif"`))
	if !errors.Is(refusal(rbac), orchestrator.ErrRefused) {
		t.Error("a verb the role does not grant is not a refusal")
	}

	f := newFixture(t, Config{})
	f.client.PrependReactor("patch", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, quota
	})
	err := f.o.Apply(context.Background(), spec("orders", 1, 1, false))
	if err == nil || errors.Is(err, orchestrator.ErrRefused) {
		t.Errorf("apply under a full quota = %v", err)
	}
}

// Pods of another runtime image are rolled when the integration is applied
// first; the fleet hears of it before.
func TestRestartsWhenTheImageChanged(t *testing.T) {
	old := newFixture(t, Config{Image: "dif:old"})
	old.apply(spec("orders", 2, 1, false))
	d := old.deployment("orders")

	f := newFixture(t, Config{Image: "dif:new"}, d)
	if got := f.o.Restarts(spec("orders", 2, 1, false)); got != "runtime image changed" {
		t.Errorf("Restarts = %q", got)
	}
	if got := f.o.Restarts(spec("orders", 2, 0, false)); got != "" {
		t.Errorf("Restarts of a stop = %q", got)
	}
	f.apply(spec("orders", 2, 1, false))
	if got := f.o.Restarts(spec("orders", 2, 1, false)); got != "" {
		t.Errorf("Restarts after the apply = %q", got)
	}
	if img := f.deployment("orders").Spec.Template.Spec.Containers[0].Image; img != "dif:new" {
		t.Errorf("image = %s", img)
	}
	same := newFixture(t, Config{Image: "dif:old"}, d)
	if got := same.o.Restarts(spec("orders", 2, 1, false)); got != "" {
		t.Errorf("Restarts with the same image = %q", got)
	}
}

// The clean-up of an integration's Secrets waits for an Apply of it.
func TestCleanupWaitsForApply(t *testing.T) {
	f := newFixture(t, Config{})
	f.apply(spec("orders", 1, 1, false))
	release := f.o.turn("orders") // an Apply that runs
	done := make(chan error, 1)
	go func() { done <- f.o.cleanup(context.Background(), "orders") }()
	select {
	case err := <-done:
		t.Fatalf("the clean-up ran during an Apply: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
