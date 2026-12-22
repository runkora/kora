package operator

import (
	"slices"
	"strconv"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	"github.com/runkora/kora/backend/internal/platform/ports"
)

// allowedPorts lists every "namespace/app:port" the policy admits. An empty
// namespace is the policy's own; an empty app is any pod.
func allowedPorts(p *networkingv1.NetworkPolicy) []string {
	var out []string
	for _, rule := range p.Spec.Egress {
		for _, peer := range rule.To {
			ns, app := "", ""
			if peer.NamespaceSelector != nil {
				ns = peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]
			}
			if peer.IPBlock != nil {
				ns = peer.IPBlock.CIDR
			}
			if peer.PodSelector != nil {
				for k, v := range peer.PodSelector.MatchLabels {
					app = k + "=" + v
				}
			}
			for _, port := range rule.Ports {
				out = append(out, ns+"/"+app+":"+port.Port.String()+"/"+string(*port.Protocol))
			}
		}
	}
	slices.Sort(out)
	return out
}

func TestAgentEgressPolicy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		collector AgentCollector
		extra     []string
	}{
		{name: "no collector"},
		{name: "namespace without a port", collector: AgentCollector{Namespace: "observability"}},
		{name: "external collector without CIDRs", collector: AgentCollector{Host: "otel.example.com", Port: 4317}},
		{
			name:      "external collector",
			collector: AgentCollector{Host: "otel.example.com", Port: 4317, CIDRs: []string{"203.0.113.0/24", "198.51.100.7/32"}},
			extra:     []string{"203.0.113.0/24/:4317/TCP", "198.51.100.7/32/:4317/TCP"},
		},
		{
			name:      "in-cluster wins over CIDRs",
			collector: AgentCollector{Namespace: "observability", Host: "otel.observability.svc", Port: 4317, CIDRs: []string{"203.0.113.0/24"}},
			extra:     []string{"observability/:4317/TCP"},
		},
		{
			name:      "in-cluster collector",
			collector: AgentCollector{Namespace: "observability", Port: 4317},
			extra:     []string{"observability/:4317/TCP"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := agentEgressPolicy("kora-tenant-acme", "acme", tc.collector)

			if p.Spec.PodSelector.MatchLabels["runkora.io/managed-agent"] != "true" {
				t.Errorf("pod selector = %v, want agent pods", p.Spec.PodSelector.MatchLabels)
			}
			if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != networkingv1.PolicyTypeEgress {
				t.Errorf("policy types = %v, want Egress only", p.Spec.PolicyTypes)
			}
			want := append([]string{
				"kube-system/k8s-app=kube-dns:53/UDP",
				"kube-system/k8s-app=kube-dns:53/TCP",
				systemNamespace + "/app.kubernetes.io/name=kora-workload-identity:8443/TCP",
				systemNamespace + "/app=kora-identity:8080/TCP",
				systemNamespace + "/app=kora-agents:8080/TCP",
				systemNamespace + "/app=kora-inference-gateway:8081/TCP",
				systemNamespace + "/app=kora-tool-gateway:8096/TCP",
				systemNamespace + "/app=kora-policy-service:8083/TCP",
				systemNamespace + "/app=kora-skills-service:8098/TCP",
				"/runkora.io/role=sandbox:" + strconv.Itoa(ports.SandboxExecGRPC) + "/TCP",
			}, tc.extra...)
			slices.Sort(want)
			if got := allowedPorts(p); !slices.Equal(got, want) {
				t.Errorf("allowed =\n%v\nwant\n%v", got, want)
			}
		})
	}
}

func TestSPIRENeedsNoIssuerEgress(t *testing.T) {
	prev := spireIdentity
	spireIdentity = true
	t.Cleanup(func() { spireIdentity = prev })
	for _, p := range []*networkingv1.NetworkPolicy{
		agentEgressPolicy("kora-tenant-a", "a", AgentCollector{}),
		sandboxEgressPolicy("kora-tenant-a", "a"),
	} {
		if slices.Contains(allowedPorts(p), systemNamespace+"/app.kubernetes.io/name=kora-workload-identity:8443/TCP") {
			t.Errorf("%s permits issuer egress with SPIRE", p.Name)
		}
	}
}
