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
		"List the Integrations in the caller's tenant. Each one connects an outside system such as GitHub or Slack "+
			"and owns the trigger source, connection and MCP server it projects. An admin declares them as resources.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), base, "", nil))
		})

	addTool(srv, "integrations.get",
		"Get one Integration by name, with its status and the parts it owns.",
		func(ctx context.Context, a integrationNameArgs) (*sdk.CallToolResult, error) {
			if a.Name == "" {
				return toolError(errors.New("name is required")), nil
			}
			return jsonResult(jc.Get(ctx, caller(ctx), base, "/{name}", nil, a.Name))
		})
}

type integrationNameArgs struct {
	Name string `json:"name" jsonschema:"the Integration name, from integrations.list"`
}
