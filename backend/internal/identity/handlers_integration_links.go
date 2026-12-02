package identity

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// triggersComponent is the SYSTEM component that resolves senders at ingest.
const triggersComponent = "kora-triggers"

// LinkController serves the account link routes beside the identity Controller.
type LinkController struct {
	base   *Controller
	links  *LinkService
	logger logging.Logger
}

// NewLinkController returns the account link routes. They authenticate through
// base's chains.
func NewLinkController(base *Controller, links *LinkService, logger logging.Logger) *LinkController {
	return &LinkController{base: base, links: links, logger: logger}
}

// GroupedBy returns the identity route prefix.
func (c *LinkController) GroupedBy() string { return "/identity" }

// Middleware returns nil. Each route names its own chain.
func (c *LinkController) Middleware() mw.MiddlewareHandler { return nil }

// Boot registers the account link routes.
//
//	GET    /identity/integration-links                     The caller's link state per integration.
//	POST   /identity/integration-links/{integration}/start Start a sign-in at the outside system.
//	POST   /identity/integration-links/callback            Complete the sign-in the caller started.
//	DELETE /identity/integration-links/{integration}       Remove the caller's link.
//	GET    /identity/integrations/{integration}/members    Tenant members with their link (identity:users:read).
//	GET    /identity/integration-link-counts               Linked members per integration (identity:users:read).
//	POST   /identity/internal/integration-links/resolve    The user behind a sender (kora-triggers only).
//	POST   /identity/internal/integration-links/object-key The key of an object a run source label shows (kora-triggers only).
//	POST   /identity/internal/integration-links/sweep      Remove links of deleted integrations (operator only).
func (c *LinkController) Boot(mux *api.Mux) {
	auth := c.base.authChain()
	mux.HandleWithMiddleware("GET /integration-links", auth, c.handleListLinks)
	mux.HandleWithMiddleware("POST /integration-links/callback", auth, c.handleCompleteLink)
	mux.HandleWithMiddleware("POST /integration-links/{integration}/start", auth, c.handleStartLink)
	mux.HandleWithMiddleware("DELETE /integration-links/{integration}", auth, c.handleUnlink)
	mux.HandleWithMiddleware("GET /integrations/{integration}/members", auth, c.handleListMembers)
	mux.HandleWithMiddleware("GET /integration-link-counts", auth, c.handleLinkCounts)

	// The edge refuses the /internal/ prefix. Each route admits one platform component.
	internal := func(component string) mw.MiddlewareHandler {
		return mw.MiddlewareChain(c.base.svc.AuthMiddleware(c.logger), mw.RequireSystemCaller(c.logger, component))
	}
	mux.HandleWithMiddleware("POST /internal/integration-links/resolve", internal(triggersComponent), c.handleResolveSender)
	mux.HandleWithMiddleware("POST /internal/integration-links/object-key", internal(triggersComponent), c.handleObjectKey)
	mux.HandleWithMiddleware("POST /internal/integration-links/sweep", internal(declarative.OperatorComponent), c.handleSweepLinks)
}

// person returns the signed-in human's claims. A link belongs to a person, and
// an agent, a service or a delegated run cannot hold or start one.
func (c *LinkController) person(w http.ResponseWriter, r *http.Request) (*token.PlatformClaims, bool) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return nil, false
	}
	if claims.Kora.PrincipalType != token.PrincipalTypeHuman {
		api.ErrorResponse(ctx, w, c.logger,
			api.ForbiddenError("person_required", "Sign in as a person to link an account.", nil), nil)
		return nil, false
	}
	return claims, true
}

// linkError maps a link service error to its API error.
func linkError(err error) *api.APIError {
	switch {
	case errors.Is(err, ErrIntegrationNotFound):
		return api.NotFoundError(api.ErrCodeResourceNotFound, "integration not found", nil)
	case errors.Is(err, ErrLinkNotFound):
		return api.NotFoundError(api.ErrCodeResourceNotFound, "no linked account for this integration", nil)
	case errors.Is(err, ErrLinkingNotSupported):
		return api.ConflictError("linking_not_supported", "Account linking is not available for this integration.", nil)
	case errors.Is(err, ErrInvalidReturnTo):
		return api.ValidationError(api.ErrCodeInvalidField, "return_to must be a relative path", map[string]any{"field": "return_to"})
	case errors.Is(err, ErrInvalidLinkState):
		return api.BadRequestError("invalid_state", "The sign-in expired or was already used. Start again.", nil)
	case errors.Is(err, ErrLinkStateOtherUser):
		return api.ForbiddenError(api.ErrCodeForbidden, "Someone else started this sign-in.", nil)
	case errors.Is(err, ErrAccountAlreadyLinked):
		return api.ConflictError("account_already_linked", "This account is linked to another person.", nil)
	case errors.Is(err, ErrWrongOrganization):
		return api.ConflictError("wrong_organization", "This account is not in the integration's organization.", nil)
	case errors.Is(err, ErrLinkRaced):
		return api.ConflictError(api.ErrCodeConflict, "Another link is in progress. Try again.", nil)
	case errors.Is(err, integrations.ErrSignInRefused), errors.Is(err, ErrPlatformTokenReturned):
		return &api.APIError{Code: "sign_in_failed", Message: "The provider refused the sign-in.", StatusCode: http.StatusBadGateway}
	case errors.Is(err, ErrSenderLookupFailed):
		return &api.APIError{Code: "sender_lookup_failed", Message: "The provider did not answer the sender lookup.", StatusCode: http.StatusBadGateway}
	case errors.Is(err, ErrObjectKeyLookupFailed):
		return &api.APIError{Code: "object_key_lookup_failed", Message: "The provider did not answer the object key lookup.", StatusCode: http.StatusBadGateway}
	case errors.Is(err, ErrLinkingUnavailable), errors.Is(err, ErrIntegrationSecretMissing):
		return api.ServiceUnavailableError("linking_unavailable", "Account linking is not available for this integration.", nil)
	default:
		return api.InternalError(api.ErrCodeInternalError, "account link request failed", nil)
	}
}

func (c *LinkController) fail(w http.ResponseWriter, r *http.Request, err error) {
	api.ErrorResponse(r.Context(), w, c.logger, linkError(err), err)
}

func (c *LinkController) handleListLinks(w http.ResponseWriter, r *http.Request) {
	claims, ok := c.person(w, r)
	if !ok {
		return
	}
	links, err := c.links.List(r.Context(), claims.Kora.TenantID, claims.Subject)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, map[string]any{"links": links})
}

type startLinkRequest struct {
	ReturnTo string `json:"return_to"`
}

func (c *LinkController) handleStartLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := c.person(w, r)
	if !ok {
		return
	}
	var req startLinkRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	authorizeURL, err := c.links.Start(ctx, claims.Kora.TenantID, claims.Subject, r.PathValue("integration"), req.ReturnTo)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]string{"authorize_url": authorizeURL})
}

type completeLinkRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

type completeLinkResponse struct {
	UserLink
	ReturnTo string `json:"return_to"`
}

func (c *LinkController) handleCompleteLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := c.person(w, r)
	if !ok {
		return
	}
	var req completeLinkRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	if req.Code == "" || req.State == "" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "code and state are required", nil), nil)
		return
	}
	link, returnTo, err := c.links.Complete(ctx, claims.Kora.TenantID, claims.Subject, req.Code, req.State)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	c.logger.Info(ctx, "integration account linked",
		logging.Field{Key: "integration", Value: link.Integration},
		logging.Field{Key: "user_id", Value: claims.Subject},
	)
	api.JSON(ctx, w, c.logger, http.StatusOK, completeLinkResponse{UserLink: link, ReturnTo: returnTo})
}

func (c *LinkController) handleUnlink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := c.person(w, r)
	if !ok {
		return
	}
	if err := c.links.Unlink(ctx, claims.Kora.TenantID, claims.Subject, r.PathValue("integration")); err != nil {
		c.fail(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusNoContent, nil)
}

type memberResponse struct {
	ID                  string     `json:"id"`
	Email               string     `json:"email"`
	DisplayName         string     `json:"display_name"`
	ExternalDisplayName *string    `json:"external_display_name,omitempty"`
	Method              *string    `json:"method"`
	LinkedAt            *time.Time `json:"linked_at,omitempty"`
}

type membersResponse struct {
	Members []memberResponse `json:"members"`
	Total   int              `json:"total"`
	Linked  int              `json:"linked"`
	Page    int              `json:"page"`
	Limit   int              `json:"limit"`
}

// Bounds on the member list's page number and search term.
const (
	maxMemberPage   = 1_000_000
	maxMemberSearch = 200
)

// handleListMembers takes search, state (linked or not_linked), page and limit.
func (c *LinkController) handleListMembers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}
	q := r.URL.Query()
	filter := IntegrationMemberFilter{Search: strings.TrimSpace(q.Get("search")), State: q.Get("state"), Page: 1, Limit: defaultUserProfileLimit}
	if len(filter.Search) > maxMemberSearch {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField, "search is too long", map[string]any{"field": "search", "max": maxMemberSearch}), nil)
		return
	}
	if filter.State != "" && filter.State != "linked" && filter.State != "not_linked" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField, "state must be linked or not_linked", map[string]any{"field": "state"}), nil)
		return
	}
	for field, dest := range map[string]*int{"page": &filter.Page, "limit": &filter.Limit} {
		v := q.Get(field)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		// The bound keeps the row offset, page times limit, far inside an int.
		if err != nil || n < 1 || n > maxMemberPage {
			api.ErrorResponse(ctx, w, c.logger,
				api.ValidationError(api.ErrCodeInvalidField, field+" must be a positive integer of at most "+strconv.Itoa(maxMemberPage),
					map[string]any{"field": field, "max": maxMemberPage}), nil)
			return
		}
		*dest = n
	}
	filter.Limit = min(filter.Limit, maxUserProfileLimit)

	page, err := c.links.Members(ctx, claims.Kora.TenantID, r.PathValue("integration"), filter)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	members := make([]memberResponse, 0, len(page.Members))
	for _, m := range page.Members {
		out := memberResponse{ID: m.ID, Email: m.Email, DisplayName: m.DisplayName}
		if m.Method != "" {
			out.ExternalDisplayName, out.Method, out.LinkedAt = &m.ExternalDisplayName, &m.Method, &m.LinkedAt
		}
		members = append(members, out)
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, membersResponse{
		Members: members, Total: page.Total, Linked: page.Linked, Page: filter.Page, Limit: filter.Limit,
	})
}

type linkCountsResponse struct {
	Members int            `json:"members"`
	Linked  map[string]int `json:"linked"`
}

func (c *LinkController) handleLinkCounts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		api.ErrorResponse(ctx, w, c.logger, api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}
	members, linked, err := c.links.Counts(ctx, claims.Kora.TenantID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, linkCountsResponse{Members: members, Linked: linked})
}

type resolveSenderRequest struct {
	TenantID       string `json:"tenant_id"`
	Integration    string `json:"integration"`
	ExternalUserID string `json:"external_user_id"`
}

func (c *LinkController) handleResolveSender(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req resolveSenderRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	if req.TenantID == "" || req.Integration == "" || req.ExternalUserID == "" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "tenant_id, integration and external_user_id are required", nil), nil)
		return
	}
	sender, err := c.links.Resolve(ctx, req.TenantID, req.Integration, req.ExternalUserID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, sender)
}

type objectKeyRequest struct {
	TenantID    string `json:"tenant_id"`
	Integration string `json:"integration"`
	Object      string `json:"object"`
}

// handleObjectKey returns the key a run source label shows for an outside
// object, "" when identity cannot read it.
func (c *LinkController) handleObjectKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req objectKeyRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	if req.TenantID == "" || req.Integration == "" || req.Object == "" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "tenant_id, integration and object are required", nil), nil)
		return
	}
	// The object becomes a path segment of the outside system's API.
	if _, err := uuid.Parse(req.Object); err != nil {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField, "object must be a UUID", nil), nil)
		return
	}
	key, err := c.links.ObjectKey(ctx, req.TenantID, req.Integration, req.Object)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]string{"key": key})
}

type sweepLinksRequest struct {
	TenantID     string           `json:"tenant_id"`
	Integrations []IntegrationRef `json:"integrations"`
}

func (c *LinkController) handleSweepLinks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req sweepLinksRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	// A missing list is refused: an empty one removes every link of the tenant.
	if req.TenantID == "" || req.Integrations == nil {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "tenant_id and integrations are required", nil), nil)
		return
	}
	removed, err := c.links.Sweep(ctx, req.TenantID, req.Integrations)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if removed > 0 {
		c.logger.Info(ctx, "integration account links swept",
			logging.Field{Key: "tenant_id", Value: req.TenantID},
			logging.Field{Key: "removed", Value: removed},
		)
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]int{"removed": removed})
}
