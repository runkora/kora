package skills

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// errRollback rolls back a test transaction so no row reaches a running relay.
var errRollback = errors.New("roll back test rows")

// inRolledBackTx runs fn on a bundle repository inside a transaction that is
// rolled back, for a fresh tenant.
func inRolledBackTx(t *testing.T, fn func(ctx context.Context, r *BundlePostgres, pool *storage.Pool, tenant string)) {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run skill bundle Postgres tests")
	}
	raw, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(raw.Close)
	pool := storage.NewPool(raw)
	err = storage.WithTransaction(context.Background(), pool, func(ctx context.Context, _ pgx.Tx) error {
		fn(ctx, NewBundlePostgres(pool), pool, "test-"+uuid.NewString())
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
}

// outboxTypes lists the tenant's outbox event types in write order.
func outboxTypes(t *testing.T, ctx context.Context, pool *storage.Pool, tenant string) []string {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT type FROM event_outbox WHERE tenant_id = $1 ORDER BY id`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	types, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return types
}

func TestPostgres_BundleWritesRecordEvents(t *testing.T) {
	inRolledBackTx(t, func(ctx context.Context, r *BundlePostgres, pool *storage.Pool, tenant string) {
		created, err := r.CreateBundle(ctx, Bundle{TenantID: tenant, Slug: "review", Name: "Review", Skills: []SkillRef{ref("skills/pdf"), ref("skills/docx")}})
		if err != nil {
			t.Fatal(err)
		}
		if created.Source != declarative.SourceAPI || !slices.Equal(created.Skills, []SkillRef{ref("skills/pdf"), ref("skills/docx")}) {
			t.Errorf("created = %+v, want the skills in order", created)
		}
		if _, err := r.CreateBundle(ctx, Bundle{TenantID: tenant, Slug: "review", Name: "Again", Skills: []SkillRef{}}); !errors.Is(err, ErrBundleExists) {
			t.Errorf("a taken slug = %v, want ErrBundleExists", err)
		}

		rename := func(b *Bundle) error { b.Name = "Reviews"; return nil }
		if _, err := r.UpdateBundle(ctx, tenant, "review", rename); err != nil {
			t.Fatal(err)
		}
		if _, err := r.UpdateBundle(ctx, tenant, "review", rename); err != nil {
			t.Fatal(err)
		}
		refused := errors.New("refused")
		if _, err := r.UpdateBundle(ctx, tenant, "review", func(*Bundle) error { return refused }); !errors.Is(err, refused) {
			t.Errorf("an apply error = %v", err)
		}
		if err := r.DeleteBundle(ctx, tenant, "review"); err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteBundle(ctx, tenant, "review"); !errors.Is(err, ErrBundleNotFound) {
			t.Errorf("a second delete = %v", err)
		}
		want := []string{"skills.bundle.created.v1", "skills.bundle.updated.v1", "skills.bundle.deleted.v1"}
		if got := outboxTypes(t, ctx, pool, tenant); !slices.Equal(got, want) {
			t.Errorf("events = %v, want %v and none from an unchanged update", got, want)
		}
	})
}

// A failed write rolls back with its event.
func TestPostgres_BundleEventCommitsWithTheWrite(t *testing.T) {
	inRolledBackTx(t, func(ctx context.Context, r *BundlePostgres, pool *storage.Pool, tenant string) {
		failed := errors.New("abort")
		err := storage.WithSavepoint(ctx, func(ctx context.Context) error {
			if _, err := r.CreateBundle(ctx, Bundle{TenantID: tenant, Slug: "review", Name: "Review", Skills: []SkillRef{}}); err != nil {
				return err
			}
			return failed
		})
		if !errors.Is(err, failed) {
			t.Fatal(err)
		}
		if _, err := r.GetBundle(ctx, tenant, "review"); !errors.Is(err, ErrBundleNotFound) {
			t.Errorf("bundle after rollback = %v", err)
		}
		if got := outboxTypes(t, ctx, pool, tenant); len(got) != 0 {
			t.Errorf("events after rollback = %v", got)
		}
	})
}

func TestPostgres_DeclaredBundles(t *testing.T) {
	inRolledBackTx(t, func(ctx context.Context, r *BundlePostgres, pool *storage.Pool, tenant string) {
		declared := Bundle{TenantID: tenant, Slug: "gitops", Name: "G", Skills: []SkillRef{ref("skills/pdf")}, ResourceUID: "u1", ResourceGeneration: 1, Repository: "github.com/example-org/gitops"}
		put, err := r.PutDeclaredBundle(ctx, declared)
		if err != nil || put == nil || put.Source != declarative.SourceCRD || put.Repository != declared.Repository {
			t.Fatalf("put = %+v, %v", put, err)
		}
		if _, err := r.UpdateBundle(ctx, tenant, "gitops", func(b *Bundle) error { b.Name = "API edit"; return nil }); !errors.Is(err, declarative.ErrManagedByResource) {
			t.Errorf("API update of a declared bundle = %v", err)
		}
		if err := r.DeleteBundle(ctx, tenant, "gitops"); !errors.Is(err, declarative.ErrManagedByResource) {
			t.Errorf("API delete of a declared bundle = %v", err)
		}
		if _, err := r.CreateBundle(ctx, Bundle{TenantID: tenant, Slug: "gitops", Name: "X", Skills: []SkillRef{}}); !errors.Is(err, ErrBundleExists) {
			t.Errorf("API create of a declared slug = %v", err)
		}

		if _, err := r.CreateBundle(ctx, Bundle{TenantID: tenant, Slug: "api", Name: "A", Skills: []SkillRef{ref("skills/docx"), ref("skills/pdf")}}); err != nil {
			t.Fatal(err)
		}
		if put, err := r.PutDeclaredBundle(ctx, Bundle{TenantID: tenant, Slug: "api", Name: "Declared", Skills: []SkillRef{}, ResourceUID: "u2"}); err != nil || put != nil {
			t.Errorf("declared put over an API bundle = %+v, %v, want nil", put, err)
		}
		if err := r.DeleteDeclaredBundle(ctx, tenant, "api"); err != nil {
			t.Fatal(err)
		}
		if b, err := r.GetBundle(ctx, tenant, "api"); err != nil || b.Name != "A" {
			t.Errorf("API bundle after a declared delete = %+v, %v", b, err)
		}

		listed, err := r.ListDeclaredBundles(ctx, tenant)
		if err != nil || len(listed) != 1 || listed[0].Name != "gitops" || listed[0].UID != "u1" {
			t.Errorf("declared = %+v, %v", listed, err)
		}
		slugs, err := r.BundleSlugs(ctx, tenant)
		if err != nil || !slices.Equal(slugs, []string{"api", "gitops"}) {
			t.Errorf("slugs = %v, %v", slugs, err)
		}

		if err := r.DeleteDeclaredBundle(ctx, tenant, "gitops"); err != nil {
			t.Fatal(err)
		}
		want := []string{"skills.bundle.created.v1", "skills.bundle.created.v1", "skills.bundle.deleted.v1"}
		if got := outboxTypes(t, ctx, pool, tenant); !slices.Equal(got, want) {
			t.Errorf("events = %v, want %v", got, want)
		}
	})
}

func TestPostgres_BundlesBySlug(t *testing.T) {
	inRolledBackTx(t, func(ctx context.Context, r *BundlePostgres, _ *storage.Pool, tenant string) {
		for _, slug := range []string{"a", "b", "c"} {
			if _, err := r.CreateBundle(ctx, Bundle{TenantID: tenant, Slug: slug, Name: slug, Skills: []SkillRef{ref("skills/pdf")}}); err != nil {
				t.Fatal(err)
			}
		}
		slugs := []string{"c", "unknown", "a", "a"}
		got, err := r.BundlesBySlug(ctx, tenant, slugs)
		if err != nil || len(got) != 2 || got[0].Slug != "a" || got[1].Slug != "c" {
			t.Fatalf("bundles = %+v, %v", got, err)
		}
		for _, q := range []struct {
			tenant string
			slugs  []string
		}{{tenant, nil}, {tenant + "-other", slugs}} {
			if rows, err := r.BundlesBySlug(ctx, q.tenant, q.slugs); err != nil || len(rows) != 0 {
				t.Errorf("unexpected bundles: %+v, %v", rows, err)
			}
		}
	})
}
