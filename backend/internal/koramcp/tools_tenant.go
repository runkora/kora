package koramcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// registerTenantTools wires the read of the tenant's limit usage. The limits
// themselves are declared on the tenant's KoraTenant, so no tool sets one.
func registerTenantTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	addTool(srv, "tenant.usage",
		"Get the tenant's use of each limit it sets: agents, triggers, roles, concurrent_runs and concurrent_sandboxes. "+
			"Each entry has used, limit, level (0, 50, 80 or 100 percent reached) and updatedAt. A limit the tenant does not set has no entry. "+
			"Requires platform:limits:read.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), b.Agents+"/api/v1/tenant/usage", "", nil))
		})
}
