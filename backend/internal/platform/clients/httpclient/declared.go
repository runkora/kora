package httpclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"syscall"
	"time"

	"go.opentelemetry.io/otel"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ErrRedirectRefused is returned when a declared endpoint redirects to
// another host or scheme.
var ErrRedirectRefused = errors.New("declared endpoint redirect refused")

// maxDeclaredRedirects bounds the same-host redirects a call follows.
const maxDeclaredRedirects = 5

// providerErrorCode is the shape of an OAuth or Slack error code: lower-case
// words joined by underscores.
var providerErrorCode = regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)

// ProviderErrorCode returns the error field of a declared endpoint's answer
// when it reads as an error code, and "unrecognized" otherwise. The endpoint
// chooses that field, and an echoed secret must not reach a log or a span.
func ProviderErrorCode(code string) string {
	if len(code) <= 64 && providerErrorCode.MatchString(code) {
		return code
	}
	return "unrecognized"
}

// NewForDeclaredEndpoint constructs a Base for calls to an endpoint an
// Integration in namespace declares. pins is the registry entry's
// endpoint_pins. A tenant chooses that endpoint. Every
// connection is checked with integrations.CheckAddress on the address it
// resolves to. See NewDeclaredEndpointClient.
func NewForDeclaredEndpoint(tracerName string, logger logging.Logger, timeout time.Duration, namespace string, pins map[string]string) *Base {
	return &Base{
		httpClient: NewDeclaredEndpointClient(namespace, pins, timeout),
		logger:     logger,
		tracer:     otel.Tracer(tracerName),
		declared:   true,
	}
}

// NewForDeclaredClient constructs a Base over client, an *http.Client from
// NewDeclaredEndpointClient that the caller built for the endpoint.
func NewForDeclaredClient(tracerName string, logger logging.Logger, client *http.Client) *Base {
	return &Base{httpClient: client, logger: logger, tracer: otel.Tracer(tracerName), declared: true}
}

// NewDeclaredEndpointClient returns the *http.Client for calls to an endpoint
// an Integration in namespace declares, for an SDK that takes a client. It
// uses no proxy, follows no redirect to another host or scheme, and opens a
// connection per call so that each call is checked.
func NewDeclaredEndpointClient(namespace string, pins map[string]string, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:           DeclaredEndpointDialContext(namespace, pins),
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: timeout,
		},
		CheckRedirect: checkDeclaredRedirect,
	}
}

// DeclaredEndpointDialContext returns the DialContext for connections to an
// endpoint an Integration in namespace declares. The check runs in the
// dialer's Control, on the address the socket connects to. A name that passes
// admission and resolves to an internal address is refused there.
func DeclaredEndpointDialContext(namespace string, pins map[string]string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("split %q: %w", addr, err)
		}
		dialer := &net.Dialer{Timeout: 10 * time.Second, Control: declaredEndpointControl(host, namespace, pins)}
		return dialer.DialContext(ctx, network, addr)
	}
}

// declaredEndpointControl checks the resolved address of one connection to host.
func declaredEndpointControl(host, namespace string, pins map[string]string) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		resolved, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("%w: %s", integrations.ErrAddressRefused, address)
		}
		return integrations.CheckAddress(host, namespace, pins, resolved.Addr())
	}
}

// checkDeclaredRedirect follows a redirect only to the host and scheme of the
// first request. The dialer checks the new connection as it checked the first.
func checkDeclaredRedirect(req *http.Request, via []*http.Request) error {
	first := via[0].URL
	if req.URL.Scheme != first.Scheme || req.URL.Host != first.Host {
		return fmt.Errorf("%w: %s", ErrRedirectRefused, req.URL.Host)
	}
	if len(via) >= maxDeclaredRedirects {
		return fmt.Errorf("%w: more than %d redirects", ErrRedirectRefused, maxDeclaredRedirects)
	}
	return nil
}
