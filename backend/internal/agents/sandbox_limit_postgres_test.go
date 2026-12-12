package agents

import (
	"context"
	"errors"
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
				return nil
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
	// Admission records no threshold event, whatever level the count reached.
	if types, _ := limitEvents(t, r, tenant); len(types) != 0 {
		t.Errorf("%d limit events after the provisions, want none", len(types))
	}

	// The refusal event records once a minute.
	exceeded := &limits.ExceededError{Limit: limits.ConcurrentSandboxes, Max: max, Current: max}
	for range 3 {
		if err := r.RecordLimitExceeded(ctx, tenant, exceeded); err != nil {
			t.Fatal(err)
		}
	}
	if types, _ := limitEvents(t, r, tenant); len(types) != 1 || types[0] != events.LimitExceeded {
		t.Errorf("events = %v, want one exceeded", types)
	}
}
