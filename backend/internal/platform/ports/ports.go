// Package ports holds well-known service port numbers that must agree across
// more than one binary, so a single value cannot drift between consumers — for
// example the sandbox's HTTPS_PROXY URL (internal/agents) and the NetworkPolicy
// that must allow it (internal/operator).
package ports

// EgressGatewayCONNECT is the egress gateway's HTTP CONNECT port. It must match
// charts/kora/values.yaml and charts/kora/templates/egress-gateway/service.yaml.
const EgressGatewayCONNECT = 8085

// WorkloadReadiness serves the identity and capture readiness probes.
const WorkloadReadiness = 15022

// EgressGatewayAdmin is the egress gateway HTTP administration port.
const EgressGatewayAdmin = 8086

// SandboxExecGRPC is the sandbox-exec gRPC port. kora-agents renders it onto
// the sandbox pod and the operator's ingress NetworkPolicy admits it. A constant
// rather than configuration, because a pod and a policy disagreeing on it makes
// the sandbox unreachable with nothing to show for it.
const SandboxExecGRPC = 50051

// StandaloneOperatorMetrics keeps Prometheus scrapes outside service capture.
const StandaloneOperatorMetrics = 9465

// WorkloadIssuer serves certificate enrollment over TLS.
const WorkloadIssuer = 8443

// Listener ports shared by Envoy and the chained CNI redirects.
const (
	CaptureHTTP      = 16001
	IdentityExchange = 16002
	CaptureTLS       = 16003
	CaptureInbound   = 16006
)
