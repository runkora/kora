package identityproxy

import (
	"context"
	"sync"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Refresher exchanges the workload identity on certificate rotation and
// before the cached token expires. Both paths wait for Envoy to be ready.
type Refresher struct {
	cache      *TokenCache
	exchanger  tokenExchanger
	logger     logging.Logger
	tracer     trace.Tracer
	cfg        Config
	envoyReady <-chan struct{} // closed by Server once Envoy is ready
	svid       svidState
}

// svidState records the pod's SVIDs. A pool pod holds a pool SVID until
// kora-agents binds it to an agent (docs/adr/2026-11-22-agent-cold-tier.md).
// WatchCertificate delivers rotations serially.
type svidState struct {
	once, boundOnce, changeOnce sync.Once
	seen                        chan struct{} // closed on the first SVID
	bound                       chan struct{} // closed on the first SVID that is not a pool SVID
	changed                     chan struct{} // closed when the SPIFFE ID differs from the bound one
	pool                        bool          // the first SVID was a pool SVID, written before seen closes
	boundID                     spiffeid.ID   // the first SPIFFE ID that is not a pool ID
}

// observe records an SVID. pool reports a pool SVID. changed reports a SPIFFE ID
// other than the one the pod was bound to: a pod never serves a second agent.
func (s *svidState) observe(id spiffeid.ID) (pool, changed bool) {
	_, pool = token.PoolNamespace(id.String())
	s.once.Do(func() {
		s.pool = pool
		close(s.seen)
	})
	switch {
	case closedChan(s.bound) && id != s.boundID:
		changed = true
		s.changeOnce.Do(func() { close(s.changed) })
	case !pool:
		s.boundOnce.Do(func() {
			s.boundID = id
			close(s.bound)
		})
	}
	return pool, changed
}

// NewRefresher constructs a Refresher. The envoyReady gate is injected by
// NewServer via the package-internal envoyReady field; tests that do not need
// the gate can leave it nil (exchangeWithBackoff checks for nil before blocking).
func NewRefresher(cache *TokenCache, exchanger tokenExchanger, logger logging.Logger, cfg Config) *Refresher {
	return &Refresher{
		cache:     cache,
		exchanger: exchanger,
		logger:    logger,
		tracer:    otel.Tracer("github.com/runkora/kora/backend/internal/identityproxy"),
		cfg:       cfg,
		svid:      svidState{seen: make(chan struct{}), bound: make(chan struct{}), changed: make(chan struct{})},
	}
}

// awaitPool waits up to timeout for the first SVID and reports whether it is a
// pool SVID. With no SVID by then it reports false, the agent pod's path.
func (r *Refresher) awaitPool(ctx context.Context, timeout time.Duration) bool {
	select {
	case <-r.svid.seen:
	case <-time.After(timeout):
		return false
	case <-ctx.Done():
		return false
	}
	return r.svid.pool
}

// closedChan reports whether ch is closed.
func closedChan(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// awaitBind waits for the first SVID that is not a pool SVID.
func (r *Refresher) awaitBind(ctx context.Context) error {
	select {
	case <-r.svid.bound:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run starts the background poll goroutine. It blocks until ctx is canceled.
// Call this in its own goroutine after the initial token has been cached.
func (r *Refresher) Run(ctx context.Context) {
	ticker := time.NewTicker(r.cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			r.logger.Info(ctx, "refresh goroutine stopping")
			return
		case <-ticker.C:
			if r.cache.IsExpiringSoon(r.cfg.RefreshThreshold) {
				r.logger.Info(ctx, "token expiring soon, proactively re-exchanging")
				r.exchangeWithBackoff(ctx)
			}
		}
	}
}

// exchangeWithBackoff performs an exchange call with exponential backoff.
//
// If envoyReady is non-nil (set by Server.NewServer), it blocks until that
// channel is closed before making the first exchange call. This prevents
// SVID-rotation callbacks that fire during Envoy's startup sequence from
// racing ahead of waitForEnvoy and hitting connection refused.
//
// It stops retrying only when the call succeeds or ctx is canceled.
func (r *Refresher) exchangeWithBackoff(ctx context.Context) {
	ctx, span := r.tracer.Start(ctx, "identityproxy.Refresh",
		trace.WithSpanKind(trace.SpanKindInternal),
	)
	defer span.End()

	// Wait for Envoy to be ready before making any outbound calls.
	// The channel is closed by Server after waitForEnvoy() returns nil.
	// Tests leave envoyReady nil, so the select is skipped entirely.
	if r.envoyReady != nil {
		select {
		case <-r.envoyReady:
			// Envoy is ready — proceed.
		case <-ctx.Done():
			observability.RecordFailure(span, errSpanContextCanceledWaitingForEnvoy, errSpanContextCanceledWaitingForEnvoy)
			return
		}
	}

	attempt := 0
	backoff := r.cfg.BackoffInitial
	for {
		attempt++
		// A pod whose SPIFFE ID changed exchanges no more. The revoked cache drops a token already in flight.
		if closedChan(r.svid.changed) {
			return
		}
		token, expiry, err := r.exchanger.Exchange(ctx)
		if err == nil {
			r.cache.Set(token, expiry)
			span.SetAttributes(observability.TokenRefreshAttemptsKey.Int(attempt))
			span.SetStatus(codes.Ok, "")
			r.logger.Info(ctx, "token cache refreshed via background goroutine")
			return
		}

		span.RecordError(err)
		r.logger.Warn(ctx, "exchange failed, retrying",
			logging.Field{Key: "error", Value: err.Error()},
			logging.Field{Key: "backoff_ms", Value: backoff.Milliseconds()},
		)

		select {
		case <-ctx.Done():
			span.SetAttributes(observability.TokenRefreshAttemptsKey.Int(attempt))
			observability.RecordFailure(span, errSpanContextCanceledDuringRetry, errSpanContextCanceledDuringRetry)
			return
		case <-time.After(backoff):
		}

		backoff *= 2
		if backoff > r.cfg.BackoffMax {
			backoff = r.cfg.BackoffMax
		}
	}
}

// OnSVIDRotation keeps the current token until its replacement arrives.
// A change of identity after binding revokes the token immediately.
func (r *Refresher) OnSVIDRotation(ctx context.Context, id spiffeid.ID) {
	pool, changed := r.svid.observe(id)
	if changed {
		r.cache.Revoke()
		r.logger.Error(ctx, "SPIFFE ID changed after the bind, dropping the token and stopping")
		return
	}
	if pool {
		r.logger.Info(ctx, "pool SVID received, no token until the pod is bound to an agent")
		return
	}
	r.logger.Info(ctx, "SVID rotated — re-exchanging platform token (serving current token until replaced)")
	go r.exchangeWithBackoff(ctx)
}
