package triggers

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// blockingPending blocks one call until its context ends, as a query on a connection whose server vanished does.
type blockingPending struct {
	PendingQueue
	block  string
	claims int
}

func (q *blockingPending) wait(ctx context.Context, call string) error {
	if q.block == call {
		q.block = ""
		<-ctx.Done()
	}
	return ctx.Err()
}

func (q *blockingPending) ReclaimStalePending(ctx context.Context, _ time.Duration) ([]string, error) {
	return nil, q.wait(ctx, "reclaim")
}

func (q *blockingPending) DrainOrphanedPending(ctx context.Context, _ int) ([]OrphanedPending, error) {
	return nil, q.wait(ctx, "orphans")
}

func (q *blockingPending) ClaimPending(ctx context.Context, _ int) ([]PendingDelivery, error) {
	q.claims++
	return nil, q.wait(ctx, "claim")
}

func TestWorker_TicksAfterBlockedQuery(t *testing.T) {
	for _, call := range []string{"reclaim", "orphans", "claim"} {
		t.Run(call, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := &blockingPending{block: call}
				w := NewWorker(nil, q, silentLogger())
				ctx, cancel := context.WithCancel(t.Context())
				w.Start(ctx)
				time.Sleep(time.Minute)
				synctest.Wait()
				if q.claims < 2 {
					t.Errorf("claims = %d, want the worker to tick again", q.claims)
				}
				cancel()
				w.Wait(context.Background())
			})
		})
	}
}

// blockingRetention blocks its first prune until its context ends.
type blockingRetention struct {
	RetentionStore
	prunes int
}

func (r *blockingRetention) PruneReplayKeys(ctx context.Context, _ time.Duration) (int64, error) {
	r.prunes++
	if r.prunes == 1 {
		<-ctx.Done()
	}
	return 0, ctx.Err()
}

func (r *blockingRetention) PurgePayloads(ctx context.Context, _ int) (int64, error) {
	return 0, ctx.Err()
}

func TestRetentionJob_RunsAfterBlockedQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &blockingRetention{}
		ctx, cancel := context.WithCancel(t.Context())
		NewRetentionJob(repo, silentLogger(), 30, nil).Start(ctx)
		time.Sleep(2*time.Hour + time.Minute)
		cancel()
		synctest.Wait()
		if repo.prunes < 2 {
			t.Errorf("prunes = %d, want the job to run again", repo.prunes)
		}
	})
}

// unreadableTriggers fails every trigger read with err.
type unreadableTriggers struct {
	*mockRepository
	err error
}

func (r unreadableTriggers) GetTrigger(context.Context, string, string) (*Trigger, error) {
	return nil, r.err
}

// A failed trigger read keeps the fire queued. Only a deleted trigger drops it.
func TestDispatchPending_KeepsFireWhenTriggerReadFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		held bool
	}{
		{"database error", errors.New("connection reset by peer"), true},
		{"deadline", context.DeadlineExceeded, true},
		{"deleted trigger", ErrTriggerNotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, deps := newTestService(t)
			svc.repo = unreadableTriggers{deps.repo, tc.err}
			held := svc.DispatchPending(context.Background(), PendingDelivery{ID: "p", TenantID: testTenant, TriggerID: "t", DeliveryID: "d"})
			if held != tc.held {
				t.Errorf("held = %v, want %v", held, tc.held)
			}
		})
	}
}
