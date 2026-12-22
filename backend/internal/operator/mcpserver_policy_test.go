package operator

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
)

func mcpWorkloadSrv(name, namespace, endpoint string, selector map[string]string) MCPServer {
	spec := MCPServerSpec{Endpoint: endpoint}
	if selector != nil {
		spec.Workload = &MCPServerWorkload{Selector: selector}
	}
	return MCPServer{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       spec,
	}
}

// The CR decides which pods are MCP workloads. A selector that does not match,
// or no selector at all, classifies nothing.
func TestMCPServer_Classifies(t *testing.T) {
	cases := map[string]struct {
		selector  map[string]string
		podLabels map[string]string
		want      bool
	}{
		"exact match":            {map[string]string{"app": "gh"}, map[string]string{"app": "gh"}, true},
		"pod carries extra":      {map[string]string{"app": "gh"}, map[string]string{"app": "gh", "x": "y"}, true},
		"value differs":          {map[string]string{"app": "gh"}, map[string]string{"app": "other"}, false},
		"key absent":             {map[string]string{"app": "gh"}, map[string]string{"other": "gh"}, false},
		"selector is a superset": {map[string]string{"app": "gh", "tier": "mcp"}, map[string]string{"app": "gh"}, false},
		"no workload block":      {nil, map[string]string{"app": "gh"}, false},
		"no pod labels":          {map[string]string{"app": "gh"}, nil, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := mcpWorkloadSrv("gh", "kora-tenant-acme", "http://gh:8000/mcp", c.selector)
			if got := srv.classifies(c.podLabels); got != c.want {
				t.Errorf("classifies = %v, want %v", got, c.want)
			}
		})
	}
}

func TestMCPServer_EndpointPort(t *testing.T) {
	cases := map[string]struct {
		endpoint string
		want     int32
		wantErr  bool
	}{
		"explicit port":     {"http://gh.acme.svc.cluster.local:8000/mcp", 8000, false},
		"http default":      {"http://gh.acme.svc/mcp", 80, false},
		"https default":     {"https://gh.acme.svc/mcp", 443, false},
		"unknown scheme":    {"tcp://gh.acme.svc/mcp", 0, true},
		"port out of range": {"http://gh.acme.svc:70000/mcp", 0, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := mcpWorkloadSrv("gh", "kora-tenant-acme", c.endpoint, map[string]string{"app": "gh"})
			got, err := srv.endpointPort()
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected an error for %q", c.endpoint)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("endpointPort = %d, want %d", got, c.want)
			}
		})
	}
}

// The ingress policy admits the tool-gateway in the system namespace and
// nothing else, on the endpoint's port.
func TestMCPServer_IngressPolicy(t *testing.T) {
	srv := mcpWorkloadSrv("gh", "kora-tenant-acme", "http://gh:8000/mcp", map[string]string{"app": "gh"})

	policy := srv.ingressPolicy(8000)

	if policy.Namespace != "kora-tenant-acme" {
		t.Errorf("namespace: got %q", policy.Namespace)
	}
	if policy.Spec.PodSelector.MatchLabels["app"] != "gh" {
		t.Errorf("podSelector: got %v", policy.Spec.PodSelector.MatchLabels)
	}
	if len(policy.Spec.PolicyTypes) != 1 || policy.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes: got %v, want Ingress only", policy.Spec.PolicyTypes)
	}
	if len(policy.Spec.Ingress) != 1 || len(policy.Spec.Ingress[0].From) != 1 {
		t.Fatalf("expected exactly one source, got %+v", policy.Spec.Ingress)
	}
	from := policy.Spec.Ingress[0].From[0]
	if from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != systemNamespace {
		t.Errorf("source namespace: got %v", from.NamespaceSelector.MatchLabels)
	}
	if from.PodSelector.MatchLabels["app"] != mcpToolGatewayApp {
		t.Errorf("source pod: got %v", from.PodSelector.MatchLabels)
	}
	if got := policy.Spec.Ingress[0].Ports[0].Port.IntValue(); got != 8000 {
		t.Errorf("port: got %d", got)
	}
}

func TestValidateMCPServerSpec_WorkloadSelectorRequired(t *testing.T) {
	spec := MCPServerSpec{Endpoint: "http://gh.kora-tenant-acme.svc:8000/mcp", Workload: &MCPServerWorkload{}}
	if err := validateMCPServerSpec(spec, "gh", "kora-tenant-acme"); err != ErrMCPServerNoWorkloadSelector {
		t.Errorf("got %v, want ErrMCPServerNoWorkloadSelector", err)
	}
}

// The name goes into a label value on the generated policies, so a name the API
// server would accept on the CR but reject on a label is caught up front.
func TestValidateMCPServerSpec_NameBoundedByLabelValue(t *testing.T) {
	spec := MCPServerSpec{Endpoint: "http://gh:8000/mcp"}

	if err := validateMCPServerSpec(spec, strings.Repeat("g", 63), "kora-tenant-acme"); err != nil {
		t.Errorf("63 characters should be accepted, got %v", err)
	}
	if err := validateMCPServerSpec(spec, strings.Repeat("g", 64), "kora-tenant-acme"); err != ErrMCPServerNameTooLong {
		t.Errorf("got %v, want ErrMCPServerNameTooLong", err)
	}
}
