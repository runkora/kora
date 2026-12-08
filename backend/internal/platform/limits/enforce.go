package limits

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Lock takes the tenant's lock for the limit until the transaction in ctx ends.
// The lock is transaction scoped, so concurrent creates of one kind in one
// tenant queue behind each other and each sees the rows of the ones before it.
// In a create path it is the first lock taken, ahead of any per-row lock.
func Lock(ctx context.Context, pool *storage.Pool, tenantID, name string) error {
	if _, err := pool.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('limit/' || $1::text || '/' || $2::text))`, tenantID, name); err != nil {
		return fmt.Errorf("lock %s limit: %w", name, err)
	}
	return nil
}

// Check refuses a create when current rows already fill max.
func Check(name string, max, current int64) error {
	if current >= max {
		return &ExceededError{Limit: name, Max: max, Current: current}
	}
	return nil
}

// Admit is the check a create path makes inside its transaction, before the
// insert: it takes the tenant's lock, counts the rows with count and refuses
// when the count has reached max. A nil max is no limit: Admit takes no lock,
// runs no count and returns 0. It returns the count the insert starts from,
// which PublishCrossed needs after the insert.
func Admit(ctx context.Context, pool *storage.Pool, tenantID, name string, max *int64, count func(ctx context.Context) (int64, error)) (int64, error) {
	if max == nil {
		return 0, nil
	}
	if err := Lock(ctx, pool, tenantID, name); err != nil {
		return 0, err
	}
	current, err := count(ctx)
	if err != nil {
		return 0, fmt.Errorf("count %s: %w", name, err)
	}
	return current, Check(name, *max, current)
}

// PublishCrossed records a threshold event for each level that one more row
// passes, in the create transaction so the events commit or roll back with the
// row. before is the count Admit returned. It does nothing without a limit.
func PublishCrossed(ctx context.Context, pool *storage.Pool, tenantID, name string, before int64, max *int64) error {
	if max == nil {
		return nil
	}
	for _, level := range Crossed(before, before+1, *max) {
		err := events.Publish(ctx, pool, events.Event{
			Type: events.LimitThresholdCrossed, Tenant: tenantID, Subject: "limits/" + name,
			Entity: events.LimitPayload{Limit: name, Level: level, Used: before + 1, Max: *max},
		})
		if err != nil {
			return fmt.Errorf("record %s limit threshold: %w", name, err)
		}
	}
	return nil
}

// PublishExceeded records that a limit refused an action. A refusal aborts
// the create transaction, so the caller publishes after it, outside any
// transaction, and the event commits on its own. The key holds the tenant, the
// limit and the UTC minute, so a client that retries a refused create records
// one event a minute.
func PublishExceeded(ctx context.Context, pool *storage.Pool, tenantID string, e *ExceededError, now time.Time) error {
	key := fmt.Sprintf("%s/%s/%s", tenantID, e.Limit, now.UTC().Format("2006-01-02T15:04"))
	err := events.PublishOnce(ctx, pool, key, events.Event{
		Type: events.LimitExceeded, Tenant: tenantID, Subject: "limits/" + e.Limit,
		Entity: events.LimitPayload{Limit: e.Limit, Used: e.Current, Max: e.Max},
	})
	if err != nil {
		return fmt.Errorf("record %s limit refusal: %w", e.Limit, err)
	}
	return nil
}

// Recorder records the event of a refused action. It runs after the refused
// transaction, which rolled back with the refusal.
type Recorder interface {
	RecordLimitExceeded(ctx context.Context, tenantID string, e *ExceededError) error
}

// RecordRefusal records the event when err is a limit refusal and reports
// whether it was one. The refusal stands when the event cannot be written, so
// a failed write logs a warning and nothing more. A nil recorder records
// nothing. The agents, triggers and roles create paths share it.
func RecordRefusal(ctx context.Context, logger logging.Logger, rec Recorder, tenantID string, err error) bool {
	exceeded, ok := errors.AsType[*ExceededError](err)
	if !ok {
		return false
	}
	if rec == nil {
		return true
	}
	if werr := rec.RecordLimitExceeded(ctx, tenantID, exceeded); werr != nil {
		logger.Warn(ctx, "limit.exceeded_event_failed",
			logging.Field{Key: "limit", Value: exceeded.Limit},
			logging.Field{Key: "error", Value: werr.Error()},
		)
	}
	return true
}
