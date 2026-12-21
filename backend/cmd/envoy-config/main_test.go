package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/envoyconfig"
)

func TestClassifyWorkload(t *testing.T) {
	c := envoyconfig.Config{TrustDomain: "local.test", SystemNamespace: "platform", ConnectPort: 8085, AdminPort: 8086}
	for _, tt := range []struct{ key, value, component string }{
		{"COMPONENT", "policy-service", "policy-service"},
		{"POOL", "true", "session-manager"},
		{"AGENT", "one", "session-manager"},
		{"WORKLOAD_ROLE", "sandbox", "sandbox"},
		{"MCP_SERVICE", "one", "tenant-service"},
		{"MCP_SERVICE", "", ""},
	} {
		t.Run(tt.key, func(t *testing.T) {
			for _, k := range []string{"COMPONENT", "POOL", "AGENT", "WORKLOAD_ROLE", "MCP_SERVICE"} {
				t.Setenv(k, "")
			}
			t.Setenv(tt.key, tt.value)
			t.Setenv("MCP_PORT", "9000")
			path := filepath.Join(t.TempDir(), "config.json")
			err := render(c, path)
			if tt.component == "" {
				if err == nil {
					t.Error("unclassified workload accepted")
				}
				return
			}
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
