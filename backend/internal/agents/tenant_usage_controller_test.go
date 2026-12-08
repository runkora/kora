package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// usageByTenant serves the usage of each tenant and records the tenants it was asked for.
type usageByTenant struct {
	usage map[string]map[string]limits.Usage
	asked []string
	err   error
}

func (u *usageByTenant) TenantUsage(_ context.Context, tenantID string) (map[string]limits.Usage, error) {
	u.asked = append(u.asked, tenantID)
	return u.usage[tenantID], u.err
}

// limitsReadEvaluator allows platform:limits:read to the callers whose subject is in holders.
type limitsReadEvaluator struct {
	allowAllEvaluator
	holders map[string]bool
}

func (e limitsReadEvaluator) Check(_ context.Context, in policy.CheckInput) (policy.Result, error) {
	scope := in.ResourceType + ":" + strings.Join(in.PathSegments, ":") + ":" + in.Action
	return policy.Result{Allow: scope == "platform:limits:read" && in.Claims != nil && e.holders[in.Claims.Subject]}, nil
}

// claimsFromHeaders stands in for token verification: X-Tenant and X-Subject name the caller.
var claimsFromHeaders = mw.NewMiddleware(func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tenant := r.Header.Get("X-Tenant"); tenant != "" || r.Header.Get("X-Subject") != "" {
			claims := &token.PlatformClaims{Kora: token.KoraClaims{TenantID: tenant, PrincipalType: token.PrincipalTypeHuman}}
			claims.Subject = r.Header.Get("X-Subject")
			r = r.WithContext(token.WithClaims(r.Context(), claims))
		}
		next.ServeHTTP(w, r)
	})
})

var usageRoutes = []routescopes.RouteScope{{PathPrefix: "/api/v1/tenant/usage", Method: "GET", RequiredScope: "platform:limits:read"}}

// activeTenants is the registry's list of active tenants, with the limits some of them set.
type activeTenants struct {
	ids    []string
	limits map[string]declarative.Limits
}

func (a activeTenants) TenantIDs() []string { return a.ids }

func (a activeTenants) TenantLimits(id string) (declarative.Limits, bool) {
	l, ok := a.limits[id]
	return l, ok
}

// passThrough stands in for the delegation middleware of a caller that sends no delegation.
var passThrough = mw.NewMiddleware(func(next http.Handler) http.Handler { return next })

// delegationFromHeader stands in for delegation verification: X-Delegation puts a delegation in the context.
var delegationFromHeader = mw.NewMiddleware(func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Delegation") != "" {
			r = r.WithContext(policy.WithDelegation(r.Context(), &policy.DelegationClaims{}))
		}
		next.ServeHTTP(w, r)
	})
})

// delegatedAgentEvaluator allows platform:limits:read to a delegated agent only when its request carries a
// delegation, as the policy service refuses a delegated agent's grant without one.
type delegatedAgentEvaluator struct{ allowAllEvaluator }

func (delegatedAgentEvaluator) Check(ctx context.Context, in policy.CheckInput) (policy.Result, error) {
	return policy.Result{Allow: policy.DelegationFromContext(ctx) != nil}, nil
}

func usageServer(t *testing.T, reader tenantUsageReader) *httptest.Server {
	t.Helper()
	return usageServerWith(t, reader, passThrough, limitsReadEvaluator{holders: map[string]bool{"admin": true}})
}

func usageServerWith(t *testing.T, reader tenantUsageReader, delegation mw.Middleware, eval policy.Evaluator) *httptest.Server {
	t.Helper()
	return usageServerFor(t, reader, activeTenants{ids: []string{"acme", "other"}}, delegation, eval)
}

func usageServerFor(t *testing.T, reader tenantUsageReader, tenants activeTenants, delegation mw.Middleware, eval policy.Evaluator) *httptest.Server {
	t.Helper()
	logger := logging.NewLoggerWithOutput(io.Discard)
	c := NewTenantUsageController(reader, tenants, claimsFromHeaders, delegation, eval, usageRoutes, "", logger)
	srv := httptest.NewServer(api.NewAPI(context.Background(), logger).Server(context.Background(), 0, "", nil, c).Handler)
	t.Cleanup(srv.Close)
	return srv
}

func getTenantUsage(t *testing.T, srv *httptest.Server, tenant, subject string) (int, map[string]map[string]limits.Usage) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/tenant/usage", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tenant != "" {
		req.Header.Set("X-Tenant", tenant)
	}
	req.Header.Set("X-Subject", subject)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Usage map[string]limits.Usage `json:"usage"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, map[string]map[string]limits.Usage{"usage": body.Usage}
}

func TestTenantUsageAdminReadsOwnTenant(t *testing.T) {
	updated := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	reader := &usageByTenant{usage: map[string]map[string]limits.Usage{
		"acme":  {limits.Agents: {Used: 8, Limit: 10, Level: 80, UpdatedAt: updated}},
		"other": {limits.Agents: {Used: 1, Limit: 2, Level: 50, UpdatedAt: updated}},
	}}
	srv := usageServer(t, reader)

	code, body := getTenantUsage(t, srv, "acme", "admin")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	got, ok := body["usage"][limits.Agents]
	if !ok || got.Used != 8 || got.Limit != 10 || got.Level != 80 || !got.UpdatedAt.Equal(updated) {
		t.Errorf("usage = %+v, want the agents entry of acme", body["usage"])
	}
	if len(body["usage"]) != 1 {
		t.Errorf("usage has %d entries, want only the caller's tenant's", len(body["usage"]))
	}
	if len(reader.asked) != 1 || reader.asked[0] != "acme" {
		t.Errorf("read tenants %v, want only the tenant in the token", reader.asked)
	}
}

// A tenant that is not active in the registry has no usage to read, whatever its KoraTenant status still holds.
func TestTenantUsageOfATenantNotInTheRegistryIsEmpty(t *testing.T) {
	reader := &usageByTenant{usage: map[string]map[string]limits.Usage{
		"suspended": {limits.Agents: {Used: 8, Limit: 10, Level: 80}},
	}}
	srv := usageServer(t, reader)
	code, body := getTenantUsage(t, srv, "suspended", "admin")
	if code != http.StatusOK || len(body["usage"]) != 0 {
		t.Fatalf("status %d usage %v, want 200 and an empty map", code, body["usage"])
	}
	if len(reader.asked) != 0 {
		t.Errorf("read the status of %v, want no read for a tenant outside the registry", reader.asked)
	}
}

func TestTenantUsageNonAdminIsRefused(t *testing.T) {
	reader := &usageByTenant{}
	srv := usageServer(t, reader)
	if code, _ := getTenantUsage(t, srv, "acme", "member"); code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", code)
	}
	if len(reader.asked) != 0 {
		t.Errorf("a refused caller read %v", reader.asked)
	}
}

func TestTenantUsageEmptyWhenNothingIsWritten(t *testing.T) {
	srv := usageServer(t, &usageByTenant{})
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/tenant/usage", nil)
	req.Header.Set("X-Tenant", "acme")
	req.Header.Set("X-Subject", "admin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"usage":{},"configured":{}}` {
		t.Errorf("got %d %s, want 200 with an empty usage map", resp.StatusCode, raw)
	}
}

// The configured object carries the request rate and the sandbox size cap from the tenant's registry
// entry, next to the usage map. A limit the tenant does not set is left out, and another tenant's
// values never appear.
func TestTenantUsageReportsConfiguredLimits(t *testing.T) {
	tenants := activeTenants{
		ids: []string{"acme", "other", "bare"},
		limits: map[string]declarative.Limits{
			"acme": {
				Agents:            new(int32(10)),
				RequestsPerMinute: new(int32(600)),
				SandboxSize:       &declarative.SandboxSizeCap{CPU: "2", Memory: "4Gi"},
			},
			"other": {RequestsPerMinute: new(int32(5))},
			"bare":  {Agents: new(int32(3))},
		},
	}
	srv := usageServerFor(t, &usageByTenant{}, tenants, passThrough, limitsReadEvaluator{holders: map[string]bool{"admin": true}})
	for tenant, want := range map[string]string{
		"acme": `{"usage":{},"configured":{"requestsPerMinute":600,"sandboxSize":{"cpu":"2","memory":"4Gi"}}}`,
		"bare": `{"usage":{},"configured":{}}`,
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/tenant/usage", nil)
		req.Header.Set("X-Tenant", tenant)
		req.Header.Set("X-Subject", "admin")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != want {
			t.Errorf("%s: got %d %s, want 200 %s", tenant, resp.StatusCode, raw, want)
		}
	}
}

func TestTenantUsageNeedsATenantAndAReadableStatus(t *testing.T) {
	srv := usageServer(t, &usageByTenant{})
	if code, _ := getTenantUsage(t, srv, "", "admin"); code != http.StatusUnauthorized {
		t.Errorf("a token with no tenant: status = %d, want 401", code)
	}
	failing := usageServer(t, &usageByTenant{err: errors.New("api down")})
	if code, _ := getTenantUsage(t, failing, "acme", "admin"); code != http.StatusInternalServerError {
		t.Errorf("an unreadable status: status = %d, want 500", code)
	}
}

// A delegated agent reads usage when its delegation reaches scope enforcement, and is refused without it.
func TestTenantUsageDelegatedAgent(t *testing.T) {
	reader := &usageByTenant{usage: map[string]map[string]limits.Usage{"acme": {limits.Agents: {Used: 1}}}}
	srv := usageServerWith(t, reader, delegationFromHeader, delegatedAgentEvaluator{})
	for name, tc := range map[string]struct {
		delegation string
		want       int
	}{
		"with a delegation":    {"yes", http.StatusOK},
		"without a delegation": {"", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/tenant/usage", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Tenant", "acme")
			req.Header.Set("X-Subject", "agent")
			if tc.delegation != "" {
				req.Header.Set("X-Delegation", tc.delegation)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}
}
