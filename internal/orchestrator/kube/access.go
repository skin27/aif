package kube

import (
	"context"
	"errors"
	"fmt"
	"strings"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Permission is one verb on one kind of resource in the namespace.
type Permission struct {
	Group       string
	Resource    string
	Subresource string
	Verb        string
}

func (p Permission) String() string {
	r := p.Resource
	if p.Subresource != "" {
		r += "/" + p.Subresource
	}
	if p.Group != "" {
		r += "." + p.Group
	}
	return p.Verb + " " + r
}

// Needed is what the Factory does in its namespace: watch and apply
// Deployments, watch pods (and, with proxy, reach their monitor port
// through the API server), make and delete the Secrets of versions, and make
// and update NetworkPolicies.
func Needed(proxy bool) []Permission {
	var out []Permission
	add := func(group, resource, sub string, verbs ...string) {
		for _, v := range verbs {
			out = append(out, Permission{Group: group, Resource: resource, Subresource: sub, Verb: v})
		}
	}
	add("apps", "deployments", "", "get", "list", "watch", "create", "patch", "delete")
	add("", "pods", "", "get", "list", "watch")
	if proxy {
		add("", "pods", "proxy", "get")
	}
	add("", "secrets", "", "get", "list", "create", "delete")
	add("networking.k8s.io", "networkpolicies", "", "get", "list", "create", "update", "delete")
	return out
}

// CheckAccess asks the API server, with SelfSubjectAccessReviews, whether
// the Factory may do what it needs in the namespace. An API server that
// cannot be reached, and every permission that is missing, are an error
// that names them.
func CheckAccess(ctx context.Context, client kubernetes.Interface, namespace string, needed []Permission) error {
	var missing []string
	for _, p := range needed {
		review := &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: namespace, Group: p.Group, Resource: p.Resource, Subresource: p.Subresource, Verb: p.Verb,
			},
		}}
		got, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("the Kubernetes API server cannot be asked what the Factory may do (is it reachable?): %w", err)
		}
		if !got.Status.Allowed {
			missing = append(missing, p.String())
		}
	}
	if len(missing) > 0 {
		return errors.New("the Factory's role in namespace " + namespace + " lacks these permissions: " + strings.Join(missing, ", "))
	}
	return nil
}
