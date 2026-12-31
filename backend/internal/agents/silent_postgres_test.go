package agents

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	eventsclient "github.com/runkora/kora/backend/internal/platform/clients/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg/looptest"
)

// silencingQueue runs the real SQL and silences the open connections just before one call.
type silencingQueue struct {
	runQueue
	beforeClaim, beforeReclaim func()
	ticks                      atomic.Int64
}

func (q *silencingQueue) ClaimPendingRuns(ctx context.Context, limit int, now time.Time) ([]Run, error) {
	q.ticks.Add(1)
	if q.beforeClaim != nil {
		q.beforeClaim()
	}
	_, err := q.runQueue.ClaimPendingRuns(ctx, limit, now)
	return nil, err // the test needs the claim, not the start
}

func (q *silencingQueue) ReclaimStaleRunClaims(ctx context.Context, cutoff time.Time) ([]string, error) {
	if q.beforeReclaim != nil {
		q.beforeReclaim()
	}
	return q.runQueue.ReclaimStaleRunClaims(ctx, cutoff)
}

// The scheduler claims a queued run although the server behind its connection vanished without a FIN or RST.
func TestPostgres_SchedulerOutlivesSilentServer(t *testing.T) {
	for _, call := range []string{"claim", "reclaim"} {
		t.Run(call, func(t *testing.T) {
			direct, tenant := testRunRepo(t)
			at := seedRunAgentType(t, direct, tenant, IdentityModeAutonomous)
			proxy, pool := silentpg.New(t, 10)
			q := &silencingQueue{runQueue: NewPostgresRepository(storage.NewPool(pool))}
			var armed, fired atomic.Bool
			silence := func() {
				if armed.Load() && fired.CompareAndSwap(false, true) {
					proxy.Silence()
				}
			}
			if call == "claim" {
				q.beforeClaim = silence
			} else {
				q.beforeReclaim = silence
			}
			s := &RunService{queue: q, logger: logging.NewLoggerWithOutput(io.Discard),
				cfg: RunServiceConfig{StartPollInterval: 20 * time.Millisecond, WorkerConcurrency: 4}}
			ctx, cancel := context.WithCancel(context.Background())
			s.StartScheduler(ctx)
			t.Cleanup(func() { proxy.Reset(); cancel(); s.WaitScheduler(context.Background()) })

			if !silentpg.Eventually(5*time.Second, func() bool { return q.ticks.Load() > 5 }) {
				t.Fatal("the scheduler never ticked")
			}
			armed.Store(true)
			if !silentpg.Eventually(5*time.Second, func() bool { return proxy.Lost.Load() > 0 }) {
				t.Fatal("no query was sent on a silent connection")
			}
			past := time.Now().UTC().Add(-time.Minute)
			id := queueRun(t, direct, tenant, at.ID, time.Now().UTC(), &past)
			claimed := func() bool {
				var ok bool
				if err := direct.pool.QueryRow(ctx, `SELECT claimed_at IS NOT NULL FROM runs WHERE id=$1`, id).Scan(&ok); err != nil {
					t.Error(err)
				}
				return ok
			}
			// The same pool serves other callers on a new connection.
			var one int
			if err := pool.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil {
				t.Fatalf("new connection: %v", err)
			}
			if !silentpg.Eventually(storage.QueryTimeout+looptest.Slack, claimed) {
				t.Fatal("run still unclaimed after the server went silent")
			}
		})
	}
}

// A claim that commits after its caller gave up leaves the run claimed. It returns to the queue once, and the
// old claim cannot place it.
func TestPostgres_LostClaimIsReclaimedOnce(t *testing.T) {
	direct, tenant := testRunRepo(t)
	at := seedRunAgentType(t, direct, tenant, IdentityModeAutonomous)
	proxy, pool := silentpg.New(t, 1)
	r := NewPostgresRepository(storage.NewPool(pool))
	ctx := context.Background()
	if _, err := r.ClaimPendingRuns(ctx, 1, time.Now()); err != nil { // prepares the statement on the one connection
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-time.Minute)
	id := queueRun(t, direct, tenant, at.ID, time.Now().UTC(), &past)
	proxy.DropReplies()

	lostAt := time.Now()
	claimCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	runs, err := r.ClaimPendingRuns(claimCtx, 10, lostAt)
	if !errors.Is(err, context.DeadlineExceeded) || len(runs) != 0 {
		t.Fatalf("claim = %v, %v, want no runs and the deadline", runIDs(runs), err)
	}
	if got := claimOwn(t, direct, tenant, time.Now()); len(got) != 0 {
		t.Fatalf("run %s was claimable at once; the lost claim did not commit", id)
	}
	if ids, err := direct.ReclaimStaleRunClaims(ctx, time.Now().Add(-staleRunClaimWindow)); err != nil || len(ids) != 0 {
		t.Fatalf("reclaimed inside the window: %v, %v", ids, err)
	}
	if ids, err := direct.ReclaimStaleRunClaims(ctx, lostAt.Add(time.Second)); err != nil || len(ids) != 1 {
		t.Fatalf("reclaimed %v, %v, want the lost run", ids, err)
	}
	nextAt := time.Now()
	if got := claimOwn(t, direct, tenant, nextAt); len(got) != 1 {
		t.Fatalf("claimed %v, want the run once", runIDs(got))
	}
	if err := direct.AssignPod(ctx, id, lostAt, "pod-old"); !errors.Is(err, ErrConflict) {
		t.Errorf("the lost claim placed the run: %v", err)
	}
	if err := direct.AssignPod(ctx, id, nextAt, "pod-new"); err != nil {
		t.Errorf("the new claim could not place the run: %v", err)
	}
}

// Each loop of kora-agents that runs a query on its own goroutine.
func TestPostgres_AgentLoopsOutliveSilentServer(t *testing.T) {
	loops := map[string]struct {
		deadline time.Duration
		run      func(ctx context.Context, r *PostgresRepository, l logging.Logger)
	}{
		"RunService.StartReaper": {cleanupTimeout, func(ctx context.Context, r *PostgresRepository, l logging.Logger) {
			(&RunService{repo: r, logger: l, cfg: RunServiceConfig{ReaperInterval: 50 * time.Millisecond}}).StartReaper(ctx)
		}},
		"DraftService.StartReaper": {cleanupTimeout, func(ctx context.Context, r *PostgresRepository, l logging.Logger) {
			(&DraftService{repo: r, logger: l, cfg: DraftServiceConfig{ReaperInterval: 50 * time.Millisecond}}).StartReaper(ctx)
		}},
		"GradeWorker.Start": {storage.QueryTimeout, func(ctx context.Context, r *PostgresRepository, l logging.Logger) {
			newGradeWorker(r, nil, nil, GradeWorkerConfig{PollInterval: 50 * time.Millisecond}, l).Start(ctx)
		}},
		"Scaler.pass": {storage.QueryTimeout, func(ctx context.Context, r *PostgresRepository, l logging.Logger) {
			s := NewScaler(r, nil, nil, ScalerConfig{TenantNamespaceFn: func(id string) string { return id }}, l)
			for ctx.Err() == nil { // Start's loop without the 5 s ticker and the cluster cache
				s.pass(ctx)
				time.Sleep(50 * time.Millisecond)
			}
		}},
		"RunFeed.handle": {storage.QueryTimeout, func(ctx context.Context, r *PostgresRepository, l logging.Logger) {
			f := NewRunFeed(nil, r, l)
			f.subs["t"] = map[*runSubscriber]struct{}{{}: {}}
			for seq := int64(1); ctx.Err() == nil; seq++ { // the stream calls handle for one event at a time
				_ = f.handle(ctx, eventsclient.Record{Seq: seq, Event: []byte(`{"koratenant":"t","korarun":"r"}`)})
				f.mu.Lock()
				f.subs["t"] = map[*runSubscriber]struct{}{{}: {}}
				f.mu.Unlock()
				time.Sleep(50 * time.Millisecond)
			}
		}},
	}
	for name, loop := range loops {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			looptest.CheckLoop(t, loop.deadline, func(ctx context.Context, pool *storage.Pool, l logging.Logger) {
				loop.run(ctx, NewPostgresRepository(pool), l)
			})
		})
	}
}
