# Weighted Fair Run Claiming

**Status:** Accepted  
**Date:** 2026-12-07  
**Deciders:** Justin Wilkin  
**Technical Story:** [Tenant Limits and Fair Scheduling](../prd/tenant-limits-and-fair-scheduling.md). Pending runs are claimed across tenants in proportion to each tenant's weight, and a tenant at its concurrent run limit is skipped.  

---

## Context

`ClaimPendingRuns` (`backend/internal/agents/postgres.go:724-755`) is one CTE that updates `runs.claimed_at` over a subselect ordered by `created_at` with `LIMIT` and `FOR UPDATE OF q SKIP LOCKED`. The subselect takes runs that are `pending`, unclaimed, due (`not_before <= now`) and not deleted, whose agent has fewer live runs than `agent_types.max_concurrent_runs`. The ordering has no tenant term. A tenant with an older backlog claims every slot until the backlog drains, and a newer tenant waits.

The scheduler ticks every second and each replica claims up to its free worker slots, at most 16 (`backend/internal/agents/run_scheduler.go:97-120`, `cmd/kora-agents/config/base.yaml:88`). A tick often claims one or two runs.

The per-agent count in the claim is advisory. It does not count the rest of its own batch or claimed runs that are still `pending`. The hard check runs again under the agent lock at placement (`run_scheduler.go:413`, `run_scheduler.go:634`). The lock is `pg_advisory_xact_lock(hashtext('agent/'||id))` (`postgres.go:1097-1111`).

`runs.tenant_id` identifies the tenant. No weight and no tenant concurrency limit exist. [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md) adds both to the `kora-tenants` registry that kora-agents already reads (`cmd/kora-agents/main.go:250-251`).

### Goals

*   Tenants with pending runs receive claims in proportion to their integer weight. The default weight is 1.
*   A tenant at its concurrent run limit is skipped.
*   Runs inside a tenant claim in `created_at` order.
*   A tenant that sets nothing claims as it does today when it is the only tenant with pending runs.

### Non-Goals

*   Priority classes beyond the weight.
*   A refusal at `StartRun`. A run over the limit waits in the queue.

---

## Considered Options

**Option A (rejected):** Stateless virtual time inside one claim, ordering by `(rn - 1) / weight` where `rn` ranks a tenant's runs by `created_at`. The shares are exact inside one call. A tick claims one or two runs, every tenant has `rn = 1`, and the tie falls to `created_at`. The tenant with the oldest head run wins every tick and starvation returns.

**Option B (chosen):** A virtual time counter stored for each tenant. The shares are exact across ticks and replicas.

**Option C (rejected):** A round-robin cursor that gives each tenant `weight` consecutive claims. A weight of 3 claims three in a row and then one. The cursor breaks when tenants appear or leave between ticks.

**Option D (rejected):** Option A ordered by recent claims taken from `runs.started_at`. It needs no table. The window has edge effects, and `started_at` lags the claim by one attempt.

---

## Decision

**Chosen Option:** Option B, persisted virtual time. Virtual time is a counter kept for each tenant that rises when the tenant claims a run, and the claim serves the lowest value first. A stride is the amount it rises for one claimed run. A tenant with a higher weight has a smaller stride and rises more slowly.

### Decision 1: Algorithm

Each claimed run advances the tenant's virtual time by `stride = 1,000,000,000 / weight`. The claim orders eligible runs by `vtime + (rn - 1) * stride`, then by the tenant that claimed least recently, then by `created_at`. The tie-break by last claim lets a tenant with no state row or a tenant at V share ties with an active tenant. A weight change applies on the next claim.

### Decision 2: State

kora-agents owns one new table.

```sql
CREATE TABLE tenant_claim_state (
    tenant_id  TEXT PRIMARY KEY,
    vtime      BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_runs_tenant_live ON runs (tenant_id)
    WHERE state IN ('starting', 'active', 'idle', 'completing');
```

The migration comes from `make migrate-create service=kora-agents name=tenant_claim_state` and follows the expand-only rule of [Database Migrations](2026-09-10-database-migrations.md). The partial index serves the per-tenant live count. The existing run indexes lead with `agent_type_id`.

The table also holds one sentinel row with an empty `tenant_id`. It stores V, the global virtual clock, and the claim upsert creates it. A migration cannot insert the row under the migration rules.

On every claim a tenant's effective virtual time is `GREATEST(vtime, V)`, and a tenant with no row has the effective time V. After the claim, V becomes `GREATEST(V, lowest effective vtime among the tenants that claimed)` and never decreases. A tenant that returns from idle starts at V and cannot bank credit, however old its stored row is.

A row is one per tenant and no sweep prunes it. The CRD limits `weight` to 1000 and the stride is `1,000,000,000 / weight`. Integer truncation stays under 0.0001 percent.

### Decision 3: Claim Transaction

The claim runs in one transaction:

1. Set `lock_timeout` to two seconds and take `pg_advisory_xact_lock(hashtext('run-claim'))`. The claim is one short statement at 1 Hz per replica. The lock removes batch skew between replicas. A lock timeout skips the tick and the next tick retries. The scheduler logs a skipped tick at Warn and counts it in `kora_agents_claim_skipped_total`.
2. Select the eligible runs with the existing predicates. Drop a tenant whose `limit - in_flight` is zero or less, where `in_flight` is the live run count plus claimed runs that are still `pending`. Keep only the first `limit - in_flight` runs of a tenant. Order by virtual time, then least recent claim, then `created_at`, and limit to `$1`.
3. Lock the picked ids with `FOR UPDATE SKIP LOCKED`, set `claimed_at`, and advance each tenant's `vtime` with an upsert to `GREATEST(previous_vtime, V) + stride * claimed_count`, using V for a missing row. The rebase to V keeps a returning tenant from banking credit while a stale stored value catches up.

Weights and limits reach the query as `unnest` arrays built from the registry. A tenant missing from the arrays has weight 1 and no limit.

```go
// runQueue is the part of the repository the scheduler claims through.
type runQueue interface {
	ClaimPendingRuns(ctx context.Context, limit int, now time.Time, tenants []TenantClaimConfig) ([]Run, error)
}

// TenantClaimConfig carries one tenant's share and ceiling into a claim.
type TenantClaimConfig struct {
	TenantID       string
	Weight         int32
	ConcurrentRuns *int32
}
```

### Decision 4: Release and the Hard Check

#### Release

A claim charges the tenant at claim time. `ReleaseRunClaim` (`backend/internal/agents`) keeps its signature and its claim-token check and `not_before` delay. The same statement subtracts the tenant's current stride from `vtime` and clamps the result at V. A weight change between claim and release makes the refund differ from the charge by the weight change, and the clamp to V bounds the error.

A release after a placement wait, where no pod, agent total or tenant limit could take the run, keeps the charge instead (`ReleaseUnplacedRunClaim`, a new function in `backend/internal/agents`). A tenant that cannot be placed ranks behind the tenants that can.

#### Unplaced Charge Cap

The kept charge is capped at `unplacedChargeCap` strides above V, set as `agents.scheduling.unplacedChargeCap`, and a recovered tenant waits for at most that many other claims. The cap has two criteria. First, an unplaceable tenant of equal weight does not reduce a healthy tenant below its fair share of claims. This protects a healthy tenant that has few runs due while an unplaceable tenant retries every poll interval. Second, a normal placement delay, such as a scale-up of up to the p90 pod ready time, does not cost the tenant its turn. One run that waits that long keeps its rank.

The value follows from both: the larger of the worker slots (`workerConcurrency` times the replicas of kora-agents) and the p90 pod ready time divided by the poll interval, rounded up. With 16 worker slots on one replica, a 33 second p90 and a 1 second poll interval, that is 33, and 33 is the default. The process does not see the replica count. An install that runs more than two replicas raises the value to the worker slots in total. The worker slots term keeps the cap from binding when every contender has a deep backlog, and the pod ready term lets a run that waits through a scale-up recover. [Measured Cap](#appendix-measured-cap) records the runs behind the default.

#### Reclaim

`ReclaimStaleRunClaims` (`backend/internal/agents/postgres.go`) refunds nothing. A lost claim keeps its stride, and a run whose claim goes stale again is charged again. One stride of drift remains per reclaim, and the stale claim window does not limit how many reclaims a run has.

#### Stale-Run Reaper

The stale-run reaper keeps its behavior and takes the tenant limits as an argument, passed from the registry the way the claim receives them. It skips one case: an unclaimed pending run of a tenant that has a concurrent run limit and is at it, counted as the claim counts. A tenant stays in that case for one minute after one of its runs ends. The limit holds the run in the queue until a place frees. A pending run held back by an agent's own `max_concurrent_runs`, a run of a tenant below its limit, and every run of a tenant with no limit are reaped after the stale window as before.

#### Placement

Placement takes `pg_advisory_xact_lock(hashtext('limit/'||tenant||'/runs'))` after the agent lock it already holds (`WithAgentLock`, `backend/internal/agents/postgres.go`) and refuses to start a run that would pass the tenant limit. The run returns to the queue.

### Decision 5: Threshold Events

Placement publishes the `concurrent_runs` threshold events of [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md) Decision 11 when a run starts, inside the placement transaction.

---

## Implementation

1. Add the migration, `tenant_claim_state` access, and the registry accessors for weight and limit.
2. Replace the claim query and the `runQueue` signature. Update `mocks_test.go`.
3. Add the tenant lock and limit check at placement and the threshold event.
4. Add `TestPostgres_*` cases in `run_claim_postgres_test.go`: equal weights alternate, weight 3 against 1 claims in a 3 to 1 ratio over many one-run claims, a tenant at its limit is skipped, a returning tenant does not bank credit, including one with a stale low row, FIFO holds inside a tenant, a released claim returns its stride, and concurrent claimers hand out no run twice.

The phase is one PR that passes `make check` alone and records a local `make test-postgres` run in its description. CI skips the Postgres tests.

---

## Consequences

### Positive

*   Tenant shares match the weights across ticks and replicas.
*   A lone tenant with pending runs claims in `created_at` order.

### Negative

*   One new table and a global claim lock.
*   A run can be claimed and then returned to the queue when placement finds the tenant at its limit.
*   The claim ranking sorts the due pending runs on every tick. An index on `(tenant_id, created_at, id)` for pending unclaimed runs becomes worth adding at about 100,000 pending runs. `EXPLAIN` measured about 20 ms at 20,000.

### Neutral

*   `max_concurrent_runs` per agent keeps its meaning and applies together with the tenant limit.

---

## Appendix: Measured Cap

The cap was measured on the local k3d cluster with one kora-agents replica and 16 worker slots. One tenant had a node selector that matched no node and was never placed. It kept 200 runs pending. A healthy tenant of equal weight ran next to it. The caps tried were 4, 8, 16, 33, 64 and 180. At every cap the healthy tenant started all 120 of its runs in 45 seconds. That matches the run with no unplaceable tenant present. Its start latency p90 stayed within 1.0 second for sparse runs and 22 to 28 seconds for a burst of 100. The burst figure is set by pod memory and does not follow the cap. The first criterion therefore does not choose a value. The lead of the unplaceable tenant over V stayed at or under 31 strides at every cap of 16 or more, about twice the 16 worker slots. Caps of 4 and 8 bound the lead and a cap of 16 bound it slightly. A cap of 33 and above never bound in these runs. The second criterion was not timed directly. A controlled delay of 10, 25 and 40 seconds needs a model turn, and the model credentials had expired. The arithmetic gives the result: one run kept through a delay of T seconds is charged T strides at a one second poll interval. A cap of 33 keeps the full charge of a delay up to the p90 pod ready time, and a smaller cap forgives part of a longer delay. The measurements did not cover unequal weights, two replicas or the capacity-wait case.

---

## Related Decisions

*   [Run Scheduling](2026-10-12-run-scheduling.md)
*   [Demand-Driven Agent Scaling](2026-11-09-demand-driven-agent-scaling.md)
*   [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md)
