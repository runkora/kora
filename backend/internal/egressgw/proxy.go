package egressgw

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/runkora/kora/backend/internal/credentials"
	platformapi "github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// ProxyHandler is the gateway's inbound HTTP handler. AuthMiddleware has
// already verified the platform JWT and put the claims in the request context.
// The handler runs the broker to resolve the connection from the request Host,
// authorize the call and mint a credential, then swaps the platform token for
// that credential and forwards to the upstream.
//
// It serves both entry points: a direct HTTPS request, and the inner request
// the CONNECT handler reads off a terminated TLS tunnel.
type ProxyHandler struct {
	broker     *Broker
	transports *TransportCache // upstream forward transport, keyed per-connection CA trust
	brand      productNamer    // names the product in the denial message the agent reads
	objects    *ObjectReporter // reports the objects runs create, nil for none
	logger     logging.Logger
}

// productNamer is the one brand method the proxy calls.
type productNamer interface {
	ProductName() string
}

// NewProxyHandler constructs a ProxyHandler. transport is the base transport for
// the forward leg, cloned per connection that declares its own CA. Every
// transport handed to the proxy is traced, so spans cover each forwarded call.
// brand supplies the product name denial messages read.
func NewProxyHandler(broker *Broker, transport *http.Transport, brand productNamer, logger logging.Logger) *ProxyHandler {
	return &ProxyHandler{broker: broker, transports: NewTransportCache(transport), brand: brand, logger: logger}
}

// WithObjectReporter reports the branches, pull requests and merge requests
// runs create through the proxy (docs/adr/2026-12-07-run-linking.md, T5).
func (p *ProxyHandler) WithObjectReporter(o *ObjectReporter) { p.objects = o }

// Transports exposes the handler's TransportCache so the owning binary can
// wire cache invalidation into the connection registry's reload hook (a
// Connection/Secret change, including a rotated ca_cert, must not require a
// gateway restart to take effect).
func (p *ProxyHandler) Transports() *TransportCache {
	return p.transports
}

// ServeHTTP implements http.Handler.
func (p *ProxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok {
		p.handleBrokerError(w, r, ErrUnauthenticated)
		return
	}

	egress := FromHTTP(r)
	decision, err := p.broker.Authorize(ctx, claims, egress)
	if err != nil {
		p.handleBrokerError(w, r, err)
		return
	}

	// Forward to the host the client asked for, not the connection's base_host:
	// one connection can serve a host family (github.com for git, plus
	// api.github.com, uploads.github.com, codeload.github.com and
	// *.githubusercontent.com for the REST API, release uploads, archives and
	// raw content). ListByHost has already constrained
	// that host to the connection's own, so the minted credential never leaves
	// them.
	//
	// It is the host the broker authorized, not r.Host: the two differ when the
	// request carries its authority in the URL rather than the Host header, and
	// the credential is scoped to whichever one policy was evaluated against.
	upstream, err := buildUpstreamURL(egress.Host)
	if err != nil {
		p.handleBrokerError(w, r, fmt.Errorf("%w: %w", ErrMissingHost, err))
		return
	}

	p.forward(w, r, upstream, decision)
}

// forward swaps the platform token for the minted credential, drops kora-only
// request headers, and proxies the request to the upstream URL via the
// configured transport. The response (including streaming bodies) is piped
// straight back to the caller.
func (p *ProxyHandler) forward(w http.ResponseWriter, r *http.Request, upstream *url.URL, d Decision) {
	transport, err := p.transports.For(d.Connection)
	if err != nil {
		// A CA trust failure is a distinct, logged failure mode from a policy
		// deny or an adapter resolve failure. Surface it as such rather than
		// letting it masquerade as a generic forward error.
		p.logger.Error(r.Context(), "egress upstream transport unavailable",
			logging.Field{Key: "connection", Value: d.Connection.Name},
			logging.Field{Key: "error", Value: err.Error()},
		)
		platformapi.ErrorResponse(r.Context(), w, p.logger,
			platformapi.ServiceUnavailableError(platformapi.ErrCodeServiceUnavailable, "upstream connection unavailable", nil),
			err)
		return
	}

	claims, _ := token.ClaimsFromContext(r.Context())
	var obs *observation
	if claims != nil {
		obs = p.objects.observe(r.Context(), r, d, upstream.Host, claims.Kora.TenantID, attestedRunID(claims))
	}
	rp := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.Out.Body = obs.teeRequest(pr.Out.Body)
			// Tools expect their original Host (e.g. github.com), not the
			// gateway's. SetXForwarded would publish the agent pod's IP, which
			// is not useful to the upstream, so it is suppressed.
			pr.Out.Host = upstream.Host

			// Strip the platform token; the minted credential replaces it.
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("X-Forwarded-Proto")

			// Inject the minted upstream credential.
			if d.Credential.Header != "" {
				pr.Out.Header.Set(d.Credential.Header, d.Credential.Value)
			}
			// Further headers (e.g. an apikey connection with several). Each
			// replaces any client-supplied value, or is added when absent.
			for _, h := range d.Credential.Headers {
				pr.Out.Header.Del(h.Name)
				pr.Out.Header.Set(h.Name, h.Value)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if d.Fallback != nil && fallbackRefused(resp) {
				// ServeHTTP only forwards a request that carries claims.
				claims, _ := token.ClaimsFromContext(r.Context())
				p.logger.Info(r.Context(), "egress denied: upstream refused anonymous read",
					logging.Field{Key: "connection", Value: d.Connection.Name},
					logging.Field{Key: "tenant_id", Value: claims.Kora.TenantID},
					logging.Field{Key: "principal_id", Value: claims.Subject},
					logging.Field{Key: "host", Value: d.Fallback.Host},
					logging.Field{Key: "method", Value: d.Fallback.Method},
					logging.Field{Key: "path", Value: d.Fallback.Path},
					logging.Field{Key: "denial_reason", Value: string(d.Fallback.Reason)},
					logging.Field{Key: "status", Value: resp.StatusCode},
				)
				return errFallbackRefused
			}
			obs.watch(resp)
			return p.explainWorkflowRefusal(resp)
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			// The upstream's refusal is discarded, so none of its body or headers reach the agent.
			if errors.Is(err, errFallbackRefused) {
				p.handleBrokerError(rw, req, d.Fallback)
				return
			}
			p.logger.Error(req.Context(), "egress forward failed",
				logging.Field{Key: "connection", Value: d.Connection.Name},
				logging.Field{Key: "upstream", Value: upstream.String()},
				logging.Field{Key: "error", Value: err.Error()},
			)
			apiErr := platformapi.ServiceUnavailableError(platformapi.ErrCodeServiceUnavailable, "upstream call failed", nil)
			if errors.Is(err, ErrLocalTarget) {
				apiErr = platformapi.ForbiddenError(platformapi.ErrCodeForbidden, "egress target not allowed", nil)
			}
			platformapi.ErrorResponse(req.Context(), rw, p.logger, apiErr, err)
		},
	}
	rp.ServeHTTP(w, r)
}

// errFallbackRefused is the upstream refusing an anonymous fallback read.
var errFallbackRefused = errors.New("upstream refused anonymous read")

// fallbackRefused reports whether resp refuses an anonymous read the way
// GitHub refuses a private resource, so the original denial explains it better.
// A 403 for an exhausted rate limit is relayed: retrying later can succeed.
// See docs/adr/2026-11-15-github-connector-route-coverage.md, item 21.
func fallbackRefused(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusNotFound:
		return true
	case http.StatusForbidden:
		return resp.Header.Get("X-RateLimit-Remaining") != "0"
	}
	return false
}

// handleBrokerError maps a Broker.Authorize sentinel to the right HTTP error
// response. A policy denial names the host, action and what would allow it;
// nothing else about the tenant's grants or connections is exposed.
func (p *ProxyHandler) handleBrokerError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *platformapi.APIError
	var denial *Denial
	switch {
	case errors.Is(err, ErrUnauthenticated):
		apiErr = platformapi.UnauthorizedError(platformapi.ErrCodeUnauthorized, "unauthenticated", nil)
	case errors.Is(err, ErrMissingHost):
		apiErr = platformapi.BadRequestError(platformapi.ErrCodeValidationFailed, "missing destination host", nil)
	// The operator's own faults are matched before the caller's. A connection
	// kora cannot read denies the call, but it is not a policy decision, and
	// wrapping one in ErrForbidden anywhere upstream would otherwise report it
	// as a denial and send an operator hunting a grant.
	case errors.Is(err, credentials.ErrInvalidConfig):
		apiErr = platformapi.InternalError(platformapi.ErrCodeInternalError, "connection configuration is invalid", nil)
	case errors.Is(err, credentials.ErrUnsupportedAdapter):
		apiErr = platformapi.InternalError(platformapi.ErrCodeInternalError, "unsupported adapter", nil)
	case errors.Is(err, ErrDelegationRunUnattested):
		apiErr = platformapi.ForbiddenError(platformapi.ErrCodeForbidden, ErrDelegationRunUnattested.Error(), nil)
	case errors.As(err, &denial):
		if denial.adapter == credentials.AdapterKubernetesBearer {
			p.writeKubernetesDenial(w, r, denial, err)
			return
		}
		apiErr = platformapi.ForbiddenError(platformapi.ErrCodeForbidden, denial.Message(p.brand.ProductName()), denial.Details())
	case errors.Is(err, ErrForbidden):
		apiErr = platformapi.ForbiddenError(platformapi.ErrCodeForbidden, "egress denied", nil)
	case errors.Is(err, ErrTenantMismatch):
		apiErr = platformapi.ForbiddenError(platformapi.ErrCodeForbidden, "connection tenant mismatch", nil)
	case errors.Is(err, credentials.ErrConnectionNotFound):
		apiErr = platformapi.NotFoundError(platformapi.ErrCodeResourceNotFound, "no connection registered for host", nil)
	default:
		apiErr = platformapi.InternalError(platformapi.ErrCodeInternalError, "broker error", nil)
	}
	platformapi.ErrorResponse(r.Context(), w, p.logger, apiErr, err)
}

// kubernetesStatus is the subset of the Kubernetes meta/v1 Status object a
// client such as kubectl reads. It is declared locally to avoid depending on
// apimachinery.
type kubernetesStatus struct {
	Kind       string         `json:"kind"`
	APIVersion string         `json:"apiVersion"`
	Metadata   struct{}       `json:"metadata"`
	Status     string         `json:"status"`
	Message    string         `json:"message"`
	Reason     string         `json:"reason"`
	Details    map[string]any `json:"details,omitempty"`
	Code       int            `json:"code"`
}

// writeKubernetesDenial answers a denied call on a Kubernetes connection with a
// Status 403, the only error body kubectl renders. Any other body shows as
// "unknown". Telemetry and logging match platformapi.ErrorResponse.
func (p *ProxyHandler) writeKubernetesDenial(w http.ResponseWriter, r *http.Request, denial *Denial, err error) {
	ctx := r.Context()
	message := denial.Message(p.brand.ProductName())
	platformapi.RecordError(ctx, p.logger, platformapi.ForbiddenError(platformapi.ErrCodeForbidden, message, nil), err)
	platformapi.JSON(ctx, w, p.logger, http.StatusForbidden, kubernetesStatus{
		Kind: "Status", APIVersion: "v1", Status: "Failure", Message: message,
		Reason: "Forbidden", Details: denial.Details(), Code: http.StatusForbidden,
	})
}

// buildUpstreamURL returns the upstream base URL (scheme + host) the forward
// proxy targets. The inbound request's path and query are NOT set here: the
// ReverseProxy's ProxyRequest.SetURL joins them onto this target, so setting
// them here too would double the path (e.g. "/x" → "/x/x").
func buildUpstreamURL(requestHost string) (*url.URL, error) {
	if requestHost == "" {
		return nil, errors.New("request has no host")
	}
	host := strings.TrimSpace(requestHost)
	// Accept either a bare host ("github.com") or a host:port.
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	host = strings.TrimSuffix(host, "/")

	return &url.URL{Scheme: "https", Host: host}, nil
}
