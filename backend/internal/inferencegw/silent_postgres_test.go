package inferencegw

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg/looptest"
)

type onePrice struct{}

func (onePrice) Fetch(context.Context) ([]ModelPriceEntry, error) {
	return []ModelPriceEntry{{Provider: "silent-test", ModelID: "m"}}, nil
}

func TestPostgres_PricingLoopsOutliveSilentServer(t *testing.T) {
	for name, run := range map[string]func(ctx context.Context, p *pgxpool.Pool, l logging.Logger){
		"DatabasePricingCache": func(ctx context.Context, p *pgxpool.Pool, l logging.Logger) {
			NewDatabasePricingCache(NewPostgresPricingCatalogRepository(p), 50*time.Millisecond, l).Start(ctx)
			<-ctx.Done()
		},
		"PricingSyncWorker": func(ctx context.Context, p *pgxpool.Pool, l logging.Logger) {
			NewPricingSyncWorker(onePrice{}, NewPostgresPricingCatalogRepository(p), 50*time.Millisecond, l).Start(ctx)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			looptest.CheckLoopPool(t, pricingWriteTimeout, func(ctx context.Context, _ *storage.Pool, raw *pgxpool.Pool, l logging.Logger) { run(ctx, raw, l) })
		})
	}
}
