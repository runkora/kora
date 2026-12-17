package policy_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// parityBundles compiles an active tenant with every kind of grant, role and
// budget, a tenant without budgets, and a tenant that has failed closed.
func parityBundles(t *testing.T) map[string][]byte {
	t.Helper()
	vocab := []*vocabulary.ScopeEntry{
		{Scope: "agents:types:read", ResourceType: "agents", PathSegments: []string{"types"}, Action: "read"},
		{Scope: "agents:runs:write", ResourceType: "agents", PathSegments: []string{"runs"}, Action: "write"},
		{Scope: "triggers:write", ResourceType: "triggers", Action: "write"},
		{Scope: "inference:invoke", ResourceType: "inference", Action: "invoke"},
		{Scope: "connection:gh:metadata:read", ResourceType: "connection", PathSegments: []string{"gh", "metadata"}, Action: "read"},
		{Scope: "connection:gh:contents:read", ResourceType: "connection", PathSegments: []string{"gh", "contents"}, Action: "read", Requires: []string{"connection:gh:metadata:read"}},
		{Scope: "mcp:srv:tool-a:use", ResourceType: "mcp", PathSegments: []string{"srv", "tool-a"}, Action: "use", Requires: []string{"connection:gh:contents:read"}},
		{Scope: "mcp:srv:tool-b:use", ResourceType: "mcp", PathSegments: []string{"srv", "tool-b"}, Action: "use"},
	}
	store := routes.NewStore()
	store.Replace([]*routes.Registration{{Service: "agents", Routes: []routes.RouteScope{
		{PathPrefix: "/api/v1/agents", Method: "GET", RequiredScope: "agents:types:read"},
		{PathPrefix: "/api/v1/me", Method: "GET", RequiredScope: ""},
	}}})
	c := bundle.NewCompiler(bundle.Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, store)

	gs := []*grants.Grant{
		{ID: "g-human", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "user-1", Scopes: []string{"agents:types:read", "triggers:write", "mcp:srv:use"},
			Budget: &grants.BudgetAssignment{LimitUSD: 50, ResetCadence: "monthly", PerRunLimitUSD: 5}},
		{ID: "g-agent", PrincipalType: grants.PrincipalTypeAgent, PrincipalID: "agent-1", Scopes: []string{"mcp:srv:tool-a:use", "agents:runs:write"},
			Budget: &grants.BudgetAssignment{LimitUSD: 10, ResetCadence: "weekly"}},
		{ID: "g-delegated", PrincipalType: grants.PrincipalTypeAgent, PrincipalID: "agent-2", Scopes: []string{"agents:types:read", "triggers:write", "inference:invoke"}, DelegationRequired: true},
		{ID: "g-pat", PrincipalType: grants.PrincipalTypePAT, PrincipalID: "pat-1", Scopes: []string{"agents:types:read"}},
	}
	rs := []*roles.RoleEntry{
		{ID: "r-analyst", Role: "analyst", Scopes: []string{"inference:invoke", "mcp:srv:tool-b:use"}, Budget: &roles.BudgetAssignment{LimitUSD: 20, ResetCadence: "monthly", Pooled: true}},
		{ID: "r-reader", Role: "reader", Scopes: []string{"agents:types:read"}},
	}
	tb := &tenantbudget.TenantBudget{TenantID: "t1", LimitUSD: 500, ResetCadence: "monthly"}
	t1, err := c.Compile("t1", gs, vocab, rs, tb, map[string][]string{"user-1": {"analyst"}, "user-2": {"reader", bundle.UserRole}})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := c.Compile("t2", gs[:1], vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t3, err := c.CompileDenyAll("t3", vocab)
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"t1": t1.Data, "t2": t2.Data, "t3": t3.Data}
}

func parityClaims(tenant string, typ token.PrincipalType, sub string, extra map[string]string) *token.PlatformClaims {
	c := &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: sub},
		Kora:             token.KoraClaims{TenantID: tenant, PrincipalType: typ, Claims: extra},
	}
	if typ == token.PrincipalTypePAT {
		c.Kora.PatID = "pat-1"
	}
	return c
}

// TestEvaluatorParity_SharedStore checks that the evaluator NewEvaluator
// builds, which every service embeds, decides every query as the evaluator
// with a store per query did, on the same bundles and inputs.
func TestEvaluatorParity_SharedStore(t *testing.T) {
	ctx := context.Background()
	bundles := parityBundles(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bundles[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]])
	}))
	t.Cleanup(srv.Close)
	shared := policy.NewEvaluator(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	perQuery, err := policy.NewPerQueryEvaluator(ctx, bundles)
	if err != nil {
		t.Fatal(err)
	}

	var principals []*token.PlatformClaims
	for _, tenant := range []string{"t1", "t2", "t3"} {
		principals = append(principals,
			parityClaims(tenant, token.PrincipalTypeHuman, "user-1", nil),
			parityClaims(tenant, token.PrincipalTypeHuman, "user-2", map[string]string{"roles": "reader, kora-user"}),
			parityClaims(tenant, token.PrincipalTypeHuman, "user-3", map[string]string{"roles": "platform-admin"}),
			parityClaims(tenant, token.PrincipalTypeAgent, "agent-1", map[string]string{"run_id": "run-1"}),
			parityClaims(tenant, token.PrincipalTypeAgent, "agent-2", nil),
			parityClaims(tenant, token.PrincipalTypePAT, "user-1", nil),
			parityClaims(tenant, token.PrincipalTypeService, "svc-1", nil),
		)
	}
	resources := []struct {
		typ    string
		path   []string
		action string
	}{
		{"agents", []string{"types"}, "read"},
		{"agents", []string{"runs"}, "write"},
		{"triggers", nil, "write"},
		{"inference", nil, "invoke"},
		{"mcp", []string{"srv", "tool-a"}, "use"},
		{"mcp", []string{"srv", "tool-b"}, "use"},
		{"connection", []string{"gh", "metadata"}, "read"},
		{"connection", []string{"gh", "contents"}, "write"},
		{"", nil, ""},
	}
	delegations := []*policy.DelegationClaims{
		nil,
		{Sub: "user-1", ActSub: "agent-2", RunID: "run-1", DelegatorPrincipalType: "HUMAN"},
		{Sub: "user-1", ActSub: "agent-2", RunID: "run-1", DelegatorPrincipalType: "HUMAN", Scopes: []string{"agents:types:read"}},
		{Sub: "user-2", ActSub: "agent-1", RunID: "run-2", DelegatorPrincipalType: "HUMAN"},
		{Sub: "user-1", ActSub: "agent-2", DelegatorPrincipalType: "HUMAN"},
	}

	checks, allowed, reasons := 0, 0, map[string]bool{}
	same := func(name string, a, b any) {
		t.Helper()
		if !reflect.DeepEqual(a, b) {
			// JSON follows the pointers some methods return, so the message shows values.
			gotJSON, _ := json.Marshal(a)
			wantJSON, _ := json.Marshal(b)
			t.Errorf("%s: shared store %s, store per query %s", name, gotJSON, wantJSON)
		}
	}
	for _, claims := range principals {
		who := fmt.Sprintf("%s/%s/%s", claims.Kora.TenantID, claims.Kora.PrincipalType, claims.Subject)
		for _, d := range delegations {
			for _, runID := range []string{"", "run-1"} {
				for _, res := range resources {
					in := policy.CheckInput{Claims: claims, Delegation: d, ResourceType: res.typ, PathSegments: res.path, Action: res.action, RunID: runID}
					got, gotErr := shared.Check(ctx, in)
					want, wantErr := perQuery.Check(ctx, in)
					same(fmt.Sprintf("Check %s %v %+v run=%s", who, res, d, runID), []any{got, gotErr}, []any{want, wantErr})
					checks++
					reasons[got.Reason] = true
					if got.Allow {
						allowed++
					}
				}
			}
			q := policy.QueryInput{Claims: claims, Delegation: d, ResourceType: "mcp", Action: "use", Candidates: []policy.Candidate{
				{ID: "a", PathSegments: []string{"srv", "tool-a"}}, {ID: "b", PathSegments: []string{"srv", "tool-b"}}, {ID: "c", PathSegments: []string{"other"}},
			}}
			got, gotErr := shared.Query(ctx, q)
			want, wantErr := perQuery.Query(ctx, q)
			same("Query "+who, []any{got, gotErr}, []any{want, wantErr})
		}
		sGot, sErr := shared.Scopes(ctx, policy.ScopesInput{Claims: claims})
		sWant, sWantErr := perQuery.Scopes(ctx, policy.ScopesInput{Claims: claims})
		same("Scopes "+who, []any{sGot, sErr}, []any{sWant, sWantErr})
		eGot, eErr := shared.ScopesExplain(ctx, policy.ScopesInput{Claims: claims})
		eWant, eWantErr := perQuery.ScopesExplain(ctx, policy.ScopesInput{Claims: claims})
		same("ScopesExplain "+who, []any{eGot, eErr}, []any{eWant, eWantErr})

		tenant, typ := claims.Kora.TenantID, string(claims.Kora.PrincipalType)
		for _, spend := range []float64{0, 9, 60} {
			req := policy.BudgetCheckRequest{PrincipalID: claims.Subject, PrincipalType: typ, Roles: []string{"analyst"}, RunID: "run-1", Spends: policy.BudgetSpends{
				Run:       spend / 10,
				Principal: map[string]float64{"monthly": spend, "weekly": spend},
				RolePools: map[string]float64{"analyst": spend},
				Tenant:    map[string]float64{"monthly": spend * 10},
			}}
			if spend > 0 {
				req.DelegatorID = "user-1"
			}
			bGot, bErr := shared.CheckBudget(ctx, tenant, req)
			bWant, bWantErr := perQuery.CheckBudget(ctx, tenant, req)
			same(fmt.Sprintf("CheckBudget %s spend=%v", who, spend), []any{bGot, bErr}, []any{bWant, bWantErr})
		}
		cGot, cErr := shared.GetBudgetCategories(ctx, tenant, typ, claims.Subject)
		cWant, cWantErr := perQuery.GetBudgetCategories(ctx, tenant, typ, claims.Subject)
		same("GetBudgetCategories "+who, []any{cGot, cErr}, []any{cWant, cWantErr})
	}
	for _, tenant := range []string{"t1", "t2", "t3"} {
		rGot, rErr := shared.GetRoleBudgets(ctx, tenant, []string{"analyst", "reader", "missing"})
		rWant, rWantErr := perQuery.GetRoleBudgets(ctx, tenant, []string{"analyst", "reader", "missing"})
		same("GetRoleBudgets "+tenant, []any{rGot, rErr}, []any{rWant, rWantErr})
		p1, r1, err1 := shared.ListBudgets(ctx, tenant)
		p2, r2, err2 := perQuery.ListBudgets(ctx, tenant)
		same("ListBudgets "+tenant, []any{p1, r1, err1}, []any{p2, r2, err2})
		tGot, tErr := shared.GetTenantBudget(ctx, tenant)
		tWant, tWantErr := perQuery.GetTenantBudget(ctx, tenant)
		same("GetTenantBudget "+tenant, []any{tGot, tErr}, []any{tWant, tWantErr})
		dGot, dErr := shared.TenantDenied(ctx, tenant)
		dWant, dWantErr := perQuery.TenantDenied(ctx, tenant)
		same("TenantDenied "+tenant, []any{dGot, dErr}, []any{dWant, dWantErr})
	}

	// The inputs must reach both sides of the decision, or parity says nothing.
	if allowed == 0 || allowed == checks || len(reasons) < 8 {
		t.Errorf("%d of %d checks allowed with %d distinct reasons %v, want a mix", allowed, checks, len(reasons), reasons)
	}
}
