package probes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/ports"
)

// Check may return an earlier expiry for a successful result, such as
// the certificate's NotAfter. A zero time leaves the regular timeout in place.
type Check func(context.Context) (time.Time, error)

// WithReadiness keeps probe traffic out of the check loop. An HTTP request
// can only read the latest result, never trigger filesystem or API access.
func WithReadiness(ctx context.Context, logger logging.Logger, period time.Duration, check Check, run func(context.Context) error) error {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp4", ":"+strconv.Itoa(ports.WorkloadReadiness))
	if err != nil {
		return fmt.Errorf("bind readiness listener: %w", err)
	}
	failed := false
	return serve(ctx, l, period, func(ctx context.Context) (time.Time, error) {
		expiry, err := check(ctx)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil && !failed {
			logger.Warn(ctx, "readiness check failed", logging.Field{Key: "error", Value: err.Error()})
		}
		failed = err != nil
		return expiry, err
	}, run)
}

func serve(ctx context.Context, l net.Listener, period time.Duration, check Check, run func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &readiness{}
	server := &http.Server{
		Handler: p, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096,
	}
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(l)
		cancel()
	}()
	go p.watch(ctx, period, check)
	err := run(ctx)
	_ = server.Close()
	if e := <-done; !errors.Is(e, http.ErrServerClosed) {
		return fmt.Errorf("serve readiness: %w", e)
	}
	return err
}

type readiness struct {
	until atomic.Pointer[time.Time]
}

func (p *readiness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	until := p.until.Load()
	if r.Method != http.MethodGet || r.URL.Path != "/readyz" || until == nil || !time.Now().Before(*until) {
		http.NotFound(w, r)
	}
}

func (p *readiness) watch(ctx context.Context, period time.Duration, check Check) {
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		p.refresh(ctx, period, check)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (p *readiness) refresh(ctx context.Context, period time.Duration, check Check) {
	// Expire the previous result even when the next check stalls.
	until := time.Now().Add(2 * period)
	ctx, cancel := context.WithTimeout(ctx, period)
	defer cancel()
	expiry, err := check(ctx)
	if err != nil || ctx.Err() != nil {
		p.until.Store(nil)
		return
	}
	if !expiry.IsZero() && expiry.Before(until) {
		until = expiry
	}
	p.until.Store(&until)
}
