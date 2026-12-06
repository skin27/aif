package kube

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtimetest"
)

// reachGrants are the grants of api/fixtures/reach.dil, from the recording of
// DIF's validation of it.
func reachGrants(t *testing.T) []orchestrator.Grant {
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

func TestSecretGrantsTheManifest(t *testing.T) {
	s := spec("reach", 1, 1, true)
	s.Grants = reachGrants(t)
	secret, err := RenderSecret(ns, s)
	if err != nil {
		t.Fatal(err)
	}
	var config serviceConfig
	if err := json.Unmarshal(secret.Data["service.json"], &config); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"env":         {"DIF_TRUSTSTORE_PASSWORD"},
		"fs.read":     {"security/outbound-truststore.p12"},
		"fs.write":    {"out/rates"},
		"net.connect": {"api.example.com:443"},
	}
	if !reflect.DeepEqual(config.Permissions, want) {
		t.Errorf("permissions = %v, want %v", config.Permissions, want)
	}
	if !sandboxed(secret) {
		t.Error("a rendered Secret does not count as sandboxed")
	}
	d, err := RenderDeployment(ns, "dif:dev", s)
	if err != nil {
		t.Fatal(err)
	}
	if args := d.Spec.Template.Spec.Containers[0].Args; !slices.Contains(args, "--sandbox") {
		t.Errorf("args = %v, want --sandbox", args)
	}

	// Nothing granted is a sandbox that grants nothing.
	empty, err := RenderSecret(ns, spec("ticker", 1, 1, true))
	if err != nil {
		t.Fatal(err)
	}
	if !sandboxed(empty) {
		t.Errorf("service.json without grants = %s, want empty permissions", empty.Data["service.json"])
	}
}

// A Secret and a Deployment made before the sandbox: the fleet hears that
// the pods are replaced, and the Secret is made again with the grants.
func TestUpgradeToTheSandbox(t *testing.T) {
	s := spec("orders", 2, 1, false)
	s.Grants = []orchestrator.Grant{{Kind: "net.connect", Target: "api.example.com:443"}}
	legacy, err := RenderSecret(ns, s)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Data["service.json"] = []byte(`{"files":["/etc/dif/integration.dil"],"monitorAddress":"0.0.0.0:9090","shutdownTimeout":"25s"}`)
	if sandboxed(legacy) {
		t.Fatal("a Secret without permissions counts as sandboxed")
	}
	old := newFixture(t, Config{})
	old.apply(s)
	d := old.deployment("orders")
	d.Spec.Template.Spec.Containers[0].Args = []string{"run", "--config", "/etc/dif/service.json"}
	d.Annotations[SpecHashAnnotation] = "of-slice-4"

	f := newFixture(t, Config{}, legacy, d)
	if got := f.o.Restarts(s); got != "the runtime now runs in DIF's sandbox" {
		t.Errorf("Restarts = %q", got)
	}
	f.apply(s)
	got, err := f.client.CoreV1().Secrets(ns).Get(context.Background(), SecretName("orders", 2), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !sandboxed(got) {
		t.Errorf("service.json after the apply = %s", got.Data["service.json"])
	}
	if f.actions("delete", "secrets") != 1 {
		t.Errorf("deleted %d secrets, want the one made before the sandbox", f.actions("delete", "secrets"))
	}
	if args := f.deployment("orders").Spec.Template.Spec.Containers[0].Args; !slices.Contains(args, "--sandbox") {
		t.Errorf("args after the apply = %v", args)
	}
}

// A version applied before its grants were known is applied again with
// them: its Secret is made again, and its pods are replaced.
func TestGrantsLearnedLater(t *testing.T) {
	f := newFixture(t, Config{})
	s := spec("orders", 1, 1, false)
	f.apply(s)
	before := f.deployment("orders").Spec.Template.Annotations[GrantsAnnotation]
	s.Grants = []orchestrator.Grant{{Kind: "fs.write", Target: "out"}}
	f.apply(s)
	secret, err := f.client.CoreV1().Secrets(ns).Get(context.Background(), SecretName("orders", 1), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := secretGrants(secret); key != ConfigKey(s.Grants, s.Tracing) {
		t.Errorf("service.json = %s", secret.Data["service.json"])
	}
	if after := f.deployment("orders").Spec.Template.Annotations[GrantsAnnotation]; after == before || after != GrantsHash(s.Grants) {
		t.Errorf("grants annotation %q, then %q", before, after)
	}
}

// A Factory that starts again in the middle of a rollout learns the grants
// of the versions that run from their Secrets: the old version's ports stay
// open until its pods are gone.
func TestEgressAfterARestartMidRollout(t *testing.T) {
	v1, v2 := spec("orders", 1, 1, false), spec("orders", 2, 1, false)
	v1.Grants = []orchestrator.Grant{{Kind: "net.connect", Target: "api.example.com:443"}}
	v2.Grants = []orchestrator.Grant{{Kind: "net.connect", Target: "db.example.com:5432"}}
	s1, err := RenderSecret(ns, v1)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := RenderSecret(ns, v2)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, Config{}, s1, s2, RenderTokenSecret(ns, "orders", orchestrator.NewTokens()), runningPod("orders", "aif-orders-a", 1, "10.0.0.7", t0, 0))
	f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 })
	f.apply(v2)
	np, err := f.client.NetworkingV1().NetworkPolicies(ns).Get(context.Background(), EgressPolicyName("orders"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var ports []int
	for _, rule := range np.Spec.Egress[1:] {
		for _, p := range rule.Ports {
			ports = append(ports, p.Port.IntValue())
		}
	}
	if !reflect.DeepEqual(ports, []int{443, 5432}) {
		t.Errorf("ports after a restart mid-rollout = %v", ports)
	}
	if f.actions("create", "secrets") != 0 {
		t.Error("a Secret that exists with its grants was made again")
	}
}

// The egress policy opens DNS and the ports of the net.connect grants of the
// versions that run: during a rollout both, after it the new one's.
func TestEgressFollowsTheVersionsThatRun(t *testing.T) {
	f := newFixture(t, Config{})
	ctx := context.Background()
	ports := func() []int32 {
		t.Helper()
		np, err := f.client.NetworkingV1().NetworkPolicies(ns).Get(ctx, EgressPolicyName("orders"), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if np.Spec.PolicyTypes[0] != "Egress" || len(np.Spec.Egress) == 0 || np.Spec.Egress[0].Ports[0].Port.IntValue() != dnsPort {
			t.Fatalf("egress policy = %+v", np.Spec)
		}
		var out []int32
		for _, rule := range np.Spec.Egress[1:] {
			for _, p := range rule.Ports {
				out = append(out, int32(p.Port.IntValue()))
			}
		}
		return out
	}
	v1 := spec("orders", 1, 1, false)
	v1.Grants = []orchestrator.Grant{{Kind: "net.connect", Target: "api.example.com:443"}, {Kind: "fs.write", Target: "out"}}
	f.apply(v1)
	if got := ports(); !reflect.DeepEqual(got, []int32{443}) {
		t.Errorf("ports of v1 = %v", got)
	}
	pods := f.client.CoreV1().Pods(ns)
	if _, err := pods.Create(ctx, runningPod("orders", "aif-orders-a", 1, "10.0.0.7", t0, 0), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.instances("orders", func(in []orchestrator.Instance) bool { return len(in) == 1 })

	v2 := spec("orders", 2, 1, false)
	v2.Grants = []orchestrator.Grant{{Kind: "net.connect", Target: "db.example.com:5432"}}
	f.apply(v2)
	if got := ports(); !reflect.DeepEqual(got, []int32{443, 5432}) {
		t.Errorf("ports during the rollout = %v", got)
	}

	if err := pods.Delete(ctx, "aif-orders-a", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the port of v1 closed", func() bool { return reflect.DeepEqual(ports(), []int32{5432}) })

	// Nothing granted: DNS only.
	v3 := spec("orders", 3, 1, false)
	f.apply(v3)
	f.waitFor("DNS only", func() bool { return len(ports()) == 0 })
}
