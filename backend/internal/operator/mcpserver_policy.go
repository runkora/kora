// MCP workload classification and the policies that front an MCP server.
//
// An MCPServer naming its serving pods makes them a workload class of their
// own: the pod webhook skips the identity-proxy and OPA an agent pod requires,
// and the policies below admit the tool-gateway and nothing else. See
// docs/adr/2026-09-17-mcp-workload-class.md.
package operator

import (
	"fmt"
	"net/url"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// podLabelMCPServer marks a pod the webhook matched to an MCPServer. The
	// webhook sets it from the CR; a pod that carries it without a matching CR
	// is denied admission.
	podLabelMCPServer = "runkora.io/mcp-server"

	// mcpToolGatewayApp is the tool-gateway pod label, set by its chart.
	mcpToolGatewayApp = "kora-tool-gateway"
)

// classifies reports whether this MCPServer names pods, and if so whether the
// given pod labels match. A CR without a workload selector classifies nothing.
func (m *MCPServer) classifies(podLabels map[string]string) bool {
	if m.Spec.Workload == nil || len(m.Spec.Workload.Selector) == 0 {
		return false
	}
	for k, want := range m.Spec.Workload.Selector {
		if podLabels[k] != want {
			return false
		}
	}
	return true
}

// endpointPort is the TCP port the tool-gateway dials, taken from the endpoint
// URL and falling back to the scheme's default.
func (m *MCPServer) endpointPort() (int32, error) {
	u, err := url.Parse(m.Spec.Endpoint)
	if err != nil {
		return 0, fmt.Errorf("parse endpoint %q: %w", m.Spec.Endpoint, err)
	}
	n, err := urlPort(u)
	if err != nil {
		return 0, err
	}
	return int32(n), nil //nolint:gosec // urlPort bounds the port to 1-65535
}

// ingressPolicyName is the tenant-namespace policy admitting the gateway.
func (m *MCPServer) ingressPolicyName() string { return "mcp-" + m.Name + "-allow-tool-gateway" }

// managedPolicyLabels mark a policy as generated for one MCPServer.
func (m *MCPServer) managedPolicyLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": "kora-operator",
		"runkora.io/mcp-server":        m.Name,
		"runkora.io/mcp-server-ns":     m.Namespace,
	}
}

// ingressPolicy admits the tool gateway to the serving port.
func (m *MCPServer) ingressPolicy(port int32) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      m.ingressPolicyName(),
			Namespace: m.Namespace,
			Labels:    m.managedPolicyLabels(),
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: m.Spec.Workload.Selector},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": systemNamespace},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"app": mcpToolGatewayApp},
					},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{
					Protocol: new(corev1.ProtocolTCP), Port: portIntOrString(int(port)),
				}},
			}},
		},
	}
}

func (m *MCPServer) workloadSpiffeID() string {
	return fmt.Sprintf("spiffe://%s/tenant/%s/service/%s", trustDomain, m.Namespace, m.Name)
}

const schemeHTTP = "http"

func urlPort(u *url.URL) (int, error) {
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("URL %q has an invalid port", u.String())
		}
		return n, nil
	}
	switch u.Scheme {
	case "https":
		return 443, nil
	case schemeHTTP:
		return 80, nil
	default:
		return 0, fmt.Errorf("URL %q has no port and scheme %q has no default", u.String(), u.Scheme)
	}
}
