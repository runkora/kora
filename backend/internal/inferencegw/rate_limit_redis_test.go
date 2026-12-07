package inferencegw

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// TestRedis_RequestLimiterIsAtomic runs the limiter against a real Redis, so
// the Lua script is exercised rather than a fake of it. It skips unless
// KORA_TEST_REDIS_URL is set, for example against the compose Redis:
//
//	KORA_TEST_REDIS_URL=redis://:kora@localhost:6379/15 go test ./internal/inferencegw -run TestRedis_
//
// CI does not run it.
func TestRedis_RequestLimiterIsAtomic(t *testing.T) {
	url := os.Getenv("KORA_TEST_REDIS_URL")
	if url == "" {
		t.Skip("KORA_TEST_REDIS_URL is not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatalf("parse KORA_TEST_REDIS_URL: %v", err)
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()

	tenant := fmt.Sprintf("test-%d", time.Now().UnixNano())
	now := time.Now()
	key := rateLimitKey(tenant, now)
	t.Cleanup(func() { client.Del(ctx, key) })

	l := &RedisRequestLimiter{rdb: client, logger: logging.NewLoggerWithOutput(io.Discard)}
	const limit, callers = 25, 200
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, _, err := l.Allow(ctx, tenant, limit, now)
			if err != nil {
				t.Errorf("Allow: %v", err)
				return
			}
			if ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != limit {
		t.Errorf("allowed = %d of %d concurrent requests, want exactly %d", got, callers, limit)
	}

	if n, err := client.Get(ctx, key).Int(); err != nil || n != callers {
		t.Errorf("counter = %d, err %v, want %d", n, err, callers)
	}
	ttl, err := client.TTL(ctx, key).Result()
	if err != nil {
		t.Fatal(err)
	}
	if ttl <= 0 || ttl > 120*time.Second {
		t.Errorf("ttl = %v, want in (0, 120s]", ttl)
	}
}
