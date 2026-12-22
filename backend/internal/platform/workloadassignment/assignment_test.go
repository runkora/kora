package workloadassignment

import (
	"testing"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRegisteredMCPDeployment(t *testing.T) {
	srv := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "runkora.io/v1alpha1", "kind": "MCPServer", "metadata": map[string]any{"name": "tracker", "namespace": "demo"}, "spec": map[string]any{"workload": map[string]any{"selector": map[string]any{"app": "tracker-mcp"}}}}}
	tmpl := v1.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{"app": "tracker-mcp"}}}
	dep := &appsv1.Deployment{ObjectMeta: meta.ObjectMeta{Name: "tracker-mcp", Namespace: "demo", UID: "dep"}, Spec: appsv1.DeploymentSpec{Template: tmpl}}
	rs := &appsv1.ReplicaSet{ObjectMeta: meta.ObjectMeta{Name: "tracker-rs", Namespace: "demo", UID: "rs", OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(dep, appsv1.SchemeGroupVersion.WithKind("Deployment"))}}, Spec: appsv1.ReplicaSetSpec{Template: tmpl}}
	p := &v1.Pod{ObjectMeta: meta.ObjectMeta{Namespace: "demo", Labels: map[string]string{"app": "tracker-mcp", "runkora.io/mcp-server": "tracker", serviceLabel: "tracker"}, OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))}}, Spec: v1.PodSpec{ServiceAccountName: "default"}}
	a := Resolver{Reader: fake.NewClientBuilder().WithObjects(srv, dep, rs).Build(), Domain: spiffeid.RequireTrustDomainFromString("example.test")}
	if id, err := a.tenantID(t.Context(), p, nil); err != nil || id.String() != "spiffe://example.test/tenant/demo/service/tracker" {
		t.Fatalf("attest: %s %v", id, err)
	}
	for name, change := range map[string]func(*v1.Pod){
		"controller":   func(p *v1.Pod) { p.OwnerReferences[0].UID = "stale" },
		"selector":     func(p *v1.Pod) { delete(p.Labels, "app") },
		"account":      func(p *v1.Pod) { p.Spec.ServiceAccountName = "other" },
		"registration": func(p *v1.Pod) { p.Labels[serviceLabel] = "other"; p.Labels["runkora.io/mcp-server"] = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := p.DeepCopy()
			change(bad)
			if _, err := a.tenantID(t.Context(), bad, nil); err == nil {
				t.Fatal("accepted unauthorized pod")
			}
		})
	}
}
