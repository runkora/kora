# Tenant Limits, Placement and Usage

**Status:** Accepted (Amended 2026-12-12)  
**Date:** 2026-12-07  
**Deciders:** Justin Wilkin  
**Technical Story:** [Tenant Limits and Fair Scheduling](../prd/tenant-limits-and-fair-scheduling.md).  

---

## Context

One install serves several tenants, and every tenant draws on the same capacity. `KoraTenantSpec` (`backend/internal/operator/models.go`) carries `displayName`, `active`, `namespace`, `oidc`, `apiAuthoring`, `budget` and `events`. It carries no count limit, no placement and no weight. The only concurrency ceiling is `agent_types.max_concurrent_runs`, enforced per agent at claim time (`ClaimPendingRuns` in `backend/internal/agents`).

The operator already hands tenant settings to services through the `kora-tenants` ConfigMap. `TenantRegistry.Sync` (`backend/internal/operator/registry.go`) writes `apiAuthoring`, `budget` and `events` into it, and `declarative.Registry` (`backend/internal/platform/declarative/tenants.go`) reads it with hot reload and keeps the last good contents on a parse error. kora-agents (`cmd/kora-agents/main.go`), kora-triggers, policy-service, kora-events and identity construct that registry today. The inference gateway does not.

The operator does not render pool Deployments, StatefulSets, sandbox pods or capacity warming. kora-agents renders them (`backend/internal/agents/pool.go`). The operator renders per-tenant warmer DaemonSets for `SandboxImage` resources with install-wide placement (the warmer DaemonSet in `backend/internal/operator/sandboximage_controller.go`).

Decisions 6 (sandbox size dimensions), 7 (`ResourceQuota`) and 8 (manifest patches or operator rendering) below settle the technical choices the PRD leaves open. Weighted claiming is in [Weighted Fair Run Claiming](2026-12-07-weighted-fair-run-claiming.md). The request rate limit is in [Tenant Request Rate Limit](2026-12-07-tenant-request-rate-limit.md).

---

## Decision

**Chosen Option:** Extend the `kora-tenants` registry with `limits`, `placement` and `scheduling`. Each service enforces its own limits in the transaction that creates the resource. kora-agents alone writes `KoraTenantStatus.usage`.

### Decision 1: Spec Shape

`KoraTenantSpec` gains three optional blocks. An unset field means no limit and the install-wide value.

```go
// Limits holds hard ceilings for one tenant. A nil field applies no limit.
type Limits struct {
	Agents              *int32 `json:"agents,omitempty"`
	Triggers            *int32 `json:"triggers,omitempty"`
	Roles               *int32 `json:"roles,omitempty"`
	ConcurrentRuns      *int32 `json:"concurrentRuns,omitempty"`
	ConcurrentSandboxes *int32 `json:"concurrentSandboxes,omitempty"`
	SandboxSize         *SandboxSizeCap `json:"sandboxSize,omitempty"`
	RequestsPerMinute   *int32 `json:"requestsPerMinute,omitempty"`
}

// SandboxSizeCap bounds one sandbox. Each value is a Kubernetes quantity.
type SandboxSizeCap struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
	Disk   string `json:"disk,omitempty"`
}

// Placement steers the tenant's agent pool pods and sandbox pods.
type Placement struct {
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	Tolerations  []corev1.Toleration `json:"tolerations,omitempty"`
	PoolSize     *int32 `json:"poolSize,omitempty"`
	Warming      *Warming `json:"warming,omitempty"`
}

// Warming configures the per-tenant sandbox image warmers.
type Warming struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// Scheduling holds the tenant's share of run claims.
type Scheduling struct {
	Weight *int32 `json:"weight,omitempty"`
}
```

The types live in `backend/internal/platform/declarative/tenants.go` beside `Budget` and `Events`, with kubebuilder minimum markers (`Minimum=0` for counts, `Minimum=1` for `requestsPerMinute`, and `Minimum=1` with `Maximum=1000` for `weight`). A limit of 0 refuses every create of a counted resource. Runs over `concurrentRuns` wait in the queue, as the claiming ADR describes.

### Decision 2: Channel to Services

The operator copies the three blocks into the `kora-tenants` registry entry. `declarative.Registry` gains `TenantLimits`, `TenantPlacement` and `TenantWeight` accessors. Each consumer declares a narrow unexported interface for the accessor it calls.

The operator leaves the whole `placement` out of the entry when a node selector key or value is not a valid label, or a toleration has an unknown operator or effect, an `Exists` operator with a value, an empty key, a key that is not a valid label key, an `Equal` value that is not a valid label value, or `tolerationSeconds` without `NoExecute`. It reports the reason in the `PlacementValid` condition of the tenant, and the tenant keeps the install-wide placement.

**Option A (chosen):** The registry ConfigMap. The mechanism exists, needs no database, no new RBAC and no network call, and every enforcing service already holds a registry. The staleness bound is ConfigMap propagation, about one minute.

**Option B (rejected):** Copy the values into a service table on a ticker, the way policy-service copies the tenant budget (`backend/internal/policyservice/api/declared.go`). OPA reads the budget from the database. A count compared in process gains nothing from a copy and costs a table, a migration and a sync loop.

**Option C (rejected):** A tenant HTTP client against the identity service. No endpoint exists, and every create would add a hop and a cache.

A registry that becomes unreadable keeps its last good contents and the limits last read stay in force. A registry that has never had a good read applies no limit. `APIAuthoringEnabled` fails closed. A limit that failed closed would block every create on a registry fault.

### Decision 3: Enforcement Point and Atomicity

Each create path takes `pg_advisory_xact_lock(hashtext('limit/'||tenant||'/'||kind))`, counts the live rows, compares and inserts in one `storage.WithTransaction`. In a create path the tenant lock is the first lock taken. At run placement the order is the agent lock and then the tenant lock. The service resolves the limit from the registry before the transaction and passes it to the repository method. The repository method returns a typed `*limits.ExceededError`.

*   **Agents:** `AgentTypeService.CreateAgentType` (`backend/internal/agents/agent_type_service.go`) is the one path for API and declared creates, and the count is `tenant_id = $1 AND deleted_at IS NULL`. `AgentTypeService.ReplaceAgentType` is the second path, used by the declared applier to recreate an agent: it soft deletes the old row and inserts the new one in one transaction, takes the agents lock first when a limit applies, and takes no admission. A lowered limit does not refuse the replacement. Drafts are payload rows and do not count.
*   **Triggers:** `postgresRepository.CreateTrigger` (`backend/internal/triggers/postgres.go`) holds the check. `provisionTrigger` creates policy grants before the insert and already rolls them back when the insert fails. The count is every trigger row of the tenant. Trigger sources do not count. A declared trigger that replaces a stored one swaps the rows in one transaction under the same lock and takes no admission. The stored trigger's waiting fires are cancelled and its grants revoked after the swap commits.
*   **Roles:** `roles.Upsert` and `roles.UpsertDeclared` (`backend/internal/policyservice/roles/repository.go`) both check, and only when the row does not exist. Reserved roles are derived and do not count.
*   **Concurrent runs:** the claiming ADR. A run holding a pod in `starting`, `active`, `idle` or `completing` counts.
*   **Concurrent sandboxes:** Decision 5.

A declared resource over a limit maps to `OutcomeInvalid` in the applier with the refusal message, and the declared apply failure event records it.

### Decision 4: Refusal Contract

`platform/api` gains `ErrCodeLimitExceeded = "LIMIT_EXCEEDED"` and a `platform/limits` package with the typed error and one writer.

`limits.ExceededError` carries the limit name (`agents`, `triggers`, `roles`, `concurrent_runs`, `concurrent_sandboxes`, `sandbox_size` or `requests_per_minute`), `Max` and `Current`, and for a size limit the `Dimension` (`cpu`, `memory` or `disk`) with `MaxText` and `CurrentText` as the quantity strings the tenant wrote. `limits.Write` renders it.

The response is 403 with `{"code":"LIMIT_EXCEEDED","message":"the tenant limit of 20 agents is reached","details":{"limit":"agents","max":20,"current":20}}`. A size refusal adds `dimension`, `max_text` and `current_text` to the details. A count or size refusal is not transient. The request rate limit is transient and returns 429 under the same code (see [Tenant Request Rate Limit](2026-12-07-tenant-request-rate-limit.md)). Agent runtimes retry 429 and do not retry 403, the reason the budget refusal uses 403 (the `BUDGET_EXCEEDED` response in `backend/internal/inferencegw/controller.go`). The code is upper case to match `BUDGET_EXCEEDED`. The other `api.ErrCode*` constants are lower snake case, and the constant carries a comment that says why. The session-manager notifier (`backend/internal/agents/sessionmanager/notifier.go`) falls through to an unexpected-status error for a 403 today. The sandbox phase adds a `LIMIT_EXCEEDED` case that the notifier treats as terminal.

### Decision 5: Concurrent Sandboxes

A sandbox is a pod with no database row (`backend/internal/agents/k8s.go`). `RunService.ProvisionSandbox` (`backend/internal/agents/run_service.go`) takes the tenant sandbox lock and lists pods by the sandbox label in the tenant namespace. It refuses when the count is at the limit and otherwise creates the pod. The lock is a transaction-scoped advisory lock. It covers the list and the create call and is released before `waitForPodReady`. Pods in `Succeeded` or `Failed` phase and pods with a deletion timestamp do not count, and a `replace` excludes the pod it replaces. Headroom and wake-reserve pods carry no sandbox label. A run that reuses a pod already counted is exempt, and a retry hits the same pod name. Recreating a pod that does not count, such as a `Failed` pod that `replaceIfDeadSandboxPod` (`backend/internal/agents/k8s.go`) replaces, takes a free slot like any other create. The lock serializes all kora-agents replicas and the count does not overshoot.

**Option A (chosen):** Count pods through the Kubernetes API. The pod is the thing that holds capacity.

**Option B (rejected):** Count non-terminal runs with an environment set. The count can disagree with the pods after a crash between the pod create and the run update.

### Decision 6: Sandbox Size Cap

The cap covers `cpu`, `memory` and `disk`, the three fields `EnvironmentSize.within` validates (`backend/internal/agents/environments.go`). Ephemeral storage is derived from disk plus a fixed allowance (the ephemeral storage limit in `k8s.go`) and has no field of its own. `EnvironmentService.validate` (`environments.go`) passes the smaller of the tenant cap and `EnvironmentSizes.Max`. `ProvisionSandbox` checks again. An environment saved before the cap was lowered still refuses. `GET /api/v1/environment-sizes` returns the caller tenant's sizes: per dimension the smaller of the tenant cap and `EnvironmentSizes.Max`, with the default size lowered to that maximum. A tenant with no cap gets the install-wide sizes.

### Decision 7: No Namespace ResourceQuota

**Option A (chosen):** No `ResourceQuota` in the first cut.

**Option B (rejected):** Render a `ResourceQuota` in the tenant namespace. Kubernetes rejects the pod after kora-agents has admitted the run. The tenant sees a late opaque failure and no `LIMIT_EXCEEDED`. The quota counts injected sidecars, pool pods, warmers and headroom pods, and in-place resize changes requests over time. The operator ClusterRole has no rule for it. A quota can return later as a backstop under a separate ADR.

### Decision 8: Placement Mechanism

kora-agents applies the tenant placement and the operator renders no pool Deployments. `buildTenantPool` runs when an agent is provisioned and at startup (`ApplyAll`). The placement watcher applies every tenant of the registry on its first pass, and a tenant with no active agent has its pool reconciled directly. kora-agents re-runs the render for the agents of a tenant when the registry entry for that tenant changes, and `SizePool` reads the pool size on every pass. A tenant that sets `poolSize` counts the roll steps and scale-ups that bind a pool pod as bind demand, like a cold wake, and a pass that did not count one of its agents leaves its pool as it is. A tenant that sets no `poolSize` counts no bind demand and its pool is sized by cold wakes alone. A placement change alters the pool template hash and rolls the tenant's pool pods.

**Option A (chosen):** The registry carries `placement` and kora-agents applies it in `buildTenantPool`, `SizePool` and the sandbox pod build, between the `agents.workloads.*` values and the manifest patches. `cfg.PoolSize` (read in `pool.go` and `pods.go`) becomes a per-tenant lookup that falls back to the install value. The `nodeSelector` and tolerations keep the reserved-label validation of `workloads.go`. The workspace invariant of [First-Class Workload Placement](2026-09-16-first-class-workload-placement.md) holds: a tenant placement that splits session-manager and sandbox nodes requires a ReadWriteMany workspace. Over a ReadWriteOnce workspace the sandbox is pinned to the node of its session-manager pod. The sandbox pod build skips the tenant `nodeSelector` and applies the tenant tolerations only. The pinned node can carry taints. Over ReadWriteMany the sandbox takes the full tenant placement. A placement change reaches an existing sandbox only when its session-manager pod rolls onto the new placement.

**Option B (rejected):** The manifest patch mechanism. Patches load once at kora-agents start and a change restarts the service. They target StatefulSet, Service, ServiceAccount, PVC and Pod and cannot target a Deployment (the kinds listed in `manifestpatch/patch.go`). They cannot set pool replicas. [Sandbox Environments](2026-10-03-sandbox-environments.md) and the placement ADR list per-tenant patches as non-goals.

**Option C (rejected):** The operator renders per-tenant pool Deployments. It duplicates the rendering in `pool.go` and splits one workload between two owners.

### Decision 9: Warming

`placement.warming` configures the per-tenant warmer DaemonSets of `SandboxImage` resources. Each DaemonSet takes the tenant `nodeSelector` and tolerations, and `warming.enabled: false` removes it. Install-wide headroom and wake-reserve stay Helm-owned (`sandbox-headroom.yaml`, `wake-reserve.yaml`) and are outside this change.

### Decision 10: Usage in Status

`KoraTenantStatus` gains `usage`, a map from limit name to `{used, limit, level, updatedAt}`, with `level` 0, 50, 80 or 100.

kora-agents is the single writer of `status.usage`. It counts agents, concurrent runs and concurrent sandboxes from its own tables and pods. kora-triggers and policy-service each serve a service-authenticated count endpoint (`GET /api/v1/internal/usage/triggers` and `GET /api/v1/internal/usage/roles`, restricted to the kora-agents system principal) that kora-agents reads through a typed client in `internal/platform/clients/`. kora-agents patches the status when a value or level changes and at least once a minute otherwise. Its ClusterRole gains `patch` on `koratenants/status` (it has `get` on `koratenants` today). Neither kora-triggers nor policy-service holds a Kubernetes client, and they gain no new RBAC. The operator's `GenerationChangedPredicate` means a status write does not requeue a reconcile.

A tenant admin reads usage through `GET /api/v1/tenant/usage` on kora-agents. It returns the `usage` map from the tenant's `KoraTenant` status and a `configured` object next to it. `configured` holds `requestsPerMinute` and `sandboxSize` as the tenant's registry entry sets them, and leaves out a value that is unset. Neither has a usage entry: the gateway keeps no request total to report, and the size cap has no count. The `status` shape does not change. The console view reads that endpoint, refreshes it every 30 seconds and shows the two configured values read-only. The endpoint requires the `platform:limits:read` scope that the usage phase adds to the policy vocabulary and the route table.

**Option A (chosen):** kora-agents is the single writer. It reads the trigger and role counts through service-authenticated endpoints, and only kora-agents needs `patch` on the status subresource.

**Option B (rejected):** Each service patches its own keys. kora-triggers and policy-service would need a Kubernetes client and a ClusterRole, and a cluster-wide `patch` on the status subresource lets each service write any key.

**Option C (rejected):** The operator polls a usage endpoint on each service. It needs service-to-service credentials for the operator and a poll loop for every tenant.

### Decision 11: Threshold Events

The catalog in `platform/events` gains `tenant.limit.threshold_crossed.v1` and `tenant.limit.exceeded.v1`. Both carry a `LimitPayload` with `limit`, `level`, `used` and `max`, modeled on `BudgetPayload` (`platform/events/payloads.go`). The `level` values are `50`, `80` and `100`. The `limit` enum holds `agents`, `triggers`, `roles`, `concurrent_runs` and `concurrent_sandboxes`. The sandbox size cap and the request rate are configured values with no running total. Their refusals return the 403 or 429 body of Decision 4 and publish no event.

The usage reporter of Decision 10 publishes the threshold event ([Amendment](#amendment-threshold-events-from-the-usage-reporter)). A level is a percent of the limit, taken as `level * max / 100` rounded up. Each pass compares the level it computes for a limit with the level stored in the `status.usage` entry, and records one event for the new level when it is higher. A jump from 0 to 80 records one event for 80. A pass that finds the level unchanged records nothing, and neither does the heartbeat write or a level that falls. A missing entry counts as level 0. The reporter publishes after the status patch succeeds. A failed patch is retried at the next pass and repeats no event. Publishing is best effort: a failure is logged and the event is not retried. The event reaches the log up to one pass interval after the use changes, and a use that rises and falls within one pass records none. The `level` in `status.usage` is always current. A tenant that falls below 80 and climbs again records 80 again. A limit set while use already sits at a level records that level once on the first pass. The create paths and run placement publish no threshold event.

A refusal aborts the create transaction. The `exceeded` event therefore publishes in a separate short transaction with `PublishOnce` and a key of tenant, limit and UTC minute. A tenant that retries a refused create records at most one event a minute.

`docs/reference/events.md` and the console event labels follow the catalog.

---

## Implementation

One PR per phase of this stack, each passing `make check`. The phase order is the order of the decisions above.

---

## Consequences

### Positive

*   A tenant with no limit set keeps today's behavior outside run claiming.
*   Declared and API creates share one check per resource.
*   The create paths take the lock, count and insert, and publish no threshold event.

### Negative

*   A change to a limit takes about one minute to reach a service.
*   A threshold event can arrive one pass interval after the use changed, and a use that crosses a level and falls back within one pass records none.
*   A pod that never becomes Ready still counts against the sandbox limit until it ends. The lock is released before `waitForPodReady`.
*   kora-agents needs `patch` on the tenant status subresource.

### Neutral

None at this time.

---

## Related Decisions

*   [Hierarchical Budget Enforcement](2026-06-10-hierarchical-budget-enforcement.md)
*   [First-Class Workload Placement](2026-09-16-first-class-workload-placement.md)
*   [Run Scheduling](2026-10-12-run-scheduling.md)
*   [Agent Cold Tier](2026-11-22-agent-cold-tier.md)
*   [Run Claiming and Rate Limit ADRs](2026-12-07-weighted-fair-run-claiming.md), [rate limit](2026-12-07-tenant-request-rate-limit.md)

---

## Amendment: Threshold Events from the Usage Reporter

Decision 11 first published the threshold event inside each create transaction, under the tenant lock. The usage reporter now publishes it, and the create paths and run placement publish none.

The reporter counts every limit on each pass and reads the stored level of each entry. It publishes `tenant.limit.threshold_crossed.v1` when the level it computes is higher than the stored level, with the payload `limit`, `level`, `used` and `max` and the subject `limits/<name>`. It records one event for the new level and none for the levels it skipped. It records nothing when the level is unchanged or falls. The heartbeat write repeats no event: only a change of level against the stored status publishes. One replica reports at a time under a session lock. That makes one publisher.

The change is a simplification. One code path covers every limit, and the concurrent sandbox limit has no database row to commit an event with. The create paths keep the lock and the count the refusal needs. They lose the `before` count, the growth tracking and the follow-up publish that only the event used. The `tenant.limit.exceeded.v1` refusal is unchanged: it publishes outside the refused transaction with `PublishOnce`, once a minute for each tenant and limit, and the check that refuses stays exact under the lock.

The event is now a notification. It arrives up to one reporter interval after the use changed. A use that rises past a level and falls back within one pass records no event. The reporter accepts both.
