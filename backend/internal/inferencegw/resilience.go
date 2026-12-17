package inferencegw

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"sync"
	"time"
)

const (
	firstEventTimeout = 2 * time.Minute
	streamIdleTimeout = 90 * time.Second
	// DefaultBufferedTimeout matches the Anthropic SDK's ten minute default for
	// non-streaming calls, which refuses longer calls and asks for streaming.
	DefaultBufferedTimeout = 10 * time.Minute
	maxHealthEntries       = 4096
	breakerThreshold       = 5
	breakerCooldown        = 30 * time.Second
	// Allow sequential stalls to count together, even at the first-event deadline.
	failureTTL    = 2 * firstEventTimeout
	minBackoff    = 250 * time.Millisecond
	backoffJitter = 500 * time.Millisecond
	timeoutCode   = "UPSTREAM_TIMEOUT"
)

var errCircuitOpen = errors.New("route circuit open")

type routeKey struct {
	tenant     string
	provider   ProviderName
	model      string
	capability ModelCapability
}
type breakerState struct {
	lastFailure time.Time
	failures    int
	until       time.Time
	probing     bool
}
type routeHealth struct {
	mu      sync.Mutex
	entries map[routeKey]breakerState
}

func (h *routeHealth) allow(key routeKey, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.entries[key]
	if state.probing || state.until.After(now) {
		return false
	}
	if !state.until.IsZero() {
		state.probing = true
		h.entries[key] = state
	}
	return true
}
func transientFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if ce, ok := errors.AsType[*ConnectorError](err); ok {
		// A silence timeout after the first event is a health signal even though
		// restarting the stream would duplicate already delivered output.
		return !ce.RequestRejected && ce.Code != "MODEL_NOT_SUPPORTED" && (ce.Retryable || ce.Code == timeoutCode)
	}
	return errors.Is(err, io.ErrUnexpectedEOF)
}

func (h *routeHealth) finish(key routeKey, now time.Time, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.entries[key]
	if state.until.After(now) {
		return
	}
	if err == nil {
		delete(h.entries, key)
		return
	}
	if !transientFailure(err) {
		if state.probing {
			state.probing = false
			h.entries[key] = state
		}
		return
	}
	if h.entries == nil {
		h.entries = make(map[routeKey]breakerState)
	}
	if state.failures == 0 && len(h.entries) >= maxHealthEntries {
		for k, v := range h.entries {
			if !v.probing && !v.until.After(now) {
				delete(h.entries, k)
				break
			}
		}
		if len(h.entries) >= maxHealthEntries {
			return
		}
	}
	if !state.probing && now.Sub(state.lastFailure) > failureTTL {
		state.failures = 0
	}
	state.lastFailure = now
	state.failures++
	state.probing = false
	if state.failures >= breakerThreshold {
		state.until = now.Add(breakerCooldown)
	}
	h.entries[key] = state
}

func backoff(ctx context.Context) error {
	delay := minBackoff + rand.N(backoffJitter) // #nosec G404 -- retry jitter only
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return ctx.Err()
	}
}

func streamTimeout(provider ProviderName, retry bool) error {
	return &ConnectorError{Provider: provider, Code: timeoutCode, Retryable: retry, Underlying: context.DeadlineExceeded}
}

// Keep setup inside the retry boundary. After the first event the caller owns
// the stream. Downstream backpressure must not count as provider inactivity.
func openStream[T any](ctx context.Context, provider ProviderName, first, idle time.Duration, open func(context.Context) (<-chan T, error), eventErr func(T) error, fail func(error) T) (<-chan T, error) {
	upstream, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(first, cancel)
	in, err := open(upstream)
	var head T
	var received bool
	if err == nil {
		head, received = firstStreamEvent(upstream, in)
	}
	expired := !timer.Stop()
	switch {
	case received:
		err = eventErr(head)
	case expired:
		err = streamTimeout(provider, true)
	case err == nil:
		err = io.ErrUnexpectedEOF
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		cancel()
		if in != nil {
			go drainCancelled(in)
		}
		return nil, err
	}
	out := make(chan T, 1)
	out <- head
	go func() {
		defer drainCancelled(in)
		defer close(out)
		defer cancel()
		forwardStream(ctx, in, out, idle, fail(streamTimeout(provider, false)))
	}()
	return out, nil
}

// Prefer an already available event when the timer and input become ready together.
func firstStreamEvent[T any](ctx context.Context, in <-chan T) (v T, ok bool) {
	select {
	case v, ok = <-in:
	case <-ctx.Done():
		select {
		case v, ok = <-in:
		default:
		}
	}
	return
}

func forwardStream[T any](ctx context.Context, in <-chan T, out chan<- T, idle time.Duration, timeout T) {
	t := time.NewTimer(idle)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			select {
			case out <- timeout:
			case <-ctx.Done():
			}
			return
		case v, ok := <-in:
			if !ok {
				return
			}
			select {
			case out <- v:
			case <-ctx.Done():
				return
			}
			t.Reset(idle)
		}
	}
}

// bufferedDeadline cancels a buffered attempt whose upstream stops answering.
// The overall deadline applies until a connector opens an upstream stream.
type bufferedDeadline struct {
	mu       sync.Mutex
	timer    *time.Timer
	received bool
}

type bufferedDeadlineKey struct{}

// boundBuffered runs one buffered attempt. An expired deadline becomes the
// stream timeout error, retryable only before the first upstream event.
func boundBuffered[T any](ctx context.Context, provider ProviderName, overall time.Duration, call func(context.Context) (T, error)) (T, error) {
	attempt, cancel := context.WithCancel(ctx)
	defer cancel()
	d := &bufferedDeadline{timer: time.AfterFunc(overall, cancel)}
	result, err := call(context.WithValue(attempt, bufferedDeadlineKey{}, d))
	d.mu.Lock()
	expired, received := !d.timer.Stop(), d.received
	d.mu.Unlock()
	// Keep an upstream rejection that lands as the deadline fires.
	if ce, ok := errors.AsType[*ConnectorError](err); ok && ce.RequestRejected {
		return result, err
	}
	if err != nil && expired && ctx.Err() == nil {
		return result, streamTimeout(provider, !received)
	}
	return result, err
}

// BufferedStreamOpening reports that a buffered call is about to open an
// upstream stream. The first-event deadline replaces the overall one.
func BufferedStreamOpening(ctx context.Context) {
	restartDeadline(ctx, firstEventTimeout, false)
}

// BufferedStreamEvent reports an event on that stream and restarts the idle deadline.
func BufferedStreamEvent(ctx context.Context) {
	restartDeadline(ctx, streamIdleTimeout, true)
}

func restartDeadline(ctx context.Context, after time.Duration, event bool) {
	d, ok := ctx.Value(bufferedDeadlineKey{}).(*bufferedDeadline)
	if !ok {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// An event that races the deadline still counts, since the caller may already have accepted it.
	d.received = d.received || event
	if d.timer.Stop() {
		d.timer.Reset(after)
	}
}

// SDK readers may be blocked on a final channel send when the context ends.
func drainCancelled[T any](in <-chan T) {
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case _, ok := <-in:
			if !ok {
				return
			}
		case <-deadline.C:
			return
		}
	}
}

func firstFailure(previous, current error) error {
	if previous != nil {
		return previous
	}
	return current
}

func attemptError(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func retryDecision(err error) (*ConnectorError, bool) {
	ce, ok := errors.AsType[*ConnectorError](err)
	if !ok {
		return nil, errors.Is(err, context.Canceled)
	}
	if ce.RequestRejected {
		return nil, true
	}
	if !ce.Retryable || ce.Code == "MODEL_NOT_SUPPORTED" {
		return nil, false
	}
	return ce, false
}

func (s *Service) beginAttempt(ctx context.Context, key routeKey, retry *ConnectorError) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !s.health.allow(key, time.Now()) {
		return &ConnectorError{Provider: key.provider, Code: "CIRCUIT_OPEN", Retryable: true, Underlying: errCircuitOpen}
	}
	if retry != nil {
		if err := backoff(ctx); err != nil {
			s.health.finish(key, time.Now(), err)
			return err
		}
	}
	return nil
}
