package agents

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// blockingQueue blocks one call until its context ends, as a query on a connection whose server vanished does.
type blockingQueue struct {
	runQueue
	blockClaim, blockReclaim bool
	claims                   int
}

func (q *blockingQueue) ClaimPendingRuns(ctx context.Context, _ int, _ time.Time) ([]Run, error) {
	q.claims++
	if q.blockClaim && q.claims == 1 {
		<-ctx.Done()
	}
	return nil, ctx.Err()
}

func (q *blockingQueue) ReclaimStaleRunClaims(ctx context.Context, _ time.Time) ([]string, error) {
	if q.blockReclaim {
		q.blockReclaim = false
		<-ctx.Done()
	}
	return nil, ctx.Err()
}

func TestScheduler_TicksAfterBlockedQuery(t *testing.T) {
	for name, q := range map[string]*blockingQueue{"claim": {blockClaim: true}, "reclaim": {blockReclaim: true}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &RunService{queue: q, logger: logging.NewLoggerWithOutput(io.Discard)}
				ctx, cancel := context.WithCancel(t.Context())
				s.StartScheduler(ctx)
				time.Sleep(staleRunClaimWindow - startAttemptTimeout) // a slow claim leaves room for its attempt
				synctest.Wait()
				if q.claims < 2 {
					t.Errorf("claims = %d, want the scheduler to tick again", q.claims)
				}
				cancel()
				s.WaitScheduler(context.Background())
			})
		})
	}
}
