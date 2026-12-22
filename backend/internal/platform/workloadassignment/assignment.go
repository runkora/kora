// Package workloadassignment derives a SPIFFE ID from a pod and its live owners.
package workloadassignment

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	poolName     = "session-manager-pool"
	sandbox      = "sandbox"
	agentLabel   = "spiffe.io/agent"
	serviceLabel = "spiffe.io/service"
	roleLabel    = "runkora.io/role"
	// PoolLabel marks an unbound session manager.
	PoolLabel      = "runkora.io/pool"
	componentLabel = "spiffe.io/component"
)

// ErrDenied indicates a missing or invalid workload assignment.
var ErrDenied = errors.New("workload identity denied")

// Resolver reads current assignments directly from the Kubernetes API.
// Admission supplies a tenant pod. The issuer also verifies system deployments.
type Resolver struct {
	Reader          client.Reader
	Domain          spiffeid.TrustDomain
	SystemNamespace string
	Gateway         string
}

// A missing object invalidates the assignment. Transport and API errors
// remain distinguishable from a negative attestation.
func (a Resolver) read(ctx context.Context, key client.ObjectKey, obj client.Object) error {
	err := a.Reader.Get(ctx, key, obj)
	if apierrors.IsNotFound(err) {
		return ErrDenied
	}
	if err != nil {
		return fmt.Errorf("read %T: %w", obj, err)
	}
	return nil
}

// LivePod checks the UID of an existing pod before using its identity.
func (a Resolver) LivePod(ctx context.Context, key client.ObjectKey, uid types.UID) (*v1.Pod, error) {
	p := &v1.Pod{}
	if err := a.read(ctx, key, p); err != nil {
		return nil, err
	}
	if uid == "" || p.UID != uid || p.DeletionTimestamp != nil || p.Status.Phase == v1.PodFailed || p.Status.Phase == v1.PodSucceeded {
		return nil, ErrDenied
	}
	return p, nil
}

// Resolve requires a single workload role, an active tenant and live controller UIDs.
func (a Resolver) Resolve(ctx context.Context, p *v1.Pod) (spiffeid.ID, error) {
	var empty spiffeid.ID
	l := p.Labels
	n := 0
	for _, key := range []string{componentLabel, agentLabel, serviceLabel, PoolLabel} {
		if _, ok := l[key]; ok {
			n++
		}
	}
	if l[roleLabel] == sandbox {
		n++
	}
	if n != 1 {
		return empty, ErrDenied
	}
	if p.Namespace == a.SystemNamespace {
		c := l[componentLabel]
		account := "kora-" + strings.TrimPrefix(c, "kora-")
		deployment := account
		if c == "ingress-gateway" {
			account = "kora-gateway"
			deployment = a.Gateway
		}
		if c == "" || p.Spec.ServiceAccountName != account {
			return empty, ErrDenied
		}
		if err := a.deployment(ctx, p, deployment); err != nil {
			return empty, err
		}
		return spiffeid.FromSegments(a.Domain, "system", c)
	}
	tenant, err := a.tenant(ctx, p.Namespace)
	if err != nil {
		return empty, err
	}
	return a.tenantID(ctx, p, tenant)
}

func (a Resolver) tenant(ctx context.Context, namespace string) (*unstructured.Unstructured, error) {
	ns := &v1.Namespace{}
	if err := a.read(ctx, client.ObjectKey{Name: namespace}, ns); err != nil {
		return nil, fmt.Errorf("read namespace: %w", err)
	}
	name := ns.Labels["runkora.io/tenant"]
	if ns.DeletionTimestamp != nil || ns.Labels[roleLabel] != "tenant" || name == "" {
		return nil, ErrDenied
	}
	t := &unstructured.Unstructured{}
	t.SetGroupVersionKind(schema.GroupVersionKind{Group: "runkora.io", Version: "v1alpha1", Kind: "KoraTenant"})
	if err := a.read(ctx, client.ObjectKey{Name: name}, t); err != nil {
		return nil, fmt.Errorf("read tenant: %w", err)
	}
	nsName, _, err := unstructured.NestedString(t.Object, "spec", "namespace")
	if err != nil {
		return nil, ErrDenied
	}
	if nsName == "" {
		nsName = "kora-tenant-" + name
	}
	active, _, err := unstructured.NestedBool(t.Object, "spec", "active")
	if err != nil || !active || t.GetDeletionTimestamp() != nil || nsName != namespace {
		return nil, ErrDenied
	}
	return t, nil
}

func (a Resolver) tenantID(ctx context.Context, p *v1.Pod, t meta.Object) (spiffeid.ID, error) {
	l, account := p.Labels, p.Spec.ServiceAccountName
	id := func(path ...string) (spiffeid.ID, error) {
		return spiffeid.FromSegments(a.Domain, append([]string{"tenant", p.Namespace}, path...)...)
	}
	switch {
	case l[PoolLabel] == "true" && account == poolName:
		if err := a.deployment(ctx, p, poolName); err != nil {
			return spiffeid.ID{}, err
		}
		return id("pool", p.Name)
	case boundTo(p, l[agentLabel], t):
		return id("agent", l[agentLabel])
	case l[serviceLabel] != "":
		if err := a.mcpDeployment(ctx, p, l[serviceLabel]); err != nil {
			return spiffeid.ID{}, err
		}
		return id("service", l[serviceLabel])
	case l[roleLabel] == sandbox && account == sandbox:
		if err := a.validParent(ctx, p, t); err != nil {
			return spiffeid.ID{}, err
		}
		return id("agent", l["runkora.io/agent-slug"], sandbox, l["runkora.io/run-id"])
	}
	return spiffeid.ID{}, ErrDenied
}

// The registered selector, not a naming convention, binds a tenant service
// to its Deployment. Require the live controller templates to match as well.
func (a Resolver) mcpDeployment(ctx context.Context, p *v1.Pod, name string) error {
	account := p.Spec.ServiceAccountName
	if account == sandbox || account == poolName || p.Labels["runkora.io/mcp-server"] != name {
		return ErrDenied
	}
	srv := &unstructured.Unstructured{}
	srv.SetGroupVersionKind(schema.GroupVersionKind{Group: "runkora.io", Version: "v1alpha1", Kind: "MCPServer"})
	if err := a.read(ctx, client.ObjectKey{Namespace: p.Namespace, Name: name}, srv); err != nil {
		return err
	}
	if srv.GetDeletionTimestamp() != nil {
		return ErrDenied
	}
	match, _, err := unstructured.NestedStringMap(srv.Object, "spec", "workload", "selector")
	if err != nil || len(match) == 0 {
		return ErrDenied
	}
	selector := labels.SelectorFromSet(match)
	matches := func(template v1.PodTemplateSpec) bool {
		return selector.Matches(labels.Set(template.Labels)) && cmp.Or(template.Spec.ServiceAccountName, "default") == account
	}
	rs, dep, err := a.owners(ctx, p)
	if err != nil {
		return err
	}
	if !selector.Matches(labels.Set(p.Labels)) || !matches(rs.Spec.Template) || !matches(dep.Spec.Template) {
		return ErrDenied
	}
	return nil
}

func boundTo(p *v1.Pod, slug string, t meta.Object) bool {
	ref := meta.GetControllerOf(p)
	return slug != "" && p.Spec.ServiceAccountName == poolName && p.Labels[agentLabel] == slug && p.Labels["app"] == slug &&
		ref != nil && ref.APIVersion == "runkora.io/v1alpha1" && ref.Kind == "KoraTenant" && ref.Name == t.GetName() && ref.UID == t.GetUID()
}

func (a Resolver) validParent(ctx context.Context, p *v1.Pod, t meta.Object) error {
	if run := p.Labels["runkora.io/run-id"]; run == "" || p.Name != "sandbox-"+run || len(p.OwnerReferences) != 1 {
		return ErrDenied
	}
	ref := p.OwnerReferences[0]
	if ref.Kind != "Pod" || ref.APIVersion != "v1" {
		return ErrDenied
	}
	parent, err := a.LivePod(ctx, client.ObjectKey{Namespace: p.Namespace, Name: ref.Name}, ref.UID)
	if err != nil {
		return err
	}
	if !boundTo(parent, p.Labels["runkora.io/agent-slug"], t) {
		return ErrDenied
	}
	return nil
}

func (a Resolver) deployment(ctx context.Context, p *v1.Pod, name string) error {
	_, dep, err := a.owners(ctx, p)
	if err != nil {
		return err
	}
	matches := dep.Name == name || name == "kora-tool-gateway" && dep.Name == "kora-tool-gateway-publisher"
	if !matches || dep.Spec.Template.Spec.ServiceAccountName != p.Spec.ServiceAccountName {
		return ErrDenied
	}
	return nil
}

func (a Resolver) owners(ctx context.Context, p *v1.Pod) (*appsv1.ReplicaSet, *appsv1.Deployment, error) {
	rs := &appsv1.ReplicaSet{}
	dep := &appsv1.Deployment{}
	if err := a.controller(ctx, p, "ReplicaSet", rs); err != nil {
		return nil, nil, err
	}
	if err := a.controller(ctx, rs, "Deployment", dep); err != nil {
		return nil, nil, err
	}
	return rs, dep, nil
}

func (a Resolver) controller(ctx context.Context, obj meta.Object, kind string, out client.Object) error {
	ref := meta.GetControllerOf(obj)
	if ref == nil || ref.APIVersion != "apps/v1" || ref.Kind != kind {
		return ErrDenied
	}
	if err := a.read(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: ref.Name}, out); err != nil {
		return err
	}
	if out.GetUID() != ref.UID || out.GetDeletionTimestamp() != nil {
		return ErrDenied
	}
	return nil
}
