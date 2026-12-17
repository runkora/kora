package inferencegw

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestCircuitRecovery(t *testing.T) {
	var h routeHealth
	k := routeKey{provider: ProviderBedrock, model: "test", capability: CapabilityChat}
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
	_, _, retries, err := retryTargets(ctx, retryTestService(), []RouteTarget{{Provider: ProviderBedrock}}, CapabilityChat, "retry", func(context.Context, ProviderConnector, RouteTarget) (string, error) {
		calls++
		cancel()
		return "", &ConnectorError{Retryable: true}
	})
	if calls != 1 || retries != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("calls=%d retries=%d err=%v", calls, retries, err)
	}
}

func TestOpenStreamKeepsReceivedHead(t *testing.T) {
	// Reproduce an event that is ready at the exact point the deadline fires.
	in := make(chan error, 1)
	in <- nil
	close(in)
	same := func(e error) error { return e }
	out, err := openStream(t.Context(), ProviderBedrock, time.Millisecond, time.Second, func(ctx context.Context) (<-chan error, error) {
		<-ctx.Done()
		return in, nil
	}, same, same)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := <-out; !ok || v != nil {
		t.Fatalf("lost first event: %v", v)
	}
	if _, ok := <-out; ok {
		t.Fatal("extra event")
	}
}

func TestFailoverStartsWithFreshRetryState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		s := retryTestService()
		s.router.maxAttemptsPerTarget = 1
		targets := []RouteTarget{{Provider: ProviderBedrock}, {Provider: ProviderVertexAI}}
		calls := 0
		_, used, retries, err := retryTargets(t.Context(), s, targets, CapabilityChat, "retry", func(_ context.Context, _ ProviderConnector, target RouteTarget) (string, error) {
			calls++
			if target.Provider == ProviderBedrock {
				return "", &ConnectorError{Retryable: true}
			}
			return "ok", nil
		})
		if err != nil || calls != 2 || used == nil || used.Provider != ProviderVertexAI || retries != 1 {
			t.Fatalf("calls=%d used=%v retries=%d err=%v", calls, used, retries, err)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("backoff on fresh target: %v", elapsed)
		}
	})
}

func TestCircuitIsolationAndFailover(t *testing.T) {
	s := retryTestService()
	target := RouteTarget{Provider: ProviderBedrock, ModelID: "m"}
	ctx := ctxFromClaims(testClaims("one"))
	k := healthKey(ctx, target, CapabilityChat)
	now := time.Now()
	for range breakerThreshold {
		s.health.finish(k, now, &ConnectorError{Retryable: true})
	}
	if err := s.beginAttempt(ctx, k, nil); !errors.Is(err, errCircuitOpen) {
		t.Fatalf("expected circuit error: %v", err)
	}
	calls := 0
	dispatch := func(_ context.Context, _ ProviderConnector, target RouteTarget) (ProviderName, error) {
		calls++
		return target.Provider, nil
	}
	for _, tc := range []struct {
		tenant string
		want   ProviderName
	}{{"one", ProviderVertexAI}, {"two", ProviderBedrock}} {
		got, _, retries, err := retryTargets(ctxFromClaims(testClaims(tc.tenant)), s, []RouteTarget{target, {Provider: ProviderVertexAI}}, CapabilityChat, "retry", dispatch)
		if err != nil || got != tc.want || retries != 0 {
			t.Fatalf("tenant %s: %v retries=%d err=%v", tc.tenant, got, retries, err)
		}
	}
	if calls != 2 {
		t.Fatalf("dispatched %d attempts", calls)
	}
}

func TestCircuitFailedProbeAndFailureExpiry(t *testing.T) {
	var h routeHealth
	key := routeKey{provider: ProviderBedrock}
	now := time.Now()
	fail := &ConnectorError{Retryable: true}
	for range breakerThreshold {
		h.finish(key, now, fail)
		now = now.Add(failureTTL + time.Second)
	}
	h.finish(key, now, fail)
	if h.entries[key].failures != 1 {
		t.Fatal("old failures still count")
	}
	for range breakerThreshold {
		h.finish(key, now, NewAPINotServedError(ProviderBedrock, "messages"))
	}
	if h.entries[key].failures != 1 {
		t.Fatal("permanent target limitation counted as transient failure")
	}
	for range breakerThreshold - 1 {
		h.finish(key, now, fail)
	}
	now = now.Add(breakerCooldown)
	if !h.allow(key, now) {
		t.Fatal("no probe")
	}
	h.finish(key, now, &ConnectorError{RequestRejected: true})
	if !h.allow(key, now) {
		t.Fatal("probe held by request rejection")
	}
	h.finish(key, now, fail)
	if h.allow(key, now) {
		t.Fatal("failed probe did not reopen")
	}
}

func TestCircuitTableCapacity(t *testing.T) {
	var h routeHealth
	now := time.Now()
	fail := &ConnectorError{Retryable: true}
	for i := range maxHealthEntries {
		k := routeKey{model: strconv.Itoa(i)}
		for range breakerThreshold {
			h.finish(k, now, fail)
		}
	}
	extra := routeKey{model: "extra"}
	h.finish(extra, now, fail)
	if len(h.entries) != maxHealthEntries || h.entries[extra].failures != 0 {
		t.Fatal("evicted an open circuit")
	}
	h.finish(extra, now.Add(breakerCooldown), fail)
	if len(h.entries) != maxHealthEntries || h.entries[extra].failures != 1 {
		t.Fatal("failed to reuse an expired entry")
	}
}

func TestStreamHealthWaitsForDrain(t *testing.T) {
	s := retryTestService()
	ctx := ctxWithClaims(t)
	target := RouteTarget{Provider: ProviderBedrock, ModelID: "m"}
	key := healthKey(ctx, target, CapabilityChat)
	for range breakerThreshold - 1 {
		s.health.finish(key, time.Now(), streamTimeout(ProviderBedrock, false))
	}
	in, used, _, err := retryStream(ctx, s, []RouteTarget{target}, "retry",
		func(context.Context, ProviderConnector, RouteTarget) (<-chan OpenAIStreamResult, error) {
			events := make(chan OpenAIStreamResult, 2)
			events <- OpenAIStreamResult{}
			events <- OpenAIStreamResult{Err: streamTimeout(ProviderBedrock, false)}
			close(events)
			return events, nil
		}, func(e OpenAIStreamResult) error { return e.Err }, func(err error) OpenAIStreamResult { return OpenAIStreamResult{Err: err} })
	if err != nil || used == nil {
		t.Fatalf("failed to open: %v", err)
	}
	_, _, _, _, _, err = drainOpenAIStream(ctx, in, make(chan OpenAIStreamResult, 2))
	s.health.finish(key, time.Now(), err)
	if s.health.allow(key, time.Now()) {
		t.Fatal("stream setup reset prior failures before drain")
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

func TestBufferedDeadlines(t *testing.T) {
	stall := map[string]func(context.Context){
		"buffered":    func(context.Context) {},
		"unopened":    BufferedStreamOpening,
		"accumulated": func(ctx context.Context) { BufferedStreamOpening(ctx); BufferedStreamEvent(ctx) },
	}
	for _, tc := range []struct {
		name  string
		bound time.Duration
		retry bool
	}{{"buffered", time.Hour, true}, {"unopened", firstEventTimeout, true}, {"accumulated", streamIdleTimeout, false}} {
		synctest.Test(t, func(t *testing.T) {
			s := retryTestService().WithBufferedTimeout(time.Hour)
			s.router.maxAttemptsPerTarget = 1
			var failover time.Duration
			start := time.Now()
			call := func(ctx context.Context, _ ProviderConnector, target RouteTarget) (string, error) {
				if target.Provider == ProviderVertexAI {
					failover = time.Since(start)
					return "ok", nil
				}
				stall[tc.name](ctx)
				<-ctx.Done()
				return "", ctx.Err()
			}
			_, _, _, err := retryTargets(t.Context(), s, []RouteTarget{{Provider: ProviderBedrock}}, CapabilityChat, "retry", call)
			if ce, ok := errors.AsType[*ConnectorError](err); !ok || ce.Code != timeoutCode || ce.Retryable != tc.retry || time.Since(start) != tc.bound {
				t.Fatalf("%s: after %v err=%v", tc.name, time.Since(start), err)
			}
			start = time.Now()
			got, _, _, err := retryTargets(t.Context(), s, []RouteTarget{{Provider: ProviderBedrock}, {Provider: ProviderVertexAI}}, CapabilityChat, "retry", call)
			if err != nil || got != "ok" || failover != tc.bound {
				t.Fatalf("%s: failover after %v got=%q err=%v", tc.name, failover, got, err)
			}
		})
	}
}

func TestBufferedDeadlineKeepsRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rejected := &ConnectorError{Code: "INVALID_REQUEST", RequestRejected: true}
		_, err := boundBuffered(t.Context(), ProviderBedrock, time.Minute, func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "", rejected
		})
		if !errors.Is(err, rejected) {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestParallelDisconnectsCancelUpstream(t *testing.T) {
	const clients = 128
	var workers sync.WaitGroup
	defer workers.Wait()
	stopped := make(chan struct{}, clients)
	for range clients {
		workers.Go(func() {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			same := func(e error) error { return e }
			ch, err := openStream(ctx, ProviderBedrock, time.Second, time.Second, func(up context.Context) (<-chan error, error) {
				in := make(chan error, 1)
				in <- nil
				go func() { <-up.Done(); close(in); stopped <- struct{}{} }()
				return in, nil
			}, same, same)
			if err != nil {
				t.Errorf("open: %v", err)
				return
			}
			<-ch
			cancel()
			for range ch {
			}
		})
	}
	timeout := time.After(5 * time.Second)
	for i := range clients {
		select {
		case <-stopped:
		case <-timeout:
			t.Fatalf("only %d streams cancelled", i)
		}
	}
}
