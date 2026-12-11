package agents

import (
	"context"
	"errors"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
)

// errTenantAtRunLimit keeps a run queued because its tenant already has as many runs holding pods as its
// concurrent run limit allows. The run is not refused: it waits for a slot
// (docs/adr/2026-12-07-weighted-fair-run-claiming.md).
var errTenantAtRunLimit = errors.New("tenant is at its concurrent run limit")

// tenantRunSource reports the registry's per-tenant scheduling weight and limits.
type tenantRunSource interface {
	limitSource
	// TenantScheduling lists every active tenant's weight and limits from one read.
	TenantScheduling() []declarative.TenantScheduling
	TenantWeight(tenantID string) int32
}

// tenantRunStore holds the tenant's concurrent run lock and count at placement.
// The calls join the transaction of the agent lock the scheduler holds.
type tenantRunStore interface {
	// AdmitTenantRun takes the tenant's concurrent run lock until the transaction in ctx ends, counts the
	// tenant's runs that hold a pod, idle runs included, and returns that count. It returns a
	// *limits.ExceededError when the count has reached max.
	AdmitTenantRun(ctx context.Context, tenantID string, max *int64) (before int64, err error)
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
	for _, t := range s.tenantRuns.TenantScheduling() {
		if t.Weight == declarative.DefaultTenantWeight && t.Limits.ConcurrentRuns == nil {
			continue
		}
		out = append(out, TenantClaimConfig{TenantID: t.ID, Weight: t.Weight, ConcurrentRuns: t.Limits.ConcurrentRuns})
	}
	return out
}

// tenantWeight is the tenant's claim weight, the default when no registry is installed. The release of a
// claim refunds the stride of this weight.
func (s *RunService) tenantWeight(tenantID string) int32 {
	if s.tenantRuns == nil {
		return declarative.DefaultTenantWeight
	}
	return s.tenantRuns.TenantWeight(tenantID)
}

// runLimit is the tenant's concurrent run limit, or nil when it sets none or no run store is installed.
func (s *RunService) runLimit(tenantID string) *int64 {
	if s.tenantRunStore == nil {
		return nil
	}
	return declarative.LimitOf(s.tenantRuns, tenantID, func(l declarative.Limits) *int32 { return l.ConcurrentRuns })
}

// admitTenantRun runs under the agent lock. It takes the tenant's run lock after it, counts the tenant's
// live runs and returns errTenantAtRunLimit when the count has reached the limit, so the run stays queued.
// It returns the count the run starts from, which recordTenantRun needs, and nil for a tenant without a limit.
func (s *RunService) admitTenantRun(ctx context.Context, tenantID string) (before int64, limit *int64, err error) {
	limit = s.runLimit(tenantID)
	if limit == nil {
		return 0, nil, nil
	}
	before, err = s.tenantRunStore.AdmitTenantRun(ctx, tenantID, limit)
	if errors.Is(err, limits.ErrLimitExceeded) {
		return 0, nil, errTenantAtRunLimit
	}
	if err != nil {
		return 0, nil, err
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
