package koraevents

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg/looptest"
)

// Each loop of kora-events that runs a query on its own goroutine.
func TestPostgres_EventLoopsOutliveSilentServer(t *testing.T) {
	testStore(t)
	loops := map[string]struct {
		deadline time.Duration
		run      func(ctx context.Context, p *pgxpool.Pool, l logging.Logger)
	}{
		"RunRelay": {relayBatchTimeout, func(ctx context.Context, p *pgxpool.Pool, l logging.Logger) {
			RunRelay(ctx, NewPostgres(p), NewListener(p, l), noop.Int64Counter{}, l)
		}},
		"Hub": {storage.QueryTimeout, func(ctx context.Context, p *pgxpool.Pool, l logging.Logger) {
			if err := NewHub(NewPostgres(p), l).Run(ctx, NewListener(p, l)); err != nil {
				t.Error(err)
			}
			<-ctx.Done()
		}},
	}
	for name, loop := range loops {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			looptest.CheckLoopPool(t, loop.deadline, func(ctx context.Context, _ *storage.Pool, raw *pgxpool.Pool, l logging.Logger) {
				loop.run(ctx, raw, l)
			})
		})
	}
}
