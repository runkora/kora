package egressgw

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/runkora/kora/backend/internal/credentials"
	"github.com/runkora/kora/backend/internal/platform/integrations/github"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	platformtoken "github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/platform/token/tokentest"
)

const mintedToken = "ghs_minted-token-value"

// mintConnector mints a fixed standalone token, or fails with err.
type mintConnector struct {
	rcConnector
	err   error
	mints *int
	asked *map[string]string
}

func (c mintConnector) MintStandalone(_ context.Context, permissions map[string]string) (credentials.Credential, error) {
	*c.mints++
	if c.asked != nil {
		*c.asked = permissions
	}
	return credentials.Credential{Token: mintedToken, ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)}, c.err
}

// mintAdapter opens a connector with a standalone mint.
type mintAdapter struct {
	rcAdapter
	err   error
	mints *int
	asked *map[string]string
}

func (a mintAdapter) Open(credentials.Connection) (credentials.Connector, error) {
	return mintConnector{err: a.err, mints: a.mints, asked: a.asked}, nil
}

// tenantLister returns the connections of the tenant asked for.
type tenantLister []*credentials.Connection

func (l tenantLister) ListByTenant(_ context.Context, tenantID string) ([]*credentials.Connection, error) {
	var out []*credentials.Connection
	for _, c := range l {
		if c.TenantID == tenantID {
			out = append(out, c)
		}
	}
	return out, nil
}

func mintRequestAs(c *MintController, name, body string, claims *platformtoken.PlatformClaims) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/connections/"+name+"/token", strings.NewReader(body))
	req.SetPathValue("name", name)
	if claims != nil {
		req = req.WithContext(platformtoken.WithClaims(req.Context(), claims))
	}
	rec := httptest.NewRecorder()
	// The caller check of Middleware, without the token verification before it.
	mw.MiddlewareChain(mw.RequireSystemCaller(c.logger, mintCallers...))(http.HandlerFunc(c.handleMint)).ServeHTTP(rec, req)
	return rec
}

func systemClaims(component string) *platformtoken.PlatformClaims {
	claims := &platformtoken.PlatformClaims{}
	claims.Kora.PrincipalType, claims.Kora.DisplayName = platformtoken.PrincipalTypeSystem, component
	return claims
}

func TestMintEndpoint(t *testing.T) {
	conns := tenantLister{
		{TenantID: "example", Name: "github-example-org", Adapter: credentials.AdapterGitHubApp, Integration: "github-example-org"},
		{TenantID: "example", Name: "standalone", Adapter: credentials.AdapterGitHubApp},
	}
	agent := &platformtoken.PlatformClaims{}
	agent.Kora.PrincipalType, agent.Kora.DisplayName, agent.Kora.TenantID = "AGENT", "tool-gateway", "example"

	cases := []struct {
		name, connection, body string
		claims                 *platformtoken.PlatformClaims
		mintErr                error
		want                   int
		minted                 bool
	}{
		{"the tool gateway", "github-example-org", `{"tenant_id":"example"}`, systemClaims("tool-gateway"), nil, http.StatusOK, true},
		{"kora-triggers", "github-example-org", `{"tenant_id":"example","permissions":{"checks":"write"}}`, systemClaims("kora-triggers"), nil, http.StatusOK, true},
		{"an agent named like the tool gateway", "github-example-org", `{"tenant_id":"example"}`, agent, nil, http.StatusForbidden, false},
		{"no tenant", "github-example-org", `{}`, systemClaims("tool-gateway"), nil, http.StatusBadRequest, false},
		{"a standalone connection", "standalone", `{"tenant_id":"example"}`, systemClaims("tool-gateway"), nil, http.StatusForbidden, false},
		{"the upstream refuses the permissions", "github-example-org", `{"tenant_id":"example"}`, systemClaims("tool-gateway"), credentials.ErrCredentialScopeRejected, http.StatusConflict, true},
		{"a permission above the ceiling", "github-example-org", `{"tenant_id":"example","permissions":{"contents":"write"}}`, systemClaims("tool-gateway"), credentials.ErrPermissionAboveCeiling, http.StatusConflict, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			mints := 0
			reg := NewAdapterRegistry()
			reg.Register(mintAdapter{rcAdapter: rcAdapter{typ: credentials.AdapterGitHubApp}, err: tc.mintErr, mints: &mints})
			c := NewMintController(conns, reg, nil, logging.NewLoggerWithOutput(&logs))

			rec := mintRequestAs(c, tc.connection, tc.body, tc.claims)
			if rec.Code != tc.want || (mints == 1) != tc.minted {
				t.Fatalf("status = %d, mints = %d, want %d and minted %v: %s", rec.Code, mints, tc.want, tc.minted, rec.Body)
			}
			if strings.Contains(logs.String(), mintedToken) {
				t.Errorf("the token is in the logs: %s", logs.String())
			}
			if tc.want != http.StatusOK {
				if strings.Contains(rec.Body.String(), mintedToken) {
					t.Errorf("a refusal carries the token: %s", rec.Body)
				}
				return
			}
			var got mintResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Token != mintedToken || got.ExpiresAt.IsZero() {
				t.Errorf("response = %s (%v)", rec.Body, err)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
}

// The controller's own middleware admits the platform tokens of the tool
// gateway and kora-triggers, and refuses every other caller before the handler runs.
func TestMintController_MiddlewareAdmitsOnlyMintCallers(t *testing.T) {
	signer := tokentest.NewSigner(t)
	system := func(component string) string {
		return signer.Sign(t, jwt.MapClaims{"sub": component, "jti": "jti-" + component, "kora": map[string]any{"principal_type": "SYSTEM", "display_name": component}})
	}
	for name, tc := range map[string]struct {
		bearer string
		want   int
	}{
		"the tool gateway":         {system("tool-gateway"), http.StatusOK},
		"kora-triggers":            {system("kora-triggers"), http.StatusOK},
		"another system component": {system("kora-agents"), http.StatusForbidden},
		"an agent":                 {signer.Agent(t, "agent-1", "example"), http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			mints := 0
			reg := NewAdapterRegistry()
			reg.Register(mintAdapter{rcAdapter: rcAdapter{typ: credentials.AdapterGitHubApp}, mints: &mints})
			conns := tenantLister{{TenantID: "example", Name: "github-example-org", Adapter: credentials.AdapterGitHubApp, Integration: "github-example-org"}}
			c := NewMintController(conns, reg, signer.Verifier, logging.NewLoggerWithOutput(&bytes.Buffer{}))

			req := tokentest.Request(http.MethodPost, "/internal/connections/github-example-org/token", tc.bearer, "")
			req.Body = io.NopCloser(strings.NewReader(`{"tenant_id":"example","permissions":{"checks":"write"}}`))
			req.SetPathValue("name", "github-example-org")
			rec := httptest.NewRecorder()
			c.Middleware()(http.HandlerFunc(c.handleMint)).ServeHTTP(rec, req)

			if rec.Code != tc.want || (mints == 1) != (tc.want == http.StatusOK) {
				t.Errorf("status = %d, mints = %d, want %d: %s", rec.Code, mints, tc.want, rec.Body)
			}
		})
	}
}

// The requested permissions reach the adapter unchanged.
func TestMintEndpointPassesPermissions(t *testing.T) {
	mints, asked := 0, map[string]string(nil)
	reg := NewAdapterRegistry()
	reg.Register(mintAdapter{rcAdapter: rcAdapter{typ: credentials.AdapterGitHubApp}, mints: &mints, asked: &asked})
	conns := tenantLister{{TenantID: "example", Name: "github-example-org", Adapter: credentials.AdapterGitHubApp, Integration: "github-example-org"}}
	c := NewMintController(conns, reg, nil, logging.NewLoggerWithOutput(&bytes.Buffer{}))

	rec := mintRequestAs(c, "github-example-org", `{"tenant_id":"example","permissions":{"checks":"write","issues":"write"}}`, systemClaims("kora-triggers"))
	if rec.Code != http.StatusOK || len(asked) != 2 || asked["checks"] != "write" || asked["issues"] != "write" {
		t.Errorf("status = %d, permissions = %v", rec.Code, asked)
	}
}

// Each caller mints only the adapters and permissions it uses. kora-triggers
// never gets a GitHub App connection's whole ceiling, and the tool gateway
// never gets a Slack bot token.
func TestMintEndpointBindsEachCaller(t *testing.T) {
	conns := tenantLister{
		{TenantID: "example", Name: "github", Adapter: credentials.AdapterGitHubApp, Integration: "github"},
		{TenantID: "example", Name: "slack", Adapter: credentials.AdapterSlackBot, Integration: "slack"},
		{TenantID: "example", Name: "plane", Adapter: credentials.AdapterAPIKey, Integration: "plane"},
	}
	triggers, tools := systemClaims("kora-triggers"), systemClaims("tool-gateway")
	for _, tc := range []struct {
		name, connection, body string
		claims                 *platformtoken.PlatformClaims
		want                   int
	}{
		{"kora-triggers with the feedback permissions", "github", `{"tenant_id":"example","permissions":{"checks":"write","issues":"write","pull_requests":"write"}}`, triggers, http.StatusOK},
		{"kora-triggers with the whole ceiling", "github", `{"tenant_id":"example"}`, triggers, http.StatusForbidden},
		{"kora-triggers with an empty permissions map", "github", `{"tenant_id":"example","permissions":{}}`, triggers, http.StatusForbidden},
		{"kora-triggers with another permission", "github", `{"tenant_id":"example","permissions":{"checks":"write","contents":"write"}}`, triggers, http.StatusForbidden},
		{"kora-triggers at another level", "github", `{"tenant_id":"example","permissions":{"checks":"read"}}`, triggers, http.StatusForbidden},
		{"kora-triggers with a bot token", "slack", `{"tenant_id":"example"}`, triggers, http.StatusOK},
		{"kora-triggers narrowing a bot token", "slack", `{"tenant_id":"example","permissions":{"checks":"write"}}`, triggers, http.StatusForbidden},
		{"kora-triggers with an API key", "plane", `{"tenant_id":"example"}`, triggers, http.StatusForbidden},
		{"the tool gateway with the whole ceiling", "github", `{"tenant_id":"example"}`, tools, http.StatusOK},
		{"the tool gateway with a bot token", "slack", `{"tenant_id":"example"}`, tools, http.StatusForbidden},
		{"the tool gateway with an API key", "plane", `{"tenant_id":"example"}`, tools, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mints := 0
			reg := NewAdapterRegistry()
			for _, typ := range []credentials.AdapterType{credentials.AdapterGitHubApp, credentials.AdapterSlackBot, credentials.AdapterAPIKey} {
				reg.Register(mintAdapter{rcAdapter: rcAdapter{typ: typ}, mints: &mints})
			}
			c := NewMintController(conns, reg, nil, logging.NewLoggerWithOutput(&bytes.Buffer{}))

			rec := mintRequestAs(c, tc.connection, tc.body, tc.claims)
			if rec.Code != tc.want || (mints == 1) != (tc.want == http.StatusOK) {
				t.Errorf("status = %d, mints = %d, want %d: %s", rec.Code, mints, tc.want, rec.Body)
			}
		})
	}
}

// kora-triggers may mint exactly the permissions the GitHub integration's
// feedback asks for, so the two cannot drift apart.
func TestKoraTriggersMintsTheFeedbackPermissions(t *testing.T) {
	grant := mintGrants[koraTriggersCaller]
	if !grant.allows(credentials.AdapterGitHubApp, github.FeedbackPermissions) {
		t.Errorf("kora-triggers is refused the feedback permissions %v", github.FeedbackPermissions)
	}
	for key, level := range github.FeedbackPermissions {
		if !grant.allows(credentials.AdapterGitHubApp, map[string]string{key: level}) {
			t.Errorf("kora-triggers is refused %s:%s", key, level)
		}
	}
}
