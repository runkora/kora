package inferencegw

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/metric"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// ErrRateLimited is a request refused because its tenant sent more requests
// in the current minute than its requestsPerMinute limit allows. The refusal
// is transient: the caller retries after the window ends. It is distinct from
// the client sentinel of the same name in platform/clients/inference.
var ErrRateLimited = errors.New("request rate limit exceeded")

// rateLimitWindow is the fixed window the limiter counts in.
const rateLimitWindow = time.Minute

// rateLimitKeyTTL outlives the window so a counter never expires inside it,
// and still removes the key of every past minute.
const rateLimitKeyTTL = 120

// rateLimitScript counts one request and sets the key's expiry in the same
// step. Running INCR and EXPIRE as two calls could leave a key with no expiry
// when the process stops between them.
const rateLimitScript = `
local n = redis.call('INCR', KEYS[1])
if n == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return n
`

// rateLimitedError carries the limit and the wait of a refusal to the wire
// mapping while still matching ErrRateLimited.
type rateLimitedError struct {
	limit      int32
	retryAfter time.Duration
}

func (e *rateLimitedError) Error() string {
	return fmt.Sprintf("%v: the tenant may make %d requests per minute", ErrRateLimited, e.limit)
}

func (e *rateLimitedError) Unwrap() error { return ErrRateLimited }

// Quiet keeps the response layer from logging the refusal: logRateLimited logs it once per tenant per window.
func (e *rateLimitedError) Quiet() bool { return true }

// requestLimiter counts requests per tenant per minute.
type requestLimiter interface {
	// Allow records one request and reports whether the tenant is within limit.
	// RetryAfter is the time to the next window when the request is refused.
	Allow(ctx context.Context, tenantID string, limit int32, now time.Time) (ok bool, retryAfter time.Duration, err error)
}

// tenantLimitSource reads the limits declared on a tenant. The kora-tenants
// registry implements it.
type tenantLimitSource interface {
	TenantLimits(tenantID string) (declarative.Limits, bool)
}

// rateLimitOps is the one Redis command the limiter runs.
type rateLimitOps interface {
	Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd
}

// RedisRequestLimiter is a fixed one-minute window counter in Redis, shared by
// every gateway replica. A tenant can send up to twice its limit across a
// window boundary; the limit is an approximate ceiling.
//
// Key layout: rl:rpm:{tenant_id}:{unix_minute}.
//
// Redis being unreachable allows the request, as the budget check does: the
// call is skipped while the client reports Redis unavailable, one log line
// marks each change of state, and a counter records every skipped or failed
// check.
type RedisRequestLimiter struct {
	rdb rateLimitOps
	// available reports Redis reachability. Nil means always available.
	available func() bool
	logger    logging.Logger
	// unavailable records the checks that failed open. Nil records nothing.
	unavailable metric.Int64Counter
	// degraded is set while checks fail open, so the log marks transitions only.
	degraded atomic.Bool
}

// NewRedisRequestLimiter builds a limiter on the gateway's Redis client.
func NewRedisRequestLimiter(rc *storage.RedisClient, logger logging.Logger) *RedisRequestLimiter {
	return &RedisRequestLimiter{rdb: rc.Client(), available: rc.Available, logger: logger}
}

func rateLimitKey(tenantID string, now time.Time) string {
	return "rl:rpm:" + tenantID + ":" + strconv.FormatInt(now.Unix()/60, 10)
}

// Allow implements requestLimiter.
func (l *RedisRequestLimiter) Allow(ctx context.Context, tenantID string, limit int32, now time.Time) (bool, time.Duration, error) {
	if l.available != nil && !l.available() {
		l.failOpen(ctx, "redis unavailable", nil)
		return true, 0, nil
	}
	n, err := l.rdb.Eval(ctx, rateLimitScript, []string{rateLimitKey(tenantID, now)}, rateLimitKeyTTL).Int64()
	if err != nil {
		// A cancelled request context is a client that went away, not a Redis fault, so it
		// neither counts as a failed check nor marks the limiter degraded.
		if ctx.Err() != nil {
			return true, 0, fmt.Errorf("count request: %w", err)
		}
		l.failOpen(ctx, "request rate check failed", err)
		return true, 0, fmt.Errorf("count request: %w", err)
	}
	if l.degraded.CompareAndSwap(true, false) {
		l.logger.Info(ctx, "request rate limiting recovered")
	}
	if n <= int64(limit) {
		return true, 0, nil
	}
	return false, untilNextWindow(now), nil
}

// untilNextWindow is the time from now to the next minute boundary.
func untilNextWindow(now time.Time) time.Duration {
	return now.Truncate(rateLimitWindow).Add(rateLimitWindow).Sub(now)
}

// failOpen records one check allowed without a count, and logs the first of a
// run of them.
func (l *RedisRequestLimiter) failOpen(ctx context.Context, reason string, err error) {
	if l.unavailable != nil {
		l.unavailable.Add(ctx, 1)
	}
	if !l.degraded.CompareAndSwap(false, true) {
		return
	}
	fields := []logging.Field{{Key: "reason", Value: reason}}
	if err != nil {
		fields = append(fields, logging.Field{Key: "error", Value: err.Error()})
	}
	l.logger.Warn(ctx, "request rate limiting is not enforced: requests are allowed", fields...)
}

// WithMeter exports a counter of the checks that failed open on meter. The
// Prometheus exporter exposes it as
// kora_inference_gateway_rate_limit_unavailable_total. It carries no tenant
// label: the metrics endpoint is unauthenticated
// (docs/adr/2026-10-06-prometheus-metrics-endpoints.md).
func (l *RedisRequestLimiter) WithMeter(meter metric.Meter) (*RedisRequestLimiter, error) {
	c, err := meter.Int64Counter(
		"kora.inference_gateway.rate_limit_unavailable",
		metric.WithDescription("Request rate checks allowed without a count because Redis was unavailable or failed"),
	)
	if err != nil {
		return nil, fmt.Errorf("create rate limit unavailable counter: %w", err)
	}
	l.unavailable = c
	return l, nil
}

// WithRateLimit enables the per-tenant request rate limit: limits names each
// tenant's requestsPerMinute and limiter counts against it. A tenant with no
// limit is never counted.
func (s *Service) WithRateLimit(limits tenantLimitSource, limiter requestLimiter) *Service {
	s.tenantLimits = limits
	s.limiter = limiter
	return s
}

// checkRateLimit refuses the request when its tenant is over its
// requestsPerMinute limit. A tenant with no limit, a service without a limiter
// and a failed count all allow the request. It runs before checkBudget and
// writes no usage row: a row per refused request would load the component
// that sheds load.
func (s *Service) checkRateLimit(ctx context.Context, p principal) error {
	if s.limiter == nil || s.tenantLimits == nil {
		return nil
	}
	limits, ok := s.tenantLimits.TenantLimits(p.TenantID)
	if !ok || limits.RequestsPerMinute == nil {
		return nil
	}
	limit := *limits.RequestsPerMinute
	now := time.Now()
	allowed, retryAfter, err := s.limiter.Allow(ctx, p.TenantID, limit, now)
	if err != nil {
		// The limiter already logged and counted the failure and allowed the request.
		return nil
	}
	if allowed {
		return nil
	}
	s.metrics.recordRateLimited(ctx)
	s.logRateLimited(ctx, p.TenantID, limit, now)
	return &rateLimitedError{limit: limit, retryAfter: retryAfter}
}

// logRateLimited logs a refusal at most once per tenant per window. The refusal counter carries the
// volume, and a client that retries in a loop would otherwise turn every refused request into a log line
// on the component that is shedding load.
func (s *Service) logRateLimited(ctx context.Context, tenantID string, limit int32, now time.Time) {
	window := now.Truncate(rateLimitWindow).Unix()
	if prev, loaded := s.refusalLogged.Swap(tenantID, window); loaded && prev == window {
		return
	}
	s.logger.Warn(ctx, "request refused by the tenant request rate limit",
		logging.Field{Key: "tenant_id", Value: tenantID},
		logging.Field{Key: "limit", Value: limit},
	)
}
