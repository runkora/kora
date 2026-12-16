package inferencegw

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"sync"
	"time"
)

type routeKey struct {
	provider   ProviderName
	model      string
	capability ModelCapability
}
type breakerState struct {
	failures int
	until    time.Time
	probing  bool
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
	ce, ok := errors.AsType[*ConnectorError](err)
	if !ok || !ce.Retryable || ce.RequestRejected {
		if state.probing {
			state.probing = false
			h.entries[key] = state
		}
		return
	}
	if h.entries == nil {
		h.entries = make(map[routeKey]breakerState)
	}
	if state.failures == 0 && len(h.entries) >= 4096 {
		for k, v := range h.entries {
			if !v.probing && !v.until.After(now) {
				delete(h.entries, k)
				break
			}
		}
		if len(h.entries) >= 4096 {
			return
		}
	}
	state.failures++
	state.probing = false
	if state.failures >= 5 {
		state.until = now.Add(30 * time.Second)
	}
	h.entries[key] = state
}

func backoff(ctx context.Context) error {
	delay := 250*time.Millisecond + rand.N(500*time.Millisecond) // #nosec G404 -- retry jitter only
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return ctx.Err()
	}
}

func streamTimeout(provider ProviderName, retry bool) error {
	return &ConnectorError{Provider: provider, Code: "UPSTREAM_TIMEOUT", Retryable: retry, Underlying: context.DeadlineExceeded}
}

// Keep setup inside the retry boundary. After the first event the caller owns
// the stream. Downstream backpressure must not count as provider inactivity.
func openStream[T any](ctx context.Context, provider ProviderName, first, idle time.Duration, open func(context.Context) (<-chan T, error), eventErr func(T) error, fail func(error) T) (<-chan T, error) {
	upstream, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(first, cancel)
	in, err := open(upstream)
	var head T
	if err == nil {
		select {
		case <-upstream.Done():
			err = upstream.Err()
		case item, ok := <-in:
			if !ok {
				err = io.ErrUnexpectedEOF
			} else {
				head = item
				err = eventErr(item)
			}
		}
	}
	if !timer.Stop() {
		err = streamTimeout(provider, true)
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
	if !ce.Retryable {
		return nil, false
	}
	return ce, false
}

func (s *Service) beginAttempt(ctx context.Context, key routeKey, retry *ConnectorError) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !s.health.allow(key, time.Now()) {
		return &ConnectorError{Provider: key.provider, Code: "CIRCUIT_OPEN", Retryable: true}
	}
	if retry != nil {
		if err := backoff(ctx); err != nil {
			s.health.finish(key, time.Now(), err)
			return err
		}
	}
	return nil
}
