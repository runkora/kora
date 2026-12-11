# Tenant Limits, Placement and Usage

**Status:** Accepted  
**Date:** 2026-12-07  
**Deciders:** Justin Wilkin  
**Technical Story:** [Tenant Limits and Fair Scheduling](../prd/tenant-limits-and-fair-scheduling.md).  

---

## Context

One install serves several tenants, and every tenant draws on the same capacity. `KoraTenantSpec` (`backend/internal/operator/models.go`) carries `displayName`, `active`, `namespace`, `oidc`, `apiAuthoring`, `budget` and `events`. It carries no count limit, no placement and no weight. The only concurrency ceiling is `agent_types.max_concurrent_runs`, enforced per agent at claim time (`ClaimPendingRuns` in `backend/internal/agents`).

The operator already hands tenant settings to services through the `kora-tenants` ConfigMap. `TenantRegistry.Sync` (`backend/internal/operator/registry.go`) writes `apiAuthoring`, `budget` and `events` into it, and `declarative.Registry` (`backend/internal/platform/declarative/tenants.go`) reads it with hot reload and keeps the last good contents on a parse error. kora-agents (`cmd/kora-agents/main.go`), kora-triggers, policy-service, kora-events and identity construct that registry today. The inference gateway does not.

The operator does not render pool Deployments, StatefulSets, sandbox pods or capacity warming. kora-agents renders them (`backend/internal/agents/pool.go`). The operator renders per-tenant warmer DaemonSets for `SandboxImage` resources with install-wide placement (the warmer DaemonSet in `backend/internal/operator/sandboximage_controller.go`).

The PRD records the answers to its earlier open questions as Decisions 6 (sandbox size dimensions), 7 (`ResourceQuota`) and 8 (manifest patches or operator rendering) below. Weighted claiming is in [Weighted Fair Run Claiming](2026-12-07-weighted-fair-run-claiming.md). The request rate limit is in [Tenant Request Rate Limit](2026-12-07-tenant-request-rate-limit.md).

### Goals

*   An install operator sets every value through the `KoraTenant`.
*   A refused action returns `LIMIT_EXCEEDED` and states the limit.
*   A tenant that sets nothing behaves as it does today, except that run claiming shares capacity by weight whenever several tenants have pending runs.
*   `KoraTenantStatus` reports usage against the agent, trigger, role, concurrent run and concurrent sandbox limits. Events fire at 50, 80 and 100 percent of those limits. The request rate and the sandbox size cap show as configured values with no usage and no events.

### Non-Goals

*   A write API or console form for any of these values.
*   Soft limits, overage, and limits per agent or per principal.
*   A namespace `ResourceQuota`.

---

## Decision

**Chosen Option:** Extend the `kora-tenants` registry with `limits`, `placement` and `scheduling`. Each service enforces its own limits in the transaction that creates the resource. Each service writes its slice of `KoraTenantStatus.usage`.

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

The types live in `backend/internal/platform/declarative/tenants.go` beside `Budget` and `Events`, with kubebuilder minimum markers (`Minimum=0` for counts, `Minimum=1` for `requestsPerMinute`, and `Minimum=1` with `Maximum=1000` for `weight`). A limit of 0 refuses every create.

### Decision 2: Channel to Services

The operator copies the three blocks into the `kora-tenants` registry entry. `declarative.Registry` gains `TenantLimits`, `TenantPlacement` and `TenantWeight` accessors. Each consumer declares a narrow unexported interface for the accessor it calls.

**Option A (chosen):** The registry ConfigMap. The mechanism exists, needs no database, no new RBAC and no network call, and every enforcing service already holds a registry. The staleness bound is ConfigMap propagation, about one minute.

**Option B (rejected):** Copy the values into a service table on a ticker, the way policy-service copies the tenant budget (`backend/internal/policyservice/api/declared.go`). OPA reads the budget from the database. A count compared in process gains nothing from a copy and costs a table, a migration and a sync loop.

**Option C (rejected):** A tenant HTTP client against the identity service. No endpoint exists, and every create would add a hop and a cache.

An unreadable or missing registry applies no limit. `APIAuthoringEnabled` fails closed. A limit that failed closed would block every create on a registry fault.

### Decision 3: Enforcement Point and Atomicity

Each create path takes `pg_advisory_xact_lock(hashtext('limit/'||tenant||'/'||kind))`, counts the live rows, compares, inserts and publishes the threshold event in one `storage.WithTransaction`. In a create path the tenant lock is the first lock taken. At run placement the order is the agent lock and then the tenant lock. The service resolves the limit from the registry before the transaction and passes it to the repository method. The repository method returns a typed `*limits.ExceededError`.

*   **Agents:** `AgentTypeService.CreateAgentType` (`backend/internal/agents/agent_type_service.go`) is the one path for API and declared creates, and the count is `tenant_id = $1 AND deleted_at IS NULL`. Drafts are payload rows and do not count.
*   **Triggers:** `postgresRepository.CreateTrigger` (`backend/internal/triggers/postgres.go`) holds the check. `provisionTrigger` creates policy grants before the insert and already rolls them back when the insert fails. The count is every trigger row of the tenant. Trigger sources do not count.
*   **Roles:** `roles.Upsert` and `roles.UpsertDeclared` (`backend/internal/policyservice/roles/repository.go:117, 163`) both check, and only when the row does not exist. Reserved roles are derived and do not count.
*   **Concurrent runs:** the claiming ADR. A run holding a pod in `starting`, `active`, `idle` or `completing` counts.
*   **Concurrent sandboxes:** Decision 5.

A declared resource over a limit maps to `OutcomeInvalid` in the applier with the refusal message, and the declared apply failure event records it.

### Decision 4: Refusal Contract

`platform/api` gains `ErrCodeLimitExceeded = "LIMIT_EXCEEDED"` and a `platform/limits` package with the typed error and one writer.

```go
// ExceededError reports that an action would pass a tenant limit.
type ExceededError struct {
	Limit     string // "agents", "triggers", "roles", "concurrent_runs", "concurrent_sandboxes", "sandbox_size", "requests_per_minute"
	Max       int64
	Current   int64
	Dimension string // the part of a limit that has several, such as "cpu"; empty for a count
	// MaxText and CurrentText carry Max and Current as the quantity strings the tenant wrote, for a size limit.
	MaxText, CurrentText string
}

func (e *ExceededError) Error() string
func Write(ctx context.Context, w http.ResponseWriter, logger logging.Logger, err *ExceededError)
```

The response is 403 with `{"code":"LIMIT_EXCEEDED","message":"the tenant limit of 20 agents is reached","details":{"limit":"agents","max":20,"current":20}}`. A size refusal adds `dimension`, `max_text` and `current_text` to the details. A count or size refusal is not transient. The request rate limit is transient and returns 429 under the same code (see [Tenant Request Rate Limit](2026-12-07-tenant-request-rate-limit.md)). Agent runtimes retry 429 and do not retry 403, the reason the budget refusal uses 403 (the `BUDGET_EXCEEDED` response in `backend/internal/inferencegw/controller.go`). The code is upper case to match `BUDGET_EXCEEDED`. The other `api.ErrCode*` constants are lower snake case, and the constant carries a comment that says why. The session-manager notifier (`backend/internal/agents/sessionmanager/notifier.go`) falls through to an unexpected-status error for a 403 today. The sandbox phase adds a `LIMIT_EXCEEDED` case that the notifier treats as terminal.

### Decision 5: Concurrent Sandboxes

A sandbox is a pod with no database row (`backend/internal/agents/k8s.go`). `RunService.ProvisionSandbox` (`backend/internal/agents/run_service.go`) takes the tenant sandbox lock and lists pods by the sandbox label in the tenant namespace. It refuses when the count is at the limit and otherwise creates the pod. The lock is a transaction-scoped advisory lock. It covers the list and the create call and is released before `waitForPodReady`. Pods in `Succeeded` or `Failed` phase and pods with a deletion timestamp do not count, and a `replace` excludes the pod it replaces. Headroom and wake-reserve pods carry no sandbox label. A run that reuses a pod already counted is exempt, and a retry hits the same pod name. Recreating a pod that does not count, such as a `Failed` pod that `replaceIfDeadSandboxPod` (`backend/internal/agents/k8s.go`) replaces, takes a free slot like any other create. The lock serializes all kora-agents replicas and the count does not overshoot.

**Option A (chosen):** Count pods through the Kubernetes API. The pod is the thing that holds capacity.

**Option B (rejected):** Count non-terminal runs with an environment set. The count can disagree with the pods after a crash between the pod create and the run update.

### Decision 6: Sandbox Size Cap

The cap covers `cpu`, `memory` and `disk`, the three fields `EnvironmentSize.within` validates (`backend/internal/agents/environments.go`). Ephemeral storage is derived from disk plus a fixed allowance (the ephemeral storage limit in `k8s.go`) and has no field of its own. `EnvironmentService.validate` (`environments.go`) passes the smaller of the tenant cap and `EnvironmentSizes.Max`. `ProvisionSandbox` checks again. An environment saved before the cap was lowered still refuses.

### Decision 7: No Namespace ResourceQuota

**Option A (chosen):** No `ResourceQuota` in the first cut.

**Option B (rejected):** Render a `ResourceQuota` in the tenant namespace. Kubernetes rejects the pod after kora-agents has admitted the run. The tenant sees a late opaque failure and no `LIMIT_EXCEEDED`. The quota counts injected sidecars, pool pods, warmers and headroom pods, and in-place resize changes requests over time. The operator ClusterRole has no rule for it. A quota can return later as a backstop under a separate ADR.

### Decision 8: Placement Mechanism

kora-agents applies the tenant placement and the operator renders no pool Deployments. `buildTenantPool` runs when an agent is provisioned and at startup (`ApplyAll`). kora-agents re-runs the render for the agents of a tenant when the registry entry for that tenant changes, and `SizePool` reads the pool size on every pass. A placement change alters the pool template hash and rolls the tenant's pool pods.

**Option A (chosen):** The registry carries `placement` and kora-agents applies it in `buildTenantPool`, `SizePool` and the sandbox pod build, between the `agents.workloads.*` values and the manifest patches. `cfg.PoolSize` (read in `pool.go` and `pods.go`) becomes a per-tenant lookup that falls back to the install value. The `nodeSelector` and tolerations keep the reserved-label validation of `workloads.go`. The workspace invariant of [First-Class Workload Placement](2026-09-16-first-class-workload-placement.md) holds: a tenant placement that splits session-manager and sandbox nodes requires a ReadWriteMany workspace.

**Option B (rejected):** The manifest patch mechanism. Patches load once at kora-agents start and a change restarts the service. They target StatefulSet, Service, ServiceAccount, PVC and Pod and cannot target a Deployment (the kinds listed in `manifestpatch/patch.go`). They cannot set pool replicas. [Sandbox Environments](2026-10-03-sandbox-environments.md) and the placement ADR list per-tenant patches as non-goals.

**Option C (rejected):** The operator renders per-tenant pool Deployments. It duplicates the rendering in `pool.go` and splits one workload between two owners.

### Decision 9: Warming

`placement.warming` configures the per-tenant warmer DaemonSets of `SandboxImage` resources. Each DaemonSet takes the tenant `nodeSelector` and tolerations, and `warming.enabled: false` removes it. Install-wide headroom and wake-reserve stay Helm-owned (`sandbox-headroom.yaml`, `wake-reserve.yaml`) and are outside this change.

### Decision 10: Usage in Status

`KoraTenantStatus` gains `usage`, a map from limit name to `{used, limit, level, updatedAt}`.

```go
type LimitUsage struct {
	Used      int64       `json:"used"`
	Limit     int64       `json:"limit"`
	Level     int32       `json:"level"` // 0, 50, 80 or 100
	UpdatedAt metav1.Time `json:"updatedAt"`
}
```

kora-agents is the single writer of `status.usage`. It counts agents, concurrent runs and concurrent sandboxes from its own tables and pods. kora-triggers and policy-service each serve a service-authenticated count endpoint (`GET /api/v1/internal/usage/triggers` and `GET /api/v1/internal/usage/roles`, restricted to the kora-agents system principal) that kora-agents reads through a typed client in `internal/platform/clients/`. kora-agents patches the status when a value or level changes and at most once a minute otherwise. Its ClusterRole gains `patch` on `koratenants/status` (it has `get` on `koratenants` today). Neither kora-triggers nor policy-service holds a Kubernetes client, and they gain no new RBAC. The operator's `GenerationChangedPredicate` means a status write does not requeue a reconcile.

A tenant admin reads usage through `GET /api/v1/tenant/usage` on kora-agents. It returns the `usage` map from the tenant's `KoraTenant` status. The console view reads that endpoint and refreshes it every 30 seconds. The endpoint requires the `platform:limits:read` scope that the usage phase adds to the policy vocabulary and the route table.

**Option A (chosen):** kora-agents is the single writer. It reads the trigger and role counts through service-authenticated endpoints, and only kora-agents needs `patch` on the status subresource.

**Option B (rejected):** Each service patches its own keys. kora-triggers and policy-service would need a Kubernetes client and a ClusterRole, and a cluster-wide `patch` on the status subresource lets each service write any key.

**Option C (rejected):** The operator polls a usage endpoint on each service. It needs service-to-service credentials for the operator and a poll loop for every tenant.

### Decision 11: Threshold Events

The catalog in `platform/events` gains `tenant.limit.threshold_crossed.v1` and `tenant.limit.exceeded.v1`. Both carry a `LimitPayload` with `limit`, `level`, `used` and `max`, modeled on `BudgetPayload` (`platform/events/payloads.go`). The `level` values are `50`, `80` and `100`. The `limit` enum holds `agents`, `triggers`, `roles`, `concurrent_runs` and `concurrent_sandboxes`. The sandbox size cap and the request rate are configured values with no running total. Their refusals return the 403 or 429 body of Decision 4 and publish no event.

The threshold event publishes inside the create transaction under the tenant lock. The crossing test is `before < level <= after`, and the lock makes creates exact against each other. Deletes of agents, triggers and roles do not take the tenant lock. Crossings are computed on creates only, and a delete publishes none. A delete that commits between the count and the insert of a create can hide a crossing. Run slots and sandbox pods are released outside a database transaction, and a release can race a claim or a pod create and hide one in the same way. The `level` in `status.usage` is derived from the current count on every write and corrects the miss. The event needs no `PublishOnce` key. A tenant that falls below 80 and climbs again fires again. A tenant that already sits at or above a level when its limit is set gets no event for that level until its use falls below the level and rises again. The level in `status.usage` still reports it.

A refusal aborts the create transaction. The `exceeded` event therefore publishes in a separate short transaction with `PublishOnce` and a key of tenant, limit and UTC minute. A tenant that retries a refused create records at most one event a minute.

`docs/reference/events.md` and the console event labels follow the catalog.

---

## Implementation

1. **Types and registry:** `Limits`, `Placement`, `Scheduling` and `LimitUsage`, regenerated CRD (`make generate`), registry entry and accessors, `platform/limits`, `ErrCodeLimitExceeded`, event catalog entries.
2. **Placement:** per-tenant placement and pool size in kora-agents, the warmer DaemonSet placement in the operator.
3. **Count limits:** agents, triggers and roles with the tenant lock and threshold events.
4. **Sandbox limits:** sandbox count and size cap in kora-agents, and the `LIMIT_EXCEEDED` case in the session-manager notifier. The concurrent run limit ships with [Weighted Fair Run Claiming](2026-12-07-weighted-fair-run-claiming.md).
5. **Weighted fair claiming:** see the claiming ADR.
6. **Rate limit:** see the rate limit ADR.
7. **Usage:** the count endpoints of kora-triggers and policy-service, the `status.usage` writer in kora-agents, `GET /api/v1/tenant/usage`, its scope, route and policy vocabulary entry, and RBAC.
8. **Console and docs:** the read-only usage view, `docs/guides/tenants.md`, `docs/reference/events.md`.

Each phase is one PR in the stack and passes `make check` alone.

---

## Future Work

Period quotas are a ceiling on total runs or total compute time per period, for example per month. Soft limits and overage are the later companion. Neither is part of this change. The `limits` block and `status.usage` are additive: a new limit is a new optional field in `limits` and a new key in `usage`, and an existing reader ignores both.

---

## Consequences

### Positive

*   A tenant with no limit set keeps today's behavior outside run claiming.
*   Declared and API creates share one check per resource.
*   The count and the threshold event commit together or not at all.

### Negative

*   A change to a limit takes about one minute to reach a service.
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
