# Identity

Every principal in runkora has one verifiable identity. Humans authenticate through their tenant's OIDC provider. An agent workload is attested by SPIRE and exchanges its SPIFFE SVID for a kora platform token, proving who it is without ever holding a long-lived secret.

![Identity](../diagrams/identity.svg)

```mermaid
sequenceDiagram
    autonumber
    participant SPIRE as SPIRE agent (node)
    participant IP as identity-proxy (agent pod sidecar)
    participant ID as identity
    participant SVC as platform service
    Note over SPIRE,IP: pod attested (k8s PSAT node + workload selectors)
    SPIRE->>IP: X.509 SVID (via SPIFFE CSI socket)
    IP->>ID: POST /identity/exchange (Istio mTLS, SVID as XFCC)
    ID->>ID: derive principal from SPIFFE path
    ID-->>IP: platform JWT (15 min)
    Note over IP: cache, refresh before expiry
    IP->>SVC: outbound request + Authorization: Bearer <JWT>
```

Platform services in `kora-system` make the same exchange in-process through the identity client and carry no identity-proxy. They attach the token only to the platform calls that need it.

People and agents share one principal model. A person can [delegate](../concepts/platform-tokens.md#delegation) to an agent, and a delegated request is allowed only when both the agent's grants and the person's live access cover it.

## Pool identity

An unbound pool pod holds the SPIFFE ID `spiffe://<trust-domain>/tenant/<namespace>/pool/<pod>` from the `kora-tenant-pool` `ClusterSPIFFEID`. A pool pod can only fetch its own tenant's policy bundle from `policy-service`, and gets a platform token once it is bound to an agent.

Binding the pod to an agent sets the `spiffe.io/agent` label, and the `kora-tenant-agent` entry issues the agent's ID, `spiffe://<trust-domain>/tenant/<namespace>/agent/<slug>`. `identity-proxy` exchanges the new SVID for the agent's platform token. Only `kora-agents` can set the label, once, on a pool pod. See [agent execution](agent-execution.md#agent-pod-pool).

## Grading principal

Each tenant has a service principal `grader:<tenant>` that `kora-agents` uses to call the decision model when it grades a run. `kora-agents` asks `identity` for a short-lived service token over `POST /identity/internal/service-token`, authenticated by its mesh identity. `identity` accepts the call only for that tenant's own grading principal. The principal's grant covers `inference:invoke` and the models the tenant's Graders use. See [run grading](agent-execution.md#run-grading).

## Integration account links

Identity stores the link between a person and an account in GitHub, Slack, Plane, GitLab or Atlassian in `integration_account_links`, keyed by tenant, integration and the outside user id. A person links an account through an OAuth sign-in at the outside system. The outside system redirects to the console's `/api/integration-links/callback`, and the console calls identity with the person's session token. Identity completes the link only for the person who started it, reads the account with the returned token and discards the token. A Slack integration with email matching also stores a match for a sender whose confirmed Slack email equals one tenant member's identity provider email.

Identity reads each integration's sign-in client from the operator-rendered `kora-integrations` ConfigMap, and the client secret and bot token (the Slack bot token, the Plane workspace API token, the GitLab service account token or the Atlassian service account key) from the `kora-integration-secrets` Secret. `kora-triggers` resolves the sender of an integration's delivery through `POST /identity/internal/integration-links/resolve`. The delivery and the run record the matched person, and the run keeps the trigger principal as `created_by`. No visibility or budget rule reads the match. A Stop or Re-run press on a GitHub check run requires a link to a person with a profile and a live session in the tenant, and `kora-triggers` evaluates that person's grants with the roles of their last sign-in, which the resolve response carries. The operator removes the links of a deleted integration through `POST /identity/internal/integration-links/sweep`. See [Connect GitHub, Slack, Plane, GitLab and Atlassian](../guides/integrations.md#link-accounts).

ADRs: [unified-identity-model](../adr/2026-03-05-unified-identity-model.md), [spiffe-spire-workload-attestation](../adr/2026-03-05-spiffe-spire-workload-attestation.md), [envoy-ext-proc-sidecar-token-injection](../adr/2026-03-21-envoy-ext-proc-sidecar-token-injection.md), [agent-cold-tier](../adr/2026-11-22-agent-cold-tier.md), [integration-account-links-and-run-attribution](../adr/2026-12-01-integration-account-links-and-run-attribution.md).
