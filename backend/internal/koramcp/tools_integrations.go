package koramcp

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// registerIntegrationTools wires the read-only Integrations and the usage of
// the runs that matched people started. Integrations are declared resources, so no tool writes one.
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

	addTool(srv, "analytics.started_by",
		"Read the model usage of trigger-started runs, grouped by the person whose event started them. "+
			"It returns up to 100 people with the highest cost over the last days (7, 30 or 90, default 30). "+
			"Runs with no matched person are left out.",
		func(ctx context.Context, a startedByArgs) (*sdk.CallToolResult, error) {
			q := url.Values{}
			if a.Days != 0 {
				q.Set("days", strconv.Itoa(a.Days))
			}
			return jsonResult(jc.Get(ctx, caller(ctx), b.Inference, "/v1/analytics/started-by", q))
		})
}

type integrationNameArgs struct {
	Name string `json:"name" jsonschema:"the Integration name, from integrations.list"`
}

type startedByArgs struct {
	Days int `json:"days,omitempty" jsonschema:"the window in days: 7, 30 or 90 (optional, default 30)"`
}
