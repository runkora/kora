package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

const maxAttributionIDs = 100

// Limit the bytes decoded for a PAT write independently of the number of permissions.
const maxPATBodyBytes = 1 << 20

// handleCreatePAT handles POST /identity/tokens.
// Issues a new Personal Access Token for the authenticated caller.
// The raw token (prefixed with "kora_") is returned exactly once.
func (c *Controller) handleCreatePAT(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok {
		api.ErrorResponse(ctx, w, c.logger,
			api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}
	if c.refuseDelegated(ctx, w) {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxPATBodyBytes)
	var req CreatePATRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "name is required", map[string]any{"field": "name"}), nil)
		return
	}
	if len(name) > 128 {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField, "name must be 128 characters or fewer", map[string]any{"field": "name"}), nil)
		return
	}
	if req.ExpiresInDays < 0 {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField,
				fmt.Sprintf("expires_in_days must be 0 (use server default) or a positive value up to %d", c.svc.cfg.Token.PATMaxTTLDays),
				map[string]any{"field": "expires_in_days"}), nil)
		return
	}
	if req.ExpiresInDays > c.svc.cfg.Token.PATMaxTTLDays {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField,
				fmt.Sprintf("expires_in_days must not exceed %d", c.svc.cfg.Token.PATMaxTTLDays),
				map[string]any{"field": "expires_in_days", "max": c.svc.cfg.Token.PATMaxTTLDays}), nil)
		return
	}
	var valid bool
	req.Scopes, valid = c.validatePATScopes(ctx, w, req.Scopes)
	if !valid {
		return
	}

	req.Name = name
	resp, err := c.svc.CreatePAT(ctx, claims.Kora.TenantID, claims.Subject, claims, req)
	if err != nil {
		if errors.Is(err, ErrPATPrincipalType) {
			api.ErrorResponse(ctx, w, c.logger,
				api.ForbiddenError(api.ErrCodeForbidden, ErrPATPrincipalType.Error(), nil), nil)
			return
		}
		var scopeErr *ErrPATScopesForbiddenError
		if errors.As(err, &scopeErr) {
			api.ErrorResponse(ctx, w, c.logger,
				api.ForbiddenError(api.ErrCodeForbidden, scopeErr.Error(), map[string]any{"scopes": scopeErr.Scopes}), nil)
			return
		}
		api.ErrorResponse(ctx, w, c.logger,
			api.InternalError(api.ErrCodeInternalError, "failed to create PAT", nil), err)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusCreated, resp)
}

// validatePATScopes keeps the first occurrence of each permission in request order.
func (c *Controller) validatePATScopes(ctx context.Context, w http.ResponseWriter, scopes []string) ([]string, bool) {
	if len(scopes) == 0 {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "at least one scope is required", map[string]any{"field": "scopes"}), nil)
		return nil, false
	}
	seen := make(map[string]struct{})
	unique := scopes[:0]
	for _, scope := range scopes {
		if _, ok := seen[scope]; ok {
			continue
		}
		if !policy.IsValidScopeName(scope) {
			api.ErrorResponse(ctx, w, c.logger,
				api.ValidationError(api.ErrCodeInvalidField,
					"scope names must match "+policy.ScopeNameGrammar,
					map[string]any{"field": "scopes", "invalid": scope}), nil)
			return nil, false
		}
		seen[scope] = struct{}{}
		unique = append(unique, scope)
	}
	return unique, true
}

// handleListPATs handles GET /identity/tokens.
// Returns all active PATs for the authenticated caller.
func (c *Controller) handleListPATs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok {
		api.ErrorResponse(ctx, w, c.logger,
			api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}

	resp, err := c.svc.ListPATs(ctx, claims.Kora.TenantID, claims.Subject)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger,
			api.InternalError(api.ErrCodeInternalError, "failed to list PATs", nil), err)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

// handleUpdatePATScopes handles PATCH /identity/tokens/{id}/scopes.
// Replaces the scope set on an existing PAT. The new scopes must be a subset
// of the caller's current effective scopes. Returns 404 for PATs that belong
// to a different user to prevent cross-user enumeration.
func (c *Controller) handleUpdatePATScopes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok {
		api.ErrorResponse(ctx, w, c.logger,
			api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}
	if c.refuseDelegated(ctx, w) {
		return
	}

	patID := r.PathValue("id")
	if patID == "" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "id is required", map[string]any{"field": "id"}), nil)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxPATBodyBytes)
	var req UpdatePATScopesRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	var valid bool
	req.Scopes, valid = c.validatePATScopes(ctx, w, req.Scopes)
	if !valid {
		return
	}

	if err := c.svc.UpdatePATScopes(ctx, claims.Kora.TenantID, claims.Subject, patID, claims, req); err != nil {
		var scopeErr *ErrPATScopesForbiddenError
		switch {
		case errors.Is(err, ErrPATPrincipalType):
			api.ErrorResponse(ctx, w, c.logger,
				api.ForbiddenError(api.ErrCodeForbidden, ErrPATPrincipalType.Error(), nil), nil)
		case errors.Is(err, ErrPATGrantCleanup):
			api.ErrorResponse(ctx, w, c.logger,
				api.InternalError(api.ErrCodeInternalError, "A grant could not be removed. This key may have more permissions than shown. Revoke it and create a new key.", nil), err)
		case errors.Is(err, ErrPATChanged):
			api.ErrorResponse(ctx, w, c.logger,
				api.ConflictError(api.ErrCodeConflict, "This API key changed. Refresh the page and reopen it to review the latest permissions.", nil), nil)
		case errors.Is(err, ErrPATNotFound):
			api.ErrorResponse(ctx, w, c.logger,
				api.NotFoundError(api.ErrCodeResourceNotFound, "PAT not found", nil), nil)
		case errors.As(err, &scopeErr):
			api.ErrorResponse(ctx, w, c.logger,
				api.ForbiddenError(api.ErrCodeForbidden, scopeErr.Error(), map[string]any{"scopes": scopeErr.Scopes}), nil)
		case errors.Is(err, ErrPATGrantUnconfirmed):
			api.ErrorResponse(ctx, w, c.logger,
				api.InternalError(api.ErrCodeInternalError, "Could not confirm which permissions are active. If you need to remove access immediately, revoke the key and create a replacement.", nil), err)
		default:
			api.ErrorResponse(ctx, w, c.logger,
				api.InternalError(api.ErrCodeInternalError, "Could not update API key permissions.", nil), err)
		}
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusNoContent, nil)
}

// handleRevokePAT handles DELETE /identity/tokens/{id}.
// Revokes a PAT by ID, scoped to the authenticated caller.
// Returns 404 for both missing tokens and tokens belonging to other users
// to prevent cross-user information leakage.
func (c *Controller) handleRevokePAT(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok {
		api.ErrorResponse(ctx, w, c.logger,
			api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}

	patID := r.PathValue("id")
	if patID == "" {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeMissingField, "id is required", map[string]any{"field": "id"}), nil)
		return
	}

	if err := c.svc.RevokePAT(ctx, claims.Kora.TenantID, claims.Subject, patID); err != nil {
		// Intentionally returns 404 for both missing tokens and tokens that belong
		// to a different user. This prevents cross-user token enumeration: a caller
		// cannot distinguish "does not exist" from "exists but belongs to someone else".
		if errors.Is(err, ErrPATNotFound) {
			api.ErrorResponse(ctx, w, c.logger,
				api.NotFoundError(api.ErrCodeResourceNotFound, "PAT not found", nil), nil)
			return
		}
		api.ErrorResponse(ctx, w, c.logger,
			api.InternalError(api.ErrCodeInternalError, "failed to revoke PAT", nil), err)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusNoContent, nil)
}

// handleGetPATAttribution handles GET /identity/tokens/attribution?ids=<comma-separated PAT UUIDs>.
// Resolves a batch of PAT IDs to the user profiles that own them.
// Intended for admin dashboards that display PAT grants with human-readable attribution.
// IDs not found or whose owners have no profile are silently omitted from the response.
func (c *Controller) handleGetPATAttribution(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok {
		api.ErrorResponse(ctx, w, c.logger,
			api.UnauthorizedError(api.ErrCodeUnauthorized, "unauthorized", nil), nil)
		return
	}

	rawIDs := r.URL.Query().Get("ids")
	if rawIDs == "" {
		api.JSON(ctx, w, c.logger, http.StatusOK, PATAttributionResponse{
			Attribution: map[string]PATGrantAttribution{},
		})
		return
	}

	var patIDs []string
	for id := range strings.SplitSeq(rawIDs, ",") {
		if t := strings.TrimSpace(id); t != "" {
			patIDs = append(patIDs, t)
		}
	}
	if len(patIDs) > maxAttributionIDs {
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeInvalidField,
				fmt.Sprintf("ids must not exceed %d entries", maxAttributionIDs),
				map[string]any{"field": "ids", "max": maxAttributionIDs}), nil)
		return
	}

	attribution, err := c.svc.GetPATAttribution(ctx, claims.Kora.TenantID, patIDs)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger,
			api.InternalError(api.ErrCodeInternalError, "failed to resolve PAT attribution", nil), err)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusOK, PATAttributionResponse{Attribution: attribution})
}

// refuseDelegated writes 403 for a delegated run. A PAT it minted or widened
// would carry the agent's grant without the delegation bound and outlive the run.
func (c *Controller) refuseDelegated(ctx context.Context, w http.ResponseWriter) bool {
	if policy.DelegationFromContext(ctx) == nil {
		return false
	}
	api.ErrorResponse(ctx, w, c.logger,
		api.ForbiddenError(api.ErrCodeForbidden, "a delegated run cannot create or change personal access tokens", nil), nil)
	return true
}
