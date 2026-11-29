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
			p := agentEgressPolicy("kora-tenant-acme", "acme", tc.collector, AgentEgressGateway{})

			if p.Spec.PodSelector.MatchLabels["runkora.io/managed-agent"] != "true" {
				t.Errorf("pod selector = %v, want agent pods", p.Spec.PodSelector.MatchLabels)
			}
			if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != networkingv1.PolicyTypeEgress {
				t.Errorf("policy types = %v, want Egress only", p.Spec.PolicyTypes)
			}
			want := append([]string{
				"kube-system/k8s-app=kube-dns:53/UDP",
				"kube-system/k8s-app=kube-dns:53/TCP",
				istioNamespace + "/:15012/TCP",
				systemNamespace + "/app=kora-identity:8080/TCP",
				systemNamespace + "/app=kora-agents:8080/TCP",
				systemNamespace + "/app=kora-inference-gateway:8081/TCP",
				systemNamespace + "/app=kora-tool-gateway:8096/TCP",
				systemNamespace + "/app=kora-policy-service:8083/TCP",
				"/runkora.io/role=sandbox:" + strconv.Itoa(ports.SandboxExecGRPC) + "/TCP",
			}, tc.extra...)
			slices.Sort(want)
			if got := allowedPorts(p); !slices.Equal(got, want) {
				t.Errorf("allowed =\n%v\nwant\n%v", got, want)
			}
		})
	}
}

func TestAgentEgressSidecar(t *testing.T) {
	s := agentEgressSidecar("kora-tenant-acme", "acme", AgentCollector{Namespace: "observability", Port: 4317}, AgentEgressGateway{})

	if s.GetKind() != "Sidecar" || s.GetNamespace() != "kora-tenant-acme" || s.GetName() != agentEgressName {
		t.Fatalf("object = %s %s/%s", s.GetKind(), s.GetNamespace(), s.GetName())
	}
	spec := s.Object["spec"].(map[string]any)
	if mode := spec["outboundTrafficPolicy"].(map[string]any)["mode"]; mode != "REGISTRY_ONLY" {
		t.Errorf("mode = %v, want REGISTRY_ONLY", mode)
	}
	if sel := spec["workloadSelector"].(map[string]any)["labels"].(map[string]any); sel["runkora.io/managed-agent"] != "true" {
		t.Errorf("workload selector = %v, want agent pods", sel)
	}
	hosts := spec["egress"].([]any)[0].(map[string]any)["hosts"].([]any)
	want := []any{
		systemNamespace + "/kora-identity." + systemNamespace + ".svc.cluster.local",
		systemNamespace + "/kora-agents." + systemNamespace + ".svc.cluster.local",
		systemNamespace + "/kora-inference-gateway." + systemNamespace + ".svc.cluster.local",
		systemNamespace + "/kora-tool-gateway." + systemNamespace + ".svc.cluster.local",
		systemNamespace + "/kora-policy-service." + systemNamespace + ".svc.cluster.local",
		"kube-system/kube-dns.kube-system.svc.cluster.local",
		"observability/*",
	}
	if !slices.Equal(hosts, want) {
		t.Errorf("hosts = %v, want %v", hosts, want)
	}

	external := agentEgressSidecar("kora-tenant-acme", "acme", AgentCollector{Host: "otel.example.com", Port: 4317, CIDRs: []string{"203.0.113.0/24"}}, AgentEgressGateway{})
	extHosts := external.Object["spec"].(map[string]any)["egress"].([]any)[0].(map[string]any)["hosts"].([]any)
	if last := extHosts[len(extHosts)-1]; last != "*/otel.example.com" {
		t.Errorf("external collector host = %v, want */otel.example.com", last)
	}

	noCollector := agentEgressSidecar("kora-tenant-acme", "acme", AgentCollector{}, AgentEgressGateway{})
	if n := len(noCollector.Object["spec"].(map[string]any)["egress"].([]any)[0].(map[string]any)["hosts"].([]any)); n != len(agentPlatformServices)+1 {
		t.Errorf("hosts without a collector = %d, want %d", n, len(agentPlatformServices)+1)
	}
}

// An egress gateway opens its pods in the system namespace on their port, and
// names the host and the gateway's Service in the Sidecar. It opens no external
// address. An incomplete one opens nothing.
func TestAgentEgress_EgressGateway(t *testing.T) {
	gw := AgentEgressGateway{Host: "api.anthropic.com", App: "kora-claude-egress", Port: 8443}

	base := allowedPorts(agentEgressPolicy("kora-tenant-acme", "acme", AgentCollector{}, AgentEgressGateway{}))
	got := allowedPorts(agentEgressPolicy("kora-tenant-acme", "acme", AgentCollector{}, gw))
	want := append(slices.Clone(base), systemNamespace+"/app=kora-claude-egress:8443/TCP")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("allowed =\n%v\nwant\n%v", got, want)
	}

	hosts := agentEgressSidecar("kora-tenant-acme", "acme", AgentCollector{}, gw).Object["spec"].(map[string]any)["egress"].([]any)[0].(map[string]any)["hosts"].([]any)
	for _, h := range []any{systemNamespace + "/api.anthropic.com", systemNamespace + "/kora-claude-egress." + systemNamespace + ".svc.cluster.local"} {
		if !slices.Contains(hosts, h) {
			t.Errorf("hosts = %v, want %v", hosts, h)
		}
	}

	for _, partial := range []AgentEgressGateway{
		{App: "kora-claude-egress", Port: 8443},
		{Host: "api.anthropic.com", Port: 8443},
		{Host: "api.anthropic.com", App: "kora-claude-egress"},
	} {
		if got := allowedPorts(agentEgressPolicy("kora-tenant-acme", "acme", AgentCollector{}, partial)); !slices.Equal(got, base) {
			t.Errorf("%+v opened %v", partial, got)
		}
	}
}
