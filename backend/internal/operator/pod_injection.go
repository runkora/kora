package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/ports"
	"github.com/runkora/kora/backend/internal/platform/workloadassignment"
)

const (
	envoyProbePort    = 15021
	identityProbePort = ports.WorkloadReadiness
	labelEnabled      = "enabled"
	captureAnnotation = "runkora.io/capture"
	workloadBundle    = "kora-workload-bundle"
)

// PodInjection holds chart-rendered pod fragments. The webhook and
// system Deployments use the same native sidecars and volume definitions.
type PodInjection struct {
	Volumes     []corev1.Volume
	Bootstrap   []corev1.Container
	Agent       []corev1.Container
	Service     []corev1.Container
	ProxyEnv    []corev1.EnvVar
	ProxyMounts []corev1.VolumeMount
}

var errInvalidFragment = errors.New("invalid pod fragment")

func ParsePodInjection(raw string) (*PodInjection, error) {
	var s PodInjection
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, fmt.Errorf("decode pod fragments: %w", err)
	}
	validEnvoy := func(pair []corev1.Container) bool {
		return len(pair) == 2 && pair[0].Name == "kora-envoy-config" && pair[1].Name == "kora-envoy"
	}
	switch {
	case !validEnvoy(s.Agent):
		return nil, fmt.Errorf("%w: agent Envoy sidecars", errInvalidFragment)
	case !validEnvoy(s.Service):
		return nil, fmt.Errorf("%w: service Envoy sidecars", errInvalidFragment)
	case len(s.Bootstrap) != 2 || s.Bootstrap[0].Name != "kora-capture-check" || s.Bootstrap[1].Name != "workload-identity":
		return nil, fmt.Errorf("%w: bootstrap containers", errInvalidFragment)
	case len(s.Volumes) == 0:
		return nil, fmt.Errorf("%w: missing volumes", errInvalidFragment)
	case len(s.ProxyEnv) == 0:
		return nil, fmt.Errorf("%w: missing identity proxy environment", errInvalidFragment)
	case len(s.ProxyMounts) == 0:
		return nil, fmt.Errorf("%w: missing identity proxy mounts", errInvalidFragment)
	}
	return &s, nil
}

func (s *PodInjection) inject(pod *corev1.Pod, service bool) error {
	if pod.Spec.HostNetwork || (pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace) {
		return fmt.Errorf("workload requires private network and process namespaces")
	}
	for _, v := range pod.Spec.Volumes {
		if protectedVolume(v.Name) || isWorkloadSocket(v) {
			return fmt.Errorf("reserved volume %q", v.Name)
		}
	}
	if reason := validateRemaining(pod, 0); reason != "" {
		return fmt.Errorf("unsafe workload: %s", reason)
	}
	delete(pod.Annotations, "proxy.istio.io/config")
	delete(pod.Annotations, "traffic.sidecar.istio.io/excludeOutboundPorts")
	pod.Labels["sidecar.istio.io/inject"] = "false"
	pod.Annotations[captureAnnotation] = "agent"
	envoy := s.Agent
	if service {
		envoy = s.Service
		pod.Annotations[captureAnnotation] = "service"
	}
	pod.Spec.Volumes = append(pod.Spec.Volumes, s.Volumes...)
	pod.Spec.InitContainers = slices.Concat(s.Bootstrap, envoy, pod.Spec.InitContainers)
	return nil
}

func isWorkloadSocket(v corev1.Volume) bool { return v.CSI != nil && v.CSI.Driver == "csi.spiffe.io" }

func protectedVolume(name string) bool {
	switch name {
	case volumeSpireSocket, "kora-proof", "kora-bundle", "kora-sds", "kora-svid", "kora-envoy-config", "kora-envoy-admin", "kora-envoy-mcp", volumeIdentityProxy, volumeOPAConfig:
		return true
	}
	return false
}

func workloadCapabilities(sc *corev1.SecurityContext) string {
	if sc == nil || sc.Capabilities == nil || !slices.Contains(sc.Capabilities.Drop, "ALL") {
		return "workload containers must drop all capabilities"
	}
	if sc.Privileged != nil && *sc.Privileged {
		return "privileged workload container"
	}
	for _, capability := range sc.Capabilities.Add {
		if capability != "NET_BIND_SERVICE" {
			return "reserved workload capability"
		}
	}
	return ""
}

func untrustedContainer(c corev1.Container, podSC *corev1.PodSecurityContext, allowWorkloadUID bool) string {
	switch c.Name {
	case "kora-capture-check", "workload-identity", "kora-envoy", "kora-envoy-config", containerIdentityProxy, containerOPA, "istio-proxy", "istio-init", "istio-validation", "linkerd-proxy":
		return "reserved sidecar name"
	}
	for _, mount := range c.VolumeMounts {
		if protectedVolume(mount.Name) {
			return "reserved workload volume"
		}
	}
	sc := c.SecurityContext
	if reason := workloadCapabilities(sc); reason != "" {
		return reason
	}
	var uid *int64
	if podSC != nil {
		uid = podSC.RunAsUser
	}
	if sc.RunAsUser != nil {
		uid = sc.RunAsUser
	}
	if uid == nil {
		return "an explicit non-root UID is required"
	}
	if *uid == 100 && !allowWorkloadUID {
		return "reserved application UID"
	}
	switch *uid {
	case 0, 1200, 1350, 1351, 1370, opaRunAsUser:
		return "reserved workload UID"
	}
	return ""
}

func (v *PodValidator) rejectionReason(pod *corev1.Pod, ns *corev1.Namespace) string {
	s := v.Config.PodInjection
	if competingCapture(pod, ns) {
		return "competing mesh interception"
	}
	if pod.Spec.HostNetwork || (pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace) {
		return "invalid workload capture"
	}
	expected := s.Service
	volumes := s.Volumes
	mode := "service"
	if pod.Labels[podLabelMCPServer] == "" {
		if reason := agentAdmission(pod, ns); reason != "" {
			return reason
		}
		mode = "agent"
		m := PodMutator{Config: v.Config}
		id, opa := m.policyContainers(pod.DeepCopy())
		expected = slices.Concat(s.Agent, []corev1.Container{id, opa})
		volumes = slices.Concat(volumes, policyVolumes())
	} else if !serviceAdmission(pod) {
		return "invalid MCP workload"
	}
	if pod.Annotations[captureAnnotation] != mode {
		return "invalid workload capture mode"
	}
	if !volumesMatch(pod.Spec.Volumes, volumes) {
		return "unexpected workload credential volumes"
	}
	prefix := slices.Concat(s.Bootstrap, expected)
	if len(pod.Spec.InitContainers) < len(prefix) {
		return "missing workload initialization"
	}
	for i, want := range prefix {
		if !matchesBootstrap(pod.Spec.InitContainers[i], want) {
			return "unexpected workload initialization"
		}
	}
	return validateRemaining(pod, len(prefix))
}

func agentAdmission(pod *corev1.Pod, ns *corev1.Namespace) string {
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		return "agent account token must not be mounted"
	}
	if pod.Annotations[podAnnotationTenantID] == "" || pod.Annotations[podAnnotationTenantID] != ns.Labels[nsLabelTenant] {
		return "unexpected policy tenant"
	}
	if pod.Labels[podLabelRole] == podRoleSandbox {
		if pod.Spec.ServiceAccountName != "sandbox" {
			return "invalid sandbox account"
		}
	} else if pod.Spec.ServiceAccountName != "session-manager-pool" || pod.Labels[workloadassignment.PoolLabel] != "true" {
		return "invalid pool account"
	}
	for _, v := range pod.Spec.Volumes {
		if v.Projected == nil || v.Name == "kora-proof" {
			continue
		}
		for _, src := range v.Projected.Sources {
			if src.ServiceAccountToken != nil {
				return "additional service account token"
			}
		}
	}
	return ""
}

func serviceAdmission(pod *corev1.Pod) bool {
	return pod.Labels[podLabelSpiffeService] == pod.Labels[podLabelMCPServer] &&
		pod.Spec.ServiceAccountName != "sandbox" && pod.Spec.ServiceAccountName != "session-manager-pool" &&
		pod.Labels[podLabelRole] != podRoleSandbox && pod.Labels[workloadassignment.PoolLabel] == ""
}

func validateRemaining(pod *corev1.Pod, n int) string {
	for _, c := range pod.Spec.Containers {
		allowUID := c.Name == "session-manager" && pod.Spec.ServiceAccountName == "session-manager-pool" || c.Name == "sandbox-exec" && pod.Spec.ServiceAccountName == "sandbox"
		if reason := untrustedContainer(c, pod.Spec.SecurityContext, allowUID); reason != "" {
			return reason
		}
	}
	for _, c := range pod.Spec.InitContainers[n:] {
		if reason := untrustedContainer(c, pod.Spec.SecurityContext, false); reason != "" {
			return reason
		}
	}
	return ""
}

// Check the same Service and port at registry publication and pod admission.
// Redirecting either readiness probe to Envoy would block sidecar startup.
func mcpWorkloadPort(endpoint, namespace string) (int, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.ForceQuery || u.Scheme != schemeHTTP ||
		!integrations.InNamespaceService(u.Hostname(), namespace) || strings.HasSuffix(u.Host, ":") {
		return 0, ErrMCPServerWorkloadEndpoint
	}
	port, err := urlPort(u)
	if port == envoyProbePort || port == identityProbePort {
		return 0, fmt.Errorf("%w: port %d is reserved for readiness", ErrMCPServerWorkloadEndpoint, port)
	}
	if err != nil {
		return 0, ErrMCPServerWorkloadEndpoint
	}
	return port, nil
}

func (r *TenantReconciler) ensureWorkloadIdentity(ctx context.Context, tenant *KoraTenant) error {
	ns := tenantNamespace(tenant)
	if !spireIdentity {
		source := &corev1.ConfigMap{}
		if err := r.Get(ctx, client.ObjectKey{Name: workloadBundle, Namespace: systemNamespace}, source); err != nil {
			return fmt.Errorf("read workload bundle: %w", err)
		}
		if source.Data["bundle.pem"] == "" {
			return fmt.Errorf("missing public workload bundle")
		}
		dst := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: workloadBundle, Namespace: ns}}
		_, err := controllerutil.CreateOrPatch(ctx, r.Client, dst, func() error {
			if dst.Data == nil {
				dst.Data = map[string]string{}
			}
			dst.Data["bundle.pem"] = source.Data["bundle.pem"]
			return controllerutil.SetControllerReference(tenant, dst, r.Scheme)
		})
		if err != nil {
			return fmt.Errorf("project tenant workload bundle: %w", err)
		}
	}
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: ns}}
	_, err := controllerutil.CreateOrPatch(ctx, r.Client, sa, func() error {
		sa.AutomountServiceAccountToken = new(false)
		return controllerutil.SetControllerReference(tenant, sa, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("create sandbox service account: %w", err)
	}
	return nil
}

func competingCapture(pod *corev1.Pod, ns *corev1.Namespace) bool {
	return ns.Labels["istio.io/dataplane-mode"] == "ambient" || ns.Labels["istio-injection"] == labelEnabled || ns.Labels["istio.io/rev"] != "" || pod.Labels["istio.io/dataplane-mode"] == "ambient" || pod.Annotations["sidecar.istio.io/status"] != ""
}

func matchesBootstrap(got, want corev1.Container) bool {
	if !sameEnvironment(got.Env, want.Env) || len(got.EnvFrom) > 0 || !sameMounts(got.VolumeMounts, want.VolumeMounts) || got.Lifecycle != nil {
		return false
	}
	return got.Name == want.Name && got.Image == want.Image &&
		slices.Equal(got.Command, want.Command) && slices.Equal(got.Args, want.Args) &&
		want.SecurityContext != nil && want.SecurityContext.RunAsUser != nil &&
		reflect.DeepEqual(got.SecurityContext, want.SecurityContext) && reflect.DeepEqual(got.RestartPolicy, want.RestartPolicy) &&
		sameProbe(got.StartupProbe, want.StartupProbe) && sameProbe(got.LivenessProbe, want.LivenessProbe) && sameProbe(got.ReadinessProbe, want.ReadinessProbe)
}

func sameProbe(got, want *corev1.Probe) bool {
	if got == nil || want == nil {
		return got == want
	}
	return reflect.DeepEqual(probeDefaults(got), probeDefaults(want))
}

func probeDefaults(p *corev1.Probe) *corev1.Probe {
	result := p.DeepCopy()
	if result.TimeoutSeconds == 0 {
		result.TimeoutSeconds = 1
	}
	if result.SuccessThreshold == 0 {
		result.SuccessThreshold = 1
	}
	if result.PeriodSeconds == 0 {
		result.PeriodSeconds = 10
	}
	if result.FailureThreshold == 0 {
		result.FailureThreshold = 3
	}
	if result.HTTPGet != nil && result.HTTPGet.Scheme == "" {
		result.HTTPGet.Scheme = corev1.URISchemeHTTP
	}
	return result
}

// Normalize only defaults the API server adds after mutation.
func sameEnvironment(got, want []corev1.EnvVar) bool {
	return slices.EqualFunc(got, want, func(item, expected corev1.EnvVar) bool {
		if item.ValueFrom != nil && item.ValueFrom.FieldRef != nil && item.ValueFrom.FieldRef.APIVersion == "v1" {
			item.ValueFrom = item.ValueFrom.DeepCopy()
			item.ValueFrom.FieldRef.APIVersion = ""
		}
		return reflect.DeepEqual(item, expected)
	})
}

func sameMounts(got, want []corev1.VolumeMount) bool {
	return slices.EqualFunc(got, want, func(m, expected corev1.VolumeMount) bool {
		if m.MountPropagation != nil && *m.MountPropagation == corev1.MountPropagationNone {
			m.MountPropagation = nil
		}
		return reflect.DeepEqual(m, expected)
	})
}

func volumesMatch(volumes, expected []corev1.Volume) bool {
	for _, v := range volumes {
		if isWorkloadSocket(v) && (v.Name != volumeSpireSocket || !slices.ContainsFunc(expected, isWorkloadSocket)) {
			return false
		}
	}
	for _, want := range expected {
		i := slices.IndexFunc(volumes, func(v corev1.Volume) bool { return v.Name == want.Name })
		if i < 0 {
			return false
		}
		v := volumes[i].DeepCopy()
		if v.ConfigMap != nil && v.ConfigMap.DefaultMode != nil && *v.ConfigMap.DefaultMode == corev1.ConfigMapVolumeSourceDefaultMode {
			v.ConfigMap.DefaultMode = nil
		}
		if v.Projected != nil && v.Projected.DefaultMode != nil && *v.Projected.DefaultMode == corev1.ProjectedVolumeSourceDefaultMode {
			v.Projected.DefaultMode = nil
		}
		if !reflect.DeepEqual(*v, want) {
			return false
		}
	}
	return true
}
