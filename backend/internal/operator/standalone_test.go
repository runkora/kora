package operator

import (
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestStandaloneAdmission(t *testing.T) {
	role := func(name string, uid int64) corev1.Container {
		return corev1.Container{Name: name, Image: "trusted", SecurityContext: restrictedContainerSecurityContext(uid)}
	}
	cfg := StandaloneInjection{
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
	m.Config.Standalone, err = ParseStandaloneInjection(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseStandaloneInjection("{}"); err == nil {
		t.Fatal("accepted empty bootstrap")
	}
	p := sandboxLikePod()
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
			p.Spec.InitContainers = append(p.Spec.InitContainers, corev1.Container{Name: "extra"})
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

func TestStandaloneTenant(t *testing.T) {
	prev := standalone
	standalone = true
	t.Cleanup(func() { standalone = prev })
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

func TestStandaloneMCPProbePorts(t *testing.T) {
	for _, port := range []string{"15021", "15022", "15023"} {
		server := &MCPServer{ObjectMeta: metav1.ObjectMeta{Name: "tools", Namespace: "tenant"}}
		server.Spec.Endpoint = "http://tools:" + port
		m := testMutator()
		m.Client = fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(server).Build()
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{}}}
		err := m.setMCPPort(t.Context(), pod, server.Namespace, server.Name)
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
