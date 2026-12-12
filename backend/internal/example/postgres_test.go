package example

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Postgres integration tests for the example repository. The example tables
// are not part of the product schema, so cmd/migrate does not create them and
// `make test-postgres` does not run these. They run only when
// KORA_EXAMPLE_TEST_DB_URL points at a database where cmd/example/migrations
// has been applied by hand; otherwise they skip.
//
//	KORA_EXAMPLE_TEST_DB_URL='postgres://kora:kora@localhost:5432/kora?sslmode=disable' \
//	  go test ./internal/example/ -run Postgres
func testRepo(t *testing.T) *PostgresRepository {
	t.Helper()
	dsn := os.Getenv("KORA_EXAMPLE_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_EXAMPLE_TEST_DB_URL to run example Postgres integration tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("database unreachable: %v", err)
	}
	t.Cleanup(pool.Close)
	return NewPostgresRepository(storage.NewPool(pool))
}

func newTestUser() *User {
	id := "user-" + uuid.NewString()
	return &User{ID: id, Email: id + "@example.com"}
}

func TestPostgres_CreateAndGetUser(t *testing.T) {
	r := testRepo(t)
	ctx := context.Background()
	u := newTestUser()
	t.Cleanup(func() { _, _ = r.pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, u.ID) })

	if err := r.CreateUser(ctx, u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	got, err := r.GetUserByID(ctx, u.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if got.Email != u.Email {
		t.Errorf("email round-trip = %q, want %q", got.Email, u.Email)
	}
	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt should be defaulted by the database")
	}

	// A second insert of the same id maps to ErrDuplicateKey.
	if err := r.CreateUser(ctx, u); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("duplicate insert err = %v, want ErrDuplicateKey", err)
	}
}

func TestPostgres_GetUserNotFound(t *testing.T) {
	r := testRepo(t)
	if _, err := r.GetUserByID(context.Background(), "does-not-exist"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("GetUserByID(missing) err = %v, want ErrUserNotFound", err)
	}
}

func TestPostgres_CreateUserWithProfile(t *testing.T) {
	r := testRepo(t)
	ctx := context.Background()
	u := newTestUser()
	p := &Profile{UserID: u.ID, Name: "Ada"}
	t.Cleanup(func() { _, _ = r.pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, u.ID) })

	if err := r.CreateUserWithProfile(ctx, u, p); err != nil {
		t.Fatalf("CreateUserWithProfile: %v", err)
	}
	if _, err := r.GetUserByID(ctx, u.ID); err != nil {
		t.Errorf("user should exist after transactional insert: %v", err)
	}
}

func TestPostgres_WritesJoinOuterTransaction(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	first, second := newTestUser(), newTestUser()
	t.Cleanup(func() {
		_, _ = r.pool.Exec(context.Background(), `DELETE FROM users WHERE id IN ($1, $2)`, first.ID, second.ID)
	})
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		if err := r.CreateUserWithProfile(ctx, first, &Profile{UserID: first.ID, Name: "Ada"}); err != nil {
			return err
		}
		if err := r.CreateUsers(ctx, []*User{second}); err != nil {
			return err
		}
		for _, user := range []*User{first, second} {
			if _, err := r.GetUserByID(ctx, user.ID); err != nil {
				return err
			}
		}
		return ErrUserExists
	})
	if !errors.Is(err, ErrUserExists) {
		t.Fatalf("transaction: %v", err)
	}
	for _, user := range []*User{first, second} {
		if _, err := r.GetUserByID(ctx, user.ID); !errors.Is(err, ErrUserNotFound) {
			t.Errorf("after rollback %s: %v", user.ID, err)
		}
	}
}
