# Weighted Fair Run Claiming

**Status:** Accepted (Amended 2026-12-12)  
**Date:** 2026-12-07  
**Deciders:** Justin Wilkin  
**Technical Story:** [Tenant Limits and Fair Scheduling](../prd/tenant-limits-and-fair-scheduling.md). Pending runs are claimed across tenants in proportion to each tenant's weight, and a tenant at its concurrent run limit is skipped.  

---

## Context

`ClaimPendingRuns` (`backend/internal/agents`) is one CTE that updates `runs.claimed_at` over a subselect ordered by `created_at` with `LIMIT` and `FOR UPDATE OF q SKIP LOCKED`. The subselect takes runs that are `pending`, unclaimed, due (`not_before <= now`) and not deleted, whose agent has fewer live runs than `agent_types.max_concurrent_runs`. The ordering has no tenant term. A tenant with an older backlog claims every slot until the backlog drains, and a newer tenant waits.

The scheduler ticks every second and each replica claims up to its free worker slots, at most 16 (the claim tick in `backend/internal/agents/run_scheduler.go` and `agents.scheduling.workerConcurrency` in `cmd/kora-agents/config/base.yaml`). A tick often claims one or two runs.

The per-agent count in the claim is advisory. It does not count the rest of its own batch or claimed runs that are still `pending`. The hard check runs again under the agent lock at placement (`run_scheduler.go`, where placement calls `WithAgentLock`). The lock is `pg_advisory_xact_lock(hashtext('agent/'||id))`.

`runs.tenant_id` identifies the tenant. No weight and no tenant concurrency limit exist. [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md) adds both to the `kora-tenants` registry that kora-agents already reads (`cmd/kora-agents/main.go`).

The design keeps a counter for each tenant, its virtual time. Virtual time rises by one stride, `1,000,000,000` divided by the tenant's weight, for each run the tenant claims, and the claim serves the lowest counter first.

A run over the tenant limit waits in the queue. `StartRun` does not refuse it.

---

## Considered Options

**Option A (rejected):** Stateless virtual time inside one claim, ordering by `(rn - 1) / weight` where `rn` ranks a tenant's runs by `created_at`. The shares are exact inside one call. A tick claims one or two runs, every tenant has `rn = 1`, and the tie falls to `created_at`. The tenant with the oldest head run wins every tick and starvation returns.

**Option B (chosen):** A virtual time counter stored for each tenant. The shares are exact across ticks and replicas.

**Option C (rejected):** A round-robin cursor that gives each tenant `weight` consecutive claims. A weight of 3 claims three in a row and then one. The cursor breaks when tenants appear or leave between ticks.

**Option D (rejected):** Option A ordered by recent claims taken from `runs.started_at`. It needs no table. The window has edge effects, and `started_at` lags the claim by one attempt.

---

## Decision

**Chosen Option:** Option B, persisted virtual time. A tenant with a higher weight has a smaller stride. Its virtual time rises more slowly and the claim serves it more often.

### Decision 1: Algorithm

Each claimed run advances the tenant's virtual time by `stride = 1,000,000,000 / weight`. The claim orders eligible runs by the tenant's effective virtual time plus `(rn - 1) * stride`, where the effective time is `GREATEST(vtime, V)` as Decision 2 defines it, then by the tenant that claimed least recently, then by `created_at`. The tie-break by last claim lets a tenant with no state row or a tenant at V, the global virtual clock of Decision 2, share ties with an active tenant. A weight change applies on the next claim.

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

CREATE INDEX idx_runs_tenant_claimed ON runs (tenant_id)
    WHERE state = 'pending' AND claimed_at IS NOT NULL;
```

The first migration comes from `make migrate-create service=kora-agents name=tenant_claim_state` and follows the expand-only rule of [Database Migrations](2026-09-10-database-migrations.md). The second index has its own migration. The two partial indexes serve the two legs of the in-flight count: runs that hold a pod, and claimed runs that are still `pending`. The existing run indexes lead with `agent_type_id` or `created_at`. Without the second index the count reads every pending run of the install ([Appendix: Claim Cost](#appendix-claim-cost)).

The table also holds one sentinel row with an empty `tenant_id`. It stores V, the global virtual clock, and the claim upsert creates it. A migration cannot insert the row under the migration rules.

On every claim a tenant's effective virtual time is `GREATEST(vtime, V)`, and a tenant with no row has the effective time V. After the claim, V becomes `GREATEST(V, lowest effective vtime among the tenants that claimed)` and never decreases. A tenant that returns from idle starts at V and cannot bank credit, however old its stored row is.

A row is one per tenant and no sweep prunes it. The CRD limits `weight` to 1000 and the stride is `1,000,000,000 / weight`. Integer truncation stays under 0.0001 percent.

Virtual time only rises. A tenant of weight 1 adds `1,000,000,000` for each claim, and a `BIGINT` column overflows after about 9.2 billion claims by one tenant. That takes 107 days at a sustained 1,000 claims per second and 29 years at 10. The claim rebases when V reaches 2^62. It subtracts V from every stored value in the same transaction, under the claim lock, and clamps at 0. A tenant's effective virtual time is its distance above V. The order of the tenants does not change.

### Decision 3: Claim Transaction

The claim runs in one transaction:

1. Set `lock_timeout` to two seconds and take `pg_advisory_xact_lock(hashtext('run-claim'))`. The claim is one statement at 1 Hz per replica, and its cost grows with the pending backlog ([Appendix: Claim Cost](#appendix-claim-cost)). The lock removes batch skew between replicas. A lock timeout skips the tick and the next tick retries. The scheduler logs a skipped tick at Warn and counts it in `kora_agents_claim_skipped_total`.
2. Select the eligible runs with the existing predicates. Drop a tenant whose `limit - in_flight` is zero or less, where `in_flight` is the live run count plus claimed runs that are still `pending`, each counted through its own partial index. Keep only the first `limit - in_flight` runs of a tenant. Order by virtual time, then least recent claim, then `created_at`, and limit to `$1`.
3. Lock the picked ids with `FOR UPDATE SKIP LOCKED`, set `claimed_at`, and advance each tenant's `vtime` with an upsert to `GREATEST(previous_vtime, V) + stride * claimed_count`, using V for a missing row. The rebase to V keeps a returning tenant from banking credit while a stale stored value catches up.

Weights and limits reach the query as `unnest` arrays built from the registry. A tenant missing from the arrays has weight 1 and no limit.

`ClaimPendingRuns` takes one config per tenant: its weight and its `ConcurrentRuns` limit.

### Decision 4: Release and the Hard Check

#### Release

A claim charges the tenant at claim time. `ReleaseRunClaim` (`backend/internal/agents`) keeps its claim-token check and `not_before` delay and takes the weight of the run's tenant as a parameter, passed by the scheduler from the registry. The release takes the run's tenant row lock in a statement of its own, and a later statement subtracts the stride of that weight from `vtime` and clamps the result at V. The statements are split so the refund reads the clock V after any rebase that was waiting on the row has committed. One statement that waited on the row would clamp at a V from before the rebase. A weight change between claim and release makes the refund differ from the charge by the weight change, and the clamp to V bounds the error.

A release after a placement wait, where no pod, agent total or tenant limit could take the run, keeps the charge instead (`ReleaseUnplacedRunClaim`, a new function in `backend/internal/agents/run_claim.go`). A tenant that cannot be placed ranks behind the tenants that can.

#### Unplaced Charge Cap

The kept charge is capped at `unplacedChargeCap` strides above V, set as `agents.scheduling.unplacedChargeCap`, and a recovered tenant waits for at most that many other claims. The cap has two criteria. First, an unplaceable tenant of equal weight does not reduce a healthy tenant below its fair share of claims. This protects a healthy tenant that has few runs due while an unplaceable tenant retries every poll interval. Second, a normal placement delay, such as a scale-up of up to the p90 pod ready time, does not cost the tenant its turn. One run that waits that long keeps its rank.

The value follows from both: the larger of twice the worker slots (`workerConcurrency` times the replicas of kora-agents) and the p90 pod ready time divided by the poll interval, rounded up. With 16 worker slots on one replica, a 33 second p90 and a 1 second poll interval, that is the larger of 32 and 33, and 33 is the default. The factor of two is the measured ratio: the lead of the unplaceable tenant over V reached 31 strides with 16 worker slots. The process does not see the replica count. Two replicas have 32 slots and a lead of about 64 strides, and the default 33 binds that lead. The two replica case was not measured. An install that runs more than one replica raises the value to twice the total worker slots. The worker slots term keeps the cap from binding when every contender has a deep backlog, and the pod ready term lets a run that waits through a scale-up recover. [Measured Cap](#appendix-measured-cap) records the runs behind the default.

#### Reclaim

`ReclaimStaleRunClaims` (`backend/internal/agents/postgres.go`) refunds nothing. A lost claim keeps its stride, and a run whose claim goes stale again is charged again. One stride of drift remains per reclaim, and the stale claim window does not limit how many reclaims a run has.

#### Stale-Run Reaper

The stale-run reaper keeps its behavior and takes the tenant limits as an argument, passed from the registry the way the claim receives them. It skips one case: an unclaimed pending run of a tenant that has a concurrent run limit and is at it, counted as the claim counts, from the same SQL text, with one more leg for the claimed runs that ended within the grace. A tenant stays in that case for one minute after one of its runs ends. The limit holds the run in the queue until a place frees, and the reaper sets no age bound on that wait: a run of a tenant with `concurrentRuns: 0`, or of one whose limit is filled by live runs that do not end, stays queued until the limit is raised or a user terminates the run. A pending run held back by an agent's own `max_concurrent_runs`, a run of a tenant below its limit, and every run of a tenant with no limit are reaped after the stale window as before. The registry keeps its last good contents when the file becomes unreadable. A registry that has never had a good read gives no limits, and until the first good read the reaper treats every tenant as unlimited.

#### Placement

Placement takes `pg_advisory_xact_lock(hashtext('limit/'||tenant||'/runs'))` after the agent lock it already holds (`WithAgentLock`, `backend/internal/agents/postgres.go`) and refuses to start a run that would pass the tenant limit. The run returns to the queue.

### Decision 5: Threshold Events

The usage reporter publishes the `concurrent_runs` threshold events. [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md) Decision 11 and its amendment describe them. Placement publishes none.

---

## Implementation

One PR that passes `make check` and records a local `make test-postgres` run in its description. CI skips the Postgres tests.

---

## Future Work

Bound the ranking by the number of tenants and the batch. Take the first `$1` due runs of each tenant with a `LATERAL` scan of a partial index on `(tenant_id, created_at, id)` for unclaimed pending runs. Apply the agent total test inside the lateral. A tenant whose oldest runs belong to a full agent then still reaches its other runs. The tenant list for the lateral needs a loose index scan or the registry. This rewrites the `ranked` and `due` steps. It stays out of this change: one claim stays under 50 ms up to 20,000 pending runs ([Appendix: Claim Cost](#appendix-claim-cost)). Add it when an install keeps a backlog past 100,000 pending runs.

---

## Consequences

### Positive

*   Tenant shares match the weights across ticks and replicas.
*   A lone tenant with pending runs claims in `created_at` order.

### Negative

*   One new table and a global claim lock.
*   A run can be claimed and then returned to the queue when placement finds the tenant at its limit.
*   The claim ranking sorts the due pending runs of every tenant on every tick, under the claim lock, with or without tenant settings. One claim took 31 to 46 ms with 20,050 pending runs, 215 ms with 200,050 and 358 ms with 400,050. A plain index on `(tenant_id, created_at, id)` does not bound it. Past a few hundred thousand pending runs several replicas keep the lock busy and claims skip ticks ([Appendix: Claim Cost](#appendix-claim-cost)).
*   Virtual time is a `BIGINT` that the claim rebases at 2^62. It cannot overflow.
*   The reaper sets no age bound on the pending runs a tenant holds at its concurrent run limit, so that backlog grows and the claim ranking sorts it every tick. Raising the limit or terminating runs bounds it.

### Neutral

*   `max_concurrent_runs` per agent keeps its meaning and applies together with the tenant limit.

---

## Appendix: Measured Cap

The cap was measured on the local k3d cluster with one kora-agents replica and 16 worker slots. One tenant had a node selector that matched no node and was never placed. It kept 200 runs pending. A healthy tenant of equal weight ran next to it. The caps tried were 4, 8, 16, 33, 64 and 180. At every cap the healthy tenant started all 120 of its runs in 45 seconds. That matches the run with no unplaceable tenant present. Its start latency p90 stayed within 1.0 second for sparse runs and 22 to 28 seconds for a burst of 100. The burst figure is set by pod memory and does not follow the cap. The first criterion therefore does not choose a value. The lead of the unplaceable tenant over V stayed at or under 31 strides at every cap of 16 or more, about twice the 16 worker slots. Caps of 4 and 8 bound the lead and a cap of 16 bound it slightly. A cap of 33 and above never bound in these runs. The second criterion was not timed directly. A controlled delay of 10, 25 and 40 seconds needs a model turn, and the model credentials had expired. The arithmetic gives the result: one run kept through a delay of T seconds is charged T strides at a one second poll interval. A cap of 33 keeps the full charge of a delay up to the p90 pod ready time, and a smaller cap forgives part of a longer delay. The measurements did not cover unequal weights, two replicas or the capacity-wait case. The two replica rule is the measured ratio of 2 to 1 applied to 32 slots.

---

## Appendix: Claim Cost

The claim statement was run with `EXPLAIN (ANALYZE, BUFFERS)` on seeded runs in scratch Postgres 18 databases that were dropped afterwards. The runs were pending, unclaimed and due, and no tenant had a weight. One claim for `$1 = 20` took this long:

*   With 20,050 pending runs: 31 to 46 ms on the audit database, 17 to 24 ms on a rerun with four tenants.
*   With 200,050 pending runs: 215 ms on the audit database, 140 to 157 ms on the rerun.
*   With 400,050 pending runs: 358 ms on the audit database, 274 to 286 ms on the rerun.

The audit database held tenants with no limit and one limited tenant. The rerun gave the same time with and without a limited tenant. The plan sorts the whole backlog by tenant and `created_at` before the window function applies `rn <= $1`, and the sort spills to disk from about 150,000 rows. The claim before this change read the head of `idx_runs_pending` and took about 1 ms at 400,000 runs.

`idx_runs_tenant_claimed` removes a smaller cost. Without it the claimed pending leg of the in-flight count scanned a limited tenant's runs through `runs_trigger_delivery_key` and removed 50,020 rows by filter to find 50, at 6,223 buffers. With it the leg is an index only scan of 3 buffers. The stale-run reaper counts the same set through the same index. The claim time changed by less than 10 ms. The ranking sort dominates it. A partial index on `(tenant_id, created_at, id)` for unclaimed pending runs did not help: the audit measured 23 ms at 20,050 runs and 188 ms at 200,050 with it. The joins to `agent_types` and the live count sit between the scan and the window.

At three replicas and a 1 Hz tick, a claim of 300 ms keeps the lock busy about 90 percent of the time. A claim that waits longer than the 2 second lock timeout skips its tick and is counted in `kora_agents_claim_skipped_total`.

---

## Amendment 1 (2026-12-12): Threshold events come from the usage reporter

Decision 5 first had placement publish the `concurrent_runs` threshold events when a run start found the tenant at or past a level. The usage reporter publishes them instead, from the same count it reports. Placement publishes none.

---

## Related Decisions

*   [Run Scheduling](2026-10-12-run-scheduling.md)
*   [Demand-Driven Agent Scaling](2026-11-09-demand-driven-agent-scaling.md)
*   [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md)
