package identity

import (
	"net/http"

	"github.com/runkora/kora/backend/internal/platform/token"
)

// PrincipalExtractor extracts a verified Principal from an inbound HTTP request.
//
// Envoy terminates mutual TLS and replaces XFCC with the verified peer identity.
// The CNI redirects off-pod requests through the inbound listener.
//
// In local development there is no Envoy sidecar, but there is also no threat
// model — callers simply set the x-forwarded-client-cert header directly (e.g.
// via curl or test code). The security guarantee lives in the mesh topology, not
// in application code.
type PrincipalExtractor interface {
	Extract(r *http.Request) (*Principal, error)
}

// XFCCPrincipalExtractor is implemented in internal/platform/token so services
// that must not import this package can use it.
type XFCCPrincipalExtractor = token.XFCCPrincipalExtractor
