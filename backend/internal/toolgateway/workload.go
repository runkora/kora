package toolgateway

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/runkora/kora/backend/internal/platform/envoyconfig"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func (s Server) workloadNamespace() (string, error) {
	id, err := spiffeid.FromString(s.WorkloadID)
	if err != nil {
		return "", fmt.Errorf("%w: invalid workload SPIFFE ID", ErrUpstreamFailed)
	}
	if s.TenantID == "" || s.PlatformEndpoint {
		return "", fmt.Errorf("%w: expected a tenant workload", ErrUpstreamFailed)
	}
	parts := strings.Split(id.Path(), "/")
	if len(parts) != 5 || parts[1] != "tenant" || parts[3] != "service" || parts[4] != s.Name {
		return "", fmt.Errorf("%w: workload identity does not match MCP server", ErrUpstreamFailed)
	}
	ns := parts[2]
	if len(validation.IsDNS1123Label(ns)) != 0 || s.IntegrationNamespace != "" && s.IntegrationNamespace != ns {
		return "", fmt.Errorf("%w: invalid or mismatched workload namespace", ErrUpstreamFailed)
	}
	return ns, nil
}

// workloadEndpoint checks the operator-issued URI and Service together.
// The route stays on the private socket even for malformed registrations.
func (s Server) workloadEndpoint() (*url.URL, error) {
	ns, err := s.workloadNamespace()
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(s.Endpoint)
	// A URL parse error can echo credentials. Report the failed check only.
	if err != nil || u.Scheme != "http" || u.User != nil {
		return nil, fmt.Errorf("%w: expected an HTTP service URL without userinfo", ErrUpstreamFailed)
	}
	if !integrations.InNamespaceService(u.Hostname(), ns) {
		return nil, fmt.Errorf("%w: service outside workload namespace", ErrUpstreamFailed)
	}
	if strings.Contains(u.Host, ":") {
		if n, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || n == 0 {
			return nil, fmt.Errorf("%w: invalid workload service port", ErrUpstreamFailed)
		}
	}
	return u, nil
}

type workloadTransport struct {
	server Server
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	base   http.RoundTripper
}

func newWorkloadTransport(s Server) *workloadTransport {
	return &workloadTransport{
		server: s, lookup: net.DefaultResolver.LookupNetIP,
		base: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", envoyconfig.MCPPeerSocket)
			},
			DisableKeepAlives: true,
		},
	}
}

// Resolve exactly once per request and give Envoy the checked numeric address.
// A DNS change between verification and connect cannot redirect credentials.
func (t *workloadTransport) address(ctx context.Context, u *url.URL) (string, error) {
	host := integrations.PinKey(u.Hostname())
	fqdn := strings.TrimSuffix(host, ".cluster.local") + ".cluster.local."
	addrs, err := t.lookup(ctx, "ip4", fqdn)
	if err != nil {
		return "", fmt.Errorf("%w: resolve MCP Service: %w", ErrUpstreamFailed, err)
	}
	if len(addrs) == 0 {
		return "", fmt.Errorf("%w: no MCP service address", ErrUpstreamFailed)
	}
	for _, a := range addrs {
		if !a.Unmap().Is4() || !a.Unmap().IsGlobalUnicast() {
			return "", fmt.Errorf("%w: expected a unicast IPv4 service address", ErrUpstreamFailed)
		}
		if t.server.declaredEndpoint() {
			if err := integrations.CheckAddress(host, t.server.IntegrationNamespace, t.server.EndpointPins, a); err != nil {
				return "", fmt.Errorf("%w: %w", ErrUpstreamFailed, err)
			}
		}
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(addrs[0].Unmap().String(), port), nil
}

func (t *workloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u, err := t.server.workloadEndpoint()
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != u.Scheme || req.URL.Host != u.Host {
		return nil, fmt.Errorf("%w: request destination differs from registered service", ErrUpstreamFailed)
	}
	addr, err := t.address(req.Context(), u)
	if err != nil {
		return nil, err
	}
	// Apply these after credential and operator-specified headers. No tenant
	// header, including one with different case, can supply routing metadata.
	r := req.Clone(req.Context())
	r.Host = u.Host
	for k := range r.Header {
		if strings.EqualFold(k, envoyconfig.MCPAddressHeader) || strings.EqualFold(k, envoyconfig.PeerHeader) {
			delete(r.Header, k)
		}
	}
	r.Header.Set(envoyconfig.MCPAddressHeader, addr)
	r.Header.Set(envoyconfig.PeerHeader, t.server.WorkloadID)
	return t.base.RoundTrip(r)
}
