# Standalone Envoy for authenticated traffic

*   **Status** Accepted
*   **Date** 2026-12-21
*   **Deciders** kora Core Team
*   **Technical Story** [Standalone workload identity and enforcement](../prd/standalone-workload-identity-and-enforcement.md)

## Context

The [service mesh decision](2026-03-05-service-mesh-and-network-enforcement-infrastructure.md) gives Istio responsibility for routing and workload authentication. The chart adds HTTP filters for [token injection](2026-03-21-envoy-ext-proc-sidecar-token-injection.md), policy and [brokered egress](2026-06-06-jit-credential-brokering-egress-gateway.md). Tenant agents depend on all three before their first request.

The feasibility test passed an intercepted TLS request through an Envoy internal listener, token injection, OPA and the credential broker. Another test reached an upstream after certificate expiry with TLS session caching enabled.

## Decision Drivers

*   A pool can acquire an agent identity after Envoy starts.
*   A new external destination should not require distributing its address to every agent.
*   A customer mesh may run on other workloads. A protected pod can have only one interception owner.

## Considered Options

*   **Istiod (rejected)** would keep the existing configuration distribution model. It would retain a required upstream control plane.
*   **A new network xDS service (rejected)** would provide acknowledgments for route updates. It would also need authenticated bootstrap and an availability model before workloads could start.
*   **Local rendering and file SDS (chosen)** will keep the service routing graph in the deployment and rotate credentials independently. Dynamic access decisions will stay in the policy service and gateways.

## Decision

kora will render a scoped Envoy bootstrap in each protected pod and use file SDS for credentials and trust.

### Who is this agent?

Envoy will verify the destination SPIFFE URI on internal connections and authenticate callers with mutual TLS. Inbound HTTP filters will replace the forwarded certificate header from the verified peer. A workload helper will publish the certificate and validation context by atomic file replacement. Envoy will disable session resumption and bound connection lifetimes. Pool binding must retire connections under the previous identity before the agent receives work.

### What can it access?

Inbound listeners will select the application by original destination port. Plaintext health probes will have exact paths and methods. Internal management routes will admit only the principals authorized by the service contract. Agent requests will pass through identity processing before OPA. Both filters will deny on failure. The policy bundle fetch and the identity proxy's own enrollment traffic require narrow bootstrap exceptions. The policy service will verify bundle callers.

### How does it connect?

Known internal authorities will resolve through explicit service clusters. Direct pod connections will use original destinations only for declared workload ports and peer identities. The proxy will send explicit CONNECT requests and intercepted TLS with a server name to the egress gateway. Neither path will give the caller a direct external route. Providers, tool registrations and connection removals take effect in the owning gateways and policy bundles. Changes to the service graph require a new pod revision.

### Dynamic destinations

The scheduler will dial a pod address with the tenant namespace and bound agent slug in the HTTP authority. Envoy will derive the exact agent SPIFFE URI from this authority and require it in the server certificate. A pool identity cannot receive session traffic.

For tenant MCP workloads the operator will publish the workload URI with the server registration. The tool gateway will validate the Service name and any Integration address pin before sending the resolved address and expected URI over a private Unix socket to its Envoy. This keeps registration changes live without distributing endpoint credentials. Only the tool gateway and its publisher will have this socket. Each dynamic request requires a fresh TLS connection to verify the requested peer before sending the request.

## Consequences

### Positive

The operator can roll out service routes without distributing agent endpoints to every proxy.

### Negative

kora owns Envoy image upgrades, bootstrap validation, probe handling, connection draining and tests for the HTTP filter order.

### Neutral

The agent retains its existing URLs, delegation contract and trust store for the egress gateway.

## Implementation

### Migration Path

Stage the replacement issuer and proxy configuration before admitting workloads. Keep the trust domain and publish the overlapping public bundles. Verify both sets of credentials at each boundary before moving traffic. Where the two proxies cannot interoperate, drain active runs and switch callers and destinations together. Never enable both capture mechanisms in the same pod.

Move ingress after verifying internal service identity and policy. On a failed cutover, stop new assignments, drain affected connections and restore the prior deployment and ingress routing with the overlap still in place. Remove the retired trust bundle only after the last old session closes. Leave customer-managed mesh resources intact.

## Validation

Compare allowed and denied requests against the production policy fixtures. Exercise bundle bootstrap, pool binding, run attribution, provider removal, gRPC, streams and brokered TLS. Check the upstream credential and audit event for an allowed call. A denied call must reach neither the credential mint nor the destination.

### Monitoring

Track proxy readiness, rejected configurations, certificate expiry and the active policy revision. Test partial startup and issuer failure with established and new sessions.

## Related Decisions

*   [Agent pod egress lockdown](2026-09-30-agent-pod-egress-lockdown.md)
*   [Agent cold tier](2026-11-22-agent-cold-tier.md)
*   [Enforcement sidecar injection and preflight](2026-09-04-enforcement-sidecar-injection-and-preflight.md)
