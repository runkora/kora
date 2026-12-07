package agents

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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

// SetTenantWeights installs the source of the weights a released claim refunds. Without it a refund
// uses weight 1.
func (r *PostgresRepository) SetTenantWeights(src TenantWeightSource) { r.weights = src }

// claimQuery picks the runs to claim. $1 is the number of runs, $2 the claim time and $3, $4 and $5 are the
// tenant ids, weights and limits. A tenant with no entry takes weight 1 and no limit.
//
//   - elig ranks each tenant's due runs in created_at order. The per-agent total is advisory here, as it
//     always was: the hard check runs under the agent lock at placement.
//   - flight counts a limited tenant's runs that hold a pod plus the claimed runs still pending.
//   - tenants gives every tenant with a claimable run its room under the limit. The minimum stored vtime
//     of those tenants is the floor, so a tenant that returns from idle, or has no row, starts at the floor
//     and cannot bank credit.
//   - picked orders runs by vtime + (rn - 1) * stride, then the tenant that claimed least recently, then
//     created_at, and keeps the first $1. A tenant at the floor shares its vtime with the tenants ahead of
//     it, and without the recency tie-break the tenant with the older run would win every such tie.
//
// A window query cannot carry FOR UPDATE, so locked re-selects the picked ids. SKIP LOCKED leaves a run that
// a terminate holds for a later claim. The upsert charges each tenant for the runs that were really locked.
var claimQuery = `
	WITH cfg AS (
	    SELECT * FROM unnest($3::text[], $4::int[], $5::int[]) AS c(tenant_id, weight, lim)
	),
	elig AS (
	    SELECT q.id, q.tenant_id, q.created_at,
	           row_number() OVER (PARTITION BY q.tenant_id ORDER BY q.created_at, q.id) AS rn
	    FROM   runs q JOIN agent_types qa ON qa.id = q.agent_type_id
	    WHERE  q.state = 'pending' AND q.claimed_at IS NULL AND q.not_before <= $2 AND q.deleted_at IS NULL
	    AND    (SELECT COUNT(*) FROM runs o WHERE o.agent_type_id = q.agent_type_id AND o.state IN (` + "%[1]s" + `)) < qa.max_concurrent_runs
	),
	flight AS (
	    SELECT r.tenant_id, COUNT(*) AS n
	    FROM   runs r
	    WHERE  r.tenant_id IN (SELECT tenant_id FROM cfg WHERE lim IS NOT NULL)
	    AND    (r.state IN (` + "%[1]s" + `) OR (r.state = 'pending' AND r.claimed_at IS NOT NULL))
	    GROUP  BY r.tenant_id
	),
	base AS (
	    SELECT e.tenant_id, COALESCE(c.weight, 1) AS weight, s.vtime AS stored, s.updated_at AS last_claim,
	           c.lim - COALESCE(f.n, 0) AS room
	    FROM   (SELECT DISTINCT tenant_id FROM elig) e
	    LEFT   JOIN cfg c ON c.tenant_id = e.tenant_id
	    LEFT   JOIN flight f ON f.tenant_id = e.tenant_id
	    LEFT   JOIN tenant_claim_state s ON s.tenant_id = e.tenant_id
	    WHERE  c.lim IS NULL OR c.lim - COALESCE(f.n, 0) > 0
	),
	floor AS (
	    SELECT COALESCE(MIN(stored), 0) AS v FROM base
	),
	tenants AS (
	    SELECT b.tenant_id, b.room, b.last_claim, (` + "%[2]d" + ` / GREATEST(b.weight, 1))::bigint AS stride,
	           GREATEST(COALESCE(b.stored, f.v), f.v) AS vtime
	    FROM   base b CROSS JOIN floor f
	),
	picked AS (
	    SELECT e.id
	    FROM   elig e JOIN tenants t ON t.tenant_id = e.tenant_id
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
	charged AS (
	    INSERT INTO tenant_claim_state (tenant_id, vtime, updated_at)
	    SELECT t.tenant_id, t.vtime + t.stride * n.n, $2
	    FROM   tenants t JOIN (SELECT tenant_id, COUNT(*) AS n FROM claimed GROUP BY tenant_id) n ON n.tenant_id = t.tenant_id
	    ON CONFLICT (tenant_id) DO UPDATE SET vtime = EXCLUDED.vtime, updated_at = EXCLUDED.updated_at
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
	limits := make([]*int32, len(tenants))
	for i, t := range tenants {
		ids[i], weights[i], limits[i] = t.TenantID, t.Weight, t.ConcurrentRuns
	}
	var out []Run
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+claimLockWait+`'`); err != nil {
			return fmt.Errorf("set claim lock timeout: %w", err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('run-claim'))`); err != nil {
			return fmt.Errorf("take claim lock: %w", err)
		}
		rows, err := tx.Query(ctx, claimSQL, limit, claimToken(now), ids, weights, limits)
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

// ReleaseRunClaim returns a run claimed at claimedAt to the queue until notBefore, and gives the tenant back
// the stride the claim charged, never below the lowest vtime. Returns ErrConflict when the run is gone, has
// moved on, or another worker holds it.
func (r *PostgresRepository) ReleaseRunClaim(ctx context.Context, id string, claimedAt, notBefore time.Time) error {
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
		weight := DefaultClaimWeight
		if r.weights != nil {
			weight = r.weights.TenantWeight(tenantID)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE tenant_claim_state SET vtime = GREATEST(vtime - $2, (SELECT MIN(vtime) FROM tenant_claim_state))
			WHERE  tenant_id = $1`, tenantID, claimStride(weight)); err != nil {
			return fmt.Errorf("refund claim stride: %w", err)
		}
		return nil
	})
}

// DefaultClaimWeight is the weight of a tenant the registry does not know.
const DefaultClaimWeight int32 = 1

// LockTenantRuns takes the tenant's concurrent run lock until the transaction in ctx ends. Placement
// takes it after the agent lock, so the order is always agent then tenant.
func (r *PostgresRepository) LockTenantRuns(ctx context.Context, tenantID string) error {
	return limits.Lock(ctx, r.pool, tenantID, limits.ConcurrentRuns)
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
func (r *PostgresRepository) RecordRunsCrossed(ctx context.Context, tenantID string, before, max int64) error {
	return limits.PublishCrossed(ctx, r.pool, tenantID, limits.ConcurrentRuns, before, &max)
}
