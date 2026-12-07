package agents

import (
	"context"
	"errors"
	"fmt"

	"github.com/runkora/kora/backend/internal/platform/declarative"
)

// errTenantAtRunLimit keeps a run queued because its tenant already has as many runs holding pods as its
// concurrent run limit allows. The run is not refused: it waits for a slot
// (docs/adr/2026-12-07-weighted-fair-run-claiming.md).
var errTenantAtRunLimit = errors.New("tenant is at its concurrent run limit")

// tenantRunSource reports the registry's per-tenant scheduling weight and limits.
type tenantRunSource interface {
	TenantIDs() []string
	TenantWeight(tenantID string) int32
	TenantLimits(tenantID string) (declarative.Limits, bool)
}

// tenantRunStore holds the tenant's concurrent run lock and count at placement.
// The calls join the transaction of the agent lock the scheduler holds.
type tenantRunStore interface {
	// LockTenantRuns takes the tenant's concurrent run lock until the transaction in ctx ends.
	LockTenantRuns(ctx context.Context, tenantID string) error
	// CountTenantLiveRuns counts the tenant's runs that hold a pod, idle runs included.
	CountTenantLiveRuns(ctx context.Context, tenantID string) (int64, error)
	// RecordRunsCrossed records the threshold events that one more run passes.
	RecordRunsCrossed(ctx context.Context, tenantID string, before, ceiling int64) error
}

// SetTenantRuns installs the registry that supplies tenant weights and run limits to the claim, and the
// store that enforces the run limit at placement. Without it every tenant has weight 1 and no limit.
func (s *RunService) SetTenantRuns(src tenantRunSource, store tenantRunStore) {
	s.tenantRuns, s.tenantRunStore = src, store
}

// claimConfigs builds the claim's entry for each tenant that sets a weight or a limit. A tenant with no
// entry, or one the registry does not know, claims at weight 1 with no limit.
func (s *RunService) claimConfigs() []TenantClaimConfig {
	if s.tenantRuns == nil {
		return nil
	}
	var out []TenantClaimConfig
	for _, id := range s.tenantRuns.TenantIDs() {
		weight := s.tenantRuns.TenantWeight(id)
		l, _ := s.tenantRuns.TenantLimits(id)
		if weight == declarative.DefaultTenantWeight && l.ConcurrentRuns == nil {
			continue
		}
		out = append(out, TenantClaimConfig{TenantID: id, Weight: weight, ConcurrentRuns: l.ConcurrentRuns})
	}
	return out
}

// runLimit is the tenant's concurrent run limit, or nil when it sets none or no registry is installed.
func (s *RunService) runLimit(tenantID string) *int64 {
	if s.tenantRuns == nil || s.tenantRunStore == nil {
		return nil
	}
	l, _ := s.tenantRuns.TenantLimits(tenantID)
	if l.ConcurrentRuns == nil {
		return nil
	}
	ceiling := int64(*l.ConcurrentRuns)
	return &ceiling
}

// admitTenantRun runs under the agent lock. It takes the tenant's run lock after it, counts the tenant's
// live runs and returns errTenantAtRunLimit when the count has reached the limit, so the run stays queued.
// It returns the count the run starts from, which recordTenantRun needs, and nil for a tenant without a limit.
func (s *RunService) admitTenantRun(ctx context.Context, tenantID string) (before int64, limit *int64, err error) {
	limit = s.runLimit(tenantID)
	if limit == nil {
		return 0, nil, nil
	}
	if err = s.tenantRunStore.LockTenantRuns(ctx, tenantID); err != nil {
		return 0, nil, err
	}
	before, err = s.tenantRunStore.CountTenantLiveRuns(ctx, tenantID)
	if err != nil {
		return 0, nil, fmt.Errorf("count tenant runs: %w", err)
	}
	if before >= *limit {
		return 0, nil, errTenantAtRunLimit
	}
	return before, limit, nil
}

// recordTenantRun publishes the threshold events of a run that has just started, in the placement
// transaction so they commit with the assignment.
func (s *RunService) recordTenantRun(ctx context.Context, tenantID string, before int64, limit *int64) error {
	if limit == nil {
		return nil
	}
	return s.tenantRunStore.RecordRunsCrossed(ctx, tenantID, before, *limit)
}
