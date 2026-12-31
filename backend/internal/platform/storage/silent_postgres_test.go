package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/storage/silentpg"
)

// A holder whose server vanished loses its context before another session can hold the same lock for long.
func TestPostgres_SessionLockHolderNoticesSilentServer(t *testing.T) {
	t.Parallel()
	proxy, pool := silentpg.New(t, 4)
	key := "test-" + uuid.NewString()
	ctx, cancel := context.WithCancel(context.Background())
	held, release, ok, err := (&SessionLocker{pool: pool, ping: 100 * time.Millisecond}).TryLock(ctx, key)
	if err != nil || !ok {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	t.Cleanup(func() { proxy.Reset(); cancel(); release() })
	proxy.Silence()
	proxy.EndSessions() // the promoted standby has no session locks
	other := NewSessionLocker(testPool(t))
	var releaseOther func()
	if !silentpg.Eventually(5*time.Second, func() bool {
		_, rel, ok, err := other.TryLock(context.Background(), key)
		if err != nil {
			t.Fatal(err)
		}
		releaseOther = rel
		return ok
	}) {
		t.Fatal("the lock never became free on the server")
	}
	defer releaseOther()
	select {
	case <-held.Done():
	case <-time.After(15 * time.Second):
		t.Errorf("two holders: 15s after another session took the lock, the first holder's context is still open")
	}
}

// Taking the lock on a pooled connection whose server vanished ends with the caller's deadline or its own.
func TestPostgres_SessionLockTryOutlivesSilentServer(t *testing.T) {
	t.Parallel()
	proxy, pool := silentpg.New(t, 4)
	if _, err := pool.Exec(context.Background(), `SELECT 1`); err != nil {
		t.Fatal(err)
	}
	proxy.Silence()
	done := make(chan error, 1)
	go func() {
		_, release, ok, err := NewSessionLocker(pool).TryLock(context.Background(), "test-"+uuid.NewString())
		if ok {
			release()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("TryLock on a dead connection returned no error")
		}
	case <-time.After(15 * time.Second):
		t.Error("TryLock still blocked after 15s")
	}
}

// A transaction ends at its context's deadline although the server vanished while fn ran.
func TestPostgres_TransactionRollbackOnSilentServer(t *testing.T) {
	t.Parallel()
	proxy, pool := silentpg.New(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- WithTransaction(ctx, NewPool(pool), func(ctx context.Context, _ pgx.Tx) error {
			proxy.Silence()
			<-ctx.Done() // such as a Kubernetes call inside the agent lock
			return ctx.Err()
		})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Error("WithTransaction still blocked 14.5s after its context's deadline")
	}
}
