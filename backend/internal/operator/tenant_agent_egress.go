// Agent pod egress lockdown: the agent pod reaches only the platform services
// it needs. See docs/adr/2026-09-30-agent-pod-egress-lockdown.md.
package operator

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/ports"
)

// agentEgressName names both the NetworkPolicy and the Istio Sidecar.
const agentEgressName = "agent-egress"

// agentPodLabels select agent pods; kora-agents sets them on every one.
var agentPodLabels = map[string]string{"runkora.io/managed-agent": "true"}

// kubeDNSHost keeps a dedicated listener for DNS over TCP in the agent and sandbox Sidecars. Without it an agent pod's
// lookup goes to the blackhole cluster and a sandbox's tunnels to the egress gateway.
const kubeDNSHost = "kube-system/kube-dns.kube-system.svc.cluster.local"

// sidecarGVK is Istio's, which is not in the operator's scheme.
var sidecarGVK = schema.GroupVersionKind{Group: "networking.istio.io", Version: "v1", Kind: "Sidecar"}

// agentPlatformService is a system-namespace service an agent pod calls. The
// port is the container port, which is what a NetworkPolicy matches.
type agentPlatformService struct {
	app  string
	port int
}

var agentPlatformServices = []agentPlatformService{
	{app: "kora-identity", port: 8080},          // identity-proxy token exchange, OPA JWKS
	{app: "kora-agents", port: 8080},            // run events, state, summaries, sandbox provisioning
	{app: "kora-inference-gateway", port: 8081}, // model calls
	{app: "kora-tool-gateway", port: 8096},      // governed MCP servers
	{app: "kora-policy-service", port: 8083},    // OPA bundles
}

// AgentCollector is the OTLP collector agent pods export to: in the cluster
// (Namespace), or outside it at CIDRs, reached by Host through a ServiceEntry.
// Neither set opens nothing.
type AgentCollector struct {
	Namespace string
	Host      string
	Port      int
	CIDRs     []string
}

func (c AgentCollector) inCluster() bool { return c.Namespace != "" && c.Port != 0 }

func (c AgentCollector) external() bool {
	return !c.inCluster() && c.Host != "" && c.Port != 0 && len(c.CIDRs) > 0
}

// AgentEgressGateway is an Istio egress gateway in the system namespace that
// relays agent pods' TLS to an external Host without decrypting it. Agent pods
// reach only the gateway's pods (App, on container Port), never the host.
// Only local development sets one: kora-claude-egress for the Anthropic API in
// Claude subscription mode (docs/adr/2026-11-12-local-claude-subscription.md).
// An incomplete one opens nothing.
type AgentEgressGateway struct {
	Host string
	App  string
	Port int
}

func (g AgentEgressGateway) set() bool { return g.Host != "" && g.App != "" && g.Port != 0 }

// ensureAgentEgressPolicy reconciles the NetworkPolicy that limits agent pod
// egress to the platform services, the tenant's sandboxes, the collector and
// the egress gateway, when one is set.
func (r *TenantReconciler) ensureAgentEgressPolicy(ctx context.Context, tenant *KoraTenant) error {
	return r.ensureNetworkPolicy(ctx, tenant, agentEgressPolicy(tenantNamespace(tenant), tenant.Name, r.Collector, r.EgressGateway))
}

func agentEgressPolicy(ns, tenantName string, collector AgentCollector, gw AgentEgressGateway) *networkingv1.NetworkPolicy {
	egress := []networkingv1.NetworkPolicyEgressRule{
		{
			To: namespacePeer("kube-system", map[string]string{"k8s-app": "kube-dns"}),
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: new(corev1.ProtocolUDP), Port: portIntOrString(53)},
				{Protocol: new(corev1.ProtocolTCP), Port: portIntOrString(53)},
			},
		},
		{To: namespacePeer(istioNamespace, nil), Ports: tcpPort(15012)},
	}
	for _, svc := range agentPlatformServices {
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{
			To:    namespacePeer(systemNamespace, map[string]string{"app": svc.app}),
			Ports: tcpPort(svc.port),
		})
	}
	// No NamespaceSelector: the peer is this namespace's sandboxes only.
	egress = append(egress, networkingv1.NetworkPolicyEgressRule{
		To:    []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"runkora.io/role": "sandbox"}}}},
		Ports: tcpPort(ports.SandboxExecGRPC),
	})
	switch {
	case collector.inCluster():
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{
			To:    namespacePeer(collector.Namespace, nil),
			Ports: tcpPort(collector.Port),
		})
	case collector.external():
		peers := make([]networkingv1.NetworkPolicyPeer, 0, len(collector.CIDRs))
		for _, cidr := range collector.CIDRs {
			peers = append(peers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: cidr}})
		}
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{To: peers, Ports: tcpPort(collector.Port)})
	}
	if gw.set() {
		// The gateway's pods only: agent pods get no external address.
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{
			To:    namespacePeer(systemNamespace, map[string]string{"app": gw.App}),
			Ports: tcpPort(gw.Port),
		})
	}

	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: agentEgressName, Namespace: ns, Labels: tenantPolicyLabels(tenantName)},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: agentPodLabels},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      egress,
		},
	}
}

// ensureAgentEgressSidecar reconciles the Istio Sidecar that has the agent
// pod's Envoy refuse any other host at once, instead of the NetworkPolicy
// leaving the connection to time out.
func (r *TenantReconciler) ensureAgentEgressSidecar(ctx context.Context, tenant *KoraTenant) error {
	return r.ensureSidecar(ctx, agentEgressSidecar(tenantNamespace(tenant), tenant.Name, r.Collector, r.EgressGateway))
}

// ensureSidecar creates the Sidecar, or merge-patches an existing one so config changes reach existing tenants.
func (r *TenantReconciler) ensureSidecar(ctx context.Context, desired *unstructured.Unstructured) error {
	err := r.Create(ctx, desired)
	if err == nil || !apierrors.IsAlreadyExists(err) {
		return err
	}
	if err := r.Patch(ctx, desired, client.Merge, client.FieldOwner("kora-operator")); err != nil {
		return fmt.Errorf("patch Sidecar %q in %q: %w", desired.GetName(), desired.GetNamespace(), err)
	}
	return nil
}

func agentEgressSidecar(ns, tenantName string, collector AgentCollector, gw AgentEgressGateway) *unstructured.Unstructured {
	hosts := make([]any, 0, len(agentPlatformServices)+4)
	for _, svc := range agentPlatformServices {
		hosts = append(hosts, systemServiceHost(svc.app))
	}
	hosts = append(hosts, kubeDNSHost)
	switch {
	case collector.inCluster():
		hosts = append(hosts, collector.Namespace+"/*")
	case collector.external():
		// The install's ServiceEntry for the collector, in whichever namespace it lives.
		hosts = append(hosts, "*/"+collector.Host)
	}
	if gw.set() {
		// The install's ServiceEntry and VirtualService for the host, which send
		// it to the gateway, and the gateway's Service.
		hosts = append(hosts, systemNamespace+"/"+gw.Host, systemServiceHost(gw.App))
	}
	sidecar := tenantSidecar(ns, agentEgressName, tenantName, agentPodLabels, hosts)
	sidecar.Object["spec"].(map[string]any)["outboundTrafficPolicy"] = map[string]any{"mode": "REGISTRY_ONLY"}
	return sidecar
}

// tenantSidecar is an operator-owned Sidecar in a tenant namespace that limits the selected pods' Envoy to hosts.
func tenantSidecar(ns, name, tenantName string, selector map[string]string, hosts []any) *unstructured.Unstructured {
	sidecar := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns, "labels": toAnyMap(tenantPolicyLabels(tenantName))},
		"spec": map[string]any{
			"workloadSelector": map[string]any{"labels": toAnyMap(selector)},
			"egress":           []any{map[string]any{"hosts": hosts}},
		},
	}}
	sidecar.SetGroupVersionKind(sidecarGVK)
	return sidecar
}

// systemServiceHost is a Sidecar egress host for a system-namespace Service.
func systemServiceHost(app string) string {
	return fmt.Sprintf("%s/%s.%s.svc.cluster.local", systemNamespace, app, systemNamespace)
}

func tenantPolicyLabels(tenantName string) map[string]string {
	return map[string]string{"app.kubernetes.io/managed-by": "kora-operator", "runkora.io/tenant": tenantName}
}

func namespacePeer(namespace string, pods map[string]string) []networkingv1.NetworkPolicyPeer {
	peer := networkingv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": namespace}},
	}
	if pods != nil {
		peer.PodSelector = &metav1.LabelSelector{MatchLabels: pods}
	}
	return []networkingv1.NetworkPolicyPeer{peer}
}

func tcpPort(port int) []networkingv1.NetworkPolicyPort {
	return []networkingv1.NetworkPolicyPort{{Protocol: new(corev1.ProtocolTCP), Port: portIntOrString(port)}}
}
