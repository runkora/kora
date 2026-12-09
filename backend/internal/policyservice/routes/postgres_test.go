package routes

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Postgres integration tests for the route registration table. They run only
// when KORA_TEST_DB_URL points at a migrated database; otherwise they skip.
func testRepo(t *testing.T) (*PostgresRepository, *pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run route registration Postgres integration tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("database unreachable: %v", err)
	}
	prefix := "test-" + uuid.NewString() + "-"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM policy_route_registrations WHERE service LIKE $1`, prefix+"%")
		pool.Close()
	})
	return NewPostgresRepository(storage.NewPool(pool)), pool, prefix
}

// listOwn returns this test's rows in table order.
func listOwn(t *testing.T, repo *PostgresRepository, prefix string) []*Registration {
	t.Helper()
	all, err := repo.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var out []*Registration
	for _, reg := range all {
		if strings.HasPrefix(reg.Service, prefix) {
			out = append(out, reg)
		}
	}
	return out
}

func TestPostgres_UpsertReportsChange(t *testing.T) {
	repo, _, prefix := testRepo(t)
	ctx := context.Background()
	reg := func() *Registration {
		return &Registration{
			Service: prefix + "inference-gateway",
			Routes:  []RouteScope{{PathPrefix: "/v1/chat", Method: "POST", RequiredScope: "inference:invoke"}},
			Scopes:  []ScopeDeclaration{{Scope: "inference:invoke", ResourceType: "inference", Action: "invoke", PathSegments: []string{}}},
		}
	}
	upsert := func(r *Registration) bool {
		t.Helper()
		changed, err := repo.Upsert(ctx, r)
		if err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		return changed
	}

	if !upsert(reg()) {
		t.Error("first registration reported no change")
	}
	if upsert(reg()) {
		t.Error("identical re-registration reported a change")
	}

	withRoute := reg()
	withRoute.Routes = append(withRoute.Routes, RouteScope{PathPrefix: "/v1/models", Method: "GET", AuthenticatedOnly: true})
	if !upsert(withRoute) {
		t.Error("added route reported no change")
	}

	withScope := reg()
	withScope.Routes = withRoute.Routes
	withScope.Scopes[0].PathSegments = []string{"anthropic"}
	if !upsert(withScope) {
		t.Error("changed scope declaration reported no change")
	}

	other := reg()
	other.TenantID = "tenant-1"
	if !upsert(other) {
		t.Error("first registration for a second tenant reported no change")
	}
	noScopes := reg()
	noScopes.Scopes = nil
	if !upsert(noScopes) {
		t.Error("dropped scopes reported no change")
	}
	if upsert(noScopes) {
		t.Error("identical registration without scopes reported a change")
	}
}

// TestPostgres_UpsertReplacesAndOrders covers the replace semantics and the
// service and tenant order every replica compiles in.
func TestPostgres_UpsertReplacesAndOrders(t *testing.T) {
	repo, _, prefix := testRepo(t)
	ctx := context.Background()
	for _, r := range []*Registration{
		{Service: prefix + "b", TenantID: "t2", Routes: []RouteScope{{PathPrefix: "/b-old", Method: "GET", RequiredScope: "b:read"}}},
		{Service: prefix + "b", Routes: []RouteScope{{PathPrefix: "/b", Method: "GET", RequiredScope: "b:read"}}},
		{Service: prefix + "a", Routes: []RouteScope{{PathPrefix: "/a", Method: "GET", RequiredScope: "a:read"}}},
		{Service: prefix + "b", TenantID: "t2", Routes: []RouteScope{{PathPrefix: "/b-new", Method: "GET", RequiredScope: "b:read"}}},
	} {
		if _, err := repo.Upsert(ctx, r); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	}

	got := listOwn(t, repo, prefix)
	var keys []string
	for _, reg := range got {
		keys = append(keys, strings.TrimPrefix(reg.Service, prefix)+"/"+reg.TenantID+reg.Routes[0].PathPrefix)
		if reg.Scopes == nil || reg.RegisteredAt.IsZero() {
			t.Errorf("%s: scopes = %v, registered_at = %v", reg.Service, reg.Scopes, reg.RegisteredAt)
		}
	}
	want := []string{"a//a", "b//b", "b/t2/b-new"}
	if !slices.Equal(keys, want) {
		t.Errorf("rows = %v, want %v", keys, want)
	}
}

func TestPostgres_DeleteStale(t *testing.T) {
	repo, pool, prefix := testRepo(t)
	ctx := context.Background()
	for _, svc := range []string{"stale", "fresh"} {
		if _, err := repo.Upsert(ctx, &Registration{Service: prefix + svc, Routes: []RouteScope{{PathPrefix: "/" + svc, Method: "GET", RequiredScope: "x:read"}}}); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	}
	// stale is 6 minutes behind fresh, the newest of these rows.
	if _, err := pool.Exec(ctx, `UPDATE policy_route_registrations SET last_seen_at = now() - interval '10 minutes' WHERE service = $1`, prefix+"stale"); err != nil {
		t.Fatalf("age row: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE policy_route_registrations SET last_seen_at = now() - interval '4 minutes' WHERE service = $1`, prefix+"fresh"); err != nil {
		t.Fatalf("age row: %v", err)
	}

	deleted, err := repo.DeleteStale(ctx, 5*time.Minute)
	if err != nil {
		t.Fatalf("DeleteStale: %v", err)
	}
	if deleted < 1 {
		t.Errorf("deleted = %d, want at least 1", deleted)
	}
	got := listOwn(t, repo, prefix)
	if len(got) != 1 || got[0].Service != prefix+"fresh" {
		t.Errorf("rows after prune = %+v, want only fresh", got)
	}

	// A re-registration marks the row seen again.
	if _, err := repo.Upsert(ctx, &Registration{Service: prefix + "fresh", Routes: got[0].Routes}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	var age time.Duration
	if err := pool.QueryRow(ctx, `SELECT now() - last_seen_at FROM policy_route_registrations WHERE service = $1`, prefix+"fresh").Scan(&age); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if age > time.Minute {
		t.Errorf("last_seen_at is %v old after a registration", age)
	}
}

// TestPostgres_DeleteStaleKeepsRowsThroughOutage covers a database outage that
// stops every renewal. No row is behind the newest one, so none expires.
func TestPostgres_DeleteStaleKeepsRowsThroughOutage(t *testing.T) {
	repo, pool, prefix := testRepo(t)
	ctx := context.Background()
	var others int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM policy_route_registrations WHERE service NOT LIKE $1`, prefix+"%").Scan(&others); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if others > 0 {
		t.Skip("another test's rows set the newest renewal")
	}
	for _, svc := range []string{"a", "b"} {
		if _, err := repo.Upsert(ctx, &Registration{Service: prefix + svc, Routes: []RouteScope{{PathPrefix: "/" + svc, Method: "GET", RequiredScope: "x:read"}}}); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE policy_route_registrations SET last_seen_at = now() - interval '20 minutes' WHERE service LIKE $1`, prefix+"%"); err != nil {
		t.Fatalf("age rows: %v", err)
	}

	if _, err := repo.DeleteStale(ctx, 5*time.Minute); err != nil {
		t.Fatalf("DeleteStale: %v", err)
	}
	if got := listOwn(t, repo, prefix); len(got) != 2 {
		t.Errorf("rows after an outage = %d, want 2", len(got))
	}
}
