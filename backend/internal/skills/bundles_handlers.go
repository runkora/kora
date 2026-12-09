package skills

import (
	"context"
	"net/http"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// bundleManager is the bundle service surface the bundle handlers use.
type bundleManager interface {
	ListBundles(ctx context.Context, tenantID string) (ListBundlesResponse, error)
	GetBundle(ctx context.Context, tenantID, slug string) (BundleView, error)
	CreateBundle(ctx context.Context, tenantID string, req CreateBundleRequest) (BundleView, error)
	UpdateBundle(ctx context.Context, tenantID, slug string, req UpdateBundleRequest) (BundleView, error)
	DeleteBundle(ctx context.Context, tenantID, slug string) error
}

// BundleController serves the skill bundle API. Reads need skills:read and
// writes need skills:bundles:write.
type BundleController struct {
	service    bundleManager
	logger     logging.Logger
	middleware mw.MiddlewareHandler
}

// NewBundleController protects every route like the Marketplace API.
func NewBundleController(logger logging.Logger, service bundleManager, verifier *token.Verifier, eval policy.Evaluator, revoked mw.RevocationChecker) *BundleController {
	return &BundleController{service: service, logger: logger, middleware: publicMiddleware(logger, verifier, eval, revoked)}
}

// GroupedBy puts the routes under the public API prefix.
func (c *BundleController) GroupedBy() string { return apiPrefix }

// Middleware returns the auth, delegation and scope chain.
func (c *BundleController) Middleware() mw.MiddlewareHandler { return c.middleware }

// Boot registers the routes.
func (c *BundleController) Boot(mux *api.Mux) {
	mux.Handle("GET /bundles", c.handleList)
	mux.Handle("POST /bundles", c.handleCreate)
	mux.Handle("GET /bundles/{slug}", c.handleGet)
	mux.Handle("PATCH /bundles/{slug}", c.handleUpdate)
	mux.Handle("DELETE /bundles/{slug}", c.handleDelete)
}

func (c *BundleController) handleList(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	out, err := c.service.ListBundles(r.Context(), tenantID)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, out)
}

func (c *BundleController) handleGet(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	out, err := c.service.GetBundle(r.Context(), tenantID, r.PathValue("slug"))
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, out)
}

func (c *BundleController) handleCreate(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	var req CreateBundleRequest
	if !api.DecodeJSON(r.Context(), r, w, c.logger, &req) {
		return
	}
	out, err := c.service.CreateBundle(r.Context(), tenantID, req)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusCreated, out)
}

func (c *BundleController) handleUpdate(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	var req UpdateBundleRequest
	if !api.DecodeJSON(r.Context(), r, w, c.logger, &req) {
		return
	}
	out, err := c.service.UpdateBundle(r.Context(), tenantID, r.PathValue("slug"), req)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, out)
}

func (c *BundleController) handleDelete(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	if err := c.service.DeleteBundle(r.Context(), tenantID, r.PathValue("slug")); err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.NoBody(w, http.StatusNoContent)
}

// AgentsComponent is the SYSTEM principal name kora-agents' platform token carries.
const AgentsComponent = "kora-agents"

// bundleSlugs lists the slugs of a tenant's bundles.
type bundleSlugs interface {
	BundleSlugs(ctx context.Context, tenantID string) ([]string, error)
}

// InternalController serves the in-mesh bundle routes. The mesh
// AuthorizationPolicy and the controller both admit only kora-agents.
type InternalController struct {
	store  bundleSlugs
	runs   runSkillResolver
	auth   mw.Middleware
	logger logging.Logger
}

// NewInternalController verifies the platform token with verifier.
func NewInternalController(store bundleSlugs, runs runSkillResolver, verifier *token.Verifier, logger logging.Logger) *InternalController {
	return &InternalController{store: store, runs: runs, auth: mw.AuthMiddleware(verifier, logger), logger: logger}
}

// GroupedBy leaves paths explicit in Boot.
func (c *InternalController) GroupedBy() string { return "" }

// Middleware verifies the platform token and admits only kora-agents.
func (c *InternalController) Middleware() mw.MiddlewareHandler {
	return mw.MiddlewareChain(c.auth, mw.RequireSystemCaller(c.logger, AgentsComponent))
}

// Boot registers the internal routes.
func (c *InternalController) Boot(mux *api.Mux) {
	mux.Handle("GET /internal/v1/bundles", c.handleSlugs)
	mux.Handle("POST /internal/v1/runs/skills", c.handleRunSkills)
}

// BundleSlugsResponse is the response of GET /internal/v1/bundles.
type BundleSlugsResponse struct {
	Bundles []string `json:"bundles"`
}

// handleSlugs lists the slugs of the tenant's bundles, for kora-agents to check
// an agent's assignment.
func (c *InternalController) handleSlugs(w http.ResponseWriter, r *http.Request) {
	tenantID := r.URL.Query().Get("tenant")
	if tenantID == "" {
		api.ErrorResponse(r.Context(), w, c.logger, api.ValidationError(api.ErrCodeMissingField, "tenant is required.", nil), nil)
		return
	}
	slugs, err := c.store.BundleSlugs(r.Context(), tenantID)
	if err != nil {
		api.ErrorResponse(r.Context(), w, c.logger, api.InternalError(api.ErrCodeInternalError, "Failed to read bundles.", nil), err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, BundleSlugsResponse{Bundles: slugs})
}
