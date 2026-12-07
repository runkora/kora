package agents

import (
	"context"
	"net/http"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// tenantUsageReader reads the usage in the status of a tenant's KoraTenant.
type tenantUsageReader interface {
	TenantUsage(ctx context.Context, tenantID string) (map[string]limits.Usage, error)
}

// TenantUsageController serves GET /api/v1/tenant/usage: the caller's tenant's
// use of each limit it sets, from the status of its KoraTenant. The tenant comes
// from the verified token, so a tenant cannot read another's usage. The route
// requires platform:limits:read, which platform-admin holds.
type TenantUsageController struct {
	reader   tenantUsageReader
	auth     mw.Middleware
	eval     policy.Evaluator
	routes   []routescopes.RouteScope
	basePath string
	logger   logging.Logger
}

// NewTenantUsageController constructs the usage read controller. auth verifies the platform token.
func NewTenantUsageController(
	reader tenantUsageReader,
	auth mw.Middleware,
	eval policy.Evaluator,
	routes []routescopes.RouteScope,
	basePath string,
	logger logging.Logger,
) *TenantUsageController {
	return &TenantUsageController{reader: reader, auth: auth, eval: eval, routes: routes, basePath: basePath, logger: logger}
}

// GroupedBy leaves the path explicit in Boot.
func (c *TenantUsageController) GroupedBy() string { return "" }

// Middleware verifies the platform JWT, then enforces the route's scope.
func (c *TenantUsageController) Middleware() mw.MiddlewareHandler {
	return mw.MiddlewareChain(
		c.auth,
		mw.ScopeEnforcementMiddleware(c.eval, c.routes, c.basePath, c.logger),
	)
}

// Boot registers the read route.
func (c *TenantUsageController) Boot(mux *api.Mux) {
	mux.Handle("GET /api/v1/tenant/usage", c.handleUsage)
}

// handleUsage answers {"usage": {name: {used, limit, level, updatedAt}}}. A tenant
// that sets no limit, or whose usage is not written yet, gets an empty map.
func (c *TenantUsageController) handleUsage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims.Kora.TenantID == "" {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "missing tenant in token", nil), nil)
		return
	}
	usage, err := c.reader.TenantUsage(ctx, claims.Kora.TenantID)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to read tenant usage", nil), err)
		return
	}
	if usage == nil {
		usage = map[string]limits.Usage{}
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"usage": usage})
}
