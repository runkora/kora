package api

import (
	"context"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/storage/silentpg/looptest"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
)

type oneTenant struct{}

func (oneTenant) TenantIDs() []string                            { return []string{"silent-test"} }
func (oneTenant) TenantBudget(string) (declarative.Budget, bool) { return declarative.Budget{}, false }
func (oneTenant) Err() error                                     { return nil }

func TestPostgres_TenantBudgetSyncOutlivesSilentServer(t *testing.T) {
	looptest.CheckLoop(t, tenantBudgetSyncTimeout, func(ctx context.Context, p *storage.Pool, l logging.Logger) {
		s := &Service{tenantBudgetRepo: tenantbudget.NewPostgresRepository(p), logger: l}
		for ctx.Err() == nil { // RunTenantBudgets' loop without its fixed 30 s interval
			if err := s.syncTenantBudgets(ctx, oneTenant{}); err != nil {
				l.Error(ctx, "declared tenant budget sync failed", logging.Field{Key: "error", Value: err.Error()})
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}
