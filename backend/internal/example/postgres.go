package example

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// PostgresRepository is the Postgres-backed implementation of Repository.
type PostgresRepository struct {
	pool *storage.Pool
}

// NewPostgresRepository uses the transaction carried by each call's context.
func NewPostgresRepository(pool *storage.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// GetUserByID retrieves a user by id, returning ErrUserNotFound when absent.
func (r *PostgresRepository) GetUserByID(ctx context.Context, id string) (*User, error) {
	const query = `SELECT id, email, created_at FROM users WHERE id = $1`

	var user User
	err := r.pool.QueryRow(ctx, query, id).Scan(&user.ID, &user.Email, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("query user: %w", err)
	}
	return &user, nil
}

const insertUserSQL = `INSERT INTO users (id, email, created_at) VALUES ($1, $2, COALESCE($3, CURRENT_TIMESTAMP))`

// CreateUser inserts a new user, mapping a unique-constraint violation to
// ErrDuplicateKey.
func (r *PostgresRepository) CreateUser(ctx context.Context, user *User) error {
	if _, err := r.pool.Exec(ctx, insertUserSQL, user.ID, user.Email, storage.NullIfZero(user.CreatedAt)); err != nil {
		if isDuplicateKeyError(err) {
			return ErrDuplicateKey
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

// CreateUserWithProfile writes both rows in the same transaction.
func (r *PostgresRepository) CreateUserWithProfile(ctx context.Context, user *User, profile *Profile) error {
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		if err := r.CreateUser(ctx, user); err != nil {
			return err
		}
		const query = `INSERT INTO profiles (user_id, name) VALUES ($1, $2)`
		if _, err := r.pool.Exec(ctx, query, profile.UserID, profile.Name); err != nil {
			return fmt.Errorf("insert profile: %w", err)
		}
		return nil
	})
}

// CreateUsers sends the inserts as a batch on the current transaction.
func (r *PostgresRepository) CreateUsers(ctx context.Context, users []*User) error {
	if len(users) == 0 {
		return nil
	}
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		batch := &pgx.Batch{}
		for _, user := range users {
			batch.Queue(insertUserSQL, user.ID, user.Email, storage.NullIfZero(user.CreatedAt))
		}
		results := tx.SendBatch(ctx, batch)
		defer results.Close()
		for i := range users {
			if _, err := results.Exec(); err != nil {
				if isDuplicateKeyError(err) {
					return fmt.Errorf("batch insert user %d: %w", i, ErrDuplicateKey)
				}
				return fmt.Errorf("batch insert user %d: %w", i, err)
			}
		}
		return nil
	})
}

// isDuplicateKeyError reports whether err is a Postgres unique_violation (23505).
func isDuplicateKeyError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}
