package egressgw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/credentials"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	platformtoken "github.com/runkora/kora/backend/internal/platform/token"
)

const mintedToken = "ghs_minted-token-value"

// mintConnector mints a fixed standalone token, or fails with err.
type mintConnector struct {
	rcConnector
	err   error
	mints *int
}

func (c mintConnector) MintStandalone(context.Context) (credentials.Credential, error) {
	*c.mints++
	return credentials.Credential{Token: mintedToken, ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)}, c.err
}

// mintAdapter opens a connector with a standalone mint, or one without when plain.
type mintAdapter struct {
	rcAdapter
	err   error
	mints *int
}

func (a mintAdapter) Open(credentials.Connection) (credentials.Connector, error) {
	if a.plain {
		return rcConnector{}, nil
	}
	return mintConnector{err: a.err, mints: a.mints}, nil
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
	mw.MiddlewareChain(mw.RequireSystemCaller(c.logger, MintCaller))(http.HandlerFunc(c.handleMint)).ServeHTTP(rec, req)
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
		{TenantID: "example", Name: "cluster", Adapter: credentials.AdapterKubernetesBearer, Integration: "cluster"},
		{TenantID: "other", Name: "theirs", Adapter: credentials.AdapterGitHubApp, Integration: "theirs"},
	}
	agent := &platformtoken.PlatformClaims{}
	agent.Kora.PrincipalType, agent.Kora.DisplayName, agent.Kora.TenantID = "AGENT", MintCaller, "example"

	cases := []struct {
		name, connection, body string
		claims                 *platformtoken.PlatformClaims
		mintErr                error
		want                   int
		minted                 bool
	}{
		{"the tool gateway", "github-example-org", `{"tenant_id":"example"}`, systemClaims(MintCaller), nil, http.StatusOK, true},
		{"no claims", "github-example-org", `{"tenant_id":"example"}`, nil, nil, http.StatusForbidden, false},
		{"another system component", "github-example-org", `{"tenant_id":"example"}`, systemClaims("kora-agents"), nil, http.StatusForbidden, false},
		{"an agent named like the tool gateway", "github-example-org", `{"tenant_id":"example"}`, agent, nil, http.StatusForbidden, false},
		{"no tenant", "github-example-org", `{}`, systemClaims(MintCaller), nil, http.StatusBadRequest, false},
		{"another tenant's connection", "theirs", `{"tenant_id":"example"}`, systemClaims(MintCaller), nil, http.StatusNotFound, false},
		{"a standalone connection", "standalone", `{"tenant_id":"example"}`, systemClaims(MintCaller), nil, http.StatusForbidden, false},
		{"an adapter with no standalone mint", "cluster", `{"tenant_id":"example"}`, systemClaims(MintCaller), nil, http.StatusConflict, false},
		{"the upstream refuses the permissions", "github-example-org", `{"tenant_id":"example"}`, systemClaims(MintCaller), credentials.ErrCredentialScopeRejected, http.StatusConflict, true},
		{"the mint fails", "github-example-org", `{"tenant_id":"example"}`, systemClaims(MintCaller), errors.New("upstream down"), http.StatusInternalServerError, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			mints := 0
			reg := NewAdapterRegistry()
			reg.Register(mintAdapter{rcAdapter: rcAdapter{typ: credentials.AdapterGitHubApp}, err: tc.mintErr, mints: &mints})
			reg.Register(mintAdapter{rcAdapter: rcAdapter{typ: credentials.AdapterKubernetesBearer, plain: true}})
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
