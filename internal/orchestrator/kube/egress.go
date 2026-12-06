package kube

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/skin27/aif/internal/orchestrator"
)

// EgressPolicyName is the name of the egress NetworkPolicy of an
// integration.
func EgressPolicyName(id string) string { return "aif-" + id + "-egress" }

// DNS, which every runtime may reach: it resolves the names of its grants.
// The cluster's DNS pods, as kube-dns and CoreDNS are labelled, in
// kube-system, on port 53.
const (
	dnsPort           = 53
	dnsNamespaceLabel = "kubernetes.io/metadata.name"
	dnsNamespace      = "kube-system"
	dnsPodLabel       = "k8s-app"
	dnsPodName        = "kube-dns"
)

// RenderEgressPolicy renders the egress NetworkPolicy of an integration: its
// pods may reach the cluster's DNS (the kube-dns pods in kube-system, port
// 53), and the ports of its net.connect grants on any address, and nothing
// else. ports are those ports, sorted; version is the version last applied,
// for its label. A cluster whose DNS pods are labelled otherwise needs a
// policy of its own that admits them.
//
// Hosts are enforced by DIF's sandbox, not by the network: a NetworkPolicy
// selects addresses, and a granted host name says nothing about where DNS
// points it. So the policy limits the ports only, and DIF limits the hosts
// on them. What it adds is that a runtime cannot reach a port no grant
// names, even through a step that does not do what it declared.
func RenderEgressPolicy(namespace, id string, version int, ports []int32) *networkingv1.NetworkPolicy {
	tcp, udp := corev1.ProtocolTCP, corev1.ProtocolUDP
	dns := intstr.FromInt32(dnsPort)
	rules := []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{dnsNamespaceLabel: dnsNamespace}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{dnsPodLabel: dnsPodName}},
		}},
		Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dns}, {Protocol: &tcp, Port: &dns}},
	}}
	if len(ports) > 0 {
		granted := make([]networkingv1.NetworkPolicyPort, 0, len(ports))
		for _, p := range ports {
			port := intstr.FromInt32(p)
			granted = append(granted, networkingv1.NetworkPolicyPort{Protocol: &tcp, Port: &port})
		}
		rules = append(rules, networkingv1.NetworkPolicyEgressRule{Ports: granted})
	}
	return &networkingv1.NetworkPolicy{
		TypeMeta: metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      EgressPolicyName(id),
			Namespace: namespace,
			Labels:    labels(id, version),
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: selector(id)},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      rules,
		},
	}
}

// egressPorts are the ports the egress policy of an integration opens: of
// the net.connect grants of every version that is in use (that pods run,
// that the Deployment names, the one applied last) and whose grants this
// Factory knows. During a rollout the pods of the version being replaced
// keep reaching their ports; once they are gone, the next look closes them.
// The caller holds the integration's turn.
func (o *Orchestrator) egressPorts(id string) ([]int32, error) {
	used, err := o.usedVersions(id)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	var ports []int32
	for v, p := range o.grantPorts[id] {
		if used[v] {
			ports = append(ports, p...)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports), nil
}

// ensureEgress makes or updates the egress NetworkPolicy of an integration.
// Like the ingress policy it is created and updated, never patched. The
// caller holds the integration's turn.
func (o *Orchestrator) ensureEgress(ctx context.Context, id string) error {
	ports, err := o.egressPorts(id)
	if err != nil {
		return fmt.Errorf("the versions of %s in use: %w", id, err)
	}
	o.mu.Lock()
	version := o.applied[id]
	o.mu.Unlock()
	want := RenderEgressPolicy(o.cfg.Namespace, id, version, ports)
	key := strconv.Itoa(version) + fmt.Sprint(ports)
	o.mu.Lock()
	done := o.egress[id] == key
	if learned := o.learned[id]; !done && learned != nil {
		// What was there when the Factory started, read without a request.
		done = equality.Semantic.DeepEqual(learned.Spec, want.Spec) && equality.Semantic.DeepEqual(learned.Labels, want.Labels)
		delete(o.learned, id)
		if done {
			o.egress[id] = key
		}
	}
	o.mu.Unlock()
	if done {
		return nil
	}
	policies := o.cfg.Client.NetworkingV1().NetworkPolicies(o.cfg.Namespace)
	have, err := policies.Get(ctx, want.Name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		if _, err := policies.Create(ctx, want, metav1.CreateOptions{FieldManager: FieldManager}); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create network policy %s: %w", want.Name, refusal(err))
		}
	case err != nil:
		return fmt.Errorf("read network policy %s: %w", want.Name, err)
	case !equality.Semantic.DeepEqual(have.Spec, want.Spec) || !equality.Semantic.DeepEqual(have.Labels, want.Labels):
		have.Spec, have.Labels = want.Spec, want.Labels
		if _, err := policies.Update(ctx, have, metav1.UpdateOptions{FieldManager: FieldManager}); err != nil {
			return fmt.Errorf("update network policy %s: %w", want.Name, refusal(err))
		}
	}
	o.mu.Lock()
	o.egress[id] = key
	o.mu.Unlock()
	return nil
}

// recordGrants remembers the ports of the net.connect grants of a version.
func (o *Orchestrator) recordGrants(spec orchestrator.Spec) {
	o.mu.Lock()
	defer o.mu.Unlock()
	byVersion := o.grantPorts[spec.IntegrationID]
	if byVersion == nil {
		byVersion = make(map[int][]int32)
		o.grantPorts[spec.IntegrationID] = byVersion
	}
	byVersion[spec.Version] = orchestrator.ConnectPorts(spec.Grants)
}
