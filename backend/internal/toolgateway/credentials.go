// Upstream credentials: the one place that decides which headers a request to
// an MCP server carries, for both introspection and tools/call.
// See docs/adr/2026-10-22-mcp-server-static-credentials.md.
package toolgateway

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
)

var (
	// ErrCredentialUnavailable is returned when a server's declared credential
	// is not in the mounted Secret. The call fails closed.
	ErrCredentialUnavailable = errors.New("credential_unavailable")
	// ErrUpstreamAuthFailed replaces an upstream 401 or 403 from a server that
	// was sent credentials. The response body may echo them.
	ErrUpstreamAuthFailed = errors.New("auth_failed")
	// ErrUpstreamStatus replaces any other non-2xx error from an upstream that
	// was sent credentials, for the same reason.
	ErrUpstreamStatus = errors.New("upstream_status")
	// ErrUpstreamFailed replaces any other error from an upstream that was
	// sent credentials, for the same reason.
	ErrUpstreamFailed = errors.New("upstream_error")
)

// Caller is the principal behind a tools/call: its platform bearer, for a
// delegated run the run's delegation token, and the run it acts for.
type Caller struct {
	Bearer     string
	Delegation string
	RunID      string
}

// UpstreamCredentials returns the headers a request to srv carries.
// Introspection passes a nil caller.
type UpstreamCredentials interface {
	Headers(ctx context.Context, srv Server, caller *Caller) (http.Header, error)
}

// ConnectionMinter asks the egress gateway for a token minted from a
// connection. The connection's secret never reaches this process.
type ConnectionMinter interface {
	MintConnectionToken(ctx context.Context, tenantID, connection string) (egressgateway.Token, error)
}

// upstreamCredentials reads static credentials from the mounted Secret on each
// request. The kubelet swaps the files atomically on rotation. It asks minter
// for a token on each request too: the egress gateway caches it until shortly
// before it expires, and nothing here outlives the request.
type upstreamCredentials struct {
	secretsDir string
	minter     ConnectionMinter
}

// NewUpstreamCredentials returns the gateway's credential lookup over the
// mounted kora-mcp-server-secrets directory and the egress gateway's mint.
func NewUpstreamCredentials(secretsDir string, minter ConnectionMinter) UpstreamCredentials {
	return upstreamCredentials{secretsDir: secretsDir, minter: minter}
}

// Headers sends a server's declared credential whatever the caller. Otherwise
// it forwards the caller only to a global server flagged callerIdentity:
// forward. A tenant admin could harvest callers' platform tokens through a
// server they control. Every server gets the caller's run.
func (u upstreamCredentials) Headers(ctx context.Context, srv Server, caller *Caller) (http.Header, error) {
	// Checked before any credential is read or minted for the endpoint.
	if err := srv.checkEndpoint(ctx); err != nil {
		return nil, err
	}
	h, err := u.credentialHeaders(ctx, srv, caller)
	if err != nil {
		return nil, err
	}
	// The operator refuses a static header a credential sets. A credential still wins.
	for _, s := range srv.Headers {
		if h.Get(s.Name) == "" {
			h.Set(s.Name, s.Value)
		}
	}
	if caller != nil && caller.RunID != "" {
		h.Set(mw.RunIDHeader, caller.RunID)
	}
	return h, nil
}

// checkEndpoint refuses an endpoint an Integration declares when its host
// resolves to an address kora must not call. It runs before a credential is
// fetched. The dial checks the connected address again.
func (s Server) checkEndpoint(ctx context.Context) error {
	if s.WorkloadID != "" {
		_, err := s.workloadEndpoint()
		if err != nil {
			return err
		}
	}
	if !s.declaredEndpoint() {
		return nil
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil {
		return ErrUpstreamFailed
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil {
		return fmt.Errorf("%w: resolve endpoint host: %w", ErrUpstreamFailed, err)
	}
	for _, addr := range addrs {
		if err := integrations.CheckAddress(u.Hostname(), s.IntegrationNamespace, s.EndpointPins, addr); err != nil {
			return fmt.Errorf("%w: %w", ErrUpstreamFailed, err)
		}
	}
	return nil
}

func (u upstreamCredentials) credentialHeaders(ctx context.Context, srv Server, caller *Caller) (http.Header, error) {
	h := http.Header{}
	if srv.AuthConnection != "" {
		// Only a server an Integration projects is minted for, and its
		// endpoint is then held to the addresses that Integration may call.
		if u.minter == nil || srv.TenantID == "" || srv.IntegrationNamespace == "" {
			return nil, fmt.Errorf("%w: connection %q", ErrCredentialUnavailable, srv.AuthConnection)
		}
		tok, err := u.minter.MintConnectionToken(ctx, srv.TenantID, srv.AuthConnection)
		if err != nil {
			return nil, fmt.Errorf("%w: connection %q: %w", ErrCredentialUnavailable, srv.AuthConnection, err)
		}
		h.Set("Authorization", "Bearer "+tok.Token)
		return h, nil
	}
	if len(srv.AuthHeaders) > 0 {
		for _, a := range srv.AuthHeaders {
			v, ok := u.read(a.SecretKey)
			if !ok {
				return nil, fmt.Errorf("%w: header %q", ErrCredentialUnavailable, a.Name)
			}
			h.Set(a.Name, a.Prefix+v)
		}
		return h, nil
	}
	if srv.CallerIdentity != callerIdentityForward || srv.TenantID != "" || caller == nil || caller.Bearer == "" {
		return h, nil
	}
	h.Set("Authorization", "Bearer "+caller.Bearer)
	if caller.Delegation != "" {
		h.Set(mw.DelegationTokenHeader, caller.Delegation)
	}
	return h, nil
}

// read returns one value from the mounted Secret. Keys are flat file names.
func (u upstreamCredentials) read(key string) (string, bool) {
	if key == "" || strings.HasPrefix(key, ".") || strings.ContainsAny(key, `/\`) {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(u.secretsDir, key))
	if err != nil || len(b) == 0 {
		return "", false
	}
	return string(b), true
}

// upstreamClient adds headers to every request and does not follow redirects.
// A followed redirect would carry the headers to another host.
func upstreamClient(timeout time.Duration, headers http.Header, srv Server) (*http.Client, *headerTransport) {
	t := &headerTransport{headers: headers, base: http.DefaultTransport}
	if srv.WorkloadID != "" {
		t.base = newWorkloadTransport(srv)
	} else if srv.declaredEndpoint() {
		// An Integration declared the endpoint. Each connection is checked on
		// the address it resolves to, and none is kept for a later call.
		t.base = &http.Transport{
			DialContext:         httpclient.DeclaredEndpointDialContext(srv.IntegrationNamespace, srv.EndpointPins),
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 10 * time.Second,
		}
	}
	c := httpclient.NewHTTPClient(timeout, httpclient.NewTracingTransport("github.com/runkora/kora/backend/internal/toolgateway", "", t))
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, t
}

// headerTransport sets fixed headers on each request of one session and
// records its first auth failure and first other error status.
type headerTransport struct {
	headers    http.Header
	base       http.RoundTripper
	authFailed atomic.Int64
	errStatus  atomic.Int64
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	maps.Copy(r.Header, t.headers)
	resp, err := t.base.RoundTrip(r)
	if resp == nil {
		return resp, err
	}
	code := int64(resp.StatusCode)
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		t.authFailed.CompareAndSwap(0, code)
	case code == http.StatusMethodNotAllowed && req.Method == http.MethodGet:
		// The SDK's optional GET stream; servers without one answer 405.
	case code >= 300:
		t.errStatus.CompareAndSwap(0, code)
	}
	return resp, err
}

// upstreamError keeps upstream text out of the error once credentials were
// sent. The MCP client folds response bodies into its errors, and a body can
// echo the request headers. Without credentials, err is returned unchanged.
func (t *headerTransport) upstreamError(err error) error {
	if err == nil || len(t.headers) == 0 {
		return err
	}
	if code := t.authFailed.Load(); code != 0 {
		return fmt.Errorf("%w: HTTP %d", ErrUpstreamAuthFailed, code)
	}
	if code := t.errStatus.Load(); code != 0 {
		return fmt.Errorf("%w: HTTP %d", ErrUpstreamStatus, code)
	}
	if cause := transportCause(err); cause != nil {
		return fmt.Errorf("%w: %w", ErrUpstreamFailed, cause)
	}
	return ErrUpstreamFailed
}

// transportCause returns the network, TLS or deadline cause of err. Their text
// comes from the client side, never from a response body.
func transportCause(err error) error {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var opErr *net.OpError
	switch {
	case errors.As(err, &dnsErr):
		return dnsErr
	case errors.As(err, &certErr):
		return certErr
	case errors.As(err, &opErr):
		return opErr
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	}
	return nil
}

// failureReason classifies an upstream error for logs.
func failureReason(err error) string {
	switch {
	case errors.Is(err, ErrUpstreamAuthFailed):
		return "auth_failed"
	case errors.Is(err, ErrCredentialUnavailable):
		return "credential_unavailable"
	case errors.Is(err, ErrUpstreamStatus):
		return "upstream_status"
	case errors.Is(err, ErrUpstreamFailed):
		return "upstream_error"
	default:
		return "error"
	}
}
