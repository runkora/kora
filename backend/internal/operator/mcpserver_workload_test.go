package operator

import (
	"errors"
	"testing"
)

func TestMCPWorkloadRegistry(t *testing.T) {
	oldTrust := trustDomain
	t.Cleanup(func() { trustDomain = oldTrust })
	trustDomain = "cluster.test"
	const ns = "kora-tenant-a"
	service := mcpSrv("search", ns, MCPServerSpec{
		Endpoint: "http://search-api.kora-tenant-a.svc.cluster.local:8000/mcp",
		Workload: &MCPServerWorkload{Selector: map[string]string{"app": "search"}},
	})
	external := mcpSrv("external", ns, MCPServerSpec{Endpoint: "https://example.com/mcp"})
	entries, skipped := buildMCPRegistry([]MCPServer{service, external}, map[string]string{ns: "a"})
	if len(entries) != 2 || len(skipped) != 0 {
		t.Fatalf("expected two valid entries, got %v with skipped %v", entries, skipped)
	}
	want := "spiffe://cluster.test/tenant/kora-tenant-a/service/search"
	if entries[0].WorkloadID != "" || entries[1].WorkloadID != want {
		t.Fatalf("unexpected peer: %v", entries)
	}
}

func TestMCPWorkloadEndpoint(t *testing.T) {
	const ns = "tenant"
	workload := &MCPServerWorkload{Selector: map[string]string{"app": "tools"}}
	for _, endpoint := range []string{
		"https://tools.tenant.svc", "http://tools", "http://tools.other.svc",
		"http://tools.tenant.svc:", "http://tools.tenant.svc:0", "http://tools.tenant.svc:65536",
		"http://tools.tenant.svc:15021", "http://tools.tenant.svc:15022",
	} {
		spec := MCPServerSpec{Endpoint: endpoint, Workload: workload}
		if err := validateMCPServerSpec(spec, "tools", ns); !errors.Is(err, ErrMCPServerWorkloadEndpoint) {
			t.Errorf("endpoint %q: got %v", endpoint, err)
		}
		entries, skipped := buildMCPRegistry([]MCPServer{mcpSrv("tools", ns, spec)}, map[string]string{ns: "a"})
		if len(entries) != 0 || len(skipped) != 1 {
			t.Errorf("endpoint %q: entries %v, skipped %v", endpoint, entries, skipped)
		}
		if err := validateMCPServerSpec(spec, "tools", systemNamespace); err != nil {
			t.Errorf("global endpoint %q: %v", endpoint, err)
		}
	}
	if port, err := mcpWorkloadPort("http://tools.tenant.svc/mcp", ns); err != nil || port != 80 {
		t.Fatalf("default port %d, %v", port, err)
	}
}
