package bundle_test

import (
	"bytes"
	"context"
	"testing"

	opabundle "github.com/open-policy-agent/opa/v1/bundle"
	"github.com/open-policy-agent/opa/v1/rego"

	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
)

const (
	tenantDeniedReason = "deny:tenant_denied"
	failedTenantID     = "failed-tenant"
	denyAllAgentID     = "spiffe://runkora.test/tenant/test-tenant/agent/plain"
	denyAllMarkedID    = "spiffe://runkora.test/tenant/test-tenant/agent/marked"
	failedAgentID      = "spiffe://runkora.test/tenant/failed-tenant/agent/plain"
	failedMarkedAgent  = "spiffe://runkora.test/tenant/failed-tenant/agent/marked"
)

// denyAllRoutes holds a scoped route and a route registered without a scope.
var denyAllRoutes = []routes.RouteScope{
	{PathPrefix: "/v1/chat/completions", Method: "POST", RequiredScope: "inference:invoke"},
	{PathPrefix: "/api/v1/identity/tokens", Method: "POST", AuthenticatedOnly: true},
}

func tenantGrants(tenantID, plainID, markedID string) []*grants.Grant {
	return []*grants.Grant{
		{TenantID: tenantID, PrincipalType: grants.PrincipalTypeAgent, PrincipalID: plainID, Scopes: []string{"inference:invoke"}},
		{TenantID: tenantID, PrincipalType: grants.PrincipalTypeAgent, PrincipalID: markedID, Scopes: []string{"inference:invoke"}, DelegationRequired: true},
	}
}

// denyAllCase is one request and the decision a healthy tenant gets for it.
type denyAllCase struct {
	name, principal, method, path string
	delegated                     bool
	healthyAllow                  bool
	healthyReason                 string
}

func denyAllCases(plainID, markedID string) []denyAllCase {
	return []denyAllCase{
		{"scoped route", plainID, "POST", "/v1/chat/completions", false, true, "grant:inference:invoke"},
		{"route without a scope", plainID, "POST", "/api/v1/identity/tokens", false, true, "allow:authenticated"},
		{"delegation-required agent without a delegation", markedID, "POST", "/api/v1/identity/tokens", false, false, "deny:delegation_required"},
		{"delegation-required agent with a delegation", markedID, "POST", "/api/v1/identity/tokens", true, true, "allow:authenticated"},
	}
}

// prepareTenantBundle compiles the tenant's normal bundle, or its deny-all
// bundle, and prepares it as an OPA sidecar evaluates it.
func prepareTenantBundle(t *testing.T, jwksURL string, denied bool) rego.PreparedEvalQuery {
	t.Helper()
	store := routes.NewStore()
	store.Replace([]*routes.Registration{{Service: "test", Routes: denyAllRoutes}})
	compiler := bundle.NewCompiler(bundle.Config{JWKSURL: jwksURL, Issuer: "kora", Audience: "kora-platform"}, store)
	compile := func() (*bundle.CachedBundle, error) {
		return compiler.Compile(testTenantID, tenantGrants(testTenantID, denyAllAgentID, denyAllMarkedID), nil, nil, nil, nil)
	}
	if denied {
		compile = func() (*bundle.CachedBundle, error) { return compiler.CompileDenyAll(testTenantID, nil) }
	}
	cached, err := compile()
	if err != nil {
		t.Fatal(err)
	}
	b, err := opabundle.NewReader(bytes.NewReader(cached.Data)).Read()
	if err != nil {
		t.Fatal(err)
	}
	pq, err := rego.New(
		rego.Query(`x := {"allow": data.kora.authz.allow, "reason": data.kora.authz.reason}`),
		rego.ParsedBundle(testTenantID, &b),
	).PrepareForEval(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return pq
}

func requestHeaders(t *testing.T, tenantID, principalID string, delegated bool) map[string]string {
	t.Helper()
	headers := map[string]string{
		":authority":    "api.example.com",
		"authorization": "Bearer " + signTestJWT(t, "AGENT", tenantID, principalID, nil),
	}
	if delegated {
		headers["x-kora-delegation-token"] = signDelegationJWT(t, testDelegateID, nil)
	}
	return headers
}

// TestDenyAll_TenantBundleDeniesEveryRoute covers the OPA sidecar. The deny-all
// bundle denies a scoped route, a route without a scope and a delegation-required
// agent, each of which the tenant's normal bundle decides as before.
func TestDenyAll_TenantBundleDeniesEveryRoute(t *testing.T) {
	jwks := startJWKSServer(t).URL + "/jwks"
	normal, denyAll := prepareTenantBundle(t, jwks, false), prepareTenantBundle(t, jwks, true)

	for _, tc := range denyAllCases(denyAllAgentID, denyAllMarkedID) {
		t.Run(tc.name, func(t *testing.T) {
			headers := requestHeaders(t, testTenantID, tc.principal, tc.delegated)
			if allow, reason := evalLayer1(t, normal, tc.method, tc.path, headers); allow != tc.healthyAllow || reason != tc.healthyReason {
				t.Errorf("normal bundle: allow=%v reason=%q, want allow=%v reason=%q", allow, reason, tc.healthyAllow, tc.healthyReason)
			}
			if allow, reason := evalLayer1(t, denyAll, tc.method, tc.path, headers); allow || reason != tenantDeniedReason {
				t.Errorf("deny-all bundle: allow=%v reason=%q, want a deny with %q", allow, reason, tenantDeniedReason)
			}
		})
	}
}

// TestDenyAll_GatewayDeniesOnlyTheFailedTenant covers the edge. In one gateway
// bundle a failed tenant is denied every request, and a healthy tenant's
// decisions are unchanged.
func TestDenyAll_GatewayDeniesOnlyTheFailedTenant(t *testing.T) {
	pq := compileAndPrepareGateway(t, gatewayBundleOpts{
		jwksURL:      startJWKSServer(t).URL + "/jwks",
		tenantIDs:    []string{failedTenantID, testTenantID},
		globalRoutes: denyAllRoutes,
		grants: map[string][]*grants.Grant{
			testTenantID: tenantGrants(testTenantID, denyAllAgentID, denyAllMarkedID),
		},
		denied: map[string]bool{failedTenantID: true},
	})

	for _, tc := range denyAllCases(denyAllAgentID, denyAllMarkedID) {
		t.Run("healthy/"+tc.name, func(t *testing.T) {
			allow, reason := evalGateway(t, pq, tc.method, tc.path, requestHeaders(t, testTenantID, tc.principal, tc.delegated))
			if allow != tc.healthyAllow || reason != tc.healthyReason {
				t.Errorf("allow=%v reason=%q, want allow=%v reason=%q", allow, reason, tc.healthyAllow, tc.healthyReason)
			}
		})
	}
	for _, tc := range denyAllCases(failedAgentID, failedMarkedAgent) {
		t.Run("failed/"+tc.name, func(t *testing.T) {
			if allow, reason := evalGateway(t, pq, tc.method, tc.path, requestHeaders(t, failedTenantID, tc.principal, tc.delegated)); allow || reason != tenantDeniedReason {
				t.Errorf("allow=%v reason=%q, want a deny with %q", allow, reason, tenantDeniedReason)
			}
		})
	}
}

// TestDenyAll_GatewayIgnoresRowsPassedForADeniedTenant covers the compiler on
// its own. Grants passed for a denied tenant do not reach its gateway entry.
func TestDenyAll_GatewayIgnoresRowsPassedForADeniedTenant(t *testing.T) {
	pq := compileAndPrepareGateway(t, gatewayBundleOpts{
		jwksURL:      startJWKSServer(t).URL + "/jwks",
		tenantIDs:    []string{failedTenantID},
		globalRoutes: denyAllRoutes,
		grants:       map[string][]*grants.Grant{failedTenantID: tenantGrants(failedTenantID, failedAgentID, failedMarkedAgent)},
		denied:       map[string]bool{failedTenantID: true},
	})

	if allow, reason := evalGateway(t, pq, "POST", "/v1/chat/completions", requestHeaders(t, failedTenantID, failedAgentID, false)); allow || reason != tenantDeniedReason {
		t.Errorf("allow=%v reason=%q, want a deny with %q", allow, reason, tenantDeniedReason)
	}
}
