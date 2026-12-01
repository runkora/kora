package toolgateway

import (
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
	// A public address literal: the endpoint check passes without a lookup.
	srv := Server{
		TenantID: "example", Name: "github-example-org", AuthConnection: "github-example-org",
		IntegrationNamespace: "kora-tenant-example", Endpoint: "https://8.8.8.8/mcp",
	}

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

	// A gateway with no minter fails closed.
	if _, err := NewUpstreamCredentials("", nil).Headers(context.Background(), srv, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("no minter: err = %v, want ErrCredentialUnavailable", err)
	}
}

// A server with no tenant is never minted for, even when the egress gateway would answer.
func TestUpstreamCredentials_NoMintWithoutATenant(t *testing.T) {
	minter := &fakeMinter{}
	global := Server{Name: "github", AuthConnection: "github", IntegrationNamespace: "kora-system", Endpoint: "https://8.8.8.8/mcp"}
	if _, err := NewUpstreamCredentials("", minter).Headers(context.Background(), global, nil); !errors.Is(err, ErrCredentialUnavailable) || len(minter.calls) != 0 {
		t.Errorf("a server with no tenant: err = %v, mints = %v, want ErrCredentialUnavailable and none", err, minter.calls)
	}
}

// A server gets no token and no call when an Integration declared its endpoint
// and the host resolves to an address kora must not call, or when no
// Integration projects it at all.
func TestMintRefusedForUncheckedEndpoints(t *testing.T) {
	endpoint, requests := mintedUpstream(t)
	minter := &fakeMinter{}
	proxy := NewProxy(NewUpstreamCredentials("", minter), "test", testLogger())
	srv := Server{
		TenantID: "example", Name: "github-example-org", AuthConnection: "github-example-org",
		IntegrationNamespace: "kora-tenant-example",
		// A name that resolves to loopback, as a rebound public name would.
		Endpoint: strings.Replace(endpoint, "127.0.0.1", "localhost", 1),
	}
	_, err := proxy.CallTool(context.Background(), srv, "list_issues", nil, nil)
	if !errors.Is(err, ErrUpstreamFailed) || !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("CallTool = %v, want a refused address", err)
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
		t.Errorf("dial to a loopback address: err = %v", err)
	}

	// A hand-declared server that names a connection is never minted for.
	handWritten := Server{TenantID: "example", Name: "mine", Endpoint: endpoint, AuthConnection: "github-example-org"}
	if _, err := proxy.CallTool(context.Background(), handWritten, "list_issues", nil, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("a server no Integration projects: err = %v, want ErrCredentialUnavailable", err)
	}

	// A refused mint reaches no upstream.
	srv.Endpoint = "https://8.8.8.8/mcp"
	failing := NewProxy(NewUpstreamCredentials("", &fakeMinter{err: errors.New("refused")}), "test", testLogger())
	if _, err := failing.CallTool(context.Background(), srv, "list_issues", nil, nil); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("CallTool with a failed mint: err = %v", err)
	}
	if len(minter.calls) != 0 || requests.Load() != 0 {
		t.Errorf("mints = %v, upstream requests = %d, want none", minter.calls, requests.Load())
	}
}
