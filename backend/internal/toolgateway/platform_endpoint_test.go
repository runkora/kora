package toolgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
)

// Only a server at exactly the configured platform endpoint skips the
// declared endpoint address check. The registry file cannot claim it, and a
// variant of the URL or another name for the same address is still refused.
func TestPlatformEndpointIsTheOnlyExemption(t *testing.T) {
	upstream := mcpkit.NewServer("slack", "v0")
	upstream.AddTool(&sdk.Tool{Name: "reactions_add", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{}, nil
		})
	var bearers []string
	handler := mcpkit.NewController("/mcp", upstream).Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearers = append(bearers, r.Header.Get("Authorization"))
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	platform := ts.URL + "/mcp"

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bot-token"), []byte("xoxb-bot"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := func(name, endpoint string) map[string]any {
		return map[string]any{
			"tenant_id": "example", "name": name, "endpoint": endpoint, "integration_namespace": "kora-tenant-example",
			"auth_headers":     []map[string]string{{"name": "Authorization", "prefix": "Bearer ", "secret_key": "bot-token"}},
			"PlatformEndpoint": true, "platform_endpoint": true,
		}
	}
	file, _ := json.Marshal([]map[string]any{
		entry("platform", platform),
		entry("trailing-slash", platform+"/"),
		entry("other-name", strings.Replace(platform, "127.0.0.1", "localhost", 1)),
	})
	path := filepath.Join(dir, "servers.json")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	registry, err := LoadRegistry(context.Background(), path, testLogger(), platform)
	if err != nil {
		t.Fatal(err)
	}
	proxy := NewProxy(NewUpstreamCredentials(dir, nil), "test", testLogger())

	for _, srv := range registry.Servers() {
		_, err := proxy.CallTool(context.Background(), srv, "reactions_add", nil, nil)
		switch srv.Name {
		case "platform":
			if err != nil {
				t.Errorf("platform endpoint: %v", err)
			}
		default:
			if !errors.Is(err, integrations.ErrAddressRefused) {
				t.Errorf("%s: err = %v, want a refused address", srv.Name, err)
			}
		}
	}
	for _, b := range bearers {
		if b != "Bearer xoxb-bot" {
			t.Errorf("upstream got Authorization %q, want the bot token", b)
		}
	}
	if len(bearers) == 0 {
		t.Error("the platform endpoint was not reached")
	}
}
