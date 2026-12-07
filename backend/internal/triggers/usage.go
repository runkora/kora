package triggers

import (
	"context"
	"fmt"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// TriggerCounter counts a tenant's triggers for the usage endpoint. The count
// is the one the triggers limit admits a create against: every trigger row of
// the tenant, enabled or not.
type TriggerCounter struct {
	pool *storage.Pool
}

// NewTriggerCounter returns a counter over pool.
func NewTriggerCounter(pool *storage.Pool) *TriggerCounter {
	return &TriggerCounter{pool: pool}
}

// Count returns the number of triggers the tenant has.
func (c *TriggerCounter) Count(ctx context.Context, tenantID string) (int64, error) {
	var n int64
	if err := c.pool.QueryRow(ctx, `SELECT count(*) FROM triggers WHERE tenant_id = $1`, tenantID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count triggers: %w", err)
	}
	return n, nil
}
