package operator

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/workloadassignment"
)

func TestWorkloadAdmission(t *testing.T) {
	role := func(name string, uid int64) corev1.Container {
		return corev1.Container{Name: name, Image: "trusted", SecurityContext: restrictedContainerSecurityContext(uid)}
	}
	cfg := PodInjection{
		Bootstrap:   []corev1.Container{role("kora-capture-check", 1370), role("workload-identity", 1350)},
		Agent:       []corev1.Container{role("kora-envoy-config", 1200), role("kora-envoy", 1200)},
		Volumes:     []corev1.Volume{{Name: "kora-proof"}},
		ProxyEnv:    []corev1.EnvVar{{Name: "KORA_SVID_FILE", Value: "/leaf.pem"}},
		ProxyMounts: []corev1.VolumeMount{{Name: "kora-svid", MountPath: "/svid"}},
	}
	cfg.Service = cfg.Agent
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := testMutator()
	m.Config.PodInjection, err = ParsePodInjection(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParsePodInjection("{}"); err == nil {
		t.Fatal("accepted empty bootstrap")
	}
	for field, reason := range map[string]string{
		"Bootstrap": "bootstrap", "Agent": "agent", "Service": "service",
		"Volumes": "volumes", "ProxyEnv": "environment", "ProxyMounts": "mounts",
	} {
		var fragments map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fragments); err != nil {
			t.Fatal(err)
		}
		delete(fragments, field)
		broken, err := json.Marshal(fragments)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ParsePodInjection(string(broken)); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("missing %s: %v", field, err)
		}
	}
	p := sandboxLikePod()
	p.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	p.Spec.ServiceAccountName = "sandbox"
	p.Spec.AutomountServiceAccountToken = new(false)
	p.Spec.SecurityContext = &corev1.PodSecurityContext{RunAsUser: new(int64(100))}
	bad := p.DeepCopy()
	bad.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "kora-sds", MountPath: "/keys"}}
	if err = m.mutate(bad, "example", ""); err == nil {
		t.Fatal("accepted a key mount")
	}
	if err = m.mutate(p, "example", ""); err != nil {
		t.Fatal(err)
	}
	v := PodValidator{Config: m.Config}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{nsLabelTenant: "example"}}}
	if reason := v.rejectionReason(p, ns); reason != "" {
		t.Fatal(reason)
	}
	pool := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"runkora.io/pool": "true"}}, Spec: corev1.PodSpec{ServiceAccountName: "session-manager-pool", AutomountServiceAccountToken: new(false), Containers: []corev1.Container{role("session-manager", 100)}}}
	if err = m.mutate(pool, "example", ""); err != nil {
		t.Fatal(err)
	}
	for i := range pool.Spec.InitContainers {
		c := &pool.Spec.InitContainers[i]
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.FieldRef != nil {
				e.ValueFrom.FieldRef.APIVersion = "v1"
			}
		}
		for _, probe := range []*corev1.Probe{c.StartupProbe, c.ReadinessProbe, c.LivenessProbe} {
			if probe != nil {
				*probe = *probeDefaults(probe)
			}
		}
	}
	if reason := v.rejectionReason(pool, ns); reason != "" {
		t.Fatal(reason)
	}
	// ServiceAccount admission may have already mounted a default projection
	// in the application before the mutator attaches protected sidecars.
	service := &corev1.Pod{Spec: corev1.PodSpec{ServiceAccountName: "default", Containers: []corev1.Container{role("server", 10001)}, Volumes: []corev1.Volume{{Name: "kube-api-access-xxxxx", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token"}}}}}}}}}
	service.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "kube-api-access-xxxxx", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount", ReadOnly: true}}
	if err = m.mutate(service, "example", "tracker"); err != nil {
		t.Fatal(err)
	}
	if reason := v.rejectionReason(service, ns); reason != "" {
		t.Fatal(reason)
	}
	if len(service.Spec.InitContainers) != 4 {
		t.Fatal("unexpected MCP bootstrap")
	}
	service.Spec.InitContainers = append(service.Spec.InitContainers, role("opa", 10001))
	if reason := v.rejectionReason(service, ns); reason == "" {
		t.Fatal("accepted extra policy container")
	}

	if len(p.Spec.InitContainers) != 6 || p.Spec.InitContainers[4].Name != "identity-proxy" || p.Spec.InitContainers[5].Name != "opa" {
		t.Fatal("incorrect startup order")
	}
	for _, vol := range p.Spec.Volumes {
		if vol.CSI != nil {
			t.Fatal("unexpected CSI mount")
		}
	}
	for name, change := range map[string]func(*corev1.Pod){
		"extra SPIRE socket": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: volumeSpireSocket, VolumeSource: corev1.VolumeSource{CSI: &corev1.CSIVolumeSource{Driver: "csi.spiffe.io"}}})
		},
		"application SPIRE mount": func(p *corev1.Pod) {
			p.Spec.Containers[0].VolumeMounts = append(p.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: volumeSpireSocket, MountPath: "/socket"})
		},
		"privileged":  func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.Privileged = new(true) },
		"raw sockets": func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.Capabilities.Drop = nil },
		"network admin": func(p *corev1.Pod) {
			p.Spec.Containers[0].SecurityContext.Capabilities.Add = []corev1.Capability{"NET_ADMIN"}
		},
		"foreign capture":  func(p *corev1.Pod) { p.Annotations["sidecar.istio.io/status"] = "{}" },
		"reserved UID":     func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsUser = new(int64(1200)) },
		"missing check":    func(p *corev1.Pod) { p.Spec.InitContainers = p.Spec.InitContainers[1:] },
		"changed audience": func(p *corev1.Pod) { p.Spec.Volumes[0].Secret = &corev1.SecretVolumeSource{SecretName: "other"} },
		"changed environment": func(p *corev1.Pod) {
			p.Spec.InitContainers[1].Env = []corev1.EnvVar{{Name: "ISSUER_ADDR", Value: "other"}}
		},
		"identity image":  func(p *corev1.Pod) { p.Spec.InitContainers[4].Image = "untrusted" },
		"identity user":   func(p *corev1.Pod) { p.Spec.InitContainers[4].SecurityContext.RunAsUser = new(int64(100)) },
		"identity mounts": func(p *corev1.Pod) { p.Spec.InitContainers[4].VolumeMounts = nil },
		"policy args":     func(p *corev1.Pod) { p.Spec.InitContainers[5].Args = []string{"run"} },
		"policy volume":   func(p *corev1.Pod) { p.Spec.Volumes[2].ConfigMap.Name = "evil" },
		"policy tenant":   func(p *corev1.Pod) { p.Annotations[podAnnotationTenantID] = "evil" },
		"policy probe":    func(p *corev1.Pod) { p.Spec.InitContainers[5].StartupProbe = nil },
		"unexpected UID": func(p *corev1.Pod) {
			p.Spec.InitContainers = append(p.Spec.InitContainers, role("extra", 1350))
		},
		"additional container": func(p *corev1.Pod) { p.Spec.Containers = append(p.Spec.Containers, role("additional", 100)) },
		"reserved MCP mount": func(p *corev1.Pod) {
			p.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "kora-envoy-mcp", MountPath: "/mcp"}}
		},
		"api token":   func(p *corev1.Pod) { p.Spec.AutomountServiceAccountToken = new(true) },
		"wrong image": func(p *corev1.Pod) { p.Spec.InitContainers[0].Image = "other" },
		"wrong role":  func(p *corev1.Pod) { p.Annotations[captureAnnotation] = "service" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := p.DeepCopy()
			change(candidate)
			if v.rejectionReason(candidate, ns) == "" {
				t.Fatal("accepted invalid pod")
			}
		})
	}
}

func TestWorkloadTenant(t *testing.T) {
	scheme := NewScheme()
	tenant := &KoraTenant{ObjectMeta: metav1.ObjectMeta{Name: "a", UID: "tenant-uid"}}
	bundle := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: workloadBundle, Namespace: systemNamespace}, Data: map[string]string{"bundle.pem": "public", "other": "skip"}}
	r := &TenantReconciler{Scheme: scheme, Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(bundle).Build()}
	for range 2 {
		if err := r.ensureWorkloadIdentity(t.Context(), tenant); err != nil {
			t.Fatal(err)
		}
	}
	ns := tenantNamespace(tenant)
	projected := &corev1.ConfigMap{}
	if err := r.Get(t.Context(), client.ObjectKey{Name: workloadBundle, Namespace: ns}, projected); err != nil {
		t.Fatal(err)
	}
	if len(projected.Data) != 1 || projected.Data["bundle.pem"] != "public" {
		t.Fatal(projected.Data)
	}
	sa := &corev1.ServiceAccount{}
	if err := r.Get(t.Context(), client.ObjectKey{Name: "sandbox", Namespace: ns}, sa); err != nil {
		t.Fatal(err)
	}
	if sa.AutomountServiceAccountToken == nil || *sa.AutomountServiceAccountToken {
		t.Fatal("token mounting enabled")
	}
	if r.tenantNamespaceLabels(tenant)["istio-injection"] != "disabled" {
		t.Fatal("injection conflict")
	}
}

func TestWorkloadMCPInjection(t *testing.T) {
	m := testMutator()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{podLabelMCPServer: "tools"}}}
	if err := m.injectTenant(pod, "a", nil); err == nil {
		t.Fatal("accepted unregistered MCP label")
	}
	for _, port := range []string{"15021", "15022", "15023"} {
		server := &MCPServer{ObjectMeta: metav1.ObjectMeta{Name: "tools", Namespace: "tenant"}}
		server.Spec.Endpoint = "http://tools.tenant.svc:" + port
		pod := &corev1.Pod{}
		err := m.injectTenant(pod, "a", server)
		got := pod.Annotations["runkora.io/mcp-port"]
		if port == "15023" {
			if err != nil || got != port {
				t.Fatalf("allowed port %s: got %q, %v", port, got, err)
			}
		} else if err == nil || got != "" {
			t.Errorf("reserved port %s: got %q, %v", port, got, err)
		}
	}
}

func TestWorkloadTenantMeshConflict(t *testing.T) {
	tenant := marketTenant("example", true)
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: tenantNamespace(&tenant), Labels: map[string]string{"istio-injection": "enabled"}}}
	c := fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(ns, &tenant).WithStatusSubresource(&KoraTenant{}).Build()
	r := TenantReconciler{Client: c, Logger: logging.NewLoggerWithOutput(io.Discard)}
	key := client.ObjectKeyFromObject(&tenant)
	res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
	if err != nil || res.RequeueAfter == 0 {
		t.Fatalf("reconcile: %v, %v", res, err)
	}
	if err := c.Get(t.Context(), key, &tenant); err != nil {
		t.Fatal(err)
	}
	cond := meta.FindStatusCondition(tenant.Status.Conditions, ConditionNamespaceReady)
	if tenant.Status.Phase != TenantPhaseDegraded || cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != "CaptureConflict" {
		t.Fatalf("unexpected conflict status: %+v", tenant.Status)
	}
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(ns), ns); err != nil || ns.Labels["istio-injection"] != "enabled" {
		t.Fatalf("mesh owner changed: %v, %v", ns.Labels, err)
	}
}

func TestSPIREAdmissionRequiresLiveSandboxParent(t *testing.T) {
	tenant := marketTenant("example", true)
	tenant.UID = "tenant"
	pod := sandboxLikePod()
	pod.Labels["runkora.io/agent-slug"] = "example"
	pod.Labels["runkora.io/run-id"] = "1"
	pod.Spec.AutomountServiceAccountToken = new(false)
	pod.Spec.ServiceAccountName = "sandbox"
	pod.OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: "session", UID: "parent"}}
	parent := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: pod.Namespace, Name: "session", UID: "parent",
			Labels: map[string]string{"app": "example", "spiffe.io/agent": "example"},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "runkora.io/v1alpha1", Kind: "KoraTenant",
				Name: tenant.Name, UID: tenant.UID, Controller: new(true),
			}},
		},
		Spec: corev1.PodSpec{ServiceAccountName: "session-manager-pool"},
	}
	c := warmerTestClient(t, &tenant, parent)
	m := testMutator()
	if err := m.mutate(pod, tenant.Name, ""); err != nil {
		t.Fatal(err)
	}
	v := PodValidator{
		Config: m.Config, Client: c, Decoder: admission.NewDecoder(NewScheme()),
		Assignments: &workloadassignment.Resolver{Reader: c, Domain: spiffeid.RequireTrustDomainFromString("example.test")},
	}
	const scheduler = "system:serviceaccount:kora-system:kora-agents"
	if resp := v.Handle(t.Context(), podCreateRequest(t, pod, scheduler)); !resp.Allowed {
		t.Fatalf("valid sandbox denied: %v", resp.Result)
	}
	pod.OwnerReferences[0].UID = "replaced"
	if resp := v.Handle(t.Context(), podCreateRequest(t, pod, scheduler)); resp.Allowed || resp.Result.Code != 403 {
		t.Fatalf("expected stale parent denial: %+v", resp.Result)
	}
}
