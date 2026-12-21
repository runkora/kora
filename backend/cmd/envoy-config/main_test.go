package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/envoyconfig"
)

func TestClassifyWorkload(t *testing.T) {
	c := envoyconfig.Config{TrustDomain: "local.test", SystemNamespace: "platform"}
	for _, tt := range []struct{ key, value, component string }{
		{"COMPONENT", "policy-service", "policy-service"},
		{"COMPONENT", "ingress-gateway", "ingress-gateway"},
		{"POOL", "true", "session-manager"},
		{"AGENT", "one", "session-manager"},
		{"WORKLOAD_ROLE", "sandbox", "sandbox"},
		{"MCP_SERVICE", "one", "tenant-service"},
	} {
		t.Run(tt.key, func(t *testing.T) {
			for _, k := range []string{"COMPONENT", "POOL", "AGENT", "WORKLOAD_ROLE", "MCP_SERVICE"} {
				t.Setenv(k, "")
			}
			t.Setenv(tt.key, tt.value)
			t.Setenv("MCP_PORT", "9000")
			t.Setenv("EDGE_CONFIG", `{"apiHost":"api.test","frontendHost":"ui.test","routes":[{"prefix":"/","deny":true}]}`)
			path := filepath.Join(t.TempDir(), "config.json")
			err := render(c, path)
			if err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(out), `"id":"`+tt.component+`"`) {
				t.Fatalf("expected component %q, read error %v", tt.component, err)
			}
		})
	}
}

func TestRejectInvalidWorkload(t *testing.T) {
	c := envoyconfig.Config{TrustDomain: "local.test", SystemNamespace: "platform"}
	for _, k := range []string{"POOL", "AGENT", "WORKLOAD_ROLE", "EDGE_CONFIG"} {
		t.Setenv(k, "")
	}
	for _, tt := range []struct{ name, component, service, port, want string }{
		{"unclassified", "", "", "", "COMPONENT, MCP_SERVICE, WORKLOAD_ROLE=sandbox, POOL or AGENT"},
		{"ambiguous", "policy-service", "search", "8000", "COMPONENT and MCP_SERVICE"},
		{"missing ingress config", "ingress-gateway", "", "", "EDGE_CONFIG"},
		{"malformed port", "", "search", "http", "MCP_PORT"},
		{"port too large", "", "search", "65536", "MCP_PORT"},
		{"zero port", "", "search", "0", "MCP_PORT"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("COMPONENT", tt.component)
			t.Setenv("MCP_SERVICE", tt.service)
			t.Setenv("MCP_PORT", tt.port)
			path := filepath.Join(t.TempDir(), "config.json")
			if err := render(c, path); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected %q, got %v", tt.want, err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("invalid input created a bootstrap")
			}
		})
	}
}
