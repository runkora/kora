package toolgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
)

const mintedToken = "ghs_minted-token-value"

// fakeMinter records each mint and returns a fixed token, or err.
type fakeMinter struct {
	err   error
	calls []string
}

func (m *fakeMinter) MintConnectionToken(_ context.Context, tenantID, connection string) (egressgateway.Token, error) {
	m.calls = append(m.calls, tenantID+"/"+connection)
	if m.err != nil {
		return egressgateway.Token{}, m.err
	}
	return egressgateway.Token{Token: mintedToken, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

// mintedUpstream serves one tool to requests that carry the minted token.
func mintedUpstream(t *testing.T) (endpoint string, requests *atomic.Int32) {
	t.Helper()
	requests = new(atomic.Int32)
	upstream := mcpkit.NewServer("upstream", "v0")
	upstream.AddTool(&sdk.Tool{Name: "list_issues", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{}, nil
		})
	handler := mcpkit.NewController("/mcp", upstream).Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+mintedToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL + "/mcp", requests
}

func TestUpstreamCredentials_MintedFromConnection(t *testing.T) {
	minter := &fakeMinter{}
	creds := NewUpstreamCredentials("", minter)
	srv := Server{TenantID: "example", Name: "github-example-org", AuthConnection: "github-example-org"}

	// Introspection has no caller. A caller's own token is never sent.
	for _, caller := range []*Caller{nil, {Bearer: "agent-token", Delegation: "delegation", RunID: "run-1"}} {
		h, err := creds.Headers(context.Background(), srv, caller)
		if err != nil || h.Get("Authorization") != "Bearer "+mintedToken || h.Get(mw.DelegationTokenHeader) != "" {
			t.Errorf("caller %+v: headers = %v, err %v", caller, h, err)
		}
	}
	if len(minter.calls) != 2 || minter.calls[0] != "example/github-example-org" {
		t.Errorf("mints = %v, want one per request for the server's tenant", minter.calls)
	}

	minter.err = errors.New("egress gateway refused")
	if _, err := creds.Headers(context.Background(), srv, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("a refused mint: err = %v, want ErrCredentialUnavailable", err)
	}
	// A global server has no tenant to mint for, and a gateway with no minter fails closed.
	global := Server{Name: "github", AuthConnection: "github"}
	if _, err := creds.Headers(context.Background(), global, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("a global server: err = %v, want ErrCredentialUnavailable", err)
	}
	if _, err := NewUpstreamCredentials("", nil).Headers(context.Background(), srv, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("no minter: err = %v, want ErrCredentialUnavailable", err)
	}
}

// Introspection and tools/call both reach the upstream with the minted token,
// and the token is in no log line.
func TestMintedCredentialReachesUpstream(t *testing.T) {
	endpoint, requests := mintedUpstream(t)
	var logs bytes.Buffer
	logger := logging.NewLoggerWithOutput(&logs)
	creds := NewUpstreamCredentials("", &fakeMinter{})
	srv := Server{TenantID: "example", Name: "github-example-org", Endpoint: endpoint, AuthConnection: "github-example-org"}

	i := NewIntrospector(creds, "test", logger)
	i.Sync(context.Background(), []Server{srv}, true)
	if s := i.Snapshot()[0]; s.State != StateOK || len(s.Tools) != 1 || s.Tools[0].Name != "list_issues" {
		t.Fatalf("introspection: %+v", s)
	}
	if _, err := NewProxy(creds, "test", logger).CallTool(context.Background(), srv, "list_issues", nil, &Caller{Bearer: "agent-token"}); err != nil {
		t.Fatalf("CallTool: %v", err)
	}

	// A failed mint reaches no upstream.
	before := requests.Load()
	failing := NewUpstreamCredentials("", &fakeMinter{err: errors.New("refused")})
	if _, err := NewProxy(failing, "test", logger).CallTool(context.Background(), srv, "list_issues", nil, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("CallTool with a failed mint: err = %v", err)
	}
	if requests.Load() != before {
		t.Error("the upstream was called without a credential")
	}
	if strings.Contains(logs.String(), mintedToken) {
		t.Errorf("the token is in the logs: %s", logs.String())
	}
}

// An endpoint an Integration declares outside its namespace gets no token and
// no call when its host resolves to an address that is not public.
func TestIntegrationEndpointHeldToPublicAddresses(t *testing.T) {
	endpoint, requests := mintedUpstream(t)
	minter := &fakeMinter{}
	creds := NewUpstreamCredentials("", minter)
	srv := Server{
		TenantID: "example", Name: "github-example-org", AuthConnection: "github-example-org",
		IntegrationNamespace: "kora-tenant-example",
		// A name that resolves to loopback, as a rebound public name would.
		Endpoint: strings.Replace(endpoint, "127.0.0.1", "localhost", 1),
	}
	_, err := NewProxy(creds, "test", testLogger()).CallTool(context.Background(), srv, "list_issues", nil, nil)
	if !errors.Is(err, ErrUpstreamFailed) || !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("CallTool = %v, want a refused private address", err)
	}
	if len(minter.calls) != 0 || requests.Load() != 0 {
		t.Errorf("mints = %v, upstream requests = %d, want none", minter.calls, requests.Load())
	}

	// The dial refuses the address even when the name resolved to a public one a moment before.
	client, _ := upstreamClient(time.Second, http.Header{}, srv)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("dial to a private address: err = %v", err)
	}
	if requests.Load() != 0 {
		t.Error("the upstream was reached")
	}

	// A hand-declared server keeps today's behaviour and reaches the same address.
	standalone := Server{TenantID: "example", Name: "mine", Endpoint: endpoint, AuthConnection: "github-example-org"}
	if _, err := NewProxy(creds, "test", testLogger()).CallTool(context.Background(), standalone, "list_issues", nil, nil); err != nil {
		t.Errorf("a server no Integration projects: %v", err)
	}
}
