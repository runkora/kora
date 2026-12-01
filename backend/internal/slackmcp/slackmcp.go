// Package slackmcp is the Slack MCP server: six Slack tools on the Slack Web
// API for every tenant. It holds no token. Each call uses the Slack token the
// tool gateway sends in Authorization, so the token selects the workspace.
// See docs/adr/2026-12-01-integrations-contract-and-projection.md, section 12.
package slackmcp

import (
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/runkora/kora/backend/internal/platform/api"
	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
)

// route is where the server answers MCP requests.
const route = "/mcp"

// NewServer returns the MCP server with the six tools, calling the Slack Web
// API at apiURL through client.
func NewServer(client *slackclient.Client, apiURL string) *sdk.Server {
	srv := mcpkit.NewServer("slack", "0.1.0")
	registerTools(srv, tools{client: client, apiURL: apiURL})
	return srv
}

// Controller mounts the server behind the Slack token check.
type Controller struct {
	handler http.Handler
}

// NewController returns the controller for srv.
func NewController(srv *sdk.Server, logger logging.Logger) *Controller {
	return &Controller{handler: requireSlackToken(mcpkit.NewController(route, srv).Handler(), logger)}
}

func (c *Controller) GroupedBy() string { return "" }

// Middleware is empty: the server authorizes nothing. The tool gateway checks
// the tool scope, and Slack checks the token.
func (c *Controller) Middleware() mw.MiddlewareHandler { return mw.MiddlewareChain() }

func (c *Controller) Boot(mux *api.Mux) { mux.HandleFileServer(route, c.handler) }

// Handler returns the MCP handler behind the token check.
func (c *Controller) Handler() http.Handler { return c.handler }

// requireSlackToken answers 401 to a request whose bearer is not a Slack
// token. A kora platform token is never sent on to Slack.
func requireSlackToken(next http.Handler, logger logging.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The token the tools read, as the MCP kit lifts it from the header.
		token := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
		if !strings.HasPrefix(token, "xox") {
			api.ErrorResponse(r.Context(), w, logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "a Slack token is required", nil), nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
