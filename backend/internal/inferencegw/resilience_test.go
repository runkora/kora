package inferencegw

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCircuitRecovery(t *testing.T) {
	var h routeHealth
	k := routeKey{ProviderBedrock, "test", CapabilityChat}
	now := time.Now()
	for range 5 {
		if !h.allow(k, now) {
			t.Fatal("early open")
		}
		h.finish(k, now, &ConnectorError{Retryable: true})
	}
	if h.allow(k, now) {
		t.Fatal("unhealthy route allowed")
	}
	now = now.Add(time.Minute)
	if !h.allow(k, now) || h.allow(k, now) {
		t.Fatal("expected a single probe")
	}
	h.finish(k, now, nil)
	if !h.allow(k, now) {
		t.Fatal("recovery failed")
	}
}

func TestNoRetryAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	_, _, retries, err := retryTargets(ctx, retryTestService(), []RouteTarget{{Provider: ProviderBedrock}}, CapabilityChat, "retry", func(ProviderConnector, RouteTarget) (string, error) {
		calls++
		cancel()
		return "", &ConnectorError{Retryable: true}
	})
	if calls != 1 || retries != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("calls=%d retries=%d err=%v", calls, retries, err)
	}
}

func TestStreamDeadlines(t *testing.T) {
	for _, started := range []bool{true, false} {
		in := make(chan error, 1)
		if started {
			in <- nil
		}
		same := func(e error) error { return e }
		out, err := openStream(t.Context(), ProviderBedrock, 20*time.Millisecond, 20*time.Millisecond, func(context.Context) (<-chan error, error) { return in, nil }, same, same)
		if started {
			if err != nil || <-out != nil {
				t.Fatalf("first event failed %v", err)
			}
			err = <-out
			if _, ok := <-out; ok {
				t.Fatal("extra event after deadline")
			}
		}
		close(in)
		ce, ok := errors.AsType[*ConnectorError](err)
		if !ok || ce.Retryable == started || ce.Code != "UPSTREAM_TIMEOUT" {
			t.Fatalf("started=%v err=%v", started, err)
		}
	}
}
