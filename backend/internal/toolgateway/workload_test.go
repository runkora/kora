package toolgateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

const (
	workloadService = "search-api.kora-tenant-a.svc"
	workloadURL     = "http://" + workloadService + ":8000/mcp"
	workloadURI     = "spiffe://test.local/tenant/kora-tenant-a/service/search"
)

func TestWorkloadEndpoint(t *testing.T) {
	s := Server{TenantID: "a", Name: "search", Endpoint: workloadURL, WorkloadID: workloadURI}
	for _, u := range []string{workloadURL, "http://" + workloadService + ".cluster.local/mcp"} {
		s.Endpoint = u
		if err := s.checkEndpoint(t.Context()); err != nil {
			t.Errorf("valid service rejected: %v", err)
		}
	}
	for _, u := range []string{
		"http://other.kora-tenant-b.svc/mcp",
		"http://search-api.kora-tenant-a.svc.evil.test/mcp",
		"http://127.0.0.1/mcp", "https://public.example/mcp", "http://" + workloadService + ":0/mcp",
		"http://user@" + workloadService + "/mcp", "http://" + workloadService + ":65536/mcp",
	} {
		s.Endpoint = u
		if err := s.checkEndpoint(t.Context()); !errors.Is(err, ErrUpstreamFailed) || err == ErrUpstreamFailed || strings.Contains(err.Error(), u) {
			t.Errorf("expected a reason without echoing the endpoint, got %v", err)
		}
	}
	s.Endpoint = workloadURL
	for _, id := range []string{
		"malformed", "spiffe://test.local/tenant/kora-tenant-a/agent/search",
		"spiffe://test.local/tenant/kora-tenant-b/service/search",
		"spiffe://test.local/tenant/kora-tenant-a/service/other",
	} {
		s.WorkloadID = id
		if err := s.checkEndpoint(t.Context()); !errors.Is(err, ErrUpstreamFailed) || err == ErrUpstreamFailed {
			t.Errorf("expected a workload identity error for %s, got %v", id, err)
		}
	}
}

type workloadRecorder struct{ request *http.Request }

func (rec *workloadRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	rec.request = r
	return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
}

func TestWorkloadTransportPinsEachDial(t *testing.T) {
	s := Server{TenantID: "a", Name: "search", Endpoint: workloadURL, WorkloadID: workloadURI,
		IntegrationNamespace: "kora-tenant-a", EndpointPins: map[string]string{workloadService: "10.0.0.1"}}
	header := http.Header{"x-kora-expected-peer": {"forged"}, "X-Kora-Mcp-Address": {"127.0.0.1:1234"}}
	_, tr := upstreamClient(0, header, s)
	wt, ok := tr.base.(*workloadTransport)
	if !ok {
		t.Fatal("expected private Envoy transport")
	}
	rec := new(workloadRecorder)
	wt.base = rec
	addr := netip.MustParseAddr("10.0.0.1")
	wt.lookup = func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip4" || host != workloadService+".cluster.local." {
			t.Fatalf("unexpected DNS lookup %s %s", network, host)
		}
		return []netip.Addr{addr}, nil
	}
	r := httptest.NewRequest(http.MethodGet, workloadURL, nil)
	r.Host = "forged"
	resp, err := tr.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if rec.request.Host != workloadService+":8000" || len(rec.request.Header) != 2 || rec.request.Header.Get("X-Kora-Expected-Peer") != workloadURI || rec.request.Header.Get("X-Kora-Mcp-Address") != "10.0.0.1:8000" {
		t.Fatalf("unexpected request: %v", rec.request)
	}
	rec.request = nil
	addr = netip.MustParseAddr("10.0.0.2")
	if _, err := tr.RoundTrip(r); !errors.Is(err, integrations.ErrAddressRefused) || rec.request != nil {
		t.Fatalf("changed address accepted: %v", err)
	}
	r.URL.Host = "other.kora-tenant-b.svc"
	if _, err := tr.RoundTrip(r); !errors.Is(err, ErrUpstreamFailed) || rec.request != nil {
		t.Fatalf("changed destination accepted: %v", err)
	}
}
