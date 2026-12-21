// Package workloadidentity issues SPIFFE certificates for live Kubernetes workloads.
package workloadidentity

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	appsv1 "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	audience       = "runkora.io/workload-identity"
	poolName       = "session-manager-pool"
	sandbox        = "sandbox"
	agentLabel     = "spiffe.io/agent"
	serviceLabel   = "spiffe.io/service"
	roleLabel      = "runkora.io/role"
	poolLabel      = "runkora.io/pool"
	componentLabel = "spiffe.io/component"
)

var errDenied = errors.New("workload identity denied")

type attestor struct {
	api     client.WithWatch
	domain  spiffeid.TrustDomain
	system  string
	gateway string
}

// A missing object invalidates the assignment. Transport and API errors
// remain distinguishable from a negative attestation.
func (a attestor) read(ctx context.Context, key client.ObjectKey, obj client.Object) error {
	err := a.api.Get(ctx, key, obj)
	if apierrors.IsNotFound(err) {
		return errDenied
	}
	if err != nil {
		return fmt.Errorf("read %T: %w", obj, err)
	}
	return nil
}

func (a attestor) authenticate(ctx context.Context, proof string) (*v1.Pod, error) {
	review := &auth.TokenReview{Spec: auth.TokenReviewSpec{Token: proof, Audiences: []string{audience}}}
	if err := a.api.Create(ctx, review); err != nil {
		// An API error can echo even a truncated bearer proof.
		return nil, errors.New("token review unavailable")
	}
	status := review.Status
	// Rejected tokens can carry an authenticator error. Never log that field.
	if status.Error != "" || !status.Authenticated || !slices.Equal(status.Audiences, []string{audience}) {
		return nil, errDenied
	}
	user := status.User
	parts := strings.Split(user.Username, ":")
	uid, names := user.Extra["authentication.kubernetes.io/pod-uid"], user.Extra["authentication.kubernetes.io/pod-name"]
	if len(parts) != 4 || parts[0] != "system" || parts[1] != "serviceaccount" || len(uid) != 1 || len(names) != 1 || uid[0] == "" {
		return nil, errDenied
	}
	p := &v1.Pod{}
	if err := a.read(ctx, client.ObjectKey{Namespace: parts[2], Name: names[0]}, p); err != nil {
		return nil, fmt.Errorf("read workload: %w", err)
	}
	if !live(p, types.UID(uid[0])) || p.Spec.ServiceAccountName != parts[3] || !isolated(p) {
		return nil, errDenied
	}
	return p, nil
}

// Wait only for an already issued pool identity. A watch event wakes the
// request but never authorizes issuance: the proof and assignment are read again.
func (a attestor) attest(ctx context.Context, proof string, wait time.Duration) (spiffeid.ID, error) {
	p, err := a.authenticate(ctx, proof)
	if err != nil {
		return spiffeid.ID{}, err
	}
	id, err := a.assignment(ctx, p)
	if err != nil || wait <= 0 || p.Labels[poolLabel] != "true" {
		return id, err
	}
	err = a.awaitChange(ctx, p, wait)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return spiffeid.ID{}, nil
	}
	if err != nil {
		return spiffeid.ID{}, err
	}
	return a.attest(ctx, proof, 0)
}

func (a attestor) awaitChange(ctx context.Context, p *v1.Pod, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	w, err := a.api.Watch(ctx, &v1.PodList{}, client.InNamespace(p.Namespace), client.MatchingFields{"metadata.name": p.Name},
		&client.ListOptions{Raw: &meta.ListOptions{ResourceVersion: p.ResourceVersion}})
	if err != nil {
		return fmt.Errorf("watch pool bind: %w", err)
	}
	defer w.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e, ok := <-w.ResultChan():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !ok || e.Type == watch.Error {
				return errors.New("pool watch interrupted")
			}
			if e.Type == watch.Deleted {
				return errDenied
			}
			if obj, ok := e.Object.(*v1.Pod); ok && (obj.UID != p.UID || obj.Labels[poolLabel] != "true") {
				return nil
			}
		}
	}
}

func live(p *v1.Pod, uid types.UID) bool {
	return p.UID == uid && p.DeletionTimestamp == nil && p.Status.Phase != v1.PodFailed && p.Status.Phase != v1.PodSucceeded
}

// Check the admitted pod, including any volumes added by other mutating webhooks.
func isolated(p *v1.Pod) bool {
	if p.Spec.HostNetwork || p.Spec.HostPID || (p.Spec.ShareProcessNamespace != nil && *p.Spec.ShareProcessNamespace) || len(p.Spec.EphemeralContainers) > 0 {
		return false
	}
	helper := false
	for _, c := range slices.Concat(p.Spec.InitContainers, p.Spec.Containers) {
		if isHelper(c) {
			helper = true
			continue
		}
		for _, m := range c.VolumeMounts {
			if m.Name == "kora-proof" || m.Name == "kora-sds" && c.Name != "kora-envoy" || m.Name == "kora-svid" && c.Name != "identity-proxy" {
				return false
			}
		}
	}
	return helper && privateProof(p.Spec.Volumes)
}

func privateProof(volumes []v1.Volume) bool {
	for _, v := range volumes {
		if v.Projected == nil || v.Name == "kora-proof" {
			continue
		}
		for _, source := range v.Projected.Sources {
			if t := source.ServiceAccountToken; t != nil && t.Audience == audience {
				return false
			}
		}
	}
	return true
}

func (a attestor) assignment(ctx context.Context, p *v1.Pod) (spiffeid.ID, error) {
	var empty spiffeid.ID
	l := p.Labels
	n := 0
	for _, key := range []string{componentLabel, agentLabel, serviceLabel, poolLabel} {
		if _, ok := l[key]; ok {
			n++
		}
	}
	if l[roleLabel] == sandbox {
		n++
	}
	if n != 1 {
		return empty, errDenied
	}
	if p.Namespace == a.system {
		c := l[componentLabel]
		account := "kora-" + strings.TrimPrefix(c, "kora-")
		deployment := account
		if c == "ingress-gateway" {
			account = "kora-gateway"
			deployment = a.gateway
		}
		if c == "" || p.Spec.ServiceAccountName != account {
			return empty, errDenied
		}
		if err := a.deployment(ctx, p, deployment); err != nil {
			return empty, err
		}
		return spiffeid.FromSegments(a.domain, "system", c)
	}
	tenant, err := a.tenant(ctx, p.Namespace)
	if err != nil {
		return empty, err
	}
	return a.tenantID(ctx, p, tenant)
}

func (a attestor) tenant(ctx context.Context, namespace string) (*unstructured.Unstructured, error) {
	ns := &v1.Namespace{}
	if err := a.read(ctx, client.ObjectKey{Name: namespace}, ns); err != nil {
		return nil, fmt.Errorf("read namespace: %w", err)
	}
	name := ns.Labels["runkora.io/tenant"]
	if ns.DeletionTimestamp != nil || ns.Labels[roleLabel] != "tenant" || name == "" {
		return nil, errDenied
	}
	t := &unstructured.Unstructured{}
	t.SetGroupVersionKind(schema.GroupVersionKind{Group: "runkora.io", Version: "v1alpha1", Kind: "KoraTenant"})
	if err := a.read(ctx, client.ObjectKey{Name: name}, t); err != nil {
		return nil, fmt.Errorf("read tenant: %w", err)
	}
	nsName, _, err := unstructured.NestedString(t.Object, "spec", "namespace")
	if err != nil {
		return nil, errDenied
	}
	if nsName == "" {
		nsName = "kora-tenant-" + name
	}
	active, _, err := unstructured.NestedBool(t.Object, "spec", "active")
	if err != nil || !active || t.GetDeletionTimestamp() != nil || nsName != namespace {
		return nil, errDenied
	}
	return t, nil
}

func (a attestor) tenantID(ctx context.Context, p *v1.Pod, t meta.Object) (spiffeid.ID, error) {
	l, account := p.Labels, p.Spec.ServiceAccountName
	id := func(path ...string) (spiffeid.ID, error) {
		return spiffeid.FromSegments(a.domain, append([]string{"tenant", p.Namespace}, path...)...)
	}
	switch {
	case l[poolLabel] == "true" && account == poolName:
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
	return spiffeid.ID{}, errDenied
}

// The registered selector, not a naming convention, binds a tenant service
// to its Deployment. Require the live controller templates to match as well.
func (a attestor) mcpDeployment(ctx context.Context, p *v1.Pod, name string) error {
	account := p.Spec.ServiceAccountName
	if account == sandbox || account == poolName || p.Labels["runkora.io/mcp-server"] != name {
		return errDenied
	}
	srv := &unstructured.Unstructured{}
	srv.SetGroupVersionKind(schema.GroupVersionKind{Group: "runkora.io", Version: "v1alpha1", Kind: "MCPServer"})
	if err := a.read(ctx, client.ObjectKey{Namespace: p.Namespace, Name: name}, srv); err != nil {
		return err
	}
	if srv.GetDeletionTimestamp() != nil {
		return errDenied
	}
	match, _, err := unstructured.NestedStringMap(srv.Object, "spec", "workload", "selector")
	if err != nil || len(match) == 0 {
		return errDenied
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
		return errDenied
	}
	return nil
}

func boundTo(p *v1.Pod, slug string, t meta.Object) bool {
	ref := meta.GetControllerOf(p)
	return slug != "" && p.Spec.ServiceAccountName == poolName && p.Labels[agentLabel] == slug && p.Labels["app"] == slug &&
		ref != nil && ref.APIVersion == "runkora.io/v1alpha1" && ref.Kind == "KoraTenant" && ref.Name == t.GetName() && ref.UID == t.GetUID()
}

func (a attestor) validParent(ctx context.Context, p *v1.Pod, t meta.Object) error {
	if run := p.Labels["runkora.io/run-id"]; run == "" || p.Name != "sandbox-"+run || len(p.OwnerReferences) != 1 {
		return errDenied
	}
	ref := p.OwnerReferences[0]
	if ref.Kind != "Pod" || ref.APIVersion != "v1" {
		return errDenied
	}
	parent := &v1.Pod{}
	if err := a.read(ctx, client.ObjectKey{Namespace: p.Namespace, Name: ref.Name}, parent); err != nil {
		return err
	}
	if !live(parent, ref.UID) || !boundTo(parent, p.Labels["runkora.io/agent-slug"], t) {
		return errDenied
	}
	return nil
}

func (a attestor) deployment(ctx context.Context, p *v1.Pod, name string) error {
	_, dep, err := a.owners(ctx, p)
	if err != nil {
		return err
	}
	matches := dep.Name == name || name == "kora-tool-gateway" && dep.Name == "kora-tool-gateway-publisher"
	if !matches || dep.Spec.Template.Spec.ServiceAccountName != p.Spec.ServiceAccountName {
		return errDenied
	}
	return nil
}

func (a attestor) owners(ctx context.Context, p *v1.Pod) (*appsv1.ReplicaSet, *appsv1.Deployment, error) {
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

func (a attestor) controller(ctx context.Context, obj meta.Object, kind string, out client.Object) error {
	ref := meta.GetControllerOf(obj)
	if ref == nil || ref.APIVersion != "apps/v1" || ref.Kind != kind {
		return errDenied
	}
	if err := a.read(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: ref.Name}, out); err != nil {
		return err
	}
	if out.GetUID() != ref.UID || out.GetDeletionTimestamp() != nil {
		return errDenied
	}
	return nil
}

func isHelper(c v1.Container) bool {
	return c.Name == "workload-identity" && slices.Equal(c.Command, []string{"/app/kora", "helper"}) && c.SecurityContext != nil && c.SecurityContext.RunAsUser != nil && *c.SecurityContext.RunAsUser == 1350
}
