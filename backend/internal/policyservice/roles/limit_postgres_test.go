package roles

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
)

// limitEventLevels returns the level of each limit event of a type a tenant recorded, oldest first.
func limitEventLevels(t *testing.T, repo Repository, tenant string, typ events.Type) []int {
	t.Helper()
	rows, err := repo.(*postgresRepository).pool.Query(context.Background(),
		`SELECT COALESCE((envelope->'data'->'entity'->>'level')::int, 0) FROM event_outbox WHERE tenant_id = $1 AND type = $2 ORDER BY id`,
		tenant, string(typ))
	if err != nil {
		t.Fatal(err)
	}
	levels, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		t.Fatal(err)
	}
	return levels
}

func newRole(tenant, role string) *RoleEntry {
	return &RoleEntry{TenantID: tenant, Role: role, Scopes: []string{"agents:read"}}
}

func TestPostgres_RoleLimit(t *testing.T) {
	repo, tenant := testRolesRepo(t)
	ctx := context.Background()
	limit := &Limit{Max: 5, Exclude: []string{"reserved"}}

	// A stored row under an excluded name does not count.
	if err := repo.Upsert(ctx, newRole(tenant, "reserved"), limit); err != nil {
		t.Fatalf("excluded role: %v", err)
	}
	for _, role := range []string{"a", "b", "c", "d", "e"} {
		if err := repo.Upsert(ctx, newRole(tenant, role), limit); err != nil {
			t.Fatalf("create %s below the limit: %v", role, err)
		}
	}
	if got := limitEventLevels(t, repo, tenant, events.LimitThresholdCrossed); !slices.Equal(got, []int{50, 80, 100}) {
		t.Errorf("threshold levels = %v, want [50 80 100]", got)
	}

	err := repo.Upsert(ctx, newRole(tenant, "f"), limit)
	var exceeded *limits.ExceededError
	if !errors.As(err, &exceeded) || exceeded.Limit != limits.Roles || exceeded.Max != 5 || exceeded.Current != 5 {
		t.Fatalf("create at the limit = %v, want ExceededError 5 of 5", err)
	}
	if n, _ := repo.CountByTenant(ctx, tenant, nil); n != 6 {
		t.Errorf("%d rows stored, want 6", n)
	}

	// An update of a stored role is never refused and records no threshold event.
	updated := newRole(tenant, "a")
	updated.Scopes = []string{"agents:read", "runs:read"}
	if err := repo.Upsert(ctx, updated, limit); err != nil {
		t.Errorf("update at the limit: %v", err)
	}
	if got := limitEventLevels(t, repo, tenant, events.LimitThresholdCrossed); len(got) != 3 {
		t.Errorf("%d threshold events after a refusal and an update, want 3", len(got))
	}

	for range 3 {
		if err := repo.RecordLimitExceeded(ctx, tenant, exceeded); err != nil {
			t.Fatalf("RecordLimitExceeded: %v", err)
		}
	}
	if got := limitEventLevels(t, repo, tenant, events.LimitExceeded); len(got) != 1 {
		t.Errorf("%d exceeded events after three refusals, want 1", len(got))
	}

	// A deleted role frees its place, and no limit applies without one.
	if err := repo.Delete(ctx, tenant, "b"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, newRole(tenant, "g"), limit); err != nil {
		t.Errorf("create after a delete: %v", err)
	}
	if err := repo.Upsert(ctx, newRole(tenant, "h"), nil); err != nil {
		t.Errorf("create with no limit: %v", err)
	}
}

func TestPostgres_RoleLimitDeclared(t *testing.T) {
	repo, tenant := testRolesRepo(t)
	ctx := context.Background()
	limit := &Limit{Max: 2}
	declared := func(role, resource string) *RoleEntry {
		e := newRole(tenant, role)
		e.ResourceName, e.ResourceUID = resource, "uid-"+resource
		return e
	}

	if err := repo.UpsertDeclared(ctx, declared("sre", "oncall"), limit); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, newRole(tenant, "eng"), limit); err != nil {
		t.Fatal(err)
	}

	// At the limit a rename replaces the row, so the count stays, and a replace of the same role is no new row.
	if err := repo.UpsertDeclared(ctx, declared("ops", "oncall"), limit); err != nil {
		t.Errorf("rename at the limit: %v", err)
	}
	if err := repo.UpsertDeclared(ctx, declared("ops", "oncall"), limit); err != nil {
		t.Errorf("re-apply at the limit: %v", err)
	}
	if n, _ := repo.CountByTenant(ctx, tenant, nil); n != 2 {
		t.Errorf("%d rows after a rename, want 2", n)
	}

	// A limit lowered below the count does not block a rename, which adds no role.
	if err := repo.UpsertDeclared(ctx, declared("sre", "oncall"), &Limit{Max: 1}); err != nil {
		t.Errorf("rename with the limit below the count: %v", err)
	}
	if n, _ := repo.CountByTenant(ctx, tenant, nil); n != 2 {
		t.Errorf("%d rows after a rename under a lowered limit, want 2", n)
	}

	// A new declared role over the limit is refused and writes nothing.
	err := repo.UpsertDeclared(ctx, declared("audit", "auditors"), limit)
	var exceeded *limits.ExceededError
	if !errors.As(err, &exceeded) || exceeded.Max != 2 || exceeded.Current != 2 {
		t.Fatalf("new declared role at the limit = %v, want ExceededError 2 of 2", err)
	}
	if n, _ := repo.CountByTenant(ctx, tenant, nil); n != 2 {
		t.Errorf("%d rows after a refusal, want 2", n)
	}
}

// Concurrent creates against a limit admit exactly the limit.
func TestPostgres_RoleLimitConcurrentCreates(t *testing.T) {
	repo, tenant := testRolesRepo(t)
	const attempts, max = 16, 5
	var admitted, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			err := repo.Upsert(context.Background(), newRole(tenant, fmt.Sprintf("role-%d", i)), &Limit{Max: max})
			switch {
			case err == nil:
				admitted.Add(1)
			case errors.Is(err, limits.ErrLimitExceeded):
				refused.Add(1)
			default:
				t.Errorf("upsert: %v", err)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != max || refused.Load() != attempts-max {
		t.Errorf("admitted %d and refused %d, want %d and %d", admitted.Load(), refused.Load(), max, attempts-max)
	}
	if n, _ := repo.CountByTenant(context.Background(), tenant, nil); n != max {
		t.Errorf("%d roles stored, want %d", n, max)
	}
	if got := limitEventLevels(t, repo, tenant, events.LimitThresholdCrossed); len(got) != 3 {
		t.Errorf("%d threshold events, want 3", len(got))
	}
}
