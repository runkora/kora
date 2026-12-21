package operator

import "testing"

func TestStandaloneMCPWorkloadRegistry(t *testing.T) {
	oldMode, oldTrust := standalone, trustDomain
	t.Cleanup(func() { standalone, trustDomain = oldMode, oldTrust })
	trustDomain = "cluster.test"
	const ns = "kora-tenant-a"
	service := mcpSrv("search", ns, MCPServerSpec{
		Endpoint: "http://search-api.kora-tenant-a.svc.cluster.local:8000/mcp",
		Workload: &MCPServerWorkload{Selector: map[string]string{"app": "search"}},
	})
	external := mcpSrv("external", ns, MCPServerSpec{Endpoint: "https://example.com/mcp"})
	for _, mode := range []bool{true, false} {
		standalone = mode
		entries, skipped := buildMCPRegistry([]MCPServer{service, external}, map[string]string{ns: "a"})
		if len(entries) != 2 || len(skipped) != 0 {
			t.Fatalf("expected two valid entries, got %v with skipped %v", entries, skipped)
		}
		want := ""
		if mode {
			want = "spiffe://cluster.test/tenant/kora-tenant-a/service/search"
		}
		if entries[0].WorkloadID != "" || entries[1].WorkloadID != want {
			t.Fatalf("unexpected peer for standalone=%t: %v", mode, entries)
		}
	}
}
