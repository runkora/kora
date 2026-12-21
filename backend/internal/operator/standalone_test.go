package operator

import (
	"encoding/json"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"testing"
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
	p.Spec.SecurityContext = &corev1.PodSecurityContext{RunAsUser: new(int64(100))}
	bad := p.DeepCopy()
	bad.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "kora-sds", MountPath: "/keys"}}
	if err = m.mutate(bad, "example", ""); err == nil {
		t.Fatal("accepted a key mount")
	}
	if err = m.mutate(p, "example", ""); err != nil {
		t.Fatal(err)
	}
	v := PodValidator{Standalone: m.Config.Standalone}
	ns := &corev1.Namespace{}
	if reason := v.rejectionReason(p, ns); reason != "" {
		t.Fatal(reason)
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
