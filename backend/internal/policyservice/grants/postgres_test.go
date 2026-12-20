package grants

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Postgres integration tests for the grants Repository. They run only when
// KORA_TEST_DB_URL points at a database with policy_grants migrated;
// otherwise they skip. Each test isolates itself under a random tenant and
// cleans up on exit.
//
//	KORA_TEST_DB_URL='postgres://kora:kora@localhost:5432/kora_test?sslmode=disable' \
//	  go test ./internal/policyservice/grants/ -run Postgres
func testGrantsRepo(t *testing.T) (Repository, string) {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run grants Postgres integration tests")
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
	tenant := "test-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM policy_grants WHERE tenant_id = $1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM event_outbox WHERE tenant_id = $1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM events WHERE tenant_id = $1`, tenant)
		pool.Close()
	})
	return NewPostgresRepository(storage.NewPool(pool)), tenant
}

func TestPostgres_PurgeScopeFromAll_Grants(t *testing.T) {
	repo, tenant := testGrantsRepo(t)
	ctx := context.Background()

	keep := "keep:scope"
	purge := "purge:scope"

	grantA := &Grant{
		TenantID:      tenant,
		PrincipalType: PrincipalTypeAgent,
		PrincipalID:   "agent:" + uuid.NewString(),
		Scopes:        []string{keep, purge},
	}
	if err := repo.Create(ctx, grantA); err != nil {
		t.Fatalf("Create grant-a: %v", err)
	}

	grantB := &Grant{
		TenantID:      tenant,
		PrincipalType: PrincipalTypeAgent,
		PrincipalID:   "agent:" + uuid.NewString(),
		Scopes:        []string{keep},
	}
	if err := repo.Create(ctx, grantB); err != nil {
		t.Fatalf("Create grant-b: %v", err)
	}

	if err := repo.PurgeScopeFromAll(ctx, purge); err != nil {
		t.Fatalf("PurgeScopeFromAll: %v", err)
	}

	gotA, err := repo.GetByID(ctx, grantA.ID)
	if err != nil {
		t.Fatalf("GetByID grant-a: %v", err)
	}
	if slices.Contains(gotA.Scopes, purge) {
		t.Errorf("grant-a still contains purged scope %q; scopes=%v", purge, gotA.Scopes)
	}
	if !slices.Contains(gotA.Scopes, keep) {
		t.Errorf("grant-a lost scope %q that should be kept; scopes=%v", keep, gotA.Scopes)
	}

	gotB, err := repo.GetByID(ctx, grantB.ID)
	if err != nil {
		t.Fatalf("GetByID grant-b: %v", err)
	}
	if slices.Contains(gotB.Scopes, purge) {
		t.Errorf("grant-b (unaffected row) now contains purged scope")
	}
}

func TestPostgres_UpdateHumanScopesRejectsAgent(t *testing.T) {
	repo, tenant := testGrantsRepo(t)
	ctx := t.Context()
	g := &Grant{TenantID: tenant, PrincipalType: PrincipalTypeAgent, PrincipalID: "agent-1", Scopes: []string{"agents:read"}}
	if err := repo.Create(ctx, g); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateHumanScopes(ctx, g.ID, tenant, g.Scopes, []string{"agents:write"}); !errors.Is(err, ErrGrantNotFound) {
		t.Fatalf("editing an agent grant returned %v, want ErrGrantNotFound", err)
	}
}

func TestPostgres_ConcurrentGrantScopesAndBudget(t *testing.T) {
	repo, tenant := testGrantsRepo(t)
	ctx := t.Context()
	g := &Grant{TenantID: tenant, PrincipalType: PrincipalTypeHuman, PrincipalID: "user-1", Scopes: []string{"agents:read"}}
	if err := repo.Create(ctx, g); err != nil {
		t.Fatal(err)
	}
	next := []string{"agents:write"}
	budget := &BudgetAssignment{LimitUSD: 10, ResetCadence: "monthly"}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		results <- repo.UpdateBudget(ctx, g.ID, tenant, budget)
	}()
	go func() {
		<-start
		_, err := repo.UpdateHumanScopes(ctx, g.ID, tenant, g.Scopes, next)
		results <- err
	}()
	close(start)
	if err := errors.Join(<-results, <-results); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Scopes, next) || got.Budget == nil || *got.Budget != *budget {
		t.Fatalf("concurrent edits lost a change: scopes %v, budget %+v", got.Scopes, got.Budget)
	}
}

func TestPostgres_ListStableGrantPages(t *testing.T) {
	repo, tenant := testGrantsRepo(t)
	ctx := t.Context()
	ids := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}
	slices.Sort(ids)
	// Insert in reverse order with identical sort keys up to the grant ID.
	pool := repo.(*postgresRepository).pool
	_, err := pool.Exec(ctx, `INSERT INTO policy_grants (id,tenant_id,principal_type,principal_id,scopes,created_at)
 SELECT id, $1, 'HUMAN', 'person', '["agents:read"]', NOW()
 FROM unnest($2::text[]) AS id ORDER BY id DESC`, tenant, ids)
	if err != nil {
		t.Fatal(err)
	}
	for offset, want := range ids {
		page, total, err := repo.List(ctx, tenant, "", "", 1, offset)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 1 || total != len(ids) || page[0].ID != want {
			t.Fatalf("offset %d: got %v of %d, want grant %s", offset, page, total, want)
		}
	}
}
