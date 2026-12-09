package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// tenantEvaluator answers as a loaded bundle does: a denied tenant's checks
// fail with deny:tenant_denied, and every other check is allowed.
type tenantEvaluator struct{ denied map[string]bool }

func (e tenantEvaluator) Check(_ context.Context, in policy.CheckInput) (policy.Result, error) {
	if e.denied[in.Claims.Kora.TenantID] {
		return policy.Result{Reason: ReasonTenantDenied}, nil
	}
	return policy.Result{Allow: true, Reason: "grant:" + policy.DeriveRequiredScope(in.ResourceType, in.PathSegments, in.Action)}, nil
}

func (e tenantEvaluator) TenantDenied(_ context.Context, tenantID string) (bool, error) {
	return e.denied[tenantID], nil
}

// unreadableEvaluator cannot load any tenant's bundle.
type unreadableEvaluator struct{ tenantEvaluator }

func (unreadableEvaluator) TenantDenied(context.Context, string) (bool, error) {
	return false, context.DeadlineExceeded
}

// TestScopeEnforcement_RouteWithoutScopeChecksOnlyTenantCallers covers the
// other branches on a route without a scope. An unreadable bundle answers 403,
// and a SYSTEM principal or a caller with no tenant is not checked.
func TestScopeEnforcement_RouteWithoutScopeChecksOnlyTenantCallers(t *testing.T) {
	t.Parallel()
	routes := []routescopes.RouteScope{{PathPrefix: "/api/v1/identity/tokens", Method: "POST"}}
	chain := MiddlewareChain(ScopeEnforcementMiddleware(unreadableEvaluator{}, routes, "", logging.NewLoggerWithOutput(io.Discard)))
	h := chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	system := runCtxAgentClaims("")
	system.Kora.PrincipalType = token.PrincipalTypeSystem

	for name, tc := range map[string]struct {
		claims     *token.PlatformClaims
		wantStatus int
	}{
		"tenant caller, unreadable bundle": {runCtxAgentClaims("t1"), http.StatusForbidden},
		"system principal":                 {system, http.StatusOK},
		"caller with no tenant":            {runCtxAgentClaims(""), http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/identity/tokens", nil)
			req = req.WithContext(token.WithClaims(req.Context(), tc.claims))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}
}

// TestScopeEnforcement_RefusesADeniedTenant covers a caller whose tenant has
// failed closed. A route without a scope and a scoped route both answer 403
// with deny:tenant_denied. A healthy tenant reaches the handler on both.
func TestScopeEnforcement_RefusesADeniedTenant(t *testing.T) {
	t.Parallel()
	routes := []routescopes.RouteScope{
		{PathPrefix: "/api/v1/identity/tokens", Method: "POST"},
		{PathPrefix: "/v1/messages", Method: "POST", RequiredScope: "inference:invoke"},
	}
	eval := tenantEvaluator{denied: map[string]bool{"failed": true}}
	chain := MiddlewareChain(ScopeEnforcementMiddleware(eval, routes, "", logging.NewLoggerWithOutput(io.Discard)))
	h := chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	for _, tc := range []struct {
		tenant, path string
		wantStatus   int
	}{
		{"failed", "/api/v1/identity/tokens", http.StatusForbidden},
		{"failed", "/v1/messages", http.StatusForbidden},
		{"healthy", "/api/v1/identity/tokens", http.StatusOK},
		{"healthy", "/v1/messages", http.StatusOK},
	} {
		t.Run(tc.tenant+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, nil)
			req = req.WithContext(token.WithClaims(req.Context(), runCtxAgentClaims(tc.tenant)))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusForbidden && !strings.Contains(rec.Body.String(), ReasonTenantDenied) {
				t.Errorf("body = %s, want the reason %s", rec.Body.String(), ReasonTenantDenied)
			}
		})
	}
}
