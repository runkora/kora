# Agent execution

In runkora, agents run as governed workloads on top of Kubernetes. Each agent process runs inside a shared runtime orchestrated by the `session-manager`. This session manager is responsible for the lifecycle of an agent's run. The session manager runs each agent process under `landlock` and provisions an isolated workspace for the agent to operate within, provisions the tools it has access to and triggers the agent startup. Every agent you create in the platform holds its own identity, these are known as `agent-types`, each agent-type runs on session-manager pods that `kora-agents` binds to it from a tenant pool.

Agents do not have access to credentials in their session or environment. An agent's access outside of its pod is governed by the control plane: tokens are injected on egress from an agent's pod for all requests and evaluated by policy before making a network hop.

![Agent pod anatomy](../diagrams/agent-pod-anatomy.svg)

See [creating an agent](../guides/create-an-agent.md) for configuring an agent-type's identity, behaviour and access.

## Control plane and tenant workloads

Agents are run as tenant workloads within kora. A central `kora-agents` service within the `kora-system` owns the lifecycle of `agent-types` and their `session-managers`. It provisions the Kubernetes workloads into the tenant namespace and is responsible for forwarding run events to the appropriate tenant from triggers and conversations and managing the scaling of resources for agents and sandboxes.

## Agent runtime pod

Each tenant keeps a pool of unbound session-manager pods, and `kora-agents` binds pool pods to an agent type as its runs need them. Runs are multiplexed onto the `agent-type` instead of requiring a pod per agent run. This allows kora to scale agent runs at a different rate to the [sandboxes](sandboxes.md) those agents require for heavy workloads, reducing the idle state cost of always running agent infrastructure. 

This enables agent runs that do not require a sandbox to run barebones inside their `agent-type` pod, requiring no further compute to complete their tasks. This is typical of agentic use cases that only utilise MCPs to complete their tasks and do not require code-ready environments for build and test like activities.

The `session-manager` container hosts each agent run. `kora-session-runner` wraps the agent harness and confines it with Landlock in its own workspace. The session-manager also hosts a local `kora-runtime-mcp` which provides the harness the tools required to provision sandboxes, and manage its environment. `kora-shell` is the harness's shell. It runs every command inside the run's sandbox and refuses commands until the agent provisions one. Landlock lets the harness execute only its own binaries, `kora-shell` and `kora-runtime-mcp`, so no command runs in the agent runtime pod.

| Component | Runs in | Job |
| --- | --- | --- |
| `kora-agents` | `kora-system` | Owns agent types, provisions their workloads, starts runs and provisions sandboxes |
| `session-manager` | Agent runtime pod | Hosts every run on the pod |
| `kora-session-runner` | Agent runtime pod | Wraps the agent harness and confines it to its workspace and its own binaries with Landlock |
| `kora-runtime-mcp` | Agent runtime pod | Gives the harness the tools to provision sandboxes and manage its environment |
| `kora-shell` | Agent runtime pod | Sends the harness's shell commands into the run's sandbox |
| `istio-proxy`, `identity-proxy`, `opa` | Every agent runtime pod and sandbox | Intercept outbound requests, attach the platform token and evaluate policy |

## Agent pod pool

Each tenant namespace runs a `session-manager-pool` Deployment of unbound session-manager pods. `agents.pool.size` (default 2) sets how many pods each tenant keeps ready. A pool pod has the same sidecars, Landlock confinement and egress lockdown as an agent pod, and holds a [pool identity](identity.md#pool-identity) until it is bound.

When an agent needs a pod, `kora-agents` binds a ready pool pod to it in one patch that sets the agent's labels and takes the pod out of the pool. The pool's ReplicaSet creates a replacement. The SPIRE agent then issues the pod the agent's SVID, and the pod's `GET /health/bound` check passes once `identity-proxy` holds the agent's platform token. A run starts its session after the check passes. The `kora-agent-bind` and `kora-agents-pod-updates` admission policies allow only `kora-agents` to bind a pod.

## Scaling

The scaler in `kora-agents` binds and deletes each agent's pods from the agent's pending, starting and active runs and the memory each pod reports:

- **Placement:** A run takes the oldest ready pod whose memory use is below `agents.scheduling.placementWatermark` (default 0.70) of its limit.
- **Pressure:** The session-manager kills its newest run when memory use passes `agents.scheduling.pressureLimit` (default 0.90) of the limit.
- **Limits:** An agent runs at most `agents.scheduling.maxReplicas` pods (default 10) and at most its own `maxConcurrentRuns`.
- **Start budget:** A pending run fails after `agents.scheduling.startBudgetSecs` (default 180) when no pod is ready or coming up for it.

## Warm and cold agents

Two timers count from the end of an agent's last run and release its capacity:

- **Warm:** After `agents.scheduling.warmAfterSecs` (default 300), the agent's pods shrink in place to the `agents.workloads.sessionManager.warm` requests. A warm agent keeps at least `agents.scheduling.minReplicas` pods, and a pod grows back to full size before its next run starts.
- **Cold:** After `agents.scheduling.coldAfterSecs` (default 1800), the agent's pods are deleted with their workspaces. The agent's next run binds a pool pod and records an `agent_waking` event.

In-place resize needs Kubernetes 1.33 or the `InPlacePodVerticalScaling` feature gate.

The states of an agent's pods:

```mermaid
stateDiagram-v2
    [*] --> Pool: pool Deployment creates a pod
    Pool --> Bound: kora-agents binds it, bound check passes
    Bound --> Warm: warmAfterSecs idle, resized in place
    Warm --> Bound: next run, pod grows back
    Warm --> Cold: coldAfterSecs idle, pods deleted
    Cold --> Bound: next run binds a pool pod, agent_waking
    Bound --> Rolling: template, framework or model change
    Rolling --> Bound: new pods bound first, old pods drain
```

During a roll the scaler binds the new pods before it deletes any old pod. An old pod is deleted once a new pod passes the bound check, and an agent keeps at least one pod. Scale-down is held until the roll ends.

## Rollouts and eviction

A change to the pod template, or to an agent's framework or model, rolls the agent's pods. The scaler binds new pods first and deletes each old pod once a new pod passes the bound check. An old pod drains its runs for up to `agents.scheduling.drainGracePeriodSecs` (default 3600).

The operator's `agent-busy` and `sandbox-busy` PodDisruptionBudgets block the eviction of a pod that holds a run. A node drain or the cluster autoscaler can evict an idle agent pod, and the agent's next run binds a pool pod.

## Agent harnesses

The session-manager drives every agent harness through the Agent Client Protocol (ACP). One runner owns the harness process and turns its ACP session into kora's run events. A profile for each harness holds its command, configuration files and session settings.

| Profile | Harness | ACP adapter |
| --- | --- | --- |
| `claude-code` | Claude Code | `claude-agent-acp` |
| `codex` | Codex | `codex-acp` |
| `opencode` | OpenCode | `opencode acp` |

Every profile sends model calls through the inference gateway and gives the harness only the MCP servers the agent holds grants on. The runner allows every permission prompt from the harness, and the sandbox, Landlock and policy enforce access. The Claude Code profile removes the built-in tools `WebSearch`, `WebFetch`, `PushNotification`, `DesignSync` and `AskUserQuestion`.

## Per-run sandbox

When an agent's task requires compute or tooling, it can provision a [sandbox](sandboxes.md) for its run. Each run can request its own isolated sandbox. The sandbox is ephemeral, and is torn down when the agent run ends, or is no longer using the idle sandbox. This allows us to provision larger compute nodes to give agents resource appropriate environments to complete their tasks effectively.

## Outbound path

The kora-operator injects the Istio `istio-proxy`, the kora `identity-proxy` and an OPA `ext_authz` sidecar which govern all egress and the chain stamps a [platform credential](../concepts/platform-tokens.md) on all requests.

No credentials are brokered or stored in an agent's environment, session or sandbox. Every outbound request leaves the pod through its sidecar chain:

1. The agent makes a bare request with no credential.
2. `istio-proxy` intercepts the request and passes it to `identity-proxy`.
3. `identity-proxy` attaches the agent's platform token.
4. The `opa` `ext_authz` sidecar evaluates the token and the request against policy, and denies it in the pod or forwards it.

Every request is evaluated in the pod before it makes a network hop to the rest of the platform.

`identity-proxy` obtains that token by exchanging the pod's SPIFFE SVID for a kora platform JWT with the `identity` service. It caches this token for the lifetime of its SPIFFE identity and automatically refreshes. The node's SPIRE agent delivers the SVID to the sidecars through the SPIFFE CSI socket. Agents that run without a sandbox can only connect to platform services, all other egress is denied.

For any external system, the agent must provision a sandbox. The sandbox's egress is forced through Envoy to the `egress-gateway`, which runs the same identity and policy checks and then mints and injects a just-in-time credential for the destination service.

See [connectivity](connectivity.md) for a detailed walkthrough of the outbound path.

## Run grading

[Graders](../concepts/graders.md) score every run of an agent when it ends. `kora-agents` queues one grade job per Grader of the run's agent in the transaction that ends the run. Every `kora-agents` replica runs a grading worker that claims due jobs, so a replica restart loses no job.

```mermaid
sequenceDiagram
    autonumber
    participant AG as kora-agents (run end)
    participant W as grading worker (kora-agents)
    participant ID as identity
    participant IG as inference-gateway
    participant DB as Postgres
    participant UI as console
    AG->>DB: run ends, queue a grade job per Grader
    W->>DB: claim due jobs
    W->>ID: mint service token for grader:#lt;tenant#gt;
    ID-->>W: short-lived token
    W->>W: build the run snapshot and fit it to the decision model's window
    W->>IG: System One call with the Grader's questions
    IG-->>W: answers with probabilities
    W->>DB: score against thresholds, store the grade and verdict
    UI->>DB: read the run's grades
```

The worker calls the decision model as the tenant's grading principal, a service principal `grader:<tenant>` whose grant covers the models the tenant's Graders use. The tenant's budget ceiling bounds its spend. A failed call retries with backoff, and the last failed attempt records the grade as `error`. See [identity](identity.md) for how `kora-agents` obtains the token.

## Related decisions

- [Run and session lifecycle](../adr/2026-05-11-run-and-session-lifecycle.md)
- [Agent execution infrastructure](../adr/2026-05-11-agent-execution-infrastructure.md)
- [Per-session home isolation](../adr/2026-06-04-per-session-home-isolation.md)
- [Sandbox provisioning and shell proxy](../adr/2026-05-11-sandbox-provisioning-and-shell-proxy.md)
- [Envoy ext_proc sidecar token injection](../adr/2026-03-21-envoy-ext-proc-sidecar-token-injection.md)
- [SPIFFE and SPIRE workload attestation](../adr/2026-03-05-spiffe-spire-workload-attestation.md)
- [Demand-driven agent scaling](../adr/2026-11-09-demand-driven-agent-scaling.md)
- [Agent cold tier](../adr/2026-11-22-agent-cold-tier.md)
- [ACP as the single agent harness protocol](../adr/2026-11-07-acp-agent-harness-protocol.md)
- [JIT credential brokering in the egress gateway](../adr/2026-06-06-jit-credential-brokering-egress-gateway.md)
