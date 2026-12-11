package koramcp

import (
	"context"
	"errors"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// registerIntegrationTools wires the read-only Integrations. Integrations are
// declared resources, so no tool writes one.
func registerIntegrationTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	base := b.Agents + "/api/v1/integrations"

	addTool(srv, "integrations.list",
		"List the integrations in the caller's workspace. Each connects GitHub, Slack, Plane, GitLab or Atlassian and owns a trigger source, "+
			"a connection and an MCP server. Integrations are read-only here.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), base, "", nil))
		})

	addTool(srv, "integrations.get",
		"Get one integration by name, with its status and what it owns.",
		func(ctx context.Context, a integrationNameArgs) (*sdk.CallToolResult, error) {
			if a.Name == "" {
				return toolError(errors.New("name is required")), nil
			}
			return jsonResult(jc.Get(ctx, caller(ctx), base, "/{name}", nil, a.Name))
		})
}

type integrationNameArgs struct {
	Name string `json:"name" jsonschema:"the integration name, from integrations.list"`
}
