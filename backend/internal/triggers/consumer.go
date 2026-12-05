package triggers

import (
	"context"
	"fmt"
	"time"

	eventsclient "github.com/runkora/kora/backend/internal/platform/clients/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The advisory locks that admit one event trigger consumer and one feedback
// follower at a time. Separate locks let a slow provider hold only feedback.
const (
	consumerLockKey = "kora_triggers_event_consumer"
	followerLockKey = "kora_triggers_feedback_follower"
)

// eventStream is the kora-events internal stream.
type eventStream interface {
	Stream(ctx context.Context, q eventsclient.Query, handle func(eventsclient.Record) error) error
}

// sessionLocker takes a session-level advisory lock. held ends when the lock is lost.
type sessionLocker interface {
	TryLock(ctx context.Context, key string) (held context.Context, release func(), ok bool, err error)
}

// eventHandler records the deliveries of one event.
type eventHandler interface {
	HandleEvent(ctx context.Context, envelope []byte) error
}

// EventConsumer reads the event log from its cursor and fires event triggers.
// One replica consumes at a time, and the others retry for the lock.
type EventConsumer struct {
	handler eventHandler
	cursor  EventCursorStore
	stream  eventStream
	locker  sessionLocker
	logger  logging.Logger
	lockKey string
	// categories limits the stream, and nil reads every event.
	categories []string
	// fromHead starts a consumer with no cursor at the log's current head
	// rather than replaying it.
	fromHead bool
	// retry is how long a replica waits to try the lock again, or to reopen a failed stream.
	retry   time.Duration
	stopped chan struct{}
}

// NewEventConsumer returns a consumer that has not started.
func NewEventConsumer(handler eventHandler, cursor EventCursorStore, stream eventStream, locker sessionLocker, logger logging.Logger) *EventConsumer {
	return &EventConsumer{handler: handler, cursor: cursor, stream: stream, locker: locker, logger: logger,
		lockKey: consumerLockKey, retry: 10 * time.Second, stopped: make(chan struct{})}
}

// NewFeedbackConsumer returns a consumer of run events for the feedback
// follower, with its own lock and cursor. A new cursor starts at the log's
// head: origins exist only for new deliveries, so older run events have none.
func NewFeedbackConsumer(follower *FeedbackFollower, cursor EventCursorStore, stream eventStream, locker sessionLocker, logger logging.Logger) *EventConsumer {
	c := NewEventConsumer(follower, cursor, stream, locker, logger)
	c.lockKey, c.categories, c.fromHead = followerLockKey, []string{"agents.run"}, true
	return c
}

// Start runs the consumer until ctx ends.
func (c *EventConsumer) Start(ctx context.Context) {
	go func() {
		defer close(c.stopped)
		for {
			c.consumeWhileHeld(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(c.retry):
			}
		}
	}()
}

// Wait blocks until the consumer has stopped, its last fan-out included, or ctx ends.
func (c *EventConsumer) Wait(ctx context.Context) {
	select {
	case <-c.stopped:
	case <-ctx.Done():
	}
}

// consumeWhileHeld takes the lock and reads the stream until the lock or ctx is lost.
func (c *EventConsumer) consumeWhileHeld(ctx context.Context) {
	held, release, ok, err := c.locker.TryLock(ctx, c.lockKey)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Error(ctx, "event consumer could not try its lock", logging.Field{Key: "error", Value: err.Error()})
		}
		return
	}
	if !ok {
		return
	}
	defer release()
	c.logger.Info(ctx, "event consumer started")
	for held.Err() == nil {
		// A stream that ended at token expiry reopens after a second. A failed one waits for retry.
		wait := time.Second
		if err := c.consume(held); err != nil && held.Err() == nil {
			c.logger.Error(ctx, "event stream failed", logging.Field{Key: "error", Value: err.Error()})
			wait = c.retry
		}
		select {
		case <-held.Done():
		case <-time.After(wait):
		}
	}
}

// consume reads the stream from the cursor and advances it after each event's deliveries are recorded.
func (c *EventConsumer) consume(ctx context.Context) error {
	after, err := c.cursor.EventCursor(ctx)
	if err != nil {
		return err
	}
	q := eventsclient.Query{After: after, Categories: c.categories, Live: after == 0 && c.fromHead}
	if q.Live {
		// The start position is stored before any event, so a stream that
		// fails before its first event resumes there rather than at a newer head.
		q.Position = func(seq int64) error { return c.cursor.AdvanceEventCursor(ctx, seq) }
	}
	return c.stream.Stream(ctx, q, func(rec eventsclient.Record) error {
		if err := c.handler.HandleEvent(ctx, rec.Event); err != nil {
			return fmt.Errorf("handle event %d: %w", rec.Seq, err)
		}
		return c.cursor.AdvanceEventCursor(ctx, rec.Seq)
	})
}
