package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const linkStateKeyPrefix = "kora:integration-link:state:"

// linkStateTTL is how long a person has to finish the sign-in.
const linkStateTTL = 10 * time.Minute

// ErrLinkStateNotFound is returned when a link state is absent, expired or
// already taken.
var ErrLinkStateNotFound = errors.New("link state not found or already used")

// LinkState binds a sign-in at the outside system to the person who started it.
type LinkState struct {
	TenantID       string `json:"tenant_id"`
	UserID         string `json:"user_id"`
	Integration    string `json:"integration"`
	IntegrationUID string `json:"integration_uid"`
	ReturnTo       string `json:"return_to"`
}

// RedisLinkStateStore holds link states under kora:integration-link:state:<state>.
type RedisLinkStateStore struct {
	client *goredis.Client
}

// NewRedisLinkStateStore returns the link state store on client.
func NewRedisLinkStateStore(client *goredis.Client) *RedisLinkStateStore {
	return &RedisLinkStateStore{client: client}
}

// Store keeps the state until it is taken or linkStateTTL passes.
func (r *RedisLinkStateStore) Store(ctx context.Context, state string, data LinkState) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal link state: %w", err)
	}
	if err := r.client.Set(ctx, linkStateKeyPrefix+state, raw, linkStateTTL).Err(); err != nil {
		return fmt.Errorf("store link state: %w", err)
	}
	return nil
}

// Take returns the state and deletes it in one step. A state completes one
// callback, whatever the callback's outcome.
func (r *RedisLinkStateStore) Take(ctx context.Context, state string) (LinkState, error) {
	raw, err := r.client.GetDel(ctx, linkStateKeyPrefix+state).Bytes()
	if errors.Is(err, goredis.Nil) {
		return LinkState{}, ErrLinkStateNotFound
	}
	if err != nil {
		return LinkState{}, fmt.Errorf("take link state: %w", err)
	}
	var data LinkState
	if err := json.Unmarshal(raw, &data); err != nil {
		return LinkState{}, fmt.Errorf("unmarshal link state: %w", err)
	}
	return data, nil
}
