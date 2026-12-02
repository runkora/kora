package toolgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/runkora/kora/backend/internal/platform/logging"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
)

// GitHub's hosted MCP server refuses a tools/call that does not repeat its
// x-mcp-header arguments as Mcp-Param headers.
func TestProxyCallTool_SendsParamHeaders(t *testing.T) {
	upstream := mcpkit.NewServer("fake", "v0")
	upstream.AddTool(&sdk.Tool{
		Name:        "list_discussions",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string","x-mcp-header":"Owner"}}}`),
	}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{}, nil
	})
	handler := mcpkit.NewController("/mcp", upstream).Handler()
	var owner atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") == "tools/call" {
			owner.Store(r.Header.Get("Mcp-Param-Owner"))
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	srv := Server{Name: "github", Endpoint: ts.URL + "/mcp"}
	_, err := NewProxy(NewUpstreamCredentials("", nil), "test", logging.NewLogger()).
		CallTool(context.Background(), srv, "list_discussions", json.RawMessage(`{"owner":"example-org"}`), nil)
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if got, _ := owner.Load().(string); got != "example-org" {
		t.Errorf("Mcp-Param-Owner = %q, want example-org", got)
	}
}
