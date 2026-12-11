package agents

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The run scheduling queue against real SQL; gated on KORA_TEST_DB_URL (see testRunRepo).

// queueRun writes a pending run with an initial message and sets its queue columns.
func queueRun(t *testing.T, r *PostgresRepository, tenant, agentTypeID string, createdAt time.Time, notBefore *time.Time) string {
	t.Helper()
	ctx := context.Background()
	run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: agentTypeID, InitialMessage: "do " + createdAt.String()}
	if _, _, err := r.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET created_at=$1, not_before=$2 WHERE id=$3`, createdAt, notBefore, run.ID); err != nil {
		t.Fatalf("set queue columns: %v", err)
	}
	return run.ID
}

// claimOwn claims runs at now and keeps only this test's tenant, since the queue is shared.
func claimOwn(t *testing.T, r *PostgresRepository, tenant string, now time.Time) []Run {
	t.Helper()
	runs, err := r.ClaimPendingRuns(context.Background(), 1000, now, nil)
	if err != nil {
		t.Fatalf("ClaimPendingRuns: %v", err)
	}
	return slices.DeleteFunc(runs, func(run Run) bool { return run.TenantID != tenant })
}

func runIDs(runs []Run) []string {
	ids := make([]string, len(runs))
	for i, run := range runs {
		ids[i] = run.ID
	}
	return ids
}

func TestPostgres_ClaimPendingRuns(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)
	future := time.Now().UTC().Add(time.Hour)

	older := queueRun(t, r, tenant, at.ID, past, &past)
	newer := queueRun(t, r, tenant, at.ID, past.Add(time.Minute), &past)
	queueRun(t, r, tenant, at.ID, past, &future)
	queueRun(t, r, tenant, at.ID, past, nil)
	active := queueRun(t, r, tenant, at.ID, past, &past)
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET state='active' WHERE id=$1`, active); err != nil {
		t.Fatal(err)
	}

	got := claimOwn(t, r, tenant, time.Now())
	if want := []string{older, newer}; !slices.Equal(runIDs(got), want) {
		t.Fatalf("claimed %v, want %v", runIDs(got), want)
	}
	if got[0].InitialMessage != "do "+past.String() {
		t.Errorf("initial message = %q", got[0].InitialMessage)
	}
	if run, _ := r.GetRun(ctx, older); run.InitialMessage != "" {
		t.Errorf("GetRun read the initial message %q, want only the claim to", run.InitialMessage)
	}
	if again := claimOwn(t, r, tenant, time.Now()); len(again) != 0 {
		t.Errorf("claimed runs twice: %v", runIDs(again))
	}
}

// Replicas claiming at once never take the same run twice. This guards the claim's row lock (FOR UPDATE).
func TestPostgres_ClaimPendingRunsConcurrent(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	past := time.Now().UTC().Add(-time.Hour)
	want := make([]string, 0, 40)
	for range 40 {
		want = append(want, queueRun(t, r, tenant, at.ID, past, &past))
	}

	var mu sync.Mutex
	var got []string
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for {
				runs, err := r.ClaimPendingRuns(context.Background(), 3, time.Now(), nil)
				if err != nil {
					t.Errorf("ClaimPendingRuns: %v", err)
					return
				}
				if len(runs) == 0 {
					return
				}
				runs = slices.DeleteFunc(runs, func(run Run) bool { return run.TenantID != tenant })
				mu.Lock()
				got = append(got, runIDs(runs)...)
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("claimed %d runs (%d unique), want each of %d once", len(got), len(slices.Compact(slices.Clone(got))), len(want))
	}
}

func TestPostgres_ReleaseRunClaim(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)
	id := queueRun(t, r, tenant, at.ID, past, &past)

	claimedAt := time.Now()
	if got := claimOwn(t, r, tenant, claimedAt); !slices.Equal(runIDs(got), []string{id}) {
		t.Fatalf("claimed %v, want %s", runIDs(got), id)
	}
	if err := r.AssignPod(ctx, id, claimedAt, "pool-b"); err != nil {
		t.Fatalf("AssignPod: %v", err)
	}
	if err := r.ReleaseRunClaim(ctx, id, claimedAt.Add(time.Second), past, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("release with another claim token: err = %v, want ErrConflict", err)
	}
	if err := r.ReleaseRunClaim(ctx, id, claimedAt, time.Now().UTC().Add(time.Hour), 1); err != nil {
		t.Fatalf("ReleaseRunClaim: %v", err)
	}
	run, err := r.GetRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != RunStatePending || run.PodName != "" || run.StartedAt != nil {
		t.Fatalf("released run = state %s, pod %q, started %v", run.State, run.PodName, run.StartedAt)
	}
	if got := claimOwn(t, r, tenant, time.Now()); len(got) != 0 {
		t.Fatalf("claimed a run before its not_before: %v", runIDs(got))
	}

	claimedAt = time.Now().Add(2 * time.Hour)
	if got := claimOwn(t, r, tenant, claimedAt); !slices.Equal(runIDs(got), []string{id}) {
		t.Fatalf("claimed %v after not_before, want %s", runIDs(got), id)
	}
	if err := r.SetRunState(ctx, id, RunStatePending, RunStateFailed); err != nil {
		t.Fatal(err)
	}
	if err := r.ReleaseRunClaim(ctx, id, claimedAt, past, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("release of a failed run: err = %v, want ErrConflict", err)
	}
}

func TestPostgres_ReclaimStaleRunClaims(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)
	stale := queueRun(t, r, tenant, at.ID, past, &past)
	starting := queueRun(t, r, tenant, at.ID, past, &past)
	claimOwn(t, r, tenant, past)
	if err := r.AssignPod(ctx, starting, past, "pool-a"); err != nil {
		t.Fatalf("AssignPod: %v", err)
	}
	fresh := queueRun(t, r, tenant, at.ID, past, &past)
	claimOwn(t, r, tenant, time.Now())

	// The cutoff releases stale claims of every tenant in the shared database, which no other test holds.
	reclaimed, err := r.ReclaimStaleRunClaims(ctx, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatalf("ReclaimStaleRunClaims: %v", err)
	}
	if !slices.Contains(reclaimed, stale) || slices.Contains(reclaimed, fresh) || slices.Contains(reclaimed, starting) {
		t.Fatalf("reclaimed %v, want %s and not %s or %s", reclaimed, stale, fresh, starting)
	}
	if got := claimOwn(t, r, tenant, time.Now()); !slices.Equal(runIDs(got), []string{stale}) {
		t.Fatalf("claimed %v after reclaim, want %s", runIDs(got), stale)
	}
}

// A new run is claimable only once QueueRun has run.
func TestPostgres_QueueRun(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID}
	if _, _, err := r.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if got := claimOwn(t, r, tenant, time.Now()); len(got) != 0 {
		t.Fatalf("claimed an unqueued run: %v", runIDs(got))
	}
	if err := r.QueueRun(ctx, run.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}
	if got := claimOwn(t, r, tenant, time.Now()); !slices.Equal(runIDs(got), []string{run.ID}) {
		t.Fatalf("claimed %v, want %s", runIDs(got), run.ID)
	}
}

// A worker whose claim was reclaimed and taken by another cannot assign the run.
func TestPostgres_AssignPodFencedByClaim(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)
	id := queueRun(t, r, tenant, at.ID, past, &past)
	claimOwn(t, r, tenant, past)
	if _, err := r.ReclaimStaleRunClaims(ctx, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	second := time.Now()
	claimOwn(t, r, tenant, second)

	if err := r.AssignPod(ctx, id, past, "pool-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("assign under the stale claim: err = %v, want ErrConflict", err)
	}
	if err := r.AssignPod(ctx, id, second, "pool-a"); err != nil {
		t.Fatalf("assign under the current claim: %v", err)
	}
}

// The reaper fails a run whose claim stayed pending past the stale window.
func TestPostgres_ReapStalePendingRun(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	id := queueRun(t, r, tenant, at.ID, time.Now().Add(-time.Hour), nil)
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET claimed_at = now() - interval '1 hour', updated_at = now() - interval '1 hour' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	reaped, err := r.ReapStaleRuns(ctx, time.Minute, 0, nil)
	if err != nil {
		t.Fatalf("ReapStaleRuns: %v", err)
	}
	run, _ := r.GetRun(ctx, id)
	if !slices.ContainsFunc(reaped, func(x Run) bool { return x.ID == id && x.State == RunStateFailed }) || run.State != RunStateFailed {
		t.Errorf("reaped %v, state %s, want %s failed", reaped, run.State, id)
	}
}

// ageRun sets a run's state and moves its last update into the past.
func ageRun(t *testing.T, r *PostgresRepository, id, state string, age time.Duration) {
	t.Helper()
	if _, err := r.pool.Exec(context.Background(), `UPDATE runs SET state = $2, updated_at = now() - make_interval(secs => $3) WHERE id = $1`, id, state, age.Seconds()); err != nil {
		t.Fatal(err)
	}
}

// reapState runs the reaper with the given tenant limits and returns the state of each run.
func reapState(t *testing.T, r *PostgresRepository, tenants []TenantClaimConfig, ids ...string) map[string]RunState {
	t.Helper()
	if _, err := r.ReapStaleRuns(context.Background(), time.Minute, 0, tenants); err != nil {
		t.Fatalf("ReapStaleRuns: %v", err)
	}
	out := map[string]RunState{}
	for _, id := range ids {
		run, err := r.GetRun(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		out[id] = run.State
	}
	return out
}

// An unclaimed pending run of a tenant that sits at its concurrent run limit waits for a slot and is
// not reaped. The same run of a tenant below its limit, or with no limit, is reaped after the stale
// window as it is on an install that sets no tenant limits.
func TestPostgres_ReapLeavesRunHeldByTenantLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		limit *int32
		want  RunState
	}{
		"at the limit":    {new(int32(1)), RunStatePending},
		"below the limit": {new(int32(2)), RunStateFailed},
		"no limit":        {nil, RunStateFailed},
	} {
		t.Run(name, func(t *testing.T) {
			r, tenant := testRunRepo(t)
			at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
			running := queueRun(t, r, tenant, at.ID, time.Now().Add(-3*time.Hour), nil)
			ageRun(t, r, running, "active", time.Second)
			waiting := queueRun(t, r, tenant, at.ID, time.Now().Add(-2*time.Hour), nil)
			ageRun(t, r, waiting, "pending", 2*time.Hour)
			if _, err := r.pool.Exec(context.Background(), `INSERT INTO run_events (run_id, event_type, payload, created_at) VALUES ($1, 'text', '{}', now())`, running); err != nil {
				t.Fatal(err)
			}

			got := reapState(t, r, []TenantClaimConfig{{TenantID: tenant, Weight: 1, ConcurrentRuns: tc.limit}}, running, waiting)
			if got[waiting] != tc.want || got[running] != RunStateActive {
				t.Errorf("states = %v, want the waiting run %s and the running run active", got, tc.want)
			}
		})
	}
}

// A tenant at its limit has a gap between a run ending and the claim that refills the slot. A sweep in
// the gap leaves the backlog alone when a run of the tenant ended within the grace, and fails it as before
// when the last run ended earlier. A tenant below its limit is not held by a recent completion.
func TestPostgres_ReapLeavesBacklogWhileFreedSlotIsRefilled(t *testing.T) {
	for name, tc := range map[string]struct {
		endedAgo time.Duration
		limit    int32
		want     RunState
	}{
		"a run ended within the grace":             {time.Second, 1, RunStatePending},
		"the last run ended long ago":              {time.Hour, 1, RunStateFailed},
		"a run ended within the grace below limit": {time.Second, 2, RunStateFailed},
	} {
		t.Run(name, func(t *testing.T) {
			r, tenant := testRunRepo(t)
			at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
			ended := queueRun(t, r, tenant, at.ID, time.Now().Add(-3*time.Hour), nil)
			if _, err := r.pool.Exec(context.Background(), `UPDATE runs SET state = 'completed', claimed_at = now() - interval '3 hours', completed_at = now() - make_interval(secs => $2) WHERE id = $1`, ended, tc.endedAgo.Seconds()); err != nil {
				t.Fatal(err)
			}
			waiting := queueRun(t, r, tenant, at.ID, time.Now().Add(-2*time.Hour), nil)
			ageRun(t, r, waiting, "pending", 2*time.Hour)

			got := reapState(t, r, []TenantClaimConfig{{TenantID: tenant, Weight: 1, ConcurrentRuns: new(tc.limit)}}, waiting)
			if got[waiting] != tc.want {
				t.Errorf("waiting run is %s, want %s", got[waiting], tc.want)
			}
		})
	}
}

// A run that waits behind its agent's own max_concurrent_runs is reaped after the stale window, with a
// tenant limit that it is below and with none, and a claimed run of a tenant at its limit is reaped too.
func TestPostgres_ReapKeepsMainBehaviorOutsideTenantLimit(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	if _, err := r.pool.Exec(context.Background(), `UPDATE agent_types SET max_concurrent_runs = 1 WHERE id = $1`, at.ID); err != nil {
		t.Fatal(err)
	}
	running := queueRun(t, r, tenant, at.ID, time.Now().Add(-3*time.Hour), nil)
	ageRun(t, r, running, "active", time.Second)
	if _, err := r.pool.Exec(context.Background(), `INSERT INTO run_events (run_id, event_type, payload, created_at) VALUES ($1, 'text', '{}', now())`, running); err != nil {
		t.Fatal(err)
	}
	queuedBehindAgent := queueRun(t, r, tenant, at.ID, time.Now().Add(-2*time.Hour), nil)
	ageRun(t, r, queuedBehindAgent, "pending", 2*time.Hour)

	// The tenant limit of 5 leaves room, so only the agent's own cap holds the run back.
	got := reapState(t, r, []TenantClaimConfig{{TenantID: tenant, Weight: 1, ConcurrentRuns: new(int32(5))}}, queuedBehindAgent)
	if got[queuedBehindAgent] != RunStateFailed {
		t.Errorf("run queued behind the agent cap is %s, want failed", got[queuedBehindAgent])
	}

	claimed := queueRun(t, r, tenant, at.ID, time.Now().Add(-2*time.Hour), nil)
	ageRun(t, r, claimed, "pending", 2*time.Hour)
	if _, err := r.pool.Exec(context.Background(), `UPDATE runs SET claimed_at = now() - interval '2 hours' WHERE id = $1`, claimed); err != nil {
		t.Fatal(err)
	}
	got = reapState(t, r, []TenantClaimConfig{{TenantID: tenant, Weight: 1, ConcurrentRuns: new(int32(1))}}, claimed)
	if got[claimed] != RunStateFailed {
		t.Errorf("claimed run of a tenant at its limit is %s, want failed", got[claimed])
	}
}

// An active run is reaped after the silence window; other states keep the stale window.
func TestPostgres_ReapSilentActiveRun(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	mk := func(state string, age time.Duration) string {
		id := queueRun(t, r, tenant, at.ID, time.Now().Add(-age), nil)
		if _, err := r.pool.Exec(ctx, `UPDATE runs SET state = $2, updated_at = now() - make_interval(secs => $3) WHERE id = $1`, id, state, age.Seconds()); err != nil {
			t.Fatal(err)
		}
		return id
	}
	silent := mk("active", 20*time.Minute)
	streaming := mk("active", 20*time.Minute)
	if _, err := r.AppendRunEvent(ctx, RunEvent{RunID: streaming, EventType: "text", Payload: []byte(`{}`), CreatedAt: time.Now().Add(-5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	freshActive := mk("active", 5*time.Minute)
	pendingYoung := mk("pending", 20*time.Minute)
	pendingOld := mk("pending", 40*time.Minute)
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET claimed_at = now() - interval '40 minutes' WHERE id = $1`, pendingOld); err != nil {
		t.Fatal(err)
	}

	if _, err := r.ReapStaleRuns(ctx, 30*time.Minute, 15*time.Minute, nil); err != nil {
		t.Fatalf("ReapStaleRuns: %v", err)
	}
	for id, want := range map[string]RunState{
		silent: RunStateFailed, streaming: RunStateActive, freshActive: RunStateActive,
		pendingYoung: RunStatePending, pendingOld: RunStateFailed,
	} {
		run, err := r.GetRun(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != want {
			t.Errorf("run %s state = %s, want %s", id, run.State, want)
		}
	}
}

func TestPostgres_RunTraceParent(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	const sampled = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	const unsampled = "00-5bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00"

	ids := map[string]string{}
	for _, tp := range []string{sampled, unsampled, ""} {
		run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, TraceParent: tp}
		if _, _, err := r.CreateRun(ctx, run); err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		if err := r.QueueRun(ctx, run.ID, time.Now().UTC()); err != nil {
			t.Fatalf("QueueRun: %v", err)
		}
		ids[run.ID] = tp
	}
	claimed := claimOwn(t, r, tenant, time.Now().UTC().Add(time.Second))
	if len(claimed) != len(ids) {
		t.Fatalf("claimed %d runs, want %d", len(claimed), len(ids))
	}
	for _, run := range claimed {
		if run.TraceParent != ids[run.ID] {
			t.Errorf("claimed TraceParent = %q, want %q", run.TraceParent, ids[run.ID])
		}
		got, err := r.GetRun(ctx, run.ID)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		wantID := ids[run.ID] == sampled
		if (got.TraceID != nil) != wantID || (wantID && *got.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736") {
			t.Errorf("run with traceparent %q: TraceID = %v", ids[run.ID], got.TraceID)
		}
	}
}

// setRunState sets the run's state and pod. An empty pod leaves the run with none.
func setRunState(t *testing.T, r *PostgresRepository, id string, state RunState, pod string) {
	t.Helper()
	if _, err := r.pool.Exec(context.Background(), `UPDATE runs SET state=$2, pod_name=NULLIF($3, '') WHERE id=$1`, id, string(state), pod); err != nil {
		t.Fatal(err)
	}
}

func TestPostgres_AgentRunCounts(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)

	for _, s := range []struct {
		state RunState
		pod   string
	}{
		{RunStatePending, ""}, {RunStatePending, ""},
		{RunStateStarting, "pool-1"}, {RunStateStarting, "pool-1"}, {RunStateStarting, "pool-0"},
		{RunStateActive, "pool-0"}, {RunStateIdle, "pool-1"}, {RunStateCompleting, "pool-0"},
		{RunStateCompleted, "pool-0"}, {RunStateFailed, "pool-1"}, {RunStateTerminated, "pool-0"},
	} {
		setRunState(t, r, queueRun(t, r, tenant, at.ID, past, &past), s.state, s.pod)
	}

	// Another agent's runs do not count.
	otherAgent := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	setRunState(t, r, queueRun(t, r, tenant, otherAgent.ID, past, &past), RunStateStarting, "pool-1")
	setRunState(t, r, queueRun(t, r, tenant, otherAgent.ID, past, &past), RunStateActive, "pool-0")

	counts, err := r.AgentRunCounts(ctx, at.ID)
	if err != nil {
		t.Fatalf("AgentRunCounts: %v", err)
	}
	if want := (AgentRunCounts{Pending: 2, Starting: 3, Active: 3}); counts != want {
		t.Errorf("counts = %+v, want %+v", counts, want)
	}
	starting, err := r.StartingRunsPerPod(ctx, at.ID, time.Now())
	if err != nil {
		t.Fatalf("StartingRunsPerPod: %v", err)
	}
	if starting["pool-0"] != 1 || starting["pool-1"] != 2 || len(starting) != 2 {
		t.Errorf("starting per pod = %v, want map[pool-0:1 pool-1:2]", starting)
	}

	// A live run assigned after the cutoff counts as starting; an ended one does not.
	cutoff := time.Now().UTC().Add(-10 * time.Second)
	for _, s := range []struct {
		state RunState
		pod   string
	}{{RunStateActive, "pool-0"}, {RunStateIdle, "pool-2"}, {RunStateCompleted, "pool-2"}} {
		id := queueRun(t, r, tenant, at.ID, past, &past)
		setRunState(t, r, id, s.state, s.pod)
		if _, err := r.pool.Exec(ctx, `UPDATE runs SET started_at=now() WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	starting, err = r.StartingRunsPerPod(ctx, at.ID, cutoff)
	if err != nil {
		t.Fatalf("StartingRunsPerPod: %v", err)
	}
	if starting["pool-0"] != 2 || starting["pool-1"] != 2 || starting["pool-2"] != 1 || len(starting) != 3 {
		t.Errorf("starting per pod with recent runs = %v, want map[pool-0:2 pool-1:2 pool-2:1]", starting)
	}
}

// A run beyond the agent's total is not claimed, and is claimed once a live run ends.
func TestPostgres_ClaimHoldsAgentTotal(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := r.pool.Exec(ctx, `UPDATE agent_types SET max_concurrent_runs=2 WHERE id=$1`, at.ID); err != nil {
		t.Fatal(err)
	}
	idle := queueRun(t, r, tenant, at.ID, past, &past)
	setRunState(t, r, idle, RunStateIdle, "pool-0")
	setRunState(t, r, queueRun(t, r, tenant, at.ID, past, &past), RunStateStarting, "pool-1")
	waiting := queueRun(t, r, tenant, at.ID, past, &past)
	// Another agent at its own total does not hold this agent back, nor this agent it.
	otherAgent := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	otherWaiting := queueRun(t, r, tenant, otherAgent.ID, past.Add(time.Minute), &past)

	if got := claimOwn(t, r, tenant, time.Now()); !slices.Equal(runIDs(got), []string{otherWaiting}) {
		t.Fatalf("claimed %v with the agent at its total, want only the other agent's [%s]", runIDs(got), otherWaiting)
	}
	setRunState(t, r, idle, RunStateCompleted, "pool-0")
	if got := claimOwn(t, r, tenant, time.Now()); !slices.Equal(runIDs(got), []string{waiting}) {
		t.Errorf("claimed %v after a slot freed, want [%s]", runIDs(got), waiting)
	}
}

// The agent lock admits one holder per agent, and another agent's lock does not wait for it.
func TestPostgres_AgentLock(t *testing.T) {
	r, _ := testRunRepo(t)
	ctx := context.Background()
	agent, other := uuid.NewString(), uuid.NewString()

	held, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = r.WithAgentLock(ctx, agent, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	if err := r.WithAgentLock(ctx, other, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("lock another agent: %v", err)
	}
	waited := make(chan struct{})
	go func() {
		_ = r.WithAgentLock(ctx, agent, func(context.Context) error { close(waited); return nil })
	}()
	select {
	case <-waited:
		t.Fatal("a second holder took the agent lock while it was held")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent lock was not released")
	}
}

// The scaler's lock is the placement lock: it is refused when placement holds it past the timeout, and
// taken when placement releases it within the wait.
func TestPostgres_WaitWithAgentLockSharesPlacementLock(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()

	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error)
	go func() {
		done <- r.WithAgentLock(ctx, at.ID, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ran, err := r.WaitWithAgentLock(ctx, at.ID, 100*time.Millisecond, func(context.Context) error { return nil })
	if err != nil || ran {
		t.Errorf("lock held past the timeout: ran %v, err %v; want refused", ran, err)
	}
	time.AfterFunc(200*time.Millisecond, func() { close(release) })
	ran, err = r.WaitWithAgentLock(ctx, at.ID, 5*time.Second, func(context.Context) error { return nil })
	if err != nil || !ran {
		t.Errorf("lock released within the wait: ran %v, err %v; want taken", ran, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// The wait's timeout is lifted once the lock is held, so fn's statements run under the default.
	var timeout string
	if _, err := r.WaitWithAgentLock(ctx, at.ID, time.Second, func(ctx context.Context) error {
		return r.pool.QueryRow(ctx, `SHOW lock_timeout`).Scan(&timeout)
	}); err != nil {
		t.Fatal(err)
	}
	if timeout != "0" {
		t.Errorf("lock_timeout inside the lock = %q, want the default 0", timeout)
	}
}

// LastRunCompletedAt reads the agent's latest completion, and zero with none. idx_runs_agent_completed exists.
func TestPostgres_LastRunCompletedAt(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	other := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	if got, err := r.LastRunCompletedAt(ctx, at.ID); err != nil || !got.IsZero() {
		t.Fatalf("with no run = %v, %v; want zero", got, err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, c := range []struct {
		agent     string
		completed *time.Time
	}{
		{at.ID, new(now.Add(-time.Hour))},
		{at.ID, new(now.Add(-time.Minute))},
		{at.ID, nil},
		{other.ID, new(now)},
	} {
		id := queueRun(t, r, tenant, c.agent, now.Add(-2*time.Hour), nil)
		if _, err := r.pool.Exec(ctx, `UPDATE runs SET completed_at=$1 WHERE id=$2`, c.completed, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.LastRunCompletedAt(ctx, at.ID)
	if err != nil || !got.Equal(now.Add(-time.Minute)) {
		t.Errorf("LastRunCompletedAt = %v, %v; want %v", got, err, now.Add(-time.Minute))
	}
	var indexed bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE tablename = 'runs' AND indexname = 'idx_runs_agent_completed')`).Scan(&indexed); err != nil || !indexed {
		t.Errorf("idx_runs_agent_completed exists = %v, %v; want true", indexed, err)
	}
}

// A run that ends budget_exhausted stamps completed_at, so it resets the scaler's idle clock.
func TestPostgres_BudgetExhaustedStampsCompletedAt(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	id := queueRun(t, r, tenant, at.ID, time.Now().UTC(), nil)
	setRunState(t, r, id, RunStateActive, "pool-0")
	if err := r.SetRunState(ctx, id, RunStateActive, RunStateBudgetExhausted); err != nil {
		t.Fatal(err)
	}
	got, err := r.LastRunCompletedAt(ctx, at.ID)
	if err != nil || got.IsZero() {
		t.Errorf("LastRunCompletedAt after budget_exhausted = %v, %v; want a time", got, err)
	}
}

// A live run an earlier release placed on an agent StatefulSet pod has a pod ordinal and no pod name. It is
// listed for the cutover and counts toward the agent's total, and no pool pod counts it.
func TestPostgres_StatefulSetRuns(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)
	legacy := queueRun(t, r, tenant, at.ID, past, &past)
	setRunState(t, r, legacy, RunStateIdle, "")
	ended := queueRun(t, r, tenant, at.ID, past, &past)
	setRunState(t, r, ended, RunStateCompleted, "")
	pooled := queueRun(t, r, tenant, at.ID, past, &past)
	setRunState(t, r, pooled, RunStateActive, "pool-0")
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET pod_ordinal = 2 WHERE id = ANY($1)`, []string{legacy, ended}); err != nil {
		t.Fatal(err)
	}

	runs, err := r.ListStatefulSetRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := runIDs(runs); !slices.Contains(got, legacy) || slices.Contains(got, ended) || slices.Contains(got, pooled) {
		t.Errorf("StatefulSet runs = %v, want %s and not %s or %s", got, legacy, ended, pooled)
	}
	occupied, err := r.ActiveRunsPerPod(ctx, at.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(occupied) != 1 || occupied["pool-0"] != 1 {
		t.Errorf("runs per pod = %v, want map[pool-0:1]", occupied)
	}
	counts, err := r.AgentRunCounts(ctx, at.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Active != 2 {
		t.Errorf("active runs = %d, want 2 with the StatefulSet run counted toward the total", counts.Active)
	}
}
