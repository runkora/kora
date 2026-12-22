# SPIRE attestation with kora traffic capture

*   **Status** Accepted
*   **Date** 2026-12-22
*   **Deciders** kora Core Team
*   **Technical Story** [Workload identity and enforcement](../prd/standalone-workload-identity-and-enforcement.md)

## Context

A cluster that uses SPIRE for workload attestation can issue the [identities kora expects](2026-12-21-standalone-workload-identity.md). Who issues a certificate is independent of how kora intercepts a connection. The scheduler must still reach the agent it selected, even if another pod takes the same IP.

## Considered Options

*   Require the kora issuer wherever kora captures traffic. Operators who use SPIRE would have to manage another signer.
*   Connect Envoy directly to SPIRE over SDS. In the spike, a request to the session manager succeeded with the wrong agent or tenant in the authority.
*   Read the SPIFFE Workload API in the existing identity helper. Envoy uses the same validation context for either issuer.

## Decision

The chained CNI redirects workload traffic to Envoy, which checks requests against OPA policy. The kora gateway handles both public hosts. A cluster mesh can serve other workloads as long as it excludes the pods kora protects.

`workloadIdentity.provider` selects one issuer per installation. The kora issuer serves workloads when the setting is absent. With `workloadIdentity.provider=spire`, the chart registers the workloads with SPIRE and omits the kora issuer. The helper watches the SPIFFE Workload API for a single X.509 SVID in the configured trust domain. It checks the first SPIFFE ID against the pod metadata supplied by the Downward API. The helper writes the certificate, private key and trust bundle for Envoy. The identity proxy reads the public certificate. In a tenant pod only the helper mounts the SPIRE socket.

The pool and sandbox service accounts are shared within a tenant. A pool pod can change from a pool identity to an agent identity once. A sandbox carries the agent and run in its SPIFFE ID. Traffic capture, peer checks, policy evaluation and credential exchange stay the same.

## Consequences

Each worker needs the SPIFFE CSI driver and access to SPIRE in the configured trust domain and registration class. Admission checks the tenant and pod owners at creation. In the system namespace, only the ReplicaSet controller can create a labelled component pod. The Helm preflight also accepts an installer who can update the operator Deployment. Admission checks the component service account and prevents relabelling. Access to create or change system controllers remains privileged. SPIRE does not repeat the kora issuer's live ownership checks on renewal.

Withdrawing a registration stops renewal. An issued certificate remains usable until expiry. The helper reports unready when it expires and never falls back to the kora issuer. New connections fail until SPIRE issues a valid certificate. Existing streams and issued platform tokens have separate lifetimes.
