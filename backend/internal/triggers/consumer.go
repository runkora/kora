package triggers

import (
	"context"
	"fmt"
	"sync"
	"time"

	eventsclient "github.com/runkora/kora/backend/internal/platform/clients/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// consumerLockKey names the advisory lock that admits one consumer at a time.
const consumerLockKey = "kora_triggers_event_consumer"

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
	// retry is how long a replica waits to try the lock again, or to reopen a failed stream.
	retry   time.Duration
	stopped chan struct{}
	// whileHeld runs beside the stream only while this replica holds the lock.
	whileHeld []func(ctx context.Context)
}

// WhileHeld runs fn beside the stream while this replica holds the lock. fn
// returns when its context ends. Call it before Start.
func (c *EventConsumer) WhileHeld(fn func(ctx context.Context)) {
	c.whileHeld = append(c.whileHeld, fn)
}

// NewEventConsumer returns a consumer that has not started.
func NewEventConsumer(handler eventHandler, cursor EventCursorStore, stream eventStream, locker sessionLocker, logger logging.Logger) *EventConsumer {
	return &EventConsumer{handler: handler, cursor: cursor, stream: stream, locker: locker, logger: logger, retry: 10 * time.Second, stopped: make(chan struct{})}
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
	held, release, ok, err := c.locker.TryLock(ctx, consumerLockKey)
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
	var running sync.WaitGroup
	for _, fn := range c.whileHeld {
		running.Go(func() { fn(held) })
	}
	// The lock is released only after every whileHeld function has returned.
	defer running.Wait()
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

// handleEventTimeout bounds one event, its calls to other services included. An event cut off is read again.
const handleEventTimeout = 2 * time.Minute

// consume reads the stream from the cursor and advances it after each event's deliveries are recorded.
func (c *EventConsumer) consume(ctx context.Context) error {
	cursorCtx, cancel := context.WithTimeout(ctx, storage.QueryTimeout)
	after, err := c.cursor.EventCursor(cursorCtx)
	cancel()
	if err != nil {
		return err
	}
	return c.stream.Stream(ctx, eventsclient.Query{After: after}, func(rec eventsclient.Record) error {
		eventCtx, handled := context.WithTimeout(ctx, handleEventTimeout)
		defer handled()
		if err := c.handler.HandleEvent(eventCtx, rec.Event); err != nil {
			return fmt.Errorf("handle event %d: %w", rec.Seq, err)
		}
		return c.cursor.AdvanceEventCursor(eventCtx, rec.Seq)
	})
}
