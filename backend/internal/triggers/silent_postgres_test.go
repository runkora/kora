package triggers

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg/looptest"
)

// silencingPending runs the real SQL and silences the open connections just before one call.
type silencingPending struct {
	PendingQueue
	beforeClaim, beforeReclaim func()
	ticks                      atomic.Int64
}

func (q *silencingPending) ClaimPending(ctx context.Context, limit int) ([]PendingDelivery, error) {
	q.ticks.Add(1)
	if q.beforeClaim != nil {
		q.beforeClaim()
	}
	_, err := q.PendingQueue.ClaimPending(ctx, limit)
	return nil, err // the test needs the claim, not the dispatch
}

func (q *silencingPending) ReclaimStalePending(ctx context.Context, d time.Duration) ([]string, error) {
	if q.beforeReclaim != nil {
		q.beforeReclaim()
	}
	return q.PendingQueue.ReclaimStalePending(ctx, d)
}

// The worker claims a queued delivery although the server behind its connection vanished without a FIN or RST.
func TestPostgres_WorkerOutlivesSilentServer(t *testing.T) {
	for _, call := range []string{"claim", "reclaim"} {
		t.Run(call, func(t *testing.T) {
			direct, tenant := testRepo(t)
			tr := seedPendingTrigger(t, direct, tenant, seedSource(t, direct, tenant).ID, "silent", 4)
			proxy, pool := silentpg.New(t, 10)
			q := &silencingPending{PendingQueue: NewPostgresRepository(storage.NewPool(pool))}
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
			w := NewWorker(nil, q, logging.NewLoggerWithOutput(io.Discard))
			w.interval, w.sweepEvery = 20*time.Millisecond, 5
			ctx, cancel := context.WithCancel(context.Background())
			w.Start(ctx)
			t.Cleanup(func() { proxy.Reset(); cancel(); w.Wait(context.Background()) })

			if !silentpg.Eventually(5*time.Second, func() bool { return q.ticks.Load() > 5 }) {
				t.Fatal("the worker never ticked")
			}
			armed.Store(true)
			if !silentpg.Eventually(5*time.Second, func() bool { return proxy.Lost.Load() > 0 }) {
				t.Fatal("no query was sent on a silent connection")
			}
			p := newPending(tenant, tr.ID)
			if err := direct.EnqueuePending(ctx, p); err != nil {
				t.Fatal(err)
			}
			claimed := func() bool {
				var ok bool
				if err := direct.pool.QueryRow(ctx, `SELECT claimed_at IS NOT NULL FROM trigger_pending_deliveries WHERE id=$1`, p.ID).Scan(&ok); err != nil {
					t.Error(err)
				}
				return ok
			}
			var one int
			if err := pool.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil {
				t.Fatalf("new connection: %v", err)
			}
			if !silentpg.Eventually(storage.QueryTimeout+looptest.Slack, claimed) {
				t.Fatal("delivery still unclaimed after the server went silent")
			}
		})
	}
}

// A delivery claim that commits after its caller gave up waits out StaleClaimWindow and is claimed once more.
func TestPostgres_LostPendingClaimIsReclaimedOnce(t *testing.T) {
	direct, tenant := testRepo(t)
	tr := seedPendingTrigger(t, direct, tenant, seedSource(t, direct, tenant).ID, "lost", 4)
	proxy, pool := silentpg.New(t, 1)
	r := NewPostgresRepository(storage.NewPool(pool))
	ctx := context.Background()
	if _, err := r.ClaimPending(ctx, 1); err != nil { // prepares the statement on the one connection
		t.Fatal(err)
	}
	p := newPending(tenant, tr.ID)
	if err := direct.EnqueuePending(ctx, p); err != nil {
		t.Fatal(err)
	}
	proxy.DropReplies()
	claimCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if got, err := r.ClaimPending(claimCtx, 16); !errors.Is(err, context.DeadlineExceeded) || len(got) != 0 {
		t.Fatalf("claim = %v, %v, want none and the deadline", got, err)
	}
	if got, err := direct.ClaimPending(ctx, 16); err != nil || len(got) != 0 {
		t.Fatalf("claimable at once: %v, %v; the lost claim did not commit", got, err)
	}
	backdateClaim(t, direct, p.ID, StaleClaimWindow-time.Minute)
	if ids, err := direct.ReclaimStalePending(ctx, StaleClaimWindow); err != nil || len(ids) != 0 {
		t.Fatalf("reclaimed inside the window: %v, %v", ids, err)
	}
	backdateClaim(t, direct, p.ID, StaleClaimWindow+time.Minute)
	if ids, err := direct.ReclaimStalePending(ctx, StaleClaimWindow); err != nil || len(ids) != 1 {
		t.Fatalf("reclaimed %v, %v, want the lost delivery", ids, err)
	}
	if got, err := direct.ClaimPending(ctx, 16); err != nil || len(got) != 1 {
		t.Fatalf("claimed %v, %v, want the delivery once", got, err)
	}
}

// Each other loop of kora-triggers that runs a query on its own goroutine.
func TestPostgres_TriggerLoopsOutliveSilentServer(t *testing.T) {
	loops := map[string]struct {
		deadline time.Duration
		run      func(ctx context.Context, r Repository, l logging.Logger)
	}{
		"Feedback.Sweep": {storage.QueryTimeout, func(ctx context.Context, r Repository, l logging.Logger) {
			(&Feedback{repo: r.(*postgresRepository), logger: l}).Sweep(ctx)
		}},
		"Scheduler.tick": {storage.QueryTimeout, func(ctx context.Context, r Repository, l logging.Logger) {
			s := NewScheduler(nil, r, l, nil)
			for ctx.Err() == nil { // cron with SkipIfStillRunning runs one tick at a time
				s.tick(ctx)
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
