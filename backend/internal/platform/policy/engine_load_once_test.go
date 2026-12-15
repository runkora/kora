package policy_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// lockedBuffer collects log output written from several goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) count(s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), s)
}

// Concurrent first checks for one tenant share one fetch and one compile, and
// all get the same decision. A fetch holds until every caller has fetched or
// 500 ms pass, so callers that do not join the load each fetch.
func TestEvaluator_ConcurrentFirstChecksLoadOnce(t *testing.T) {
	const callers = 20
	bundles := parityBundles(t)
	var fetches atomic.Int32
	allFetching := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fetches.Add(1) == callers {
			close(allFetching)
		}
		select {
		case <-allFetching:
		case <-time.After(500 * time.Millisecond):
		}
		_, _ = w.Write(bundles["t1"])
	}))
	t.Cleanup(srv.Close)
	logs := &lockedBuffer{}
	ev := policy.NewEvaluator(srv.URL, time.Hour, logging.NewLoggerWithOutput(logs))

	in := policy.CheckInput{
		Claims:       parityClaims("t1", token.PrincipalTypeHuman, "user-1", nil),
		ResourceType: "agents", PathSegments: []string{"types"}, Action: "read",
	}
	results := make([]policy.Result, callers)
	var done sync.WaitGroup
	for i := range callers {
		done.Go(func() {
			var err error
			if results[i], err = ev.Check(context.Background(), in); err != nil {
				t.Errorf("check %d: %v", i, err)
			}
		})
	}
	done.Wait()

	if got := fetches.Load(); got != 1 {
		t.Errorf("fetches = %d, want 1", got)
	}
	if got := logs.count("bundle loaded"); got != 1 {
		t.Errorf("compiles = %d, want 1", got)
	}
	for i, r := range results {
		if r != results[0] || !r.Allow {
			t.Errorf("check %d = %+v, want the allow every caller got: %+v", i, r, results[0])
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
