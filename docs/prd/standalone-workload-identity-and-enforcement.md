# Standalone workload identity and enforcement - Product Requirements Document

**Status:** Approved
**Created:** 2026-12-21
**Last Updated:** 2026-12-22
**Owner:** kora Core Team
**Stakeholders:** Platform operators, security reviewers and agent developers

---

## Executive Summary

kora will run on Kubernetes 1.34 without Istio or SPIRE. Workloads will receive SPIFFE identities from kora or an existing SPIRE deployment. Envoy and OPA will enforce access with either issuer. A single Helm-managed installer will add traffic interception to the existing pod network on selected workers.

## Problem Statement

### Current State

The [install contract](install-and-distribution.md) requires a compatible mesh and workload identity provider. The operator, charts and runtime depend on their resources for admission, routing, mutual TLS, authorization and credential delivery.

### User Pain Points

Platform operators need to deploy kora alongside an existing network provider and workloads that may already use a mesh. Agent developers need existing clients to reach their normal destinations without handling credentials or configuring special URLs.

### Business Impact

Requiring customers to adopt both systems limits deployment on clusters with established networking and identity infrastructure.

## Goals and Objectives

### Primary Goals

*   **Who is this agent?** Preserve the trust domain, SPIFFE paths, agent principal, run attribution and human delegation across the transition.
*   **What can it access?** Enforce policy before execution for every protected action, including actions from child processes.
*   **How does it connect?** Intercept traffic outside the agent's control and broker credentials only for authorized requests.

### Success Metrics

*   A clean cluster will complete a scheduled run and a human-delegated run without either upstream controller, its CRDs or its sockets.
*   The same production policy fixtures will produce matching decisions, principals, delegation, run attribution and audit events on both stacks. Denied requests will produce no upstream calls or credential mints.
*   Increasing agents and runs within a tenant will add zero Kubernetes service accounts. The pool and sandbox will each use a shared tenant role account.

### Non-Goals

kora will not provide a general-purpose service mesh, replace the primary CNI or require Kubernetes 1.37 features.

## User Stories

### Primary User Stories

**Platform operator.** An operator can select a worker pool and install the networking component through Helm.

*   [ ] Preflight will identify conflicts with the primary CNI and existing mesh capture before admitting protected workloads.
*   [ ] Unrelated pods will retain their existing networking during installation, normal operation, upgrade and removal.
*   [ ] Operators can roll back an upgrade without removing customer-managed mesh or identity resources.

**Agent developer.** A developer can use the same client libraries and upstream URLs for model, tool and brokered external calls.

*   [ ] Allowed requests will reach the expected destination with the correct delegated scope.
*   [ ] A client that ignores DNS and proxy settings will still encounter enforcement or denial.

**Security reviewer.** A reviewer can trace a protected action to the agent, run, applicable policy and delegating person where present.

*   [ ] Tests will cover autonomous and delegated requests, revoked grants and cross-tenant requests between agents with identical slugs.
*   [ ] The agent will have no access to enrollment proofs, workload private keys or brokered credentials.

### Secondary User Stories

Support engineers can identify a failed node installation, identity bind, policy load or proxy configuration from readiness and diagnostics without reading secrets.

## Proposed Solution

### High-Level Approach

The primary CNI will continue to configure the pod network. A privileged `kora-cni` DaemonSet will install a chained plugin on selected nodes. The plugin will apply iptables rules inside protected pod network namespaces. Agent and sandbox pods will remain unprivileged under Restricted admission.

### User Experience

#### User Flow

1.  An operator will install kora and verify network coverage on the selected nodes.
2.  A pool pod will start with a restricted pool identity. An authorized bind will select one agent for the lifetime of that pod.
3.  kora will verify capture, workload identity, policy and proxy readiness before handing work to the agent.
4.  Each sandbox will receive a distinct run identity. The existing authorization principal will remain the agent.
5.  The proxy and broker will enforce the request and record the decision. A failed check will keep the action from executing.

### Key Components

*   The workload identity service will attest workloads, issue and rotate SPIFFE certificates and distribute trust bundles.
*   The networking installer will verify registration, detect drift and manage upgrades and removal.
*   Standalone Envoy will enforce inbound and outbound traffic rules with the identity proxy, OPA and the existing gateways.

## Scope

### In Scope

*   System services, tenant services, session managers, pool binding and run sandboxes.
*   External ingress, internal service authentication, dynamic provider and tool routes, policy delivery and brokered egress.
*   Local development, release packaging, offline installation, operator reconciliation, diagnostics and migration.
*   Flannel on k3s for development. Cilium compatibility on dedicated workers is required at launch.

### Out of Scope

Multiple installer modes, a separate RuntimeClass, customer-managed plugin binaries and two systems intercepting the same pod are outside the initial release.

### Future Considerations

Each additional provider and runtime combination will need its own compatibility results.

## Requirements

### Functional Requirements

#### Must Have (P0)

*   [ ] Derive identity from the live workload and its authorized assignment. Reject ambiguous ownership, stale pod UIDs, deleted workloads and caller-selected identities.
*   [ ] Limit unbound pools to their bootstrap permissions. Prevent reuse of pool credentials or existing connections after binding.
*   [ ] Rotate workload certificates and trust roots independently of the tenant TLS interception CA. Cover expiry, revocation, resumed sessions and established streams.
*   [ ] Verify caller and destination identity on internal connections. Reject plaintext access to protected listeners and untrusted forwarded identity headers.
*   [ ] Preserve dashboard, API, webhook, streaming, gRPC and run-scoped routes. Keep internal management paths private.
*   [ ] Require tenant MCP workloads to use an HTTP Service in their own namespace. Reserve ports `15021` and `15022` for Envoy and workload identity readiness probes.
*   [ ] Apply additions, changes and removals of providers, MCP servers and tenant destinations to running proxies. Report stale or rejected updates.
*   [ ] Test literal IPs, alternate ports, DNS, IPv4, IPv6, UDP, QUIC and secondary interfaces. Deny ungoverned traffic and reject unsupported network configurations.
*   [ ] Keep independent network policies in place. Prevent untrusted processes from using proxy exemptions or changing interception rules.
*   [ ] Block startup when capture is absent or incomplete. Loss of enforcement during a run must prevent direct access and stop new work on affected nodes.
*   [ ] Preserve the primary plugin list and order. Verify the active configuration with fresh protected and unrelated pods after changes.
*   [ ] Rehearse upgrade, drain and rollback with active runs. Preserve trust relationships and verify identity, policy and audit continuity before retiring old resources.

#### Should Have (P1)

None at this time.

#### Nice to Have (P2)

None at this time.

### Non-Functional Requirements

*   **Performance** Compare startup, first token latency, proxy memory and egress latency against the existing stack under identical workloads.
*   **Security** Separate signing authority from workload administration and keep keys out of agent workspaces, snapshots and logs.
*   **Reliability** Test node restart, missing plugins, provider reconciliation, issuer outages, policy failures and proxy restarts.
*   **Scalability** Measure concurrent binds, sandbox starts, certificate renewal and outage recovery across tenants and nodes.
*   **Observability** Record issuance, binding, authorization and failure events. Expose applied configuration versions and readiness failures.

## Dependencies

### Internal Dependencies

The operator, agent scheduler, identity proxy, policy service and gateways share the [existing service contracts](../code-organization.md).

### External Dependencies

The selected Linux workers must support a privileged installer and compatible CNI chaining. Envoy and OPA remain runtime dependencies.

## Risks and Mitigations

*   A missing chained binary blocked a new unrelated pod on the same test node. The installer will stage the binary before registration and verify deregistration before removal.
*   Adding or removing a plugin file did not reliably change capture for new pods. The operator will test the data path after registration and rollback and withhold scheduling on drift.
*   The projected token experiment established pod identity without proving which process held the token. Admission restricts access to the projected proof. Operators must restrict pod creation, exec and debugging.
*   A test client resumed TLS after certificate expiry. Acceptance tests will cover expiration and identity changes on new, resumed and long-lived connections.

## Alternatives Considered

*   Keeping Istio and SPIRE would retain both installation prerequisites.
*   DNS routing and proxy environment variables depend on client behavior. NetworkPolicy alone cannot inject credentials or apply request-level policy.
*   Rootless network namespaces worked on the host. Restricted pods using the default runtime security profile could not create them on either tested Kubernetes version.
*   A separate RuntimeClass isolated a missing plugin in the lab. It requires customer control over runtime configuration and a second provider configuration to maintain.
*   A service account per agent or run would scale Kubernetes objects with workload cardinality. A fixed identity at pod creation would miss the later pool bind.

## Architecture decisions

1.  [Workload identity](../adr/2026-12-21-standalone-workload-identity.md) binds a helper key to the live pod and controller assignment. Process attestation is outside this trust model.
2.  [Chained capture](../adr/2026-12-21-chained-workload-capture.md) registers with the primary provider and verifies redirection before application startup.
3.  [Standalone Envoy](../adr/2026-12-21-standalone-envoy.md) uses local configuration, file-based secret discovery and exact peer identities for dynamic destinations.

## Open Questions

*   How does an operator restore the signing authority after losing its key?
*   How long can a connection stay open once a peer's certificate expires?
*   What happens to active runs when an operator rolls back the platform?

## Timeline and Milestones

### Phases

1.  Agree on product scope and record the three architectural decisions above.
2.  Implement and test the replacement stack against production policies and real agent runs.
3.  Qualify the production platform and rehearse migration and rollback before release.

### Key Milestones

*   [x] PRD agreement
*   [x] Architecture decisions for identity, interception and standalone Envoy
*   [ ] End-to-end validation and compatibility results
*   [ ] Release

## Appendix

### Related Documents

*   [Service mesh and network enforcement](../adr/2026-03-05-service-mesh-and-network-enforcement-infrastructure.md)
*   [SPIFFE and SPIRE workload attestation](../adr/2026-03-05-spiffe-spire-workload-attestation.md)
*   [Installation and distribution](../adr/2026-09-04-install-and-distribution-model.md)
*   [Sidecar injection and preflight](../adr/2026-09-04-enforcement-sidecar-injection-and-preflight.md)
*   [Agent pod egress lockdown](../adr/2026-09-30-agent-pod-egress-lockdown.md)
*   [Agent cold tier](../adr/2026-11-22-agent-cold-tier.md)

### References

The feasibility tests ran on disposable k3s clusters with Flannel on Kubernetes 1.34.6 and 1.36.4. The identity experiment ran 57 workload pods on two tenant role accounts. The capture prototype exercised selected IPv4 routes. Production policy parity, enterprise networking and customer upgrades remain unverified.

### Glossary

*   **SPIFFE** defines the workload identity format that kora will preserve across issuers.
*   **CNI** is the Container Network Interface used to configure pod networking.
