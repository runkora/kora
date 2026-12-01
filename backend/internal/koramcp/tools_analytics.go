package koramcp

import (
	"context"
	"net/url"
	"strconv"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// registerAnalyticsTools wires the usage analytics the inference gateway serves.
func registerAnalyticsTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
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

type startedByArgs struct {
	Days int `json:"days,omitempty" jsonschema:"the window in days: 7, 30 or 90 (optional, default 30)"`
}
