// Agent pod egress lockdown: the agent pod reaches only the platform services
// it needs. See docs/adr/2026-09-30-agent-pod-egress-lockdown.md.
package operator

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/runkora/kora/backend/internal/platform/ports"
)

// agentEgressName names the agent NetworkPolicy.
const agentEgressName = "agent-egress"

// agentPodLabels select agent pods; kora-agents sets them on every one.
var agentPodLabels = map[string]string{"runkora.io/managed-agent": "true"}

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
	{app: "kora-skills-service", port: 8098},    // the files of a run's skills
}

// AgentCollector is the OTLP collector agent pods export to: in the cluster
// (Namespace), or outside it at CIDRs.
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

// ensureAgentEgressPolicy reconciles the NetworkPolicy that limits agent pod
// egress to the platform services, the tenant's sandboxes and the collector.
func (r *TenantReconciler) ensureAgentEgressPolicy(ctx context.Context, tenant *KoraTenant) error {
	return r.ensureNetworkPolicy(ctx, tenant, agentEgressPolicy(tenantNamespace(tenant), tenant.Name, r.Collector))
}

func bootstrapEgress() networkingv1.NetworkPolicyEgressRule {
	return networkingv1.NetworkPolicyEgressRule{To: namespacePeer(systemNamespace, map[string]string{"app.kubernetes.io/name": "kora-workload-identity"}), Ports: tcpPort(8443)}
}

func agentEgressPolicy(ns, tenantName string, collector AgentCollector) *networkingv1.NetworkPolicy {
	egress := []networkingv1.NetworkPolicyEgressRule{
		{
			To: namespacePeer("kube-system", map[string]string{"k8s-app": "kube-dns"}),
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: new(corev1.ProtocolUDP), Port: portIntOrString(53)},
				{Protocol: new(corev1.ProtocolTCP), Port: portIntOrString(53)},
			},
		},
	}
	if !spireIdentity {
		egress = append(egress, bootstrapEgress())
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

	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: agentEgressName, Namespace: ns, Labels: tenantPolicyLabels(tenantName)},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: agentPodLabels},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      egress,
		},
	}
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
