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
	sigsyaml "sigs.k8s.io/yaml"
)

const (
	// Namespace labels set by TenantReconciler.ensureNamespace.
	nsLabelRole = "runkora.io/role"
	// podLabelRole carries the same key on a pod. kora-agents sets it to
	// "sandbox" on the pods it provisions per run.
	podLabelRole   = "runkora.io/role"
	podRoleSandbox = "sandbox"
	nsLabelTenant  = "runkora.io/tenant"

	// opaRunAsUser is the OPA sidecar's uid. It must not be 1337: Istio exempts
	// that uid from traffic capture, so OPA's bundle poll would skip the mesh.
	opaRunAsUser int64 = 1001

	// Pod labels that activate the identity-proxy and OPA EnvoyFilters.
	podLabelOPAPolicy     = "runkora.io/opa-policy"
	podLabelIdentityProxy = "runkora.io/identity-proxy"

	// podLabelSpiffeService is matched by the kora-tenant-service
	// ClusterSPIFFEID, which issues spiffe://<td>/tenant/<ns>/service/<value>.
	// An MCP server pod needs it: kora's sidecars take their certificates from
	// SPIRE, so a pod with no registration has no mesh identity.
	podLabelSpiffeService = "spiffe.io/service"

	// Pod annotations: the tenant id the OPA sidecar reads through the downward
	// API, and the two Istio annotations that make the sidecar use SPIRE and
	// mount the shared sockets.
	podAnnotationTenantID        = "runkora.io/tenant-id"
	podAnnotationProxyConfig     = "proxy.istio.io/config"
	podAnnotationUserVolumeMount = "sidecar.istio.io/userVolumeMount"

	// Istio's per-pod istio-proxy resources, set on sandbox pods to pin the proxy.
	podAnnotationProxyCPU         = "sidecar.istio.io/proxyCPU"
	podAnnotationProxyCPULimit    = "sidecar.istio.io/proxyCPULimit"
	podAnnotationProxyMemory      = "sidecar.istio.io/proxyMemory"
	podAnnotationProxyMemoryLimit = "sidecar.istio.io/proxyMemoryLimit"

	spiffeSocketPath  = "unix:///run/secrets/workload-spiffe-uds/socket"
	spiffeSocketMount = "/run/secrets/workload-spiffe-uds"
	identityProxyMnt  = "/run/kora"

	// Named to override Istio's own emptyDir of this name, where istio-proxy
	// looks for an external SDS socket.
	volumeSpireSocket   = "workload-socket"
	volumeIdentityProxy = "id-proxy-sock"
	volumeOPAConfig     = "kora-opa-config"

	containerIdentityProxy = "identity-proxy"
	containerOPA           = "opa"
)

// InjectionConfig describes the containers the webhook adds to every tenant pod.
// Fixed at install time from the chart's identityProxy and opaGateway values.
type InjectionConfig struct {
	Standalone       *StandaloneInjection
	SystemNamespace  string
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
	IstioProxy    corev1.ResourceList
	IdentityProxy corev1.ResourceList
	OPA           corev1.ResourceList
}

// PodMutator injects kora enforcement dependencies before Istio injection.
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
		var server string
		server, err = m.mcpServerFor(ctx, pod, req.Namespace)
		if err != nil {
			return admission.Errored(http.StatusInternalServerError, err)
		}
		if err = m.injectTenant(ctx, mutated, tenantName, server, req.Namespace); err != nil {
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

// mcpServerFor names the MCPServer whose workload selector matches the pod, or
// "" when none does. The CR is the authority: a pod carrying the class label
// without a CR selecting it is injected and validated as an agent pod
// (docs/adr/2026-09-17-mcp-workload-class.md).
func (m *PodMutator) mcpServerFor(ctx context.Context, pod *corev1.Pod, namespace string) (string, error) {
	servers := &MCPServerList{}
	if err := m.Client.List(ctx, servers, client.InNamespace(namespace)); err != nil {
		return "", fmt.Errorf("list MCPServers in %q: %w", namespace, err)
	}
	for i := range servers.Items {
		if servers.Items[i].classifies(pod.Labels) {
			return servers.Items[i].Name, nil
		}
	}
	return "", nil
}

// mutate applies the injection to pod in place. It is idempotent so a
// reinvoked webhook produces the same pod.
//
// mcpServer names the MCPServer that selected this pod, empty for an agent pod.
// An MCP server pod gets the mesh certificate wiring and stops there:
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
		// Set by the pod itself, these would attach the EnvoyFilters this class
		// exists to keep off it.
		delete(pod.Labels, podLabelIdentityProxy)
		delete(pod.Labels, podLabelOPAPolicy)
	} else {
		pod.Labels[podLabelOPAPolicy] = labelEnabled
		pod.Labels[podLabelIdentityProxy] = labelEnabled
		pod.Annotations[podAnnotationTenantID] = tenantName
	}

	// kora's own containers below are overwritten by name. Istio's are not
	// kora's to overwrite, and a pod that declares them itself is trying to
	// stand in for the sidecar; refuse it rather than let it through.
	if name := preDeclaredIstioContainer(&pod.Spec); name != "" {
		return fmt.Errorf("pod declares its own %q container; Istio injects that", name)
	}

	for _, name := range m.Config.ImagePullSecrets {
		if !hasPullSecret(pod.Spec.ImagePullSecrets, name) {
			pod.Spec.ImagePullSecrets = append(pod.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: name})
		}
	}

	if err := m.injectNetwork(pod, mcpServer); err != nil {
		return err
	}
	if mcpServer != "" {
		return nil
	}

	for _, v := range policyVolumes() {
		ensureVolume(&pod.Spec, v)
	}
	idProxy, opa := m.policyContainers(pod)
	if m.Config.Standalone != nil {
		pod.Spec.InitContainers = slices.Insert(pod.Spec.InitContainers, 4, idProxy, opa)
		return nil
	}
	ensureNativeSidecar(&pod.Spec, idProxy)
	ensureNativeSidecar(&pod.Spec, opa)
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
	// A sandbox's egress is brokered: its NetworkPolicy admits DNS, the mesh,
	// identity, policy-service and the egress gateway, and nothing else. Handing
	// its identity-proxy a collector it cannot route to only buys export retries.
	otlpEndpoint := m.Config.OTLPEndpoint
	if pod.Labels[podLabelRole] == podRoleSandbox {
		otlpEndpoint = ""
	}
	idProxy, opa := m.identityProxyContainer(otlpEndpoint), m.opaContainer()
	if pod.Labels[podLabelRole] == podRoleSandbox {
		m.pinSandboxSidecars(pod, &idProxy, &opa)
	}
	if s := m.Config.Standalone; s != nil {
		idProxy.SecurityContext = restrictedContainerSecurityContext(1351)
		idProxy.VolumeMounts = append(idProxy.VolumeMounts[:1], s.ProxyMounts...)
		idProxy.Env = append(slices.DeleteFunc(idProxy.Env, func(e corev1.EnvVar) bool {
			return e.Name == "KORA_IDENTITY_SERVICE_URL" || e.Name == "SPIFFE_ENDPOINT_SOCKET"
		}), s.ProxyEnv...)
	}
	setGoMemLimit(&idProxy)
	setGoMemLimit(&opa)
	if m.Config.Standalone != nil {
		idProxy.RestartPolicy = new(corev1.ContainerRestartPolicyAlways)
		opa.RestartPolicy = new(corev1.ContainerRestartPolicyAlways)
	}
	return idProxy, opa
}

// pinSandboxSidecars sets a sandbox pod's sidecar requests equal to their limits, so the pod reserves what it can use.
func (m *PodMutator) pinSandboxSidecars(pod *corev1.Pod, idProxy, opa *corev1.Container) {
	pinned := m.Config.SandboxSidecars
	if len(pinned.IdentityProxy) > 0 {
		idProxy.Resources = pinnedResources(pinned.IdentityProxy)
	}
	if len(pinned.OPA) > 0 {
		opa.Resources = pinnedResources(pinned.OPA)
	}
	if cpu, ok := pinned.IstioProxy[corev1.ResourceCPU]; ok {
		pod.Annotations[podAnnotationProxyCPU] = cpu.String()
		pod.Annotations[podAnnotationProxyCPULimit] = cpu.String()
	}
	if mem, ok := pinned.IstioProxy[corev1.ResourceMemory]; ok {
		pod.Annotations[podAnnotationProxyMemory] = mem.String()
		pod.Annotations[podAnnotationProxyMemoryLimit] = mem.String()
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
			{Name: "KORA_IDENTITY_SERVICE_URL", Value: fmt.Sprintf("http://kora-identity.%s.svc.cluster.local", m.Config.SystemNamespace)},
			{Name: "SPIFFE_ENDPOINT_SOCKET", Value: spiffeSocketPath},
			{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: otlpEndpoint},
			{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: m.Config.OTLPProtocol},
			{Name: "KORA_SAMPLING_RATE", Value: m.Config.SamplingRate},
		}, podenv.Env()...),
		Ports:           []corev1.ContainerPort{{Name: "health", ContainerPort: 9090, Protocol: corev1.ProtocolTCP}},
		SecurityContext: restrictedContainerSecurityContext(1000),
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
			{Name: volumeSpireSocket, MountPath: spiffeSocketMount, ReadOnly: true},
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

// mergeProxyConfig sets the SPIRE certificate provider and in-mesh-only peer
// metadata headers on top of whatever proxy configuration the pod already carries.
// IN_MESH keeps pod details out of plain-HTTP calls that leave the mesh.
func mergeProxyConfig(existing string) (string, error) {
	cfg := map[string]any{}
	if existing != "" {
		if err := sigsyaml.Unmarshal([]byte(existing), &cfg); err != nil {
			return "", err
		}
	}
	if _, ok := cfg["holdApplicationUntilProxyStarts"]; !ok {
		cfg["holdApplicationUntilProxyStarts"] = true
	}
	meta, _ := cfg["proxyMetadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["PILOT_CERT_PROVIDER"] = "spire"
	meta["SPIFFE_ENDPOINT_SOCKET"] = spiffeSocketPath
	cfg["proxyMetadata"] = meta
	headers, _ := cfg["proxyHeaders"].(map[string]any)
	if headers == nil {
		headers = map[string]any{}
	}
	headers["metadataExchangeHeaders"] = map[string]any{"mode": "IN_MESH"}
	cfg["proxyHeaders"] = headers
	out, err := json.Marshal(cfg)
	return string(out), err
}

// mergeUserVolumeMounts adds the identity-proxy socket mount
// for istio-proxy to any mounts the pod already requests.
func mergeUserVolumeMounts(existing string) (string, error) {
	mounts := map[string]any{}
	if existing != "" {
		if err := json.Unmarshal([]byte(existing), &mounts); err != nil {
			return "", err
		}
	}
	mounts[volumeIdentityProxy] = map[string]any{"mountPath": identityProxyMnt}
	out, err := json.Marshal(mounts)
	return string(out), err
}

// ensureVolume sets a kora-owned volume by name, overwriting any pod-supplied
// definition of the same name. Every caller here is one of kora's own fixed
// volume names (workload-socket, id-proxy-sock, kora-opa-config): a tenant pod
// that pre-declares one of these itself must not get its definition kept, or the
// injected sidecar mounts an attacker-controlled volume instead of the real one.
func ensureVolume(spec *corev1.PodSpec, v corev1.Volume) {
	for i := range spec.Volumes {
		if spec.Volumes[i].Name == v.Name {
			spec.Volumes[i] = v
			return
		}
	}
	spec.Volumes = append(spec.Volumes, v)
}

// preDeclaredIstioContainer returns the first container or init container
// named like one Istio injects, or "" when there is none.
func preDeclaredIstioContainer(spec *corev1.PodSpec) string {
	for _, list := range [][]corev1.Container{spec.InitContainers, spec.Containers} {
		for _, c := range list {
			switch c.Name {
			case "istio-proxy", "istio-validation", "istio-init":
				return c.Name
			}
		}
	}
	return ""
}

// ensureNativeSidecar adds c as an init container that keeps running, which Kubernetes stops after the
// main containers (docs/adr/2026-09-04-enforcement-sidecar-injection-and-preflight.md, Amendment 3).
func ensureNativeSidecar(spec *corev1.PodSpec, c corev1.Container) {
	always := corev1.ContainerRestartPolicyAlways
	c.RestartPolicy = &always
	spec.Containers = slices.DeleteFunc(spec.Containers, func(x corev1.Container) bool { return x.Name == c.Name })
	for i := range spec.InitContainers {
		if spec.InitContainers[i].Name == c.Name {
			spec.InitContainers[i] = c
			return
		}
	}
	spec.InitContainers = append(spec.InitContainers, c)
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

func (m *PodMutator) injectTenant(ctx context.Context, mutated *corev1.Pod, tenantName, server, ns string) error {
	if m.Config.Standalone != nil && server == "" && mutated.Labels[podLabelMCPServer] != "" {
		return fmt.Errorf("unregistered MCP workload")
	}
	if err := m.mutate(mutated, tenantName, server); err != nil {
		return err
	}
	if m.Config.Standalone != nil && server != "" {
		if err := m.setMCPPort(ctx, mutated, ns, server); err != nil {
			return err
		}
	}

	return nil
}

func (m *PodMutator) injectNetwork(pod *corev1.Pod, mcpServer string) error {
	if s := m.Config.Standalone; s != nil {
		return s.inject(pod, mcpServer != "")
	}
	proxyCfg, err := mergeProxyConfig(pod.Annotations[podAnnotationProxyConfig])
	if err != nil {
		return fmt.Errorf("merge %s: %w", podAnnotationProxyConfig, err)
	}
	pod.Annotations[podAnnotationProxyConfig] = proxyCfg

	// istio-proxy mounts a volume of this name, which is how the sidecar reaches
	// the SPIFFE socket for its certificate. Both classes need it.
	ensureVolume(&pod.Spec, corev1.Volume{
		Name: volumeSpireSocket,
		VolumeSource: corev1.VolumeSource{
			CSI: &corev1.CSIVolumeSource{Driver: "csi.spiffe.io", ReadOnly: new(true)},
		},
	})

	if mcpServer == "" {
		mounts, err := mergeUserVolumeMounts(pod.Annotations[podAnnotationUserVolumeMount])
		if err != nil {
			return fmt.Errorf("merge %s: %w", podAnnotationUserVolumeMount, err)
		}
		pod.Annotations[podAnnotationUserVolumeMount] = mounts
	}

	return nil
}
