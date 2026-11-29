# Claude Subscription for Local Development

<!-- Filename: 2026-11-12-local-claude-subscription.md  (decision date + slug; no sequential number) -->

**Status:** Proposed
**Date:** 2026-11-12
**Deciders:** Subhadip Hazra
**Technical Story:** A developer without Bedrock, Vertex AI, Azure or an Anthropic API key cannot run a Claude Code agent on the local cluster. Many have a Claude Pro or Max subscription.

---

## Context

Every model call an agent makes goes through the inference gateway. The session-manager points Claude Code at `{gateway}/run/{run_id}` with `ANTHROPIC_BASE_URL` and a placeholder `ANTHROPIC_API_KEY`, the identity-proxy sidecar adds the agent's platform token, and the gateway authorises the call, applies budgets, records usage and forwards it to a registered `InferenceProvider` ([inference-gateway-architecture](2026-04-01-inference-gateway-architecture.md), [hierarchical-budget-enforcement](2026-06-10-hierarchical-budget-enforcement.md)). Locally, the providers are Bedrock through `BEDROCK_ACCOUNTS`, or any provider registered by hand ([crd-inference-providers](2026-10-01-crd-inference-providers.md)).

A Claude subscription cannot be one of those providers. Anthropic's terms for Claude Code say that developers may not "route requests through Free, Pro, Max, or Ultra plan credentials on behalf of their users" and may not "collect, store, or intermediate Claude.ai credentials or session tokens". They do allow "an end user … signing in to the unmodified Claude Code binary with their own Claude subscription, including where a platform hosts Claude Code" ([Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)). So a subscription can only authenticate Claude Code itself, calling Anthropic. Anything between Claude Code and Anthropic may carry the encrypted connection, as a VPN or a network firewall does, but must not read or hold the token. The gateway reads every request it serves, so it must never hold or forward the token.

The agent pod cannot reach Anthropic today. Its NetworkPolicy and its `REGISTRY_ONLY` Istio Sidecar admit only the platform services, the tenant's sandboxes and the collector ([agent-pod-egress-lockdown](2026-09-30-agent-pod-egress-lockdown.md)).

This touches *How does it connect?*: in this mode Claude Code's model calls go to Anthropic through a local-only Istio egress gateway that relays the encrypted stream, not through the inference gateway. *What can it access?* moves its check on those model calls from before each call to after it. *Who is this agent?* is unchanged, and the egress gateway admits only agent pod identities.

### Goals

- A developer runs Claude Code agents on the local cluster with their own Claude subscription and no other model provider.
- The mode is opt-in, off in every chart default, and switched on only by the local values.
- The subscription token never reaches the inference gateway or any platform service, and no harness other than Claude Code receives it.
- No agent pod gets a route to the internet. Calls to Anthropic leave through one egress gateway that cannot decrypt them.
- Those runs still produce the gateway's usage records, so analytics, cost, per-agent usage and budgets keep working.

### Non-Goals

- Production or shared installs. Each user of a hosted platform would need their own sign-in through Anthropic's flow, which is a separate decision.
- Subscriptions for Codex or OpenCode.
- Checking budgets and model policy *before* each call that bypasses the gateway. They are checked after it (see [Usage records from Claude Code's telemetry](#usage-records-from-claude-codes-telemetry)).
- Model calls that do not come from an agent pod: grading in kora-agents, the dashboard and `koramcp`. No Claude Code instance makes them, so the subscription cannot pay for them. They need a key on a real provider, or do not work in this mode.

---

## Decision Drivers

* Anthropic's terms: only Claude Code may use the subscription, and nothing between it and Anthropic may read or hold the token.
* The egress lockdown stays the default. Any opening is narrow, named, and off unless set.
* Agent pods get no route to the internet. Traffic leaving the cluster goes through one named egress point.
* No new credential path in production code that a misconfiguration could switch on silently.
* The gateway's usage data stays complete for these runs.

---

## Considered Options

### Option 1: A subscription `InferenceProvider` in the gateway

**Description:** A provider type that holds the subscription's OAuth token and sends gateway traffic to Anthropic with it. A variant keeps the token in Claude Code and has the gateway forward it, reading each request as it does today.

**Pros:**
- Budgets, usage and model policy keep working, checked before each call.

**Cons:**
- Forbidden by Anthropic's terms: the platform would store or intermediate the token and route requests through it.
- Anthropic rejects OAuth tokens on requests that do not come from Claude Code, so it would also have to impersonate Claude Code.
- The code would ship in every install, with a flag as the only thing between it and a shared deployment.

### Option 2: Claude Code authenticates with the developer's token and calls Anthropic itself (local only)

**Description:** kora-agents mounts `CLAUDE_CODE_OAUTH_TOKEN` from an optional Secret into the agent pod. When the session-manager finds it, a Claude Code run gets the token and no gateway base URL, and calls `api.anthropic.com`.

The egress point has two variants:

- **2a, direct pod egress:** the agent pod's NetworkPolicy admits TCP 443 to Anthropic's published ranges. Every agent pod in every tenant namespace gets a route out of the cluster, and only the IP list limits it.
- **2b, Istio egress gateway (chosen):** agent pods reach only an egress gateway in `kora-system`, which relays the TLS stream to Anthropic without decrypting it, like a VPN or a network firewall. One pod holds the route out, and its AuthorizationPolicy admits only agent pod identities.

The existing `kora-egress-gateway` was also considered as the egress point. It intercepts TLS on 443 to broker credentials, so relaying `api.anthropic.com` through it unread would add a passthrough path to a production component, and agent pods are not wired to it.

**Pros:**
- Within Anthropic's terms: the unmodified Claude Code binary, signed in with the developer's own subscription through `claude setup-token`. The egress gateway carries the encrypted stream and never sees the token.
- With 2b, agent pods keep their egress lockdown: their only new destination is an in-cluster service.
- One place to log connections (source identity, time, bytes) and to cut the bypass off.

**Cons:**
- The gateway does not see these calls, so budgets and model policy can only be checked after a call, from what Claude Code reports.
- The token sits in the agent pod's environment, against "agents never handle credentials".
- 2b adds an Istio gateway Deployment, a Gateway, a VirtualService and a DestinationRule to the local install.

### Option 3: Run Claude Code outside the cluster

**Description:** Run the session-manager on the host, where Claude Code uses the developer's keychain login.

**Pros:**
- Nothing in the cluster changes.

**Cons:**
- Contradicts [kubernetes-only-local-development](2026-07-10-kubernetes-only-local-development.md). The session-manager depends on in-cluster sandboxes, the identity-proxy and Landlock.

---

## Decision

**Chosen Option:** Option 2b - Claude Code authenticates with the developer's token and calls Anthropic through a local-only Istio egress gateway

Chart value `agents.claudeSubscription.enabled` (default `false`, `true` in `deploy/reference/values/kora.local.yaml`) turns on the following.

1. **kora-agents** adds `CLAUDE_CODE_OAUTH_TOKEN` to every agent pod from key `token` of Secret `agents.claudeSubscription.secretName` (default `kora-claude-subscription`) in the tenant namespace. The reference is `optional`, so a pod without the Secret starts in gateway mode as before.
2. **The session-manager**, at startup, takes the token out of its process environment. When there is one, it also removes `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN`, so no subprocess inherits a gateway setting or a credential that outranks the token. A Claude Code run then gets the token in its own environment and no base URL, so it calls Anthropic. Its model maps to the Claude Code alias the catalog id names (`opus`, `sonnet`, `haiku`), or to the account's default. Codex and OpenCode runs never receive the token and still use the gateway.
3. **The chart** deploys `kora-claude-egress`, an Istio egress gateway (an injected gateway Deployment and Service) in `kora-system`, and registers `api.anthropic.com` with a ServiceEntry. A VirtualService sends mesh traffic for SNI `api.anthropic.com` to the egress gateway, and the egress gateway forwards it to `api.anthropic.com:443`. The hop from the agent's sidecar to the egress gateway is Istio mTLS, with Claude Code's own TLS session to Anthropic inside it. The egress gateway ends only the mTLS layer and relays the inner stream as it is (TLS passthrough). An AuthorizationPolicy on the egress gateway admits only tenant workload identities (`<trust domain>/tenant/*`). Istio principals take one wildcard, at an end, so it cannot single out the `/agent/` segment of an agent's SPIFFE ID. Its NetworkPolicy narrows that to agent pods, admitting ingress from them only, and egress only to TCP 443 at Anthropic's published inbound ranges, plus DNS.
4. **The operator** adds the egress gateway, and nothing outside the cluster, to the agent pod's NetworkPolicy, and adds `kora-system/api.anthropic.com` to its Sidecar so the sidecar holds the route. The agent pod gets no rule for an external address.

No path from an agent pod to Anthropic skips the egress gateway. Neither Envoy, the egress gateway, nor the identity-proxy decrypts Claude Code's TLS session, so none of them sees the token. The egress gateway acts like a VPN: it carries the encrypted stream and knows only which agent connected, when, and how much it sent.

`make up` writes the Secret from `CLAUDE_CODE_OAUTH_TOKEN` in `.env`, created with `claude setup-token`. With the variable unset, nothing is written and every run uses the gateway.

### Usage records from Claude Code's telemetry

The gateway cannot see these calls, but Claude Code reports each one. With telemetry on, as the session-manager already sets it, Claude Code emits a `claude_code.api_request` log event per model call. Each event carries the model, input, output, cache-read and cache-creation tokens, and the duration. That is the content of a gateway usage row. The gateway records these events and never touches the token:

1. **Export to the gateway.** For a Claude Code run in subscription mode, the session-manager sets `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` to `{gateway}/run/{run_id}/otlp/v1/logs` (OTLP over HTTP), and `OTEL_LOGS_EXPORT_INTERVAL` to one second. Traces and metrics still go to the collector. The export leaves the agent pod like a gateway-mode model call: the identity-proxy adds the agent's platform token.
2. **Authenticate and attribute from the token.** The gateway authenticates the export as it does a model call. It takes the tenant, agent, principal and delegator from the platform token and the run path, never from the resource attributes in the payload.
3. **Record.** The gateway keeps only `claude_code.api_request` records and writes each one as an `inference_usage` row through the same path as a proxied call, with provider `claude-subscription`. The cost comes from the gateway's pricing table for the model, so it is the API-equivalent cost, comparable with every other row. The subscription itself does not bill per call. Budget counters and the gateway's usage metrics update as for any call. A retried export does not record twice, because rows are deduplicated on the record's Claude Code session and event identifiers.
4. **Enforce after the call.** If the record takes a run, agent or tenant budget over its limit, or its model is outside what the principal may use, the gateway emits the event it already emits for that case and asks kora-agents to end the run. A run can overshoot by the calls it makes in the export interval.

The endpoint exists only when `agents.claudeSubscription.enabled` is set, and refuses runs not in subscription mode. Gateway-mode runs already have usage rows.

The figures come from the agent pod, so an agent that tampers with or drops its telemetry can under-report. That is acceptable under this ADR's trust assumption: your own token, with agents and prompts you trust. The egress gateway's connection log gives a rough check.

Collecting at the collector, with an exporter that writes usage rows, was rejected. The collector can sit outside the cluster, kora does not ship its config, and it only has the self-reported resource attributes to attribute rows by.

### Run summaries from Claude Code

The session-manager's summarizer normally calls the gateway over the run's path. In subscription mode, it asks Claude Code itself for the label instead. It starts one non-interactive Claude Code invocation with the token, every tool turned off, a single turn, and the summarizer's labelling prompt as the system prompt, and it reads the label from its output. This is the unmodified Claude Code binary on the developer's subscription, calling Anthropic through the egress gateway. The session-manager never sends the token itself. It must not call Anthropic over HTTP with the token, which would intermediate it and impersonate Claude Code. The invocation exports telemetry like any run, so the label's usage is recorded too. The label still reaches kora-agents through the notifier, unchanged.

### Rationale

Option 1 is ruled out by Anthropic's terms. Option 3 brings back a second local environment. Option 2 keeps the default install exactly as it is, and in the local install it only changes Claude Code runs on pods where the developer has created the Secret. 2b beats 2a because the route out of the cluster belongs to one pod in `kora-system` behind an identity check, not to every agent pod. The agent pod's egress lockdown stays a list of in-cluster services. Telemetry gives the gateway the usage it cannot measure, so the cost of the bypass is limited to when checks happen and who reports the figures, not whether the data exists.

---

## Consequences

### Positive

- Developers with a Claude subscription can run Claude Code agents locally with no cloud account.
- Analytics, cost, per-agent usage, budget counters and run summaries keep working for those runs.
- Agent pods keep their egress lockdown. The only route out of the cluster belongs to one local-only pod.
- The gateway path is untouched: with no Secret, a local install behaves as before.

### Negative

- Claude Code runs in this mode check budgets and model policy after each call, not before, and can overshoot by the calls made in one export interval.
- Their usage records are self-reported by the agent pod.
- Grading, the dashboard's model calls and `koramcp` need a key on a real provider in this mode. Without one they fail.
- A run summary starts a second Claude Code process, which takes a few seconds longer than a gateway call.
- The token is in the Claude Code process environment. Claude Code replays its environment into sandbox commands, so a command the agent runs can read it. Use this only with agents and prompts you trust, and only with your own token.
- Agent pods in a local install can reach `api.anthropic.com` through the egress gateway whether or not the Secret exists.
- The local install runs one more pod, and its egress gateway has a route out of the cluster, limited to Anthropic's ranges on 443.
- Usage counts against the developer's subscription, whose limits assume ordinary individual use. Agents fired by cron or webhook triggers may not fit that.

### Neutral

- Claude Code's traces and metrics still reach the collector. Its log events go to the gateway instead, which records them as usage.
- The egress gateway's access log records each connection's source identity, time and bytes, but not the requests inside it.

---

## Implementation

Delivered in three pull requests, each usable on its own.

**1. Subscription mode through the egress gateway**

- `backend/internal/agents/sessionmanager/claude_subscription.go`: taking the token, and model mapping.
- `backend/internal/agents/sessionmanager/server.go`: the Claude Code run environment in subscription mode (token, no base URL, model alias).
- `backend/cmd/session-manager/main.go`: taking the token at startup.
- `backend/internal/agents/k8s.go` and the kora-agents config: the optional env var on the session-manager container.
- `backend/internal/operator/tenant_agent_egress.go` and the operator config: the NetworkPolicy rule to the egress gateway, and the Sidecar host.
- `charts/kora/templates/agents/`: the `kora-claude-egress` gateway Deployment, Service and ServiceAccount, its Gateway, VirtualService, DestinationRule, AuthorizationPolicy and NetworkPolicy, and the ServiceEntry. All are behind `agents.claudeSubscription.enabled`.
- `charts/kora/values.yaml` and `values.schema.json`: `agents.claudeSubscription`, and the config wiring for kora-agents and the operator.
- `deploy/reference/values/kora.local.yaml`: the mode switched on locally.
- `scripts/cluster/claude-subscription.sh` and `make cluster-claude-subscription`, called by `make up`.
- `deploy/local/claude-subscription.yaml`: catalog models `claude/opus`, `claude/sonnet` and `claude/haiku`, so the agent builder has a model to pick without a real provider. They route to a `compatible` provider for `api.anthropic.com` with no key. A call the gateway makes itself on that route gets a 401.

**2. Usage records and enforcement after the call**

- `backend/internal/agents/sessionmanager/claude_subscription.go` and `server.go`: the logs export endpoint for subscription runs.
- `backend/internal/inferencegw`: the OTLP logs endpoint, its route behind the gateway's config flag, and recording `claude_code.api_request` events through the usage and budget path.
- `backend/cmd/inference-gateway/migrations/`: a deduplication key on `inference_usage`, generated with `make migrate-create`.
- `backend/internal/platform/clients/agents/client.go`, and an internal kora-agents endpoint if none fits: ending a run over budget or policy.
- The inference gateway's config and chart wiring.

**3. Run summaries from Claude Code**

- `backend/internal/agents/sessionmanager/summarizer.go`: the label from a Claude Code invocation in subscription mode.

---

## Validation

- An agent pod cannot open a connection to `api.anthropic.com`, or any external address, except through `kora-claude-egress`.
- A pod that is not an agent pod cannot use the egress gateway: outside tenant namespaces the AuthorizationPolicy refuses it, and inside them the NetworkPolicy does.
- A Claude Code run on the subscription completes, and the egress gateway's access log shows the connection with the agent's identity.
- The token appears in no log, header or request seen by the egress gateway, the identity-proxy or the inference gateway.
- Each model call of such a run appears once as an `inference_usage` row with provider `claude-subscription`, attributed to the run, agent and tenant, including after a retried export.
- A run that goes over its budget is ended by kora-agents within one export interval of the call that crossed it.
- A Codex or OpenCode run in the same pod never receives the token and still uses the gateway.
- With `agents.claudeSubscription.enabled` false, the chart renders none of the new resources and agent pods are unchanged.

---

## Related Decisions

- [agent-pod-egress-lockdown](2026-09-30-agent-pod-egress-lockdown.md) - agent pods gain one in-cluster destination, the egress gateway
- [jit-credential-brokering-egress-gateway](2026-06-06-jit-credential-brokering-egress-gateway.md) - the existing egress gateway, not used here because it intercepts TLS
- [inference-gateway-architecture](2026-04-01-inference-gateway-architecture.md) - the path these runs bypass for model calls, and report usage to
- [hierarchical-budget-enforcement](2026-06-10-hierarchical-budget-enforcement.md) - budgets these runs get after each call, not before
- [kubernetes-only-local-development](2026-07-10-kubernetes-only-local-development.md) - why the agent stays in the cluster
- [acp-agent-harness-protocol](2026-11-07-acp-agent-harness-protocol.md) - the Claude Code harness this configures

---

## References

- [Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)
- [Claude Code authentication: precedence and `claude setup-token`](https://code.claude.com/docs/en/authentication)
- [Claude Code monitoring: events and OTLP export](https://code.claude.com/docs/en/monitoring-usage)
- [Anthropic API IP addresses](https://platform.claude.com/docs/en/api/ip-addresses)

---

**Last Updated:** 2026-11-28
