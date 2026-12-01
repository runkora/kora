package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// A catalog entry names the Integration that owns its connection, and a standalone connection names none.
func TestConnectionCatalog_Integration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.json")
	registry := `[
		{"tenant_id":"t1","name":"github-example-org","adapter":"github_app","base_host":"api.github.com","integration":"github-example-org"},
		{"tenant_id":"t1","name":"npm","adapter":"apikey","base_host":"registry.npmjs.org"}
	]`
	if err := os.WriteFile(path, []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := NewConnectionCatalog(path, logging.NewLogger()).ListByTenant(context.Background(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range entries {
		got[e.Name] = e.Integration
	}
	if len(got) != 2 || got["github-example-org"] != "github-example-org" || got["npm"] != "" {
		t.Errorf("integrations = %v, want only the projected connection marked", got)
	}
}
