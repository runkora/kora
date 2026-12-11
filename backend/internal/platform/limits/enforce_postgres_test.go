package limits

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

func testPool(t *testing.T) *storage.Pool {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run limits Postgres tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return storage.NewPool(pool)
}

// errDiscard rolls back a test transaction so no event reaches a running relay.
var errDiscard = errors.New("discard test rows")

func inDiscardedTx(t *testing.T, pool *storage.Pool, fn func(ctx context.Context)) {
	t.Helper()
	err := storage.WithTransaction(context.Background(), pool, func(ctx context.Context, _ pgx.Tx) error {
		fn(ctx)
		return errDiscard
	})
	if !errors.Is(err, errDiscard) {
		t.Fatal(err)
	}
}

// outboxEvent is an event the transaction in ctx wrote for a tenant: its type, its subject and the level of
// its limit payload, which only a threshold event carries.
type outboxEvent struct {
	Type, Subject string
	Level         *int
}

// outbox lists the tenant's events ordered by type and level.
func outbox(t *testing.T, ctx context.Context, pool *storage.Pool, tenant string) []outboxEvent {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT type, envelope->>'subject', (envelope->'data'->'entity'->>'level')::int
		FROM event_outbox WHERE tenant_id = $1 ORDER BY type, 3`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxEvent
	for rows.Next() {
		var e outboxEvent
		if err := rows.Scan(&e.Type, &e.Subject, &e.Level); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// A nil limit means no limit: Admit takes no lock and runs no count.
func TestPostgres_AdmitWithoutALimitCountsNothing(t *testing.T) {
	pool := testPool(t)
	got, err := Admit(t.Context(), pool, "t-"+uuid.NewString(), Agents, nil, func(context.Context) (int64, error) {
		t.Error("count ran for a tenant without a limit")
		return 0, nil
	})
	if err != nil || got != 0 {
		t.Fatalf("Admit = %d, %v; want 0 and no error", got, err)
	}
}

// Admit returns the count the insert starts from, and refuses once the count has reached the limit.
func TestPostgres_AdmitRefusesAtTheLimit(t *testing.T) {
	pool := testPool(t)
	tenant := "t-" + uuid.NewString()
	for _, tc := range []struct {
		current int64
		refused bool
	}{{0, false}, {2, false}, {3, true}, {5, true}} {
		inDiscardedTx(t, pool, func(ctx context.Context) {
			got, err := Admit(ctx, pool, tenant, Agents, new(int64(3)), func(context.Context) (int64, error) { return tc.current, nil })
			if got != tc.current {
				t.Errorf("count %d: Admit returned %d", tc.current, got)
			}
			exceeded, ok := errors.AsType[*ExceededError](err)
			if ok != tc.refused {
				t.Fatalf("count %d: err = %v, want refused = %v", tc.current, err, tc.refused)
			}
			if ok && (exceeded.Limit != Agents || exceeded.Max != 3 || exceeded.Current != tc.current) {
				t.Errorf("count %d: refusal = %+v", tc.current, exceeded)
			}
		})
	}
}

func TestPostgres_AdmitReportsAFailedCount(t *testing.T) {
	pool := testPool(t)
	boom := errors.New("count failed")
	inDiscardedTx(t, pool, func(ctx context.Context) {
		_, err := Admit(ctx, pool, "t-"+uuid.NewString(), Triggers, new(int64(3)), func(context.Context) (int64, error) { return 0, boom })
		if !errors.Is(err, boom) || errors.Is(err, ErrLimitExceeded) {
			t.Errorf("err = %v, want the count error and no refusal", err)
		}
	})
}

// Admit holds the tenant's lock until its transaction ends, so a second create of the same kind waits for it
// and a create of another kind or tenant does not.
func TestPostgres_AdmitHoldsTheTenantLock(t *testing.T) {
	pool := testPool(t)
	tenant := "t-" + uuid.NewString()
	tryLock := func(tenant, name string) bool {
		var got bool
		err := pool.QueryRow(context.Background(), `SELECT pg_try_advisory_xact_lock(hashtext('limit/' || $1::text || '/' || $2::text))`, tenant, name).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	inDiscardedTx(t, pool, func(ctx context.Context) {
		if _, err := Admit(ctx, pool, tenant, Agents, new(int64(3)), func(context.Context) (int64, error) { return 0, nil }); err != nil {
			t.Fatal(err)
		}
		if tryLock(tenant, Agents) {
			t.Error("another connection took the lock Admit holds")
		}
		if !tryLock(tenant, Triggers) || !tryLock("other-"+tenant, Agents) {
			t.Error("the lock covers another limit or another tenant")
		}
	})
	if !tryLock(tenant, Agents) {
		t.Error("the lock outlived the transaction")
	}
}

// One more row records an event for each level it passes, and none without a limit or without a crossing.
func TestPostgres_PublishCrossedRecordsEachLevelPassed(t *testing.T) {
	pool := testPool(t)
	for _, tc := range []struct {
		name   string
		before int64
		max    *int64
		want   []int
	}{
		{"no limit", 4, nil, nil},
		{"below the first level", 3, new(int64(10)), nil},
		{"passes 50", 4, new(int64(10)), []int{50}},
		{"passes 80", 7, new(int64(10)), []int{80}},
		{"passes 100", 9, new(int64(10)), []int{100}},
		{"passes 50 and 80 and 100 at once", 0, new(int64(1)), []int{50, 80, 100}},
		{"stays at a level", 5, new(int64(10)), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenant := "t-" + uuid.NewString()
			inDiscardedTx(t, pool, func(ctx context.Context) {
				if err := PublishCrossed(ctx, pool, tenant, Agents, tc.before, tc.max); err != nil {
					t.Fatal(err)
				}
				var got []int
				for _, e := range outbox(t, ctx, pool, tenant) {
					if e.Type != "tenant.limit.threshold_crossed.v1" || e.Subject != "limits/agents" || e.Level == nil {
						t.Errorf("event = %+v", e)
						continue
					}
					got = append(got, *e.Level)
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("levels recorded = %v, want %v", got, tc.want)
				}
			})
		})
	}
}

// A refusal records one event for a tenant and limit in a UTC minute, however often the client retries, and
// a later minute or another limit records again.
func TestPostgres_PublishExceededRecordsOncePerMinute(t *testing.T) {
	pool := testPool(t)
	tenant := "t-" + uuid.NewString()
	minute := time.Date(2026, 12, 11, 4, 30, 5, 0, time.UTC)
	inDiscardedTx(t, pool, func(ctx context.Context) {
		agents := &ExceededError{Limit: Agents, Max: 3, Current: 3}
		for _, at := range []time.Time{minute, minute.Add(40 * time.Second), minute.Add(time.Minute)} {
			if err := PublishExceeded(ctx, pool, tenant, agents, at); err != nil {
				t.Fatal(err)
			}
		}
		if got := len(outbox(t, ctx, pool, tenant)); got != 2 {
			t.Fatalf("a refusal repeated in one minute and once in the next recorded %d events, want 2", got)
		}
		if err := PublishExceeded(ctx, pool, tenant, &ExceededError{Limit: Triggers, Max: 3, Current: 3}, minute); err != nil {
			t.Fatal(err)
		}
		events := outbox(t, ctx, pool, tenant)
		if len(events) != 3 || events[0].Type != "tenant.limit.exceeded.v1" {
			t.Errorf("events = %+v, want three tenant.limit.exceeded.v1 events", events)
		}
	})
}
