package kube

import (
	"context"
	"log/slog"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// The Deployment informer lags (its watch delivers nothing yet): a Stop that
// follows a Play before the informer saw the Play.
func TestReviewStopAfterPlayWithALaggingInformer(t *testing.T) {
	client := fake.NewClientset()
	lag := watch.NewFake()
	client.PrependWatchReactor("deployments", func(k8stesting.Action) (bool, watch.Interface, error) {
		return true, lag, nil
	})
	o, err := New(context.Background(), Config{Client: client, Namespace: ns, Image: "dif:dev", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close(context.Background())
	ctx := context.Background()
	if err := o.Apply(ctx, spec("orders", 1, 1, false)); err != nil {
		t.Fatal(err)
	}
	if err := o.Apply(ctx, spec("orders", 1, 0, false)); err != nil {
		t.Fatal(err)
	}
	d, err := client.AppsV1().Deployments(ns).Get(ctx, "aif-orders", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if *d.Spec.Replicas != 0 {
		t.Errorf("stopped, yet the Deployment runs %d replicas", *d.Spec.Replicas)
	}
}

// Scale 1 -> 3 -> 1 while the informer still holds the Deployment at 1.
func TestReviewScaleBackWithALaggingInformer(t *testing.T) {
	client := fake.NewClientset()
	lag := watch.NewFake()
	client.PrependWatchReactor("deployments", func(k8stesting.Action) (bool, watch.Interface, error) {
		return true, lag, nil
	})
	o, err := New(context.Background(), Config{Client: client, Namespace: ns, Image: "dif:dev", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close(context.Background())
	ctx := context.Background()
	if err := o.Apply(ctx, spec("orders", 1, 1, false)); err != nil {
		t.Fatal(err)
	}
	// The informer sees replicas 1 ...
	d, err := client.AppsV1().Deployments(ns).Get(ctx, "aif-orders", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lag.Add(d.DeepCopy())
	for {
		if c, err := o.deploys.Deployments(ns).Get("aif-orders"); err == nil && *c.Spec.Replicas == 1 {
			break
		}
	}
	// ... and not yet the scale to 3 when the scale back to 1 comes.
	if err := o.Apply(ctx, spec("orders", 1, 3, false)); err != nil {
		t.Fatal(err)
	}
	if err := o.Apply(ctx, spec("orders", 1, 1, false)); err != nil {
		t.Fatal(err)
	}
	d, err = client.AppsV1().Deployments(ns).Get(ctx, "aif-orders", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if *d.Spec.Replicas != 1 {
		t.Errorf("scaled back to 1, yet the Deployment runs %d replicas", *d.Spec.Replicas)
	}
}
