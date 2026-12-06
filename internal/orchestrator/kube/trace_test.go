package kube

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stesting "k8s.io/client-go/testing"

	"github.com/skin27/aif/internal/orchestrator"
)

// TestRenderTokenSecretGolden: the Secret of an integration's tokens, with
// fixed tokens, against its golden file; and the runtime's environment reads
// it by reference, never by value.
func TestRenderTokenSecretGolden(t *testing.T) {
	tokens := orchestrator.Tokens{Inspect: strings.Repeat("i", 43), Replay: strings.Repeat("r", 43)}
	s := RenderTokenSecret(ns, "orders", tokens)
	readable := map[string]string{}
	for k, v := range s.Data {
		readable[k] = string(v)
	}
	s.Data = nil
	golden(t, "tokens/secret.json", map[string]any{"secret": s, "data": readable})

	d, err := RenderDeployment(ns, "dif:dev", orchestrator.Spec{IntegrationID: "orders", Version: 1, Source: "{}", Replicas: 1})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), tokens.Inspect) {
		t.Error("the Deployment holds a token's value")
	}
	env := map[string]string{}
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			env[*e.Name] = *e.ValueFrom.SecretKeyRef.Name + "/" + *e.ValueFrom.SecretKeyRef.Key
		}
	}
	if env["DIF_INSPECT_TOKEN"] != "aif-orders-tokens/inspect" || env["DIF_REPLAY_TOKEN"] != "aif-orders-tokens/replay" {
		t.Errorf("token environment = %v", env)
	}
}

// TestRenderChannels: the service.json of each profile has the pod's own
// channels directory in its emptyDir, and the history as the profile says;
// the emptyDir leaves room above the history's maxBytes for the journal.
func TestRenderChannels(t *testing.T) {
	for _, tt := range []struct{ profile, record string }{{"", "all"}, {"all", "all"}, {"marked", "marked"}, {"off", ""}} {
		s, err := RenderSecret(ns, orchestrator.Spec{IntegrationID: "orders", Version: 1, Source: "{}", Tracing: tt.profile})
		if err != nil {
			t.Fatal(err)
		}
		var config serviceConfig
		if err := json.Unmarshal(s.Data["service.json"], &config); err != nil {
			t.Fatal(err)
		}
		c := config.Channels
		switch {
		case c == nil || c.Directory != "/data/channels":
			t.Errorf("%q: channels = %+v", tt.profile, c)
		case tt.record == "" && c.History != nil:
			t.Errorf("%q: a history for profile off", tt.profile)
		case tt.record != "" && (c.History == nil || c.History.Record != tt.record || c.History.MaxBytes != 512<<20 ||
			c.History.Retention != 86400000 || c.History.MaxValueBytes != 256<<10):
			t.Errorf("%q: history = %+v", tt.profile, c.History)
		}
	}
	if dataLimit.Value() < orchestrator.HistoryMaxBytes+256<<20 {
		t.Errorf("the emptyDir's limit %s leaves too little room above maxBytes", dataLimit.String())
	}
}

// TestTokenSecretLifecycle: the token Secret is made once, at the first
// apply, read by RuntimeTokens, not made again by later applies or by a new
// Factory, and deleted with the integration.
func TestTokenSecretLifecycle(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	f.apply(spec("orders", 1, 1, false))
	s, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-tokens", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Labels[LabelIntegration] != "orders" || s.Labels[LabelManagedBy] != "aif" || !*s.Immutable {
		t.Errorf("token secret = %+v", s.ObjectMeta)
	}
	got, err := f.o.RuntimeTokens(ctx, "orders")
	if err != nil {
		t.Fatal(err)
	}
	if got.Inspect != string(s.Data["inspect"]) || got.Replay != string(s.Data["replay"]) || !got.Valid() || got.Inspect == got.Replay {
		t.Error("RuntimeTokens does not give the Secret's tokens")
	}
	f.apply(spec("orders", 2, 1, false))
	f.apply(spec("orders", 2, 2, false))
	creates := 0
	for _, a := range f.client.Actions() {
		if c, ok := a.(k8stesting.CreateAction); ok && a.GetVerb() == "create" {
			if sec, ok := c.GetObject().(*corev1.Secret); ok && sec.Name == "aif-orders-tokens" {
				creates++
			}
		}
	}
	if creates != 1 {
		t.Errorf("the token secret was created %d times", creates)
	}

	// A Factory that starts again reads the same tokens.
	again := newFixture(t, Config{}, s)
	same, err := again.o.RuntimeTokens(ctx, "orders")
	if err != nil {
		t.Fatal(err)
	}
	if same != got {
		t.Error("another Factory reads other tokens")
	}

	// The old version Secrets go by the clean-up; the token Secret stays.
	f.o.cleaner.mark("orders")
	if err := f.o.cleanup(ctx, "orders"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-tokens", metav1.GetOptions{}); err != nil {
		t.Errorf("the clean-up of old versions took the token secret: %v", err)
	}

	if err := f.o.Delete(ctx, "orders"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-tokens", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("the token secret outlived its integration: %v", err)
	}
}

// TestTokenSecretWithoutTokens: a token Secret that holds no valid tokens is
// made again.
func TestTokenSecretWithoutTokens(t *testing.T) {
	broken := RenderTokenSecret(ns, "orders", orchestrator.Tokens{Inspect: "short", Replay: "short"})
	f := newFixture(t, Config{}, broken)
	got, err := f.o.RuntimeTokens(context.Background(), "orders")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Valid() {
		t.Errorf("tokens of %d and %d bytes", len(got.Inspect), len(got.Replay))
	}
}

// TestProfileChangeRolls: a change of the trace profile makes the version's
// Secret again with the new history and changes the pods' annotation, so
// that the Deployment rolls; Restarts says so, for the fleet to record a
// rollout of the version onto itself. A Deployment made before slice 5 rolls
// once.
func TestProfileChangeRolls(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	s := spec("orders", 1, 2, false)
	f.apply(s)
	d := f.deployment("orders")
	if d.Spec.Template.Annotations[TracingAnnotation] != "all" {
		t.Fatalf("annotations = %v", d.Spec.Template.Annotations)
	}
	f.waitFor("the deployment in the cache", func() bool {
		live, err := f.o.deploys.Deployments(ns).Get(DeploymentName("orders"))
		return err == nil && live.Spec.Template.Annotations[TracingAnnotation] == "all"
	})

	// A new Factory, which has applied nothing yet, sees what changed.
	other := newFixture(t, Config{}, d)
	changed := s
	changed.Tracing = orchestrator.TraceOff
	if r := other.o.Restarts(changed); !strings.Contains(r, "trace profile") {
		t.Errorf("Restarts = %q", r)
	}
	if r := other.o.Restarts(s); r != "" {
		t.Errorf("Restarts of the same profile = %q", r)
	}
	old := d.DeepCopy()
	delete(old.Spec.Template.Annotations, TracingAnnotation)
	older := newFixture(t, Config{}, old)
	if r := older.o.Restarts(s); !strings.Contains(r, "message history") {
		t.Errorf("Restarts of a deployment made before slice 5 = %q", r)
	}

	// The Factory that applied it says so too, before it applies the change.
	if r := f.o.Restarts(changed); !strings.Contains(r, "trace profile") {
		t.Errorf("Restarts after an apply = %q", r)
	}
	if r := f.o.Restarts(s); r != "" {
		t.Errorf("Restarts of the applied profile = %q", r)
	}
	f.apply(changed)
	if got := f.deployment("orders").Spec.Template.Annotations[TracingAnnotation]; got != "off" {
		t.Errorf("annotation after the change = %q", got)
	}
	secret, err := f.client.CoreV1().Secrets(ns).Get(ctx, "aif-orders-v1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var config serviceConfig
	if err := json.Unmarshal(secret.Data["service.json"], &config); err != nil {
		t.Fatal(err)
	}
	if config.Channels == nil || config.Channels.History != nil {
		t.Errorf("the version's secret records %+v after profile off", config.Channels)
	}
}
