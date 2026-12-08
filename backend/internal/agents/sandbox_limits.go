package agents

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// limitSource reports the limits a tenant's KoraTenant sets.
type limitSource interface {
	TenantLimits(tenantID string) (declarative.Limits, bool)
}

// limitRefusals records the event of a refused action. It runs after the refused
// transaction, which rolled back with the refusal.
type limitRefusals interface {
	RecordLimitExceeded(ctx context.Context, tenantID string, e *limits.ExceededError) error
}

// sandboxLimiter holds the tenant's concurrent sandbox limit. The lock is a database
// transaction, and the threshold events publish in transactions of their own.
type sandboxLimiter interface {
	limitRefusals
	// WithSandboxLock runs fn holding the tenant's concurrent sandbox lock until fn returns.
	WithSandboxLock(ctx context.Context, tenantID string, fn func(ctx context.Context) error) error
	// RecordSandboxCrossed records the threshold events that one more sandbox passes.
	RecordSandboxCrossed(ctx context.Context, tenantID string, before, max int64) error
}

// SetTenantLimits installs the source of the tenant's sandbox limits and the store that
// holds the sandbox lock. Without it a sandbox applies no limit.
func (s *RunService) SetTenantLimits(src limitSource, sandboxes sandboxLimiter) {
	s.tenantLimits, s.sandboxLimiter = src, sandboxes
}

// sandboxLimit is the limit ProvisionSandbox holds around the pod create, or nil when the
// tenant sets no concurrent sandbox limit.
func (s *RunService) sandboxLimit(tenantID string) *SandboxLimit {
	if s.tenantLimits == nil || s.sandboxLimiter == nil {
		return nil
	}
	l, _ := s.tenantLimits.TenantLimits(tenantID)
	if l.ConcurrentSandboxes == nil {
		return nil
	}
	return &SandboxLimit{
		Max: int64(*l.ConcurrentSandboxes),
		Guard: func(ctx context.Context, fn func(ctx context.Context) error) error {
			return s.sandboxLimiter.WithSandboxLock(ctx, tenantID, fn)
		},
		Crossed: func(ctx context.Context, before int64) {
			if err := s.sandboxLimiter.RecordSandboxCrossed(ctx, tenantID, before, int64(*l.ConcurrentSandboxes)); err != nil {
				s.logLimitEventFailed(ctx, err)
			}
		},
	}
}

// recordSandboxRefusal records the exceeded event of a provision the limit refused. A refused replacement
// leaves the run its old sandbox, so the environment recorded for the attempt goes back to the one the run
// had. A start that fails after admission keeps the target. The thresholds of a pod the call created are
// recorded by SandboxLimit.Crossed, right after the create. None of it fails the call.
func (s *RunService) recordSandboxRefusal(ctx context.Context, run *Run, limit *SandboxLimit, switching bool, err error) {
	if limit == nil {
		return
	}
	exceeded, ok := errors.AsType[*limits.ExceededError](err)
	if !ok {
		return
	}
	if recorded := s.sandboxLimiter.RecordLimitExceeded(ctx, run.TenantID, exceeded); recorded != nil {
		s.logLimitEventFailed(ctx, recorded)
	}
	if switching {
		s.restoreRunEnvironment(ctx, run)
	}
}

// logLimitEventFailed logs a limit event that could not be recorded.
func (s *RunService) logLimitEventFailed(ctx context.Context, err error) {
	s.logger.Warn(ctx, "limit.event_failed",
		logging.Field{Key: "limit", Value: limits.ConcurrentSandboxes},
		logging.Field{Key: "error", Value: err.Error()},
	)
}

// sandboxSizeRefusal checks the size of the run's next sandbox against the tenant's cap. An
// environment saved before the cap was lowered still refuses here. The install-wide maximum
// was checked when the environment was saved, so only the cap applies.
func (s *RunService) sandboxSizeRefusal(tenantID string, size EnvironmentSize) error {
	if exceeded := exceedsSizeCap(size, sandboxSizeCap(s.tenantLimits, tenantID), EnvironmentSize{}); exceeded != nil {
		return exceeded
	}
	return nil
}

// sandboxSizeCap is the tenant's cap on one sandbox's size, or nil when it sets none.
func sandboxSizeCap(src limitSource, tenantID string) *declarative.SandboxSizeCap {
	if src == nil {
		return nil
	}
	l, _ := src.TenantLimits(tenantID)
	return l.SandboxSize
}

// exceedsSizeCap reports the first dimension of size that is above the tenant's cap, or nil.
// A dimension counts only where the cap is below the install-wide maximum: above it the
// maximum already refuses, so the smaller of the two decides. A value or cap that is not
// a quantity is skipped here, because the size and the install maximum are validated apart.
func exceedsSizeCap(size EnvironmentSize, capped *declarative.SandboxSizeCap, installMax EnvironmentSize) *limits.ExceededError {
	if capped == nil {
		return nil
	}
	for _, d := range []struct {
		name, value, cap, install string
		milli                     bool
	}{
		{"cpu", size.CPU, capped.CPU, installMax.CPU, true},
		{"memory", size.Memory, capped.Memory, installMax.Memory, false},
		{"disk", size.Disk, capped.Disk, installMax.Disk, false},
	} {
		if d.cap == "" {
			continue
		}
		value, err := resource.ParseQuantity(d.value)
		if err != nil {
			continue
		}
		limit, err := resource.ParseQuantity(d.cap)
		if err != nil {
			continue
		}
		if install, err := resource.ParseQuantity(d.install); err == nil && limit.Cmp(install) >= 0 {
			continue
		}
		if value.Cmp(limit) <= 0 {
			continue
		}
		e := &limits.ExceededError{Limit: limits.SandboxSize, Dimension: d.name, MaxText: d.cap, CurrentText: d.value}
		if d.milli {
			e.Max, e.Current = limit.MilliValue(), value.MilliValue()
		} else {
			e.Max, e.Current = limit.Value(), value.Value()
		}
		return e
	}
	return nil
}
