package agents

import (
	"context"
	"net/http"
	"slices"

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

// usageTenantIDs lists the tenants that are active in the kora-tenants registry.
type usageTenantIDs interface {
	TenantIDs() []string
}

// TenantUsageController serves GET /api/v1/tenant/usage: the caller's tenant's
// use of each limit it sets, from the status of its KoraTenant. The tenant comes
// from the verified token, so a tenant cannot read another's usage. The route
// requires platform:limits:read, which platform-admin holds.
type TenantUsageController struct {
	reader  tenantUsageReader
	tenants usageTenantIDs
	auth    mw.Middleware
	// delegation parses the delegation header of an agent that acts for a person, so scope enforcement
	// sees the delegation as it does on the main agents routes.
	delegation mw.Middleware
	eval       policy.Evaluator
	routes     []routescopes.RouteScope
	basePath   string
	logger     logging.Logger
}

// NewTenantUsageController constructs the usage read controller. auth verifies the platform token and
// delegation verifies the delegation of a delegated agent, which the tenant.usage tool of the kora MCP sends.
func NewTenantUsageController(
	reader tenantUsageReader,
	tenants usageTenantIDs,
	auth mw.Middleware,
	delegation mw.Middleware,
	eval policy.Evaluator,
	routes []routescopes.RouteScope,
	basePath string,
	logger logging.Logger,
) *TenantUsageController {
	return &TenantUsageController{reader: reader, tenants: tenants, auth: auth, delegation: delegation, eval: eval, routes: routes, basePath: basePath, logger: logger}
}

// GroupedBy leaves the path explicit in Boot.
func (c *TenantUsageController) GroupedBy() string { return "" }

// Middleware verifies the platform JWT and any delegation, then enforces the route's scope.
func (c *TenantUsageController) Middleware() mw.MiddlewareHandler {
	return mw.MiddlewareChain(
		c.auth,
		c.delegation,
		mw.ScopeEnforcementMiddleware(c.eval, c.routes, c.basePath, c.logger),
	)
}

// Boot registers the read route.
func (c *TenantUsageController) Boot(mux *api.Mux) {
	mux.Handle("GET /api/v1/tenant/usage", c.handleUsage)
}

// handleUsage answers {"usage": {name: {used, limit, level, updatedAt}}}. A tenant
// that sets no limit, whose usage is not written yet, or that is not active in the
// registry gets an empty map. A tenant that was suspended keeps the last usage in its
// KoraTenant status, which the reporter no longer updates, so the read does not serve it.
func (c *TenantUsageController) handleUsage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims.Kora.TenantID == "" {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "missing tenant in token", nil), nil)
		return
	}
	if !slices.Contains(c.tenants.TenantIDs(), claims.Kora.TenantID) {
		api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"usage": map[string]limits.Usage{}})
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
