package example

import (
	"context"
	"errors"
)

var (
	// ErrUserNotFound is returned by the repository when no user matches the id.
	ErrUserNotFound = errors.New("user not found")

	// ErrDuplicateKey is returned by the repository when a unique constraint is
	// violated (e.g. inserting a user whose id already exists).
	ErrDuplicateKey = errors.New("duplicate key violation")
)

// Repository combines the storage capabilities for binary wiring.
// Each consumer declares its own interface alongside the code that uses it.
type Repository interface {
	userStore
	CreateUserWithProfile(ctx context.Context, user *User, profile *Profile) error
	CreateUsers(ctx context.Context, users []*User) error
}
