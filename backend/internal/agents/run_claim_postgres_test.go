package agents

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// The weighted fair claim against real SQL; gated on KORA_TEST_DB_URL (see testRunRepo).
// Other tests leave pending runs and claim state in the shared database. claimFixture sets them aside so
// the claims below see only the tenants of the test.

// claimTenant is a tenant of a claim test with its own agent type.
type claimTenant struct {
	id, agentTypeID string
}

// claimFixture creates n tenants derived from the test's tenant, each with an agent type, and parks every
// other tenant's queued runs and claim state until the test ends. Runs of the tenants it creates are cleaned
// with the tenant.
func claimFixture(t *testing.T, n int) (*PostgresRepository, []claimTenant) {
	t.Helper()
	r, base := testRunRepo(t)
	ctx := context.Background()
	// The runs and rows set aside are put back when the test ends, so other tests that share the database
	// see them as they were.
	rows, err := r.pool.Query(ctx, `UPDATE runs SET not_before = now() + interval '1 day'
		WHERE state = 'pending' AND claimed_at IS NULL AND tenant_id NOT LIKE $1 RETURNING id`, base+"%")
	if err != nil {
		t.Fatalf("park foreign runs: %v", err)
	}
	parked, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	type stateRow struct {
		TenantID  string
		VTime     int64
		UpdatedAt time.Time
	}
	rows, err = r.pool.Query(ctx, `DELETE FROM tenant_claim_state WHERE tenant_id NOT LIKE $1 RETURNING tenant_id, vtime, updated_at`, base+"%")
	if err != nil {
		t.Fatalf("clear foreign claim state: %v", err)
	}
	saved, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stateRow])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = r.pool.Exec(ctx, `UPDATE runs SET not_before = not_before - interval '1 day' WHERE id = ANY($1)`, parked)
		for _, sr := range saved {
			_, _ = r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime, updated_at) VALUES ($1, $2, $3)
				ON CONFLICT (tenant_id) DO NOTHING`, sr.TenantID, sr.VTime, sr.UpdatedAt)
		}
	})
	tenants := make([]claimTenant, n)
	for i := range tenants {
		id := base
		if i > 0 {
			id = base + "-" + string(rune('a'+i))
			tid := id
			t.Cleanup(func() {
				_, _ = r.pool.Exec(ctx, `DELETE FROM event_outbox WHERE tenant_id=$1`, tid)
				_, _ = r.pool.Exec(ctx, `DELETE FROM events WHERE tenant_id=$1`, tid)
				_, _ = r.pool.Exec(ctx, `DELETE FROM runs WHERE tenant_id=$1`, tid)
				_, _ = r.pool.Exec(ctx, `DELETE FROM tenant_claim_state WHERE tenant_id=$1`, tid)
				_, _ = r.pool.Exec(ctx, `DELETE FROM agent_types WHERE tenant_id=$1`, tid)
			})
		}
		tenants[i] = claimTenant{id: id, agentTypeID: seedRunAgentType(t, r, id, IdentityModeAutonomous).ID}
	}
	return r, tenants
}

// seedQueue queues count runs for the tenant, created step apart from first.
func seedQueue(t *testing.T, r *PostgresRepository, ct claimTenant, count int, first time.Time, step time.Duration) []string {
	t.Helper()
	past := time.Now().UTC().Add(-time.Hour)
	ids := make([]string, count)
	for i := range ids {
		ids[i] = queueRun(t, r, ct.id, ct.agentTypeID, first.Add(time.Duration(i)*step), &past)
	}
	return ids
}

// claimOne claims one run and returns its tenant, or "" when nothing was claimable.
func claimOne(t *testing.T, r *PostgresRepository, cfgs []TenantClaimConfig) string {
	t.Helper()
	runs, err := r.ClaimPendingRuns(context.Background(), 1, time.Now(), cfgs)
	if err != nil {
		t.Fatalf("ClaimPendingRuns: %v", err)
	}
	if len(runs) == 0 {
		return ""
	}
	return runs[0].TenantID
}

// claimShares claims n runs one at a time and counts them by tenant.
func claimShares(t *testing.T, r *PostgresRepository, cfgs []TenantClaimConfig, n int) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for range n {
		counts[claimOne(t, r, cfgs)]++
	}
	return counts
}

// claimSequence claims n runs one at a time and returns the tenant of each.
func claimSequence(t *testing.T, r *PostgresRepository, n int) []string {
	t.Helper()
	got := make([]string, n)
	for i := range got {
		got[i] = claimOne(t, r, nil)
	}
	return got
}

// assertAlternates fails when two neighbouring claims went to the same tenant.
func assertAlternates(t *testing.T, got []string) {
	t.Helper()
	for i := 1; i < len(got); i++ {
		if got[i] == got[i-1] {
			t.Fatalf("claims %v: tenants must alternate, not run in bursts", got)
		}
	}
}

func claimVTime(t *testing.T, r *PostgresRepository, tenant string) int64 {
	t.Helper()
	var v int64
	if err := r.pool.QueryRow(context.Background(), `SELECT vtime FROM tenant_claim_state WHERE tenant_id = $1`, tenant).Scan(&v); err != nil {
		t.Fatalf("read vtime of %s: %v", tenant, err)
	}
	return v
}

// interleave seeds the tenants' runs so created_at alternates between them, the first tenant first.
func interleave(t *testing.T, r *PostgresRepository, tenants []claimTenant, each int) {
	t.Helper()
	first := time.Now().UTC().Add(-time.Hour)
	for i := range each {
		for j, ct := range tenants {
			at := first.Add(time.Duration(i*len(tenants)+j) * time.Millisecond)
			seedQueue(t, r, ct, 1, at, 0)
		}
	}
}

func TestPostgres_ClaimEqualWeightsAlternate(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	interleave(t, r, tenants, 6)
	assertAlternates(t, claimSequence(t, r, 8))
}

// A tenant with an older backlog does not hold a newer tenant back.
func TestPostgres_ClaimOlderBacklogDoesNotStarveNewTenant(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	seedQueue(t, r, tenants[0], 30, time.Now().UTC().Add(-3*time.Hour), time.Second)
	seedQueue(t, r, tenants[1], 5, time.Now().UTC().Add(-time.Hour), time.Second)
	if b := claimShares(t, r, nil, 10)[tenants[1].id]; b < 4 || b > 6 {
		t.Fatalf("the newer tenant claimed %d of 10, want about half", b)
	}
}

func TestPostgres_ClaimWeightedShares(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	interleave(t, r, tenants, 45)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 3}, {TenantID: tenants[1].id, Weight: 1}}
	counts := claimShares(t, r, cfgs, 40)
	if a, b := counts[tenants[0].id], counts[tenants[1].id]; a < 29 || a > 31 || b < 9 || b > 11 {
		t.Fatalf("weight 3 against 1 claimed %d and %d of 40, want 30 and 10", a, b)
	}
}

func TestPostgres_ClaimSkipsTenantAtConcurrentRunLimit(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	ctx := context.Background()
	interleave(t, r, tenants, 6)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 1, ConcurrentRuns: new(int32(2))}}
	counts := claimShares(t, r, cfgs, 6)
	if counts[tenants[0].id] != 2 || counts[tenants[1].id] != 4 {
		t.Fatalf("claims = %v, want the limited tenant at 2 and the other at 4", counts)
	}

	// Claimed runs that start count as live, and an idle run holds its slot.
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET state = 'idle' WHERE tenant_id = $1 AND claimed_at IS NOT NULL`, tenants[0].id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := claimOne(t, r, cfgs); got != tenants[1].id {
			t.Fatalf("claimed a run of %q while the limited tenant is at its limit and the other has runs", got)
		}
	}
	if got := claimOne(t, r, cfgs); got != "" {
		t.Fatalf("claimed a run of %q with the other tenant drained and the limited one at its limit", got)
	}

	// An ended run frees a slot.
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET state = 'completed' WHERE id = (
		SELECT id FROM runs WHERE tenant_id = $1 AND state = 'idle' LIMIT 1)`, tenants[0].id); err != nil {
		t.Fatal(err)
	}
	if got := claimOne(t, r, cfgs); got != tenants[0].id {
		t.Fatalf("claimed %q after a slot freed, want the limited tenant", got)
	}
}

// A batch cannot pass the limit either: only limit minus in flight runs of a tenant are taken.
func TestPostgres_ClaimBatchStaysWithinLimit(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	seedQueue(t, r, tenants[0], 8, time.Now().UTC().Add(-time.Hour), time.Second)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 1, ConcurrentRuns: new(int32(3))}}
	runs, err := r.ClaimPendingRuns(context.Background(), 100, time.Now(), cfgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 {
		t.Fatalf("claimed %d runs in one batch, want the limit of 3", len(runs))
	}
}

// A tenant that was idle starts at the current minimum, so it takes its share and no catch-up burst.
func TestPostgres_ClaimReturningTenantBanksNoCredit(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	seedQueue(t, r, tenants[0], 30, time.Now().UTC().Add(-3*time.Hour), time.Second)
	for range 10 {
		if got := claimOne(t, r, nil); got != tenants[0].id {
			t.Fatalf("claimed %q while only the first tenant has runs", got)
		}
	}
	seedQueue(t, r, tenants[1], 10, time.Now().UTC().Add(-time.Hour), time.Second)
	if b := claimShares(t, r, nil, 6)[tenants[1].id]; b < 2 || b > 4 {
		t.Fatalf("the returning tenant claimed %d of 6, want about half and not a burst", b)
	}
}

func TestPostgres_ClaimFIFOInsideTenant(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	base := time.Now().UTC().Add(-time.Hour)
	var want []string
	for _, off := range []int{3, 1, 4, 0, 2} {
		id := seedQueue(t, r, tenants[0], 1, base.Add(time.Duration(off)*time.Minute), 0)[0]
		want = append(want, id)
	}
	// want is in insertion order; the claim follows created_at.
	order := []int{3, 1, 4, 0, 2}
	sorted := make([]string, len(want))
	for i, off := range order {
		sorted[off] = want[i]
	}
	var got []string
	for range 5 {
		runs, err := r.ClaimPendingRuns(context.Background(), 1, time.Now(), nil)
		if err != nil || len(runs) != 1 {
			t.Fatalf("claim: runs=%d err=%v", len(runs), err)
		}
		got = append(got, runs[0].ID)
	}
	if !slices.Equal(got, sorted) {
		t.Fatalf("claimed %v, want created_at order %v", got, sorted)
	}
}

func TestPostgres_ReleaseRunClaimRefundsStride(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	ctx := context.Background()
	seedQueue(t, r, tenants[0], 2, time.Now().UTC().Add(-time.Hour), time.Second)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 4}}

	// The second tenant's low row sits below the clock the claim sets, so it is not the clamp.
	if _, err := r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime) VALUES ($1, 0), ($2, 5000000000)`,
		tenants[1].id, tenants[0].id); err != nil {
		t.Fatal(err)
	}
	claimedAt := time.Now()
	runs, err := r.ClaimPendingRuns(ctx, 1, claimedAt, cfgs)
	if err != nil || len(runs) != 1 {
		t.Fatalf("claim: runs=%d err=%v", len(runs), err)
	}
	const stride = 250_000_000
	if got := claimVTime(t, r, tenants[0].id); got != 5_000_000_000+stride {
		t.Fatalf("vtime after the claim = %d, want %d", got, 5_000_000_000+stride)
	}
	if err := r.ReleaseRunClaim(ctx, runs[0].ID, claimedAt, time.Now().UTC().Add(-time.Second), 4); err != nil {
		t.Fatalf("ReleaseRunClaim: %v", err)
	}
	if got := claimVTime(t, r, tenants[0].id); got != 5_000_000_000 {
		t.Fatalf("vtime after the release = %d, want the stride refunded to 5000000000", got)
	}

	// A refund never goes below the global clock V.
	if _, err := r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime) VALUES ('', 100)
		ON CONFLICT (tenant_id) DO UPDATE SET vtime = 100`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE tenant_claim_state SET vtime = 100 WHERE tenant_id = $1`, tenants[0].id); err != nil {
		t.Fatal(err)
	}
	claimedAt = time.Now()
	if runs, err = r.ClaimPendingRuns(ctx, 1, claimedAt, cfgs); err != nil || len(runs) != 1 {
		t.Fatalf("second claim: runs=%d err=%v", len(runs), err)
	}
	if got := claimVTime(t, r, tenants[0].id); got != 100+stride {
		t.Fatalf("vtime after the second claim = %d, want %d", got, 100+stride)
	}
	if err := r.ReleaseRunClaim(ctx, runs[0].ID, claimedAt, time.Now().UTC().Add(-time.Second), 4); err != nil {
		t.Fatal(err)
	}
	if got := claimVTime(t, r, tenants[0].id); got != 100 {
		t.Fatalf("vtime after the refund = %d, want 100", got)
	}
}

// A tenant that returns with a stale low row must not bank credit: the clock V lifts its effective vtime,
// so the two tenants alternate instead of the returning tenant taking a long run of claims.
func TestPostgres_ClaimStaleRowReturningTenantAlternates(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	ctx := context.Background()
	seedQueue(t, r, tenants[0], 30, time.Now().UTC().Add(-3*time.Hour), time.Second)
	if _, err := r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime) VALUES ($1, 5000000000), ($2, 1000)`,
		tenants[0].id, tenants[1].id); err != nil {
		t.Fatal(err)
	}
	// While only the first tenant has runs the clock follows it up to its vtime.
	for range 4 {
		if got := claimOne(t, r, nil); got != tenants[0].id {
			t.Fatalf("claimed %q while only the first tenant has runs", got)
		}
	}
	seedQueue(t, r, tenants[1], 30, time.Now().UTC().Add(-time.Hour), time.Second)
	got := claimSequence(t, r, 8)
	assertAlternates(t, got)
	if b := len(slices.DeleteFunc(slices.Clone(got), func(g string) bool { return g != tenants[1].id })); b < 3 || b > 5 {
		t.Fatalf("the returning tenant claimed %d of 8 (%v), want about half", b, got)
	}
}

// Replicas claiming at once hand out no run twice and leave none behind, with weights and limits in play.
func TestPostgres_ClaimConcurrentWithTenantConfigs(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	interleave(t, r, tenants, 40)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 2}, {TenantID: tenants[1].id, Weight: 1}}
	var mu sync.Mutex
	var got []string
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for {
				runs, err := r.ClaimPendingRuns(context.Background(), 3, time.Now(), cfgs)
				if err != nil {
					t.Errorf("ClaimPendingRuns: %v", err)
					return
				}
				if len(runs) == 0 {
					return
				}
				mu.Lock()
				got = append(got, runIDs(runs)...)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(got) != 80 || len(slices.Compact(slices.Sorted(slices.Values(got)))) != 80 {
		t.Fatalf("claimed %d runs (%d unique), want each of 80 once", len(got), len(slices.Compact(slices.Sorted(slices.Values(got)))))
	}
}

// A tenant that sets nothing, beside tenants that do, claims in created_at order.
func TestPostgres_ClaimTenantWithNoSettingsClaimsAsBefore(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	ids := seedQueue(t, r, tenants[0], 4, time.Now().UTC().Add(-time.Hour), time.Second)
	cfgs := []TenantClaimConfig{{TenantID: "someone-else", Weight: 5, ConcurrentRuns: new(int32(1))}}
	runs, err := r.ClaimPendingRuns(context.Background(), 10, time.Now(), cfgs)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(runIDs(runs), ids) {
		t.Fatalf("claimed %v, want %v", runIDs(runs), ids)
	}
}

// The placement helpers count runs that hold a pod and exclude pending ones.
func TestPostgres_CountTenantLiveRuns(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	ctx := context.Background()
	ids := seedQueue(t, r, tenants[0], 5, time.Now().UTC().Add(-time.Hour), time.Second)
	for i, state := range []string{"starting", "active", "idle", "completing", "completed"} {
		if _, err := r.pool.Exec(ctx, `UPDATE runs SET state = $2 WHERE id = $1`, ids[i], state); err != nil {
			t.Fatal(err)
		}
	}
	seedQueue(t, r, tenants[0], 2, time.Now().UTC(), time.Second)
	got, err := r.CountTenantLiveRuns(ctx, tenants[0].id)
	if err != nil || got != 4 {
		t.Fatalf("live runs = %d, err = %v, want 4", got, err)
	}
}

// Admission counts the runs that hold a pod and refuses once the count has reached the limit.
func TestPostgres_AdmitTenantRun(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	ctx := context.Background()
	ids := seedQueue(t, r, tenants[0], 3, time.Now().UTC().Add(-time.Hour), time.Second)
	for _, id := range ids[:2] {
		if _, err := r.pool.Exec(ctx, `UPDATE runs SET state = 'active' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		before, err := r.AdmitTenantRun(ctx, tenants[0].id, new(int64(3)))
		if err != nil || before != 2 {
			t.Errorf("admit under the limit = %d, %v, want 2 and no error", before, err)
		}
		_, err = r.AdmitTenantRun(ctx, tenants[0].id, new(int64(2)))
		if !errors.Is(err, limits.ErrLimitExceeded) {
			t.Errorf("admit at the limit: err = %v, want a limit refusal", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A refund that commits between the claim's read and its upsert is kept: the charge adds the stride to the row it
// finds under the row lock, so the two compose in either order.
func TestPostgres_ClaimChargeKeepsAConcurrentRefund(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	ctx := context.Background()
	seedQueue(t, r, tenants[0], 1, time.Now().UTC().Add(-time.Hour), time.Second)
	const stride = strideUnit
	if _, err := r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime) VALUES ($1, $2)`, tenants[0].id, 5*stride); err != nil {
		t.Fatal(err)
	}

	// The refund holds the tenant's row, as a ReleaseRunClaim does before it commits.
	refund, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = refund.Rollback(ctx) }()
	if _, err := refund.Exec(ctx, `UPDATE tenant_claim_state SET vtime = vtime - $2 WHERE tenant_id = $1`, tenants[0].id, stride); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := r.ClaimPendingRuns(ctx, 1, time.Now(), nil)
		done <- err
	}()
	// The claim has read the old row and now waits on the refund's lock.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%tenant_claim_state%')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the claim never waited on the tenant's row")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := refund.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("ClaimPendingRuns: %v", err)
	}
	if got := claimVTime(t, r, tenants[0].id); got != 5*stride {
		t.Fatalf("vtime = %d, want %d: the refund and the charge each apply once", got, 5*stride)
	}
}

// A refund that waits on the row a rebase of the clock has locked takes the rebased clock into its clamp. With
// the clock read from before the wait, the tenant would be set to the old V while the clock restarts near 0.
func TestPostgres_ReleaseRunClaimAfterAConcurrentRebase(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	ctx := context.Background()
	seedQueue(t, r, tenants[0], 1, time.Now().UTC().Add(-time.Hour), time.Second)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 1}}
	if _, err := r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime) VALUES ('', $1), ($2, $1)`,
		int64(vtimeRebaseAt), tenants[0].id); err != nil {
		t.Fatal(err)
	}
	claimedAt := time.Now()
	runs, err := r.ClaimPendingRuns(ctx, 1, claimedAt, cfgs)
	if err != nil || len(runs) != 1 {
		t.Fatalf("claim: runs=%d err=%v", len(runs), err)
	}
	// The claim's own rebase has run; seed the state again so the clock stands at the bound for the refund.
	if _, err := r.pool.Exec(ctx, `UPDATE tenant_claim_state SET vtime = $1 WHERE tenant_id = ''`, int64(vtimeRebaseAt)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE tenant_claim_state SET vtime = $2 WHERE tenant_id = $1`, tenants[0].id, int64(vtimeRebaseAt)+3*strideUnit); err != nil {
		t.Fatal(err)
	}

	rebase, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rebase.Rollback(ctx) }()
	if _, err := rebase.Exec(ctx, rebaseClockSQL, int64(vtimeRebaseAt)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- r.ReleaseRunClaim(ctx, runs[0].ID, claimedAt, time.Now().UTC().Add(-time.Second), 1)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%tenant_claim_state%' AND query NOT LIKE '%pg_stat_activity%')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the refund never waited on the tenant's row")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := rebase.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("ReleaseRunClaim: %v", err)
	}
	if got := claimVTime(t, r, tenants[0].id); got >= vtimeRebaseAt {
		t.Fatalf("vtime = %d after the refund, want a value on the rebased clock, below %d", got, int64(vtimeRebaseAt))
	}
}

// A tenant whose runs can never be placed releases every claim. With a full refund it would stay at the
// clock and take every slot of every batch. Keeping the charge, capped, hands the slots to the tenant that
// can start its runs. The cap is the configured one, and the default when none is set.
func TestPostgres_UnplacedTenantDoesNotMonopolizeClaims(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured int
		wantCap    int64
	}{
		{"default cap", 0, DefaultUnplacedChargeCap},
		{"configured cap", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, tenants := claimFixture(t, 2)
			if tc.configured > 0 {
				r.SetUnplacedChargeCap(tc.configured)
			}
			ctx := context.Background()
			stuck, healthy := tenants[0], tenants[1]
			seedQueue(t, r, stuck, 60, time.Now().UTC().Add(-2*time.Hour), time.Millisecond)
			seedQueue(t, r, healthy, 60, time.Now().UTC().Add(-time.Hour), time.Millisecond)

			const batch = 4
			got := map[string]int{}
			for range 10 {
				claimedAt := time.Now()
				runs, err := r.ClaimPendingRuns(ctx, batch, claimedAt, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, run := range runs {
					got[run.TenantID]++
					if run.TenantID != stuck.id {
						continue
					}
					if err := r.ReleaseUnplacedRunClaim(ctx, run.ID, claimedAt, time.Now().UTC().Add(-time.Second), 1); err != nil {
						t.Fatalf("ReleaseUnplacedRunClaim: %v", err)
					}
				}
			}
			if got[healthy.id] < 20 {
				t.Fatalf("the healthy tenant claimed %d of 40 slots (%v), want at least 20", got[healthy.id], got)
			}
			// The kept charge is capped, so a recovered tenant owes the others a bounded number of claims.
			clock := claimVTime(t, r, "")
			v := claimVTime(t, r, stuck.id)
			if v > clock+tc.wantCap*strideUnit {
				t.Fatalf("vtime %d is more than %d strides over the clock %d", v, tc.wantCap, clock)
			}
			// A refund would clamp the tenant to the clock, so a vtime above it shows the charge was kept.
			if v <= clock {
				t.Fatalf("vtime %d is not above the clock %d: the unplaced claims were refunded", v, clock)
			}
		})
	}
}

// A tenant whose concurrent run limit is 0 never claims, and its backlog does not take batch slots from
// the other tenants.
func TestPostgres_ClaimSkipsTenantWithLimitZero(t *testing.T) {
	r, tenants := claimFixture(t, 2)
	interleave(t, r, tenants, 10)
	cfgs := []TenantClaimConfig{{TenantID: tenants[0].id, Weight: 1, ConcurrentRuns: new(int32(0))}}
	runs, err := r.ClaimPendingRuns(context.Background(), 8, time.Now(), cfgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 8 {
		t.Fatalf("claimed %d runs, want a full batch of 8", len(runs))
	}
	for _, run := range runs {
		if run.TenantID != tenants[1].id {
			t.Fatalf("claimed a run of %q, the tenant at limit 0", run.TenantID)
		}
	}
}

// A claim that cannot take the claim lock within its wait claims nothing and reports errClaimLockBusy, so the
// scheduler can count the skipped tick.
func TestPostgres_ClaimReportsBusyLock(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	r.lockWait = "100ms"
	seedQueue(t, r, tenants[0], 1, time.Now().UTC().Add(-time.Hour), time.Second)
	ctx := context.Background()
	holder, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Rollback(ctx) })
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, claimLockKey); err != nil {
		t.Fatal(err)
	}
	runs, err := r.ClaimPendingRuns(ctx, 1, time.Now(), nil)
	if !errors.Is(err, errClaimLockBusy) || len(runs) != 0 {
		t.Fatalf("claim = %d runs, %v; want no runs and errClaimLockBusy", len(runs), err)
	}
}

// Once the clock V reaches vtimeRebaseAt, the claim subtracts V from every stored vtime, so the column never
// overflows. The order of the tenants stays the same: a row below V reads as V before and as 0 after.
func TestPostgres_ClaimRebasesVirtualTimeAtTheBound(t *testing.T) {
	r, tenants := claimFixture(t, 3)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = r.pool.Exec(ctx, `DELETE FROM tenant_claim_state WHERE tenant_id = ''`) })
	seedQueue(t, r, tenants[0], 1, time.Now().UTC().Add(-time.Hour), 0)
	for tenant, v := range map[string]int64{"": vtimeRebaseAt, tenants[0].id: vtimeRebaseAt, tenants[1].id: vtimeRebaseAt + 7*strideUnit, tenants[2].id: 5} {
		if _, err := r.pool.Exec(ctx, `INSERT INTO tenant_claim_state (tenant_id, vtime) VALUES ($1, $2)`, tenant, v); err != nil {
			t.Fatal(err)
		}
	}
	if got := claimOne(t, r, nil); got != tenants[0].id {
		t.Fatalf("claimed tenant %q, want %q", got, tenants[0].id)
	}
	for tenant, want := range map[string]int64{
		"":            0,
		tenants[0].id: strideUnit,
		tenants[1].id: 7 * strideUnit,
		tenants[2].id: 0,
	} {
		if got := claimVTime(t, r, tenant); got != want {
			t.Errorf("vtime of %q = %d after the rebase, want %d", tenant, got, want)
		}
	}
}

// A clock below the bound is left alone.
func TestPostgres_ClaimLeavesVirtualTimeBelowTheBound(t *testing.T) {
	r, tenants := claimFixture(t, 1)
	seedQueue(t, r, tenants[0], 1, time.Now().UTC().Add(-time.Hour), 0)
	if claimOne(t, r, nil) != tenants[0].id {
		t.Fatal("nothing claimed")
	}
	if got := claimVTime(t, r, tenants[0].id); got != strideUnit {
		t.Fatalf("vtime = %d, want %d", got, strideUnit)
	}
}
