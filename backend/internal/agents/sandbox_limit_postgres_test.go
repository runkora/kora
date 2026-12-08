package agents

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
)

// Concurrent provisions of one tenant admit exactly the limit. The pods stand in for the
// cluster: each holder counts them and adds one, and only the tenant lock orders the holders.
// The pause between the count and the add is where an unlocked count would overshoot.
func TestPostgres_SandboxLimitLock(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	const attempts, max = 12, 4
	var (
		mu                sync.Mutex
		pods              int64
		admitted, refused atomic.Int32
		wg                sync.WaitGroup
	)
	for range attempts {
		wg.Go(func() {
			err := r.WithSandboxLock(ctx, tenant, func(ctx context.Context) error {
				mu.Lock()
				current := pods
				mu.Unlock()
				if err := limits.Check(limits.ConcurrentSandboxes, max, current); err != nil {
					return err
				}
				time.Sleep(20 * time.Millisecond)
				mu.Lock()
				pods++
				mu.Unlock()
				return r.RecordSandboxCrossed(ctx, tenant, current, max)
			})
			switch {
			case err == nil:
				admitted.Add(1)
			case errors.Is(err, limits.ErrLimitExceeded):
				refused.Add(1)
			default:
				t.Errorf("provision: %v", err)
			}
		})
	}
	wg.Wait()

	if admitted.Load() != max || refused.Load() != attempts-max {
		t.Errorf("admitted %d and refused %d of %d, want %d and %d", admitted.Load(), refused.Load(), attempts, max, attempts-max)
	}
	types, payloads := limitEvents(t, r, tenant)
	levels := make([]int, len(payloads))
	for i, p := range payloads {
		levels[i] = p.Level
		if types[i] != events.LimitThresholdCrossed || p.Limit != limits.ConcurrentSandboxes || p.Max != max {
			t.Errorf("event %d = %s %+v", i, types[i], p)
		}
	}
	// 2 of 4 is 50% and 4 of 4 is both 80% and 100%: the exact count makes each level fire once.
	if !slices.Equal(levels, []int{50, 80, 100}) {
		t.Errorf("threshold levels = %v, want [50 80 100]", levels)
	}

	// The refusal event records once a minute.
	exceeded := &limits.ExceededError{Limit: limits.ConcurrentSandboxes, Max: max, Current: max}
	for range 3 {
		if err := r.RecordLimitExceeded(ctx, tenant, exceeded); err != nil {
			t.Fatal(err)
		}
	}
	if types, _ = limitEvents(t, r, tenant); len(types) != 4 || types[3] != events.LimitExceeded {
		t.Errorf("events = %v, want three thresholds and one exceeded", types)
	}
}
