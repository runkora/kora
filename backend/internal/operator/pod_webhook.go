package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/runkora/kora/backend/internal/platform/observability/podenv"
	"github.com/runkora/kora/backend/internal/platform/probes"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const (
	// Namespace labels set by TenantReconciler.ensureNamespace.
	nsLabelRole = "runkora.io/role"
	// podLabelRole carries the same key on a pod. kora-agents sets it to
	// "sandbox" on the pods it provisions per run.
	podLabelRole   = "runkora.io/role"
	podRoleSandbox = "sandbox"
	nsLabelTenant  = "runkora.io/tenant"

	opaRunAsUser int64 = 1001

	podLabelSpiffeService = "spiffe.io/service"

	podAnnotationTenantID = "runkora.io/tenant-id"
	identityProxyMnt      = "/run/kora"

	volumeSpireSocket   = "workload-socket"
	volumeIdentityProxy = "id-proxy-sock"
	volumeOPAConfig     = "kora-opa-config"

	containerIdentityProxy = "identity-proxy"
	containerOPA           = "opa"
)

// InjectionConfig describes the containers the webhook adds to every tenant pod.
// Fixed at install time from the chart's identityProxy and opaGateway values.
type InjectionConfig struct {
	PodInjection     *PodInjection
	ImagePullSecrets []string

	// OTLPEndpoint is passed to the injected identity-proxy so it exports to
	// the same collector as the rest of the platform. Empty disables its export.
	OTLPEndpoint string
	// OTLPProtocol is passed alongside it as OTEL_EXPORTER_OTLP_PROTOCOL.
	OTLPProtocol string

	// SamplingRate is passed alongside it so the sidecar samples at the same
	// rate as the platform. Empty keeps the image's own default.
	SamplingRate string

	IdentityProxyImage      string
	IdentityProxyPullPolicy corev1.PullPolicy
	IdentityProxyResources  corev1.ResourceRequirements

	OPAImage      string
	OPAPullPolicy corev1.PullPolicy
	OPALogLevel   string
	OPAResources  corev1.ResourceRequirements

	// StartupProbeSeconds is how long a sidecar may take to start before its
	// startup probe restarts it. Zero uses probes.DefaultStartupSeconds.
	StartupProbeSeconds int

	// SandboxSidecars pins the sidecars on sandbox pods. An empty list keeps that sidecar's usual resources.
	SandboxSidecars SandboxSidecars
}

// SandboxSidecars holds each sandbox sidecar's resources, used as both its requests and its limits.
type SandboxSidecars struct {
	IdentityProxy corev1.ResourceList
	OPA           corev1.ResourceList
}

// PodMutator injects kora enforcement dependencies into tenant pods.
type PodMutator struct {
	Client  client.Client
	Decoder admission.Decoder
	Config  InjectionConfig
}

// Handle is called for every pod CREATE in a tenant namespace.
func (m *PodMutator) Handle(ctx context.Context, req admission.Request) admission.Response {
	pod := &corev1.Pod{}
	if err := m.Decoder.Decode(req, pod); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	ns := &corev1.Namespace{}
	if err := m.Client.Get(ctx, types.NamespacedName{Name: req.Namespace}, ns); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	if ns.Labels[nsLabelRole] != "tenant" {
		return admission.Allowed("not a tenant namespace")
	}
	tenantName := ns.Labels[nsLabelTenant]
	if tenantName == "" {
		return admission.Denied("tenant namespace is missing the runkora.io/tenant label")
	}

	warmer, err := isSandboxWarmer(ctx, m.Client, req, pod)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	mutated := pod.DeepCopy()
	if warmer {
		m.mutateWarmer(mutated)
	} else {
		var server *MCPServer
		server, err = m.mcpServerFor(ctx, pod, req.Namespace)
		if err != nil {
			return admission.Errored(http.StatusInternalServerError, err)
		}
		if err = m.injectTenant(mutated, tenantName, server); err != nil {
			return admission.Denied(err.Error())
		}
	}

	raw, err := json.Marshal(mutated)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	return admission.PatchResponseFromRaw(req.Object.Raw, raw)
}

// mutateWarmer prepares a sandbox image warmer. It only keeps an image on the node, so it
// gets the install's pull secrets and no sidecars (docs/adr/2026-10-03-sandbox-environments.md,
// Amendment 4). The caller has verified the pod with isSandboxWarmer.
func (m *PodMutator) mutateWarmer(pod *corev1.Pod) {
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations["sidecar.istio.io/inject"] = "false"
	for _, name := range m.Config.ImagePullSecrets {
		if !hasPullSecret(pod.Spec.ImagePullSecrets, name) {
			pod.Spec.ImagePullSecrets = append(pod.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: name})
		}
	}
}

// Use the same MCPServer snapshot to classify the pod and select the port.
// A pod label alone cannot grant the MCP workload class.
func (m *PodMutator) mcpServerFor(ctx context.Context, pod *corev1.Pod, namespace string) (*MCPServer, error) {
	servers := &MCPServerList{}
	if err := m.Client.List(ctx, servers, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list MCPServers in %q: %w", namespace, err)
	}
	for i := range servers.Items {
		if servers.Items[i].classifies(pod.Labels) {
			return &servers.Items[i], nil
		}
	}
	return nil, nil
}

// mutate injects enforcement in place. Admission rejects pods
// that already declare protected volumes or sidecars.
//
// mcpServer names the MCPServer that selected this pod, empty for an agent pod.
// An MCP server pod gets the workload identity and stops there:
// identity-proxy would overwrite the credential it authenticates to its own
// upstream with, and OPA governs agent egress, which it does not perform
// (docs/adr/2026-09-17-mcp-workload-class.md).
func (m *PodMutator) mutate(pod *corev1.Pod, tenantName, mcpServer string) error {
	if pod.Labels == nil {
		pod.Labels = map[string]string{}
	}
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	if mcpServer != "" {
		pod.Labels[podLabelMCPServer] = mcpServer
		pod.Labels[podLabelSpiffeService] = mcpServer
	} else {
		pod.Annotations[podAnnotationTenantID] = tenantName
	}

	for _, name := range m.Config.ImagePullSecrets {
		if !hasPullSecret(pod.Spec.ImagePullSecrets, name) {
			pod.Spec.ImagePullSecrets = append(pod.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: name})
		}
	}

	if err := m.Config.PodInjection.inject(pod, mcpServer != ""); err != nil {
		return err
	}
	if mcpServer != "" {
		return nil
	}

	pod.Spec.Volumes = append(pod.Spec.Volumes, policyVolumes()...)
	s := m.Config.PodInjection
	idProxy, opa := m.policyContainers(pod)
	pod.Spec.InitContainers = slices.Insert(pod.Spec.InitContainers, len(s.Bootstrap)+len(s.Agent), idProxy, opa)
	return nil
}

func policyVolumes() []corev1.Volume {
	return []corev1.Volume{
		{
			Name:         volumeIdentityProxy,
			VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
		},
		{
			Name: volumeOPAConfig,
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: "kora-opa-config"},
				},
			},
		},
	}
}

// Both admission phases derive the trusted containers from the install config.
func (m *PodMutator) policyContainers(pod *corev1.Pod) (corev1.Container, corev1.Container) {
	// A sandbox's egress is brokered: its NetworkPolicy admits DNS, workload identity,
	// identity, policy-service and the egress gateway, and nothing else. Handing
	// its identity-proxy a collector it cannot route to only buys export retries.
	otlpEndpoint := m.Config.OTLPEndpoint
	if pod.Labels[podLabelRole] == podRoleSandbox {
		otlpEndpoint = ""
	}
	idProxy, opa := m.identityProxyContainer(otlpEndpoint), m.opaContainer()
	if pod.Labels[podLabelRole] == podRoleSandbox {
		m.pinSandboxSidecars(&idProxy, &opa)
	}
	idProxy.VolumeMounts = append(idProxy.VolumeMounts, m.Config.PodInjection.ProxyMounts...)
	idProxy.Env = append(idProxy.Env, m.Config.PodInjection.ProxyEnv...)
	setGoMemLimit(&idProxy)
	setGoMemLimit(&opa)
	idProxy.RestartPolicy = new(corev1.ContainerRestartPolicyAlways)
	opa.RestartPolicy = new(corev1.ContainerRestartPolicyAlways)
	return idProxy, opa
}

// pinSandboxSidecars sets a sandbox pod's sidecar requests equal to their limits, so the pod reserves what it can use.
func (m *PodMutator) pinSandboxSidecars(idProxy, opa *corev1.Container) {
	pinned := m.Config.SandboxSidecars
	if len(pinned.IdentityProxy) > 0 {
		idProxy.Resources = pinnedResources(pinned.IdentityProxy)
	}
	if len(pinned.OPA) > 0 {
		opa.Resources = pinnedResources(pinned.OPA)
	}
}

// goMemLimitPercent is the share of a Go sidecar's memory limit set as its
// GOMEMLIMIT. The chart's kora.goMemLimitEnv helper uses the same share and rounding.
const goMemLimitPercent = 90

// setGoMemLimit sets a Go sidecar's GOMEMLIMIT from its memory limit, rounded
// up to whole bytes as Kubernetes does, then down. Go reads the CPU limit from the cgroup but not the memory limit.
func setGoMemLimit(c *corev1.Container) {
	limit, ok := c.Resources.Limits[corev1.ResourceMemory]
	if !ok {
		return
	}
	// Value rounds up to whole bytes. Splitting the product keeps it inside int64.
	v := limit.Value()
	bytes := v/100*goMemLimitPercent + v%100*goMemLimitPercent/100
	if bytes <= 0 {
		return
	}
	c.Env = append(c.Env, corev1.EnvVar{Name: "GOMEMLIMIT", Value: strconv.FormatInt(bytes, 10)})
}

func pinnedResources(l corev1.ResourceList) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{Requests: l.DeepCopy(), Limits: l.DeepCopy()}
}

func (m *PodMutator) identityProxyContainer(otlpEndpoint string) corev1.Container {
	return corev1.Container{
		Name:            containerIdentityProxy,
		Image:           m.Config.IdentityProxyImage,
		ImagePullPolicy: m.Config.IdentityProxyPullPolicy,
		Env: append([]corev1.EnvVar{
			{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: otlpEndpoint},
			{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: m.Config.OTLPProtocol},
			{Name: "KORA_SAMPLING_RATE", Value: m.Config.SamplingRate},
		}, podenv.Env()...),
		Ports:           []corev1.ContainerPort{{Name: "health", ContainerPort: 9090, Protocol: corev1.ProtocolTCP}},
		SecurityContext: restrictedContainerSecurityContext(1351),
		// Checked every second until the first success, so Ready is not held
		// back by the readiness period. The budget is the ceiling for a stuck container.
		StartupProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromInt32(9090)},
			},
			PeriodSeconds:    probes.StartupPeriodSeconds,
			TimeoutSeconds:   3,
			FailureThreshold: probes.StartupFailureThreshold(m.Config.StartupProbeSeconds),
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromInt32(9090)},
			},
			PeriodSeconds:    5,
			TimeoutSeconds:   3,
			FailureThreshold: 10,
		},
		Resources: m.Config.IdentityProxyResources,
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeIdentityProxy, MountPath: identityProxyMnt},
		},
	}
}

// opaContainer exposes the policy API only on loopback.
func (m *PodMutator) opaContainer() corev1.Container {
	return corev1.Container{
		Name:            containerOPA,
		Image:           m.Config.OPAImage,
		ImagePullPolicy: m.Config.OPAPullPolicy,
		Args: []string{
			"run", "--server",
			"--config-file=/config/config.yaml",
			"--addr=127.0.0.1:8181",
			// Binding to loopback only blocks other pods; the agent container
			// shares this pod's network namespace and can still reach 8181.
			// No policy defines system.authz.allow, so this denies every
			// request the loopback bind alone would let the agent make.
			"--authorization=basic",
			"--diagnostic-addr=0.0.0.0:8282",
			"--log-level=" + m.Config.OPALogLevel,
			"/config/authz.rego",
		},
		Env: []corev1.EnvVar{{
			Name: "KORA_TENANT_ID",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.annotations['" + podAnnotationTenantID + "']"},
			},
		}},
		Ports: []corev1.ContainerPort{
			{Name: "opa-grpc", ContainerPort: 9191, Protocol: corev1.ProtocolTCP},
			{Name: "opa-diag", ContainerPort: 8282, Protocol: corev1.ProtocolTCP},
		},
		SecurityContext: restrictedContainerSecurityContext(opaRunAsUser),
		// Checked every second until bundles load. The liveness probe restarts a
		// hung opa once this succeeds, so the budget only bounds a stuck start.
		StartupProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{Path: "/health?bundles=true", Port: intstr.FromInt32(8282)},
			},
			PeriodSeconds:    probes.StartupPeriodSeconds,
			FailureThreshold: probes.StartupFailureThreshold(m.Config.StartupProbeSeconds),
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{Path: "/health?bundles=true", Port: intstr.FromInt32(8282)},
			},
			PeriodSeconds:    5,
			FailureThreshold: 12,
		},
		LivenessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{Path: "/health", Port: intstr.FromInt32(8282)},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       10,
		},
		Resources: m.OPAResourcesOrDefault(),
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeOPAConfig, MountPath: "/config", ReadOnly: true},
		},
	}
}

// OPAResourcesOrDefault returns the configured OPA resources, or a small
// default that still satisfies a namespace LimitRange.
func (m *PodMutator) OPAResourcesOrDefault() corev1.ResourceRequirements {
	if len(m.Config.OPAResources.Requests) > 0 || len(m.Config.OPAResources.Limits) > 0 {
		return m.Config.OPAResources
	}
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{"cpu": resource.MustParse("50m"), "memory": resource.MustParse("64Mi")},
		Limits:   corev1.ResourceList{"cpu": resource.MustParse("250m"), "memory": resource.MustParse("128Mi")},
	}
}

func hasPullSecret(refs []corev1.LocalObjectReference, name string) bool {
	for _, r := range refs {
		if r.Name == name {
			return true
		}
	}
	return false
}

// restrictedContainerSecurityContext satisfies the restricted Pod Security
// Standard; the pod-level seccomp profile comes from the workload's own spec.
func restrictedContainerSecurityContext(uid int64) *corev1.SecurityContext {
	return &corev1.SecurityContext{
		RunAsNonRoot:             new(true),
		RunAsUser:                new(uid),
		AllowPrivilegeEscalation: new(false),
		ReadOnlyRootFilesystem:   new(true),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
}

func (m *PodMutator) injectTenant(pod *corev1.Pod, tenantName string, server *MCPServer) error {
	if server == nil {
		if pod.Labels[podLabelMCPServer] != "" {
			return fmt.Errorf("unregistered MCP workload")
		}
		return m.mutate(pod, tenantName, "")
	}
	if err := m.mutate(pod, tenantName, server.Name); err != nil {
		return err
	}
	port, err := mcpWorkloadPort(server.Spec.Endpoint, server.Namespace)
	if err != nil {
		return err
	}
	pod.Annotations["runkora.io/mcp-port"] = strconv.Itoa(port)
	return nil
}
