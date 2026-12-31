// Package looptest checks that a background loop outlives a silent Postgres.
package looptest

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg"
)

// Slack is how long past its deadline a loop may take to send its next query.
const Slack = 10 * time.Second

// CheckLoop runs a loop through the proxy, silences its connections and fails when the loop sends nothing on a
// new connection within deadline and Slack.
func CheckLoop(t *testing.T, deadline time.Duration, run func(ctx context.Context, pool *storage.Pool, l logging.Logger)) {
	t.Helper()
	CheckLoopPool(t, deadline, func(ctx context.Context, pool *storage.Pool, _ *pgxpool.Pool, l logging.Logger) { run(ctx, pool, l) })
}

// CheckLoopPool is CheckLoop for a loop that takes the pgx pool.
func CheckLoopPool(t *testing.T, deadline time.Duration, run func(ctx context.Context, pool *storage.Pool, raw *pgxpool.Pool, l logging.Logger)) {
	t.Helper()
	proxy, pool := silentpg.New(t, 10)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx, storage.NewPool(pool), pool, logging.NewLoggerWithOutput(io.Discard))
	}()
	t.Cleanup(func() {
		proxy.Reset()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the loop did not stop")
		}
	})
	first := int64(0)
	if !silentpg.Eventually(10*time.Second, func() bool { first = proxy.Sent.Load(); return first > 0 }) {
		t.Fatal("the loop sent no query")
	}
	if !silentpg.Eventually(10*time.Second, func() bool { return proxy.Sent.Load() > first }) {
		t.Fatal("the loop did not tick")
	}
	time.Sleep(200 * time.Millisecond)
	proxy.Silence()
	if !silentpg.Eventually(10*time.Second, func() bool { return proxy.Lost.Load() > 0 }) {
		t.Fatal("no query was sent on a silent connection")
	}
	sent, start := proxy.Sent.Load(), time.Now()
	resumed := func() bool { return proxy.Sent.Load() > sent }
	if !silentpg.Eventually(deadline+Slack, resumed) {
		t.Fatalf("no query on a new connection %s after the server went silent", time.Since(start).Round(time.Second))
	}
}
