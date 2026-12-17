package policy_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Concurrent first checks for two tenants share one fetch per tenant, and each
// gets its own tenant's allow. A fetch holds until every caller has started its
// check, or 500 ms pass, so callers that do not join a load each fetch.
func TestEvaluator_ConcurrentFirstChecksLoadOnce(t *testing.T) {
	const callers = 20
	bundles := parityBundles(t)
	var fetches atomic.Int32
	var started sync.WaitGroup
	started.Add(callers)
	allStarted := make(chan struct{})
	go func() { started.Wait(); close(allStarted) }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		select {
		case <-allStarted:
		case <-time.After(500 * time.Millisecond):
		}
		_, _ = w.Write(bundles[path.Base(r.URL.Path)])
	}))
	t.Cleanup(srv.Close)
	ev := policy.NewEvaluator(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))

	results := make([]policy.Result, callers)
	var done sync.WaitGroup
	for i := range callers {
		in := policy.CheckInput{
			Claims:       parityClaims([]string{"t1", "t2"}[i%2], token.PrincipalTypeHuman, "user-1", nil),
			ResourceType: "agents", PathSegments: []string{"types"}, Action: "read",
		}
		done.Go(func() {
			started.Done()
			var err error
			if results[i], err = ev.Check(context.Background(), in); err != nil {
				t.Errorf("check %d: %v", i, err)
			}
		})
	}
	done.Wait()

	if got := fetches.Load(); got != 2 {
		t.Errorf("fetches = %d, want one per tenant", got)
	}
	for i, r := range results {
		if !r.Allow {
			t.Errorf("check %d = %+v, want allow", i, r)
		}
	}
}

// A caller's deadline ends its wait on a shared load. The load runs on, and a
// later check uses the bundle it loaded without a second fetch.
func TestEvaluator_DeadlineEndsWaitNotLoad(t *testing.T) {
	bundles := parityBundles(t)
	var fetches atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		<-release
		_, _ = w.Write(bundles["t1"])
	}))
	t.Cleanup(srv.Close)
	ev := policy.NewEvaluator(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	in := policy.CheckInput{
		Claims:       parityClaims("t1", token.PrincipalTypeHuman, "user-1", nil),
		ResourceType: "agents", PathSegments: []string{"types"}, Action: "read",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := ev.Check(ctx, in); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("check past its deadline: err = %v, want %v", err, context.DeadlineExceeded)
	}
	close(release)
	if r, err := ev.Check(context.Background(), in); err != nil || !r.Allow {
		t.Fatalf("check after the load = %+v, %v, want allow", r, err)
	}
	if got := fetches.Load(); got != 1 {
		t.Errorf("fetches = %d, want 1", got)
	}
}
