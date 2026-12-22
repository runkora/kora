# Standalone workload identity

*   **Status** Accepted
*   **Date** 2026-12-21
*   **Deciders** kora Core Team
*   **Technical Story** [Standalone workload identity and enforcement](../prd/standalone-workload-identity-and-enforcement.md)

## Context

A session manager starts in a tenant pool and receives its agent assignment in a later pod update. Each sandbox runs for one run and refers to the session manager pod by UID. The [workload assignment checks](../../backend/internal/platform/workloadassignment/assignment.go) distinguish system components, tenant services, pools, agents and sandboxes.

### Goals

Keep these SPIFFE paths and the trust domain on Kubernetes 1.34. A scheduler record alone must grant no access. The harness must never receive a workload private key.

### Non-Goals

The issuer does not provide SPIRE federation or a general-purpose SPIFFE Workload API.

## Decision Drivers

The signing service needs evidence that survives a pool bind and distinguishes two pods using the same service account. The identity experiment ran 57 workload pods on two tenant role accounts. A previous pod token still authenticated briefly after replacement in the experiment. The API returned a different live UID.

## Considered Options

*   A service account per principal was rejected. Account creation and cleanup would grow with the number of agents and runs.
*   Native pod certificates were rejected. They exceed the Kubernetes version floor and a fixed identity at creation misses the later bind.
*   A node attestor was rejected. It would introduce another privileged service with access to processes on the host.
*   A dedicated issuer with a projected, pod-bound proof was chosen. The kubelet can deliver the proof directly to a trusted helper on supported clusters.

## Decision

kora will attest the live Kubernetes pod and its controller-approved assignment and issue an X.509 SVID to a key held by a trusted helper.

### Rationale

The trusted computing base includes Kubernetes admission, the kubelet, the workload controllers and the helper image. Operators must restrict pod creation and patching, token minting, exec, debugging and write access to trust material. A valid bearer proof can be replayed while it remains valid. The certificate request proves possession of a key. Neither mechanism proves which process generated the key. Deployments requiring kernel-derived process attestation need a separate security review before adopting this model.

## Consequences

### Positive

The [bind policy](../../charts/kora/templates/agents/bind-policy.yaml) remains authoritative for the pool transition. Existing authorization and attribution can consume the same SPIFFE principals.

### Negative

Renewal depends on the Kubernetes API. A signing outage eventually prevents new authenticated connections. An issued certificate can outlive a deleted pod until expiration. Access revocation must also cover cached delegation, connection pools and established streams.

### Neutral

Operators provision a workload signing intermediate, a TLS certificate for the issuer and public trust bundles. The tenant interception CA remains separate.

## Implementation

1.  Only the helper receives the projected issuer audience token. It generates a fresh key in memory and sends a signed request over authenticated TLS.
2.  The issuer will use TokenReview, read the live pod and check its UID, service account, namespace, deletion state, role and ownership. It derives exactly one URI from those checks. It rejects caller-supplied subject and SAN fields.
3.  A pool pod receives only its pool URI until the authorized bind. A sandbox must belong to a live session manager with the same agent slug. The sandbox URI retains its run suffix.
4.  The helper verifies the returned chain, key and trust domain. It publishes the certificate and private key together by atomic replacement on a memory volume shared only with Envoy. The identity proxy watches a separate public certificate to learn the bind and run.
5.  New trust roots must reach workloads before the issuer switches signing keys. Keep the previous root until all previously issued credentials and authenticated connections have drained.

### Migration Path

The standalone path and the SPIRE path use separate delivery mechanisms. A pod uses one of them for its lifetime. Preserve the existing trust domain and test trust overlap before transitioning callers.

## Validation

Reject requests for a stale or terminating pod, a mismatched account, an untrusted namespace, ambiguous labels and a sandbox with a replaced parent. Exercise bootstrap, bind, renewal, root overlap, expiry and recovery during an issuer outage.

### Monitoring

Record issuance and denial without logging the bearer proof or the private key. Surface helper startup and certificate expiry through pod probes.

## Related Decisions

*   [SPIFFE and SPIRE workload attestation](2026-03-05-spiffe-spire-workload-attestation.md)
*   [Agent cold tier](2026-11-22-agent-cold-tier.md)
*   [Sandbox ownership](2026-09-06-owner-references-for-agents-and-sandboxes.md)

## References

*   [Kubernetes service account token verification](https://kubernetes.io/docs/reference/access-authn-authz/service-accounts-admin/)
*   [SPIFFE X.509 SVID specification](https://spiffe.io/docs/latest/spiffe-specs/x509-svid/)
