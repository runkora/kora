package agents

import (
	"errors"
	"net/http"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// IntegrationController serves the read-only integration list and detail for
// the caller's tenant. Integrations are declared resources and have no write route.
type IntegrationController struct {
	integrations *IntegrationService
	verifier     *token.Verifier
	eval         policy.Evaluator
	routes       []routescopes.RouteScope
	basePath     string
	logger       logging.Logger
}

// NewIntegrationController constructs the integration read controller.
func NewIntegrationController(
	integrations *IntegrationService,
	verifier *token.Verifier,
	eval policy.Evaluator,
	routes []routescopes.RouteScope,
	basePath string,
	logger logging.Logger,
) *IntegrationController {
	return &IntegrationController{integrations: integrations, verifier: verifier, eval: eval, routes: routes, basePath: basePath, logger: logger}
}

// GroupedBy returns the route group prefix for this controller.
func (c *IntegrationController) GroupedBy() string { return "" }

// Middleware verifies the platform JWT, then enforces the route's scope.
func (c *IntegrationController) Middleware() mw.MiddlewareHandler {
	return mw.MiddlewareChain(
		mw.AuthMiddleware(c.verifier, c.logger),
		mw.ScopeEnforcementMiddleware(c.eval, c.routes, c.basePath, c.logger),
	)
}

// Boot registers the two read routes.
func (c *IntegrationController) Boot(mux *api.Mux) {
	mux.Handle("GET /api/v1/integrations", c.handleList)
	mux.Handle("GET /api/v1/integrations/{name}", c.handleGet)
}

func (c *IntegrationController) handleList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims.Kora.TenantID == "" {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "missing tenant in token", nil), nil)
		return
	}
	list, err := c.integrations.List(ctx, claims.Kora.TenantID)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to list integrations", nil), err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"integrations": list})
}

func (c *IntegrationController) handleGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims.Kora.TenantID == "" {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "missing tenant in token", nil), nil)
		return
	}
	item, err := c.integrations.Get(ctx, claims.Kora.TenantID, r.PathValue("name"))
	switch {
	case errors.Is(err, ErrIntegrationNotFound):
		api.ErrorResponse(ctx, w, c.logger, api.NotFoundError(api.ErrCodeResourceNotFound, "integration not found", nil), nil)
	case err != nil:
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to read integration", nil), err)
	default:
		api.JSON(ctx, w, c.logger, http.StatusOK, item)
	}
}
