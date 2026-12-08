package agents

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// TenantClaimConfig carries one tenant's share and ceiling into a claim
// (docs/adr/2026-12-07-weighted-fair-run-claiming.md). A tenant that has no entry has weight 1 and no ceiling.
type TenantClaimConfig struct {
	TenantID string
	// Weight is the tenant's share of claims relative to the other tenants with pending runs.
	Weight int32
	// ConcurrentRuns is the most runs the tenant may have in flight, or nil for no limit.
	ConcurrentRuns *int32
}

const (
	// claimLockWait bounds the wait for the claim lock. A claim that cannot get it skips the tick.
	claimLockWait = "2s"
	// strideUnit is the virtual time one claim costs a tenant of weight 1. A tenant of weight w pays strideUnit/w.
	// The registry limits the weight to 1000, so integer truncation stays under 0.0001 percent.
	strideUnit int64 = 1_000_000_000
)

// claimStride is the virtual time a claim costs a tenant of the given weight.
func claimStride(weight int32) int64 {
	return strideUnit / int64(max(weight, 1))
}

// TenantWeightSource reports the scheduling weight of a tenant, which ReleaseRunClaim needs to refund the
// stride its claim charged.
type TenantWeightSource interface {
	TenantWeight(tenantID string) int32
}

// SetUnplacedChargeCap sets the most strides above V that the kept charge of an unplaced claim can leave a
// tenant. A value below 1 keeps DefaultUnplacedChargeCap.
func (r *PostgresRepository) SetUnplacedChargeCap(strides int) {
	if strides >= 1 {
		r.unplacedChargeCap = int64(strides)
	}
}

// SetTenantWeights installs the source of the weights a released claim refunds. Without it a refund
// uses weight 1.
func (r *PostgresRepository) SetTenantWeights(src TenantWeightSource) { r.weights = src }

// claimQuery picks the runs to claim. $1 is the number of runs, $2 the claim time and $3, $4 and $5 are the
// tenant ids, weights and limits. A tenant with no entry takes weight 1 and no limit.
//
//   - clock reads V, the global virtual clock, from the sentinel row of tenant_claim_state whose tenant_id is
//     empty. V only moves forward. A tenant's effective vtime is GREATEST(stored, V), so a tenant that
//     returns from idle with an old row, or has no row, starts at V and cannot bank credit.
//   - live counts the runs that hold a pod once per agent, so the per-agent total is not a subquery per
//     queued run. The total is advisory here, as it always was: the hard check runs under the agent lock at
//     placement.
//   - flight counts a limited tenant's runs that hold a pod, and its claimed runs that are still pending,
//     in two counts that each follow an index. exhausted lists the tenants whose room is used up, so ranking
//     never reads the backlog of a tenant that cannot claim.
//   - due ranks each tenant's runs in created_at order and keeps the first $1 of each. One claim never
//     takes more than $1 runs from a tenant, so the rest of a deep backlog stays out of the ordering.
//   - tenants gives every tenant with a claimable run its room under the limit and its effective vtime.
//   - picked orders runs by vtime + (rn - 1) * stride, then the tenant that claimed least recently, then
//     created_at, and keeps the first $1. A tenant at V shares its vtime with the tenants ahead of it, and
//     without the recency tie-break the tenant with the older run would win every such tie.
//
// A window query cannot carry FOR UPDATE, so locked re-selects the picked ids. SKIP LOCKED leaves a run that
// a terminate holds for a later claim. The upsert charges each tenant for the runs that were really locked,
// and the clock row moves up to the lowest effective vtime among the tenants that claimed. The charge adds
// the stride to the row as it is when the upsert gets its lock, not to the value this statement read, so a
// ReleaseRunClaim that commits in between keeps its refund.
var claimQuery = `
	WITH cfg AS (
	    SELECT * FROM unnest($3::text[], $4::int[], $5::int[]) AS c(tenant_id, weight, lim)
	),
	clock AS (
	    SELECT COALESCE((SELECT vtime FROM tenant_claim_state WHERE tenant_id = ''), 0) AS v
	),
	live AS (
	    SELECT agent_type_id, COUNT(*) AS n FROM runs WHERE state IN (` + "%[1]s" + `) GROUP BY agent_type_id
	),
	flight AS (
	    SELECT tenant_id, SUM(n) AS n FROM (
	        SELECT r.tenant_id, COUNT(*) AS n FROM runs r
	        WHERE  r.tenant_id IN (SELECT tenant_id FROM cfg WHERE lim IS NOT NULL) AND r.state IN (` + "%[1]s" + `)
	        GROUP  BY r.tenant_id
	        UNION ALL
	        SELECT r.tenant_id, COUNT(*) FROM runs r
	        WHERE  r.tenant_id IN (SELECT tenant_id FROM cfg WHERE lim IS NOT NULL)
	        AND    r.state = 'pending' AND r.claimed_at IS NOT NULL
	        GROUP  BY r.tenant_id
	    ) x GROUP BY tenant_id
	),
	exhausted AS (
	    SELECT c.tenant_id FROM cfg c LEFT JOIN flight f ON f.tenant_id = c.tenant_id
	    WHERE  c.lim IS NOT NULL AND c.lim - COALESCE(f.n, 0) <= 0
	),
	ranked AS (
	    SELECT q.id, q.tenant_id, q.created_at,
	           row_number() OVER (PARTITION BY q.tenant_id ORDER BY q.created_at, q.id) AS rn
	    FROM   runs q JOIN agent_types qa ON qa.id = q.agent_type_id
	    LEFT   JOIN live l ON l.agent_type_id = q.agent_type_id
	    WHERE  q.state = 'pending' AND q.claimed_at IS NULL AND q.not_before <= $2 AND q.deleted_at IS NULL
	    AND    COALESCE(l.n, 0) < qa.max_concurrent_runs
	    AND    q.tenant_id NOT IN (SELECT tenant_id FROM exhausted)
	),
	due AS (
	    SELECT * FROM ranked WHERE rn <= $1
	),
	tenants AS (
	    SELECT e.tenant_id, c.lim - COALESCE(f.n, 0) AS room, s.updated_at AS last_claim,
	           (` + "%[2]d" + ` / GREATEST(COALESCE(c.weight, 1), 1))::bigint AS stride,
	           GREATEST(COALESCE(s.vtime, k.v), k.v) AS vtime
	    FROM   (SELECT DISTINCT tenant_id FROM due) e
	    CROSS  JOIN clock k
	    LEFT   JOIN cfg c ON c.tenant_id = e.tenant_id
	    LEFT   JOIN flight f ON f.tenant_id = e.tenant_id
	    LEFT   JOIN tenant_claim_state s ON s.tenant_id = e.tenant_id
	    WHERE  c.lim IS NULL OR c.lim - COALESCE(f.n, 0) > 0
	),
	picked AS (
	    SELECT e.id
	    FROM   due e JOIN tenants t ON t.tenant_id = e.tenant_id
	    WHERE  t.room IS NULL OR e.rn <= t.room
	    ORDER  BY t.vtime + (e.rn - 1) * t.stride, t.last_claim NULLS FIRST, e.created_at, e.id
	    LIMIT  $1
	),
	locked AS (
	    SELECT q.id FROM runs q
	    WHERE  q.id IN (SELECT id FROM picked) AND q.state = 'pending' AND q.claimed_at IS NULL
	    FOR UPDATE SKIP LOCKED
	),
	claimed AS (
	    UPDATE runs SET claimed_at = $2, updated_at = $2
	    WHERE  id IN (SELECT id FROM locked)
	    RETURNING id, tenant_id, initial_message
	),
	per_tenant AS (
	    SELECT tenant_id, COUNT(*) AS n FROM claimed GROUP BY tenant_id
	),
	charged AS (
	    INSERT INTO tenant_claim_state (tenant_id, vtime, updated_at)
	    SELECT t.tenant_id, t.vtime + t.stride * p.n, $2
	    FROM   tenants t JOIN per_tenant p ON p.tenant_id = t.tenant_id
	    ON CONFLICT (tenant_id) DO UPDATE SET
	        vtime = GREATEST(tenant_claim_state.vtime, (SELECT v FROM clock))
	                + (SELECT t.stride * p.n FROM tenants t JOIN per_tenant p ON p.tenant_id = t.tenant_id
	                   WHERE t.tenant_id = EXCLUDED.tenant_id),
	        updated_at = EXCLUDED.updated_at
	    RETURNING tenant_id
	),
	advanced AS (
	    INSERT INTO tenant_claim_state (tenant_id, vtime, updated_at)
	    SELECT '', MIN(t.vtime), $2
	    FROM   tenants t JOIN per_tenant p ON p.tenant_id = t.tenant_id
	    HAVING COUNT(*) > 0
	    ON CONFLICT (tenant_id) DO UPDATE SET vtime = GREATEST(tenant_claim_state.vtime, EXCLUDED.vtime),
	                                          updated_at = EXCLUDED.updated_at
	    RETURNING tenant_id
	)
	SELECT ` + runColumns + `, c.initial_message
	FROM   runs r JOIN agent_types at ON at.id = r.agent_type_id JOIN claimed c ON c.id = r.id
	ORDER  BY r.created_at`

// ClaimPendingRuns claims up to limit due pending runs and charges each tenant the stride of its claims.
// Tenants take turns in proportion to their weight, runs inside a tenant go in created_at order, and a
// tenant at its concurrent run limit is skipped (docs/adr/2026-12-07-weighted-fair-run-claiming.md).
// A run of an agent at its total of live runs is left for a later claim. The claim time now is the token that
// AssignPod and ReleaseRunClaim check. A claim that cannot get the claim lock in time returns no runs and
// no error, and the next tick tries again.
func (r *PostgresRepository) ClaimPendingRuns(ctx context.Context, limit int, now time.Time, tenants []TenantClaimConfig) ([]Run, error) {
	ids := make([]string, len(tenants))
	weights := make([]int32, len(tenants))
	ceilings := make([]*int32, len(tenants))
	for i, t := range tenants {
		ids[i], weights[i], ceilings[i] = t.TenantID, t.Weight, t.ConcurrentRuns
	}
	var out []Run
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+claimLockWait+`'`); err != nil {
			return fmt.Errorf("set claim lock timeout: %w", err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('run-claim'))`); err != nil {
			return fmt.Errorf("take claim lock: %w", err)
		}
		rows, err := tx.Query(ctx, claimSQL, limit, claimToken(now), ids, weights, ceilings)
		if err != nil {
			return fmt.Errorf("claim pending runs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var msg string
			run, err := scanRun(rows, &msg)
			if err != nil {
				return err
			}
			run.InitialMessage = msg
			out = append(out, *run)
		}
		return rows.Err()
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == lockNotAvailable {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// claimSQL is claimQuery with the live states and the stride unit filled in.
var claimSQL = fmt.Sprintf(claimQuery, liveRunSQLList(), strideUnit)

// DefaultUnplacedChargeCap is the default of agents.scheduling.unplacedChargeCap, the most strides above the
// virtual clock V that the kept charges of unplaced claims can put a tenant.
//
// Virtual time is the counter each tenant carries that rises when it claims a run, and the claim serves the
// lowest value first. A stride is how far it rises for one claimed run, 1/weight of strideUnit, so the cap is
// counted in claims of the tenant's own weight.
//
// The cap protects a healthy tenant from an unplaceable one. An unplaceable tenant keeps the charge of every
// claim it retries, and next to a healthy tenant that has few runs due, nothing pulls V up to it. Its charge
// would grow with every poll and its runs would rank behind the healthy tenant for as long as the debt lasts,
// including after the cause is fixed. The cap bounds that debt, and a tenant of equal weight that cannot be
// placed does not take claims from a healthy one beyond an equal share.
//
// The value is the larger of two terms. One is the worker slots of all kora-agents replicas, the most claims
// one tick can charge a tenant, so the cap never binds while every tenant has a deep backlog. The other is
// the p90 time to a Ready pod divided by the poll interval, the number of retries one run makes during a
// normal scale-up, so a run that waits that long keeps its place. With 16 worker slots on one replica, a
// 33 second p90 and a 1 second poll interval, the terms are 16 and 33. The process does not see the replica
// count, so an install with more than two replicas sets the value itself.
// (docs/adr/2026-12-07-weighted-fair-run-claiming.md, Decision 4.)
const DefaultUnplacedChargeCap = 33

// ReleaseRunClaim returns a run claimed at claimedAt to the queue until notBefore, and gives the tenant back
// the stride the claim charged, never below the global clock V. Returns ErrConflict when the run is gone, has
// moved on, or another worker holds it.
func (r *PostgresRepository) ReleaseRunClaim(ctx context.Context, id string, claimedAt, notBefore time.Time) error {
	return r.releaseRunClaim(ctx, id, claimedAt, notBefore, false)
}

// ReleaseUnplacedRunClaim is ReleaseRunClaim for a run that no pod, agent total or tenant limit could take.
// The claim keeps its charge. A refund would leave a tenant that cannot be placed at the clock V with its
// whole backlog due on every poll, and it would take the claims the tenants that can be placed are owed. The
// charge is capped at the unplaced charge cap strides above V, so the wait ends once the other tenants have
// claimed that many runs.
func (r *PostgresRepository) ReleaseUnplacedRunClaim(ctx context.Context, id string, claimedAt, notBefore time.Time) error {
	return r.releaseRunClaim(ctx, id, claimedAt, notBefore, true)
}

func (r *PostgresRepository) releaseRunClaim(ctx context.Context, id string, claimedAt, notBefore time.Time, keepCharge bool) error {
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		var tenantID string
		err := tx.QueryRow(ctx, `
			UPDATE runs SET state = 'pending', pod_name = NULL, started_at = NULL,
			       claimed_at = NULL, not_before = $3, updated_at = $4
			WHERE  id = $1 AND claimed_at = $2 AND state IN ('pending', 'starting')
			RETURNING tenant_id`,
			id, claimToken(claimedAt), notBefore, time.Now().UTC(),
		).Scan(&tenantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return fmt.Errorf("release run claim: %w", err)
		}
		weight := declarative.DefaultTenantWeight
		if r.weights != nil {
			weight = r.weights.TenantWeight(tenantID)
		}
		stride := claimStride(weight)
		// One UPDATE locks the tenant's row. The claim charge is relative to the row it finds under that lock,
		// so a concurrent charge and this refund compose in either order. The clamp is the clock row: V only
		// moves forward, so a refund never takes a tenant below the point a returning tenant would start from.
		if keepCharge {
			if _, err := tx.Exec(ctx, `
				UPDATE tenant_claim_state SET vtime = LEAST(vtime, COALESCE((SELECT vtime FROM tenant_claim_state WHERE tenant_id = ''), 0) + $2::bigint * $3)
				WHERE  tenant_id = $1`, tenantID, stride, cmp.Or(r.unplacedChargeCap, DefaultUnplacedChargeCap)); err != nil {
				return fmt.Errorf("cap unplaced claim charge: %w", err)
			}
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE tenant_claim_state SET vtime = GREATEST(vtime - $2, COALESCE((SELECT vtime FROM tenant_claim_state WHERE tenant_id = ''), 0))
			WHERE  tenant_id = $1`, tenantID, stride); err != nil {
			return fmt.Errorf("refund claim stride: %w", err)
		}
		return nil
	})
}

// AdmitTenantRun takes the tenant's concurrent run lock until the transaction in ctx ends, then counts the
// tenant's runs that hold a pod and refuses at max. Placement takes it after the agent lock, so the order is
// always agent then tenant.
func (r *PostgresRepository) AdmitTenantRun(ctx context.Context, tenantID string, max *int64) (int64, error) {
	return limits.Admit(ctx, r.pool, tenantID, limits.ConcurrentRuns, max, func(ctx context.Context) (int64, error) {
		return r.CountTenantLiveRuns(ctx, tenantID)
	})
}

// CountTenantLiveRuns counts the tenant's runs that hold a pod. An idle run counts: it still holds its pod.
func (r *PostgresRepository) CountTenantLiveRuns(ctx context.Context, tenantID string) (int64, error) {
	var n int64
	err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM runs WHERE tenant_id = $1 AND state IN (`+liveRunSQLList()+`)`, tenantID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count tenant live runs: %w", err)
	}
	return n, nil
}

// RecordRunsCrossed records the threshold events that one more run passes, in the transaction of ctx.
func (r *PostgresRepository) RecordRunsCrossed(ctx context.Context, tenantID string, before, ceiling int64) error {
	return limits.PublishCrossed(ctx, r.pool, tenantID, limits.ConcurrentRuns, before, &ceiling)
}
