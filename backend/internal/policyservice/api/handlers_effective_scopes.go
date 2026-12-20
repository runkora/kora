package api

import (
	"net/http"
	"slices"
	"strings"

	platformapi "github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// handleEffectiveScopes handles GET /policy/effective-scopes.
// Returns the full set of scopes the authenticated principal currently holds,
// derived from its OIDC roles (HUMAN only) and explicit grants. The PAT UI
// reads it to populate the scope selector, and kora-agents reads it with the
// caller's bearer to keep an agent's grant within its creator's scopes.
// The response also carries "entries": one vocabulary entry per scope, in the
// same order, with empty metadata for a scope that has no vocabulary entry.
func (c *Controller) handleEffectiveScopes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := c.claimsFromContext(w, r)
	if !ok {
		return
	}

	if claims.Kora.PrincipalType == token.PrincipalTypeSystem {
		platformapi.ErrorResponse(ctx, w, c.logger,
			platformapi.ForbiddenError(platformapi.ErrCodeForbidden,
				"effective scopes are not available for system principals", nil), nil)
		return
	}

	scopes, vocab, err := c.callerEffectiveScopesWithVocab(ctx, claims)
	if err != nil {
		platformapi.ErrorResponse(ctx, w, c.logger,
			platformapi.InternalError(platformapi.ErrCodeInternalError, "failed to resolve effective scopes", nil), err)
		return
	}

	covers := policy.ScopeCoverage(scopes)
	entries := make([]effectiveScopeEntry, 0, len(scopes))
	for _, e := range EffectiveScopeEntries(scopes, vocab) {
		entry := effectiveScopeEntry{
			Scope: e.Scope, ResourceType: e.ResourceType, Path: e.PathSegments, Action: e.Action, Description: e.Description,
		}
		// Built-in roles skip requires expansion. Warn about an unmet
		// prerequisite without naming a scope outside the caller's access.
		for _, dep := range e.Requires {
			if covers(dep) {
				entry.Requires = append(entry.Requires, dep)
			} else {
				entry.RequiresUnavailable = true
			}
		}
		// Suggestions come from the same rules that lint a grant write.
		// Only name companions the caller can select independently.
		if parts := strings.Split(e.Scope, ":"); len(parts) >= 2 {
			for _, rule := range coherenceRules {
				if rule.matches(parts) {
					companion := rule.companion(parts)
					if _, ok := slices.BinarySearch(scopes, companion); ok && !slices.Contains(entry.Requires, companion) {
						entry.Suggests = append(entry.Suggests, companion)
					}
				}
			}
		}
		entries = append(entries, entry)
	}

	platformapi.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"scopes": scopes, "entries": entries})
}

// effectiveScopeEntry is the wire shape of one entry. It omits the vocabulary
// registration metadata (registered_by, created_at) that is not the caller's concern.
type effectiveScopeEntry struct {
	Scope               string   `json:"scope"`
	ResourceType        string   `json:"resource_type"`
	Path                []string `json:"path"`
	Action              string   `json:"action"`
	Description         string   `json:"description,omitempty"`
	Requires            []string `json:"requires,omitempty"`
	Suggests            []string `json:"suggests,omitempty"`
	RequiresUnavailable bool     `json:"requires_unavailable,omitempty"`
}
