package skills

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Scopes skills-service owns.
const (
	skillsReadScope    = "skills:read"
	bundlesWriteScope  = "skills:bundles:write"
	bundleUseScope     = "skills:bundle:use"
	apiPrefix          = "/v1"
	marketplacesPrefix = apiPrefix + "/marketplaces"
	bundlesPrefix      = apiPrefix + "/bundles"
	blobsPath          = "/internal/v1/blobs"
)

// Error codes in skills-service responses.
const (
	codeInvalidRequest         = "invalid_request"
	codeNotFound               = "not_found"
	codeMarketplaceUnavailable = "marketplace_unavailable"
	codeUnavailable            = "unavailable"
	codeTimeout                = "timeout"
	codeMarketplaceTooLarge    = "marketplace_too_large"
)

// skillReader is the service surface the handlers use.
type skillReader interface {
	ListMarketplaces(ctx context.Context, tenantID string) ([]MarketplaceSummary, error)
	ListSkills(ctx context.Context, tenantID string, q SkillQuery) (SkillPage, []failedMarketplace, error)
	GetSkill(ctx context.Context, tenantID, slug, path string) (SkillDetail, error)
	GetSkillFile(ctx context.Context, tenantID, slug, path, file string) (SkillFileContent, error)
}

// Controller serves the Marketplace API. Every route needs skills:read.
type Controller struct {
	service    skillReader
	logger     logging.Logger
	middleware mw.MiddlewareHandler
}

// NewController protects every route with authentication, delegation and the
// skills:read scope.
func NewController(logger logging.Logger, service skillReader, verifier *token.Verifier, eval policy.Evaluator, revoked mw.RevocationChecker) *Controller {
	return &Controller{service: service, logger: logger, middleware: publicMiddleware(logger, verifier, eval, revoked)}
}

// publicMiddleware authenticates the caller, applies delegation and enforces
// the scope Routes declares for the route.
func publicMiddleware(logger logging.Logger, verifier *token.Verifier, eval policy.Evaluator, revoked mw.RevocationChecker) mw.MiddlewareHandler {
	if verifier == nil || eval == nil || revoked == nil {
		panic("skills controllers require a token verifier, policy evaluator and JTI blocklist")
	}
	return mw.MiddlewareChain(
		mw.AuthMiddlewareWithRevocation(verifier, revoked, logger),
		mw.DelegationMiddlewareWithBlocklist(logger, verifier, revoked),
		mw.ScopeEnforcementMiddleware(eval, Routes(), "", logger),
	)
}

// Routes declares the coarse policy for skills endpoints.
func Routes() []routescopes.RouteScope {
	return []routescopes.RouteScope{
		{PathPrefix: marketplacesPrefix, Method: http.MethodGet, RequiredScope: skillsReadScope},
		{PathPrefix: bundlesPrefix, Method: http.MethodGet, RequiredScope: skillsReadScope},
		{PathPrefix: bundlesPrefix, Method: http.MethodPost, RequiredScope: bundlesWriteScope},
		{PathPrefix: bundlesPrefix, Method: http.MethodPatch, RequiredScope: bundlesWriteScope},
		{PathPrefix: bundlesPrefix, Method: http.MethodDelete, RequiredScope: bundlesWriteScope},
		// The blob handler checks the agent and the scope for each requested bundle.
		{PathPrefix: blobsPath, Method: http.MethodPost},
	}
}

// Scopes declares the scope vocabulary skills-service owns.
func Scopes() []routescopes.ScopeDeclaration {
	return []routescopes.ScopeDeclaration{
		{
			Scope:        skillsReadScope,
			ResourceType: "skills",
			Action:       "read",
			Description:  "Browse skill Marketplaces, read skills and read skill bundles",
		},
		{
			Scope:        bundlesWriteScope,
			ResourceType: "skills",
			PathSegments: []string{"bundles"},
			Action:       "write",
			Description:  "Create, change and delete skill bundles",
		},
		{
			Scope:        bundleUseScope,
			ResourceType: "skills",
			PathSegments: []string{"bundle"},
			Action:       "use",
			Description:  "Start a run with the files of any skill bundle. An agent's grant holds skills:bundle:<slug>:use for each bundle assigned to it",
		},
	}
}

// GroupedBy puts the routes under the public API prefix.
func (c *Controller) GroupedBy() string { return apiPrefix }

// Middleware returns the auth, delegation and scope chain.
func (c *Controller) Middleware() mw.MiddlewareHandler { return c.middleware }

// Boot registers the routes.
func (c *Controller) Boot(mux *api.Mux) {
	mux.Handle("GET /marketplaces", c.handleListMarketplaces)
	// Two segments, so it never overlaps the skill detail route below, which has
	// at least four.
	mux.Handle("GET /marketplaces/skills", c.handleListSkills)
	mux.Handle("GET /marketplaces/{slug}/skills/{path...}", c.handleGetSkill)
}

func (c *Controller) handleListMarketplaces(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	marketplaces, err := c.service.ListMarketplaces(r.Context(), tenantID)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, ListMarketplacesResponse{Marketplaces: marketplaces})
}

func (c *Controller) handleListSkills(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	query := r.URL.Query()
	offset, okOffset := parseInt(query.Get("offset"), 0, 0)
	limit, okLimit := parseInt(query.Get("limit"), defaultLimit, 1)
	if !okOffset || !okLimit {
		respondError(w, r, c.logger, ErrInvalidPage)
		return
	}
	q := SkillQuery{Marketplace: query.Get("marketplace"), Search: query.Get("search"), Offset: offset, Limit: min(limit, maxLimit)}
	// One keys parameter per skill key. A key may hold a comma, so values are
	// never split.
	if values, ok := query["keys"]; ok {
		q.Keys = []string{}
		for _, k := range values {
			if k = strings.TrimSpace(k); k != "" && len(q.Keys) < maxKeys {
				q.Keys = append(q.Keys, k)
			}
		}
	}
	page, failed, err := c.service.ListSkills(r.Context(), tenantID, q)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	for _, f := range failed {
		c.logger.Warn(r.Context(), "skill marketplace left out of the skill list",
			logging.Field{Key: "marketplace", Value: f.slug}, logging.Field{Key: "error", Value: f.err.Error()})
		page.Failures = append(page.Failures, MarketplaceFailure{Marketplace: f.slug, Message: failureMessage(f.err)})
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, page)
}

func (c *Controller) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantOf(w, r, c.logger)
	if !ok {
		return
	}
	path := r.PathValue("path")
	if !isSkillPath(path) {
		respondError(w, r, c.logger, ErrSkillNotFound)
		return
	}
	if query := r.URL.Query(); query.Has("file") {
		file := query.Get("file")
		if !isSkillPath(file) {
			respondError(w, r, c.logger, ErrFileNotFound)
			return
		}
		content, err := c.service.GetSkillFile(r.Context(), tenantID, r.PathValue("slug"), path, file)
		if err != nil {
			respondError(w, r, c.logger, err)
			return
		}
		api.JSON(r.Context(), w, c.logger, http.StatusOK, content)
		return
	}
	skill, err := c.service.GetSkill(r.Context(), tenantID, r.PathValue("slug"), path)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, skill)
}

// isSkillPath rejects a skill or file path with an empty, "." or ".." segment.
// Only paths from the crawled tree are ever fetched, so this is defense in
// depth.
func isSkillPath(p string) bool {
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// parseInt reads a non-negative query value no lower than floor. An empty
// value gives def.
func parseInt(raw string, def, floor int) (int, bool) {
	if raw == "" {
		return def, true
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil && n >= floor
}

// tenantOf returns the tenant of the verified platform token.
func tenantOf(w http.ResponseWriter, r *http.Request, logger logging.Logger) (string, bool) {
	claims, ok := token.ClaimsFromContext(r.Context())
	if !ok || claims == nil || claims.Kora.TenantID == "" {
		api.ErrorResponse(r.Context(), w, logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "tenant-scoped platform token required", nil), nil)
		return "", false
	}
	return claims.Kora.TenantID, true
}

// respondError answers err with its status. A write to a declared bundle is a
// 409, and a caller that went away gets no response.
func respondError(w http.ResponseWriter, r *http.Request, logger logging.Logger, err error) {
	if r.Context().Err() != nil {
		logger.Debug(r.Context(), "skills request cancelled", logging.Field{Key: "error", Value: err.Error()})
		return
	}
	if declarative.WriteRefusal(r.Context(), w, logger, err) {
		return
	}
	api.ErrorResponse(r.Context(), w, logger, apiError(err), err)
}

// apiError maps an error to its status, code and product message.
func apiError(err error) *api.APIError {
	switch {
	case errors.Is(err, ErrInvalidPage):
		return api.ValidationError(codeInvalidRequest, "offset must be 0 or more and limit 1 or more.", nil)
	case errors.Is(err, ErrInvalidBundle), errors.Is(err, ErrUnknownMarketplace), errors.Is(err, ErrBlobsTooLarge), errors.Is(err, ErrInvalidBlobsRequest):
		return api.ValidationError(codeInvalidRequest, err.Error(), nil)
	case errors.Is(err, ErrBundleNotFound):
		return api.NotFoundError(codeNotFound, "Bundle not found.", nil)
	case errors.Is(err, ErrBundleExists):
		return api.ConflictError(api.ErrCodeResourceExists, "A bundle with this slug already exists.", nil)
	case errors.Is(err, ErrMarketplaceNotFound):
		return api.NotFoundError(codeNotFound, "Marketplace not found.", nil)
	case errors.Is(err, ErrRepositoryNotFound):
		return api.NotFoundError(codeNotFound, "The repository or ref of this Marketplace was not found.", nil)
	case errors.Is(err, ErrSkillNotFound):
		return api.NotFoundError(codeNotFound, "Skill not found.", nil)
	case errors.Is(err, ErrFileNotFound):
		return api.NotFoundError(codeNotFound, "File not found.", nil)
	case errors.Is(err, ErrBundleForbidden):
		return api.ForbiddenError(api.ErrCodeForbidden, "The agent may not use this skill bundle.", nil)
	case errors.Is(err, ErrCredentialUnavailable):
		return statusError(http.StatusBadGateway, codeMarketplaceUnavailable, "The credential for this Marketplace is unavailable.")
	case errors.Is(err, ErrMarketplaceTooLarge):
		return statusError(http.StatusInsufficientStorage, codeMarketplaceTooLarge, "This Marketplace would take the tenant past its skill storage budget.")
	case errors.Is(err, ErrGitHubFailure):
		return statusError(http.StatusBadGateway, codeMarketplaceUnavailable, "This Marketplace could not be loaded. Try again later.")
	case errors.Is(err, storage.ErrRedisUnavailable):
		return statusError(http.StatusServiceUnavailable, codeUnavailable, "Skills are unavailable right now. Try again later.")
	case errors.Is(err, context.DeadlineExceeded):
		return statusError(http.StatusGatewayTimeout, codeTimeout, "Loading this Marketplace took too long. Try again later.")
	default:
		return api.InternalError(api.ErrCodeInternalError, "Failed to read the Marketplace.", nil)
	}
}

// failureMessage is the product message for a Marketplace left out of a page.
func failureMessage(err error) string {
	if e := apiError(err); e.StatusCode != http.StatusInternalServerError {
		return e.Message
	}
	return "This Marketplace could not be loaded. Try again later."
}

func statusError(status int, code, message string) *api.APIError {
	return &api.APIError{Code: code, Message: message, StatusCode: status}
}
