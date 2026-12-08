package agents

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	// usageReportInterval is how often the reporter counts each tenant that sets a limit.
	usageReportInterval = 15 * time.Second
	// usageHeartbeat is the longest a tenant's usage goes unwritten while it holds
	// a limit. A change in a value, a limit or a level is written at the next pass.
	usageHeartbeat = time.Minute
	// usageCountTimeout bounds one count. A source that does not answer in time fails that limit of
	// that tenant for the pass, and the entry keeps its last value.
	usageCountTimeout = 5 * time.Second
	// usageWorkers is how many tenants a pass reports at once, so a slow source delays only the
	// tenants that wait on it.
	usageWorkers = 8
)

// usageTenants lists the tenants and the limits each one sets.
type usageTenants interface {
	TenantIDs() []string
	TenantLimits(tenantID string) (declarative.Limits, bool)
}

// usageRows counts what kora-agents keeps in its own tables.
type usageRows interface {
	CountTenantAgents(ctx context.Context, tenantID string) (int64, error)
	CountTenantLiveRuns(ctx context.Context, tenantID string) (int64, error)
}

// sandboxCounter counts the live sandbox pods of a namespace.
type sandboxCounter interface {
	CountLiveSandboxes(ctx context.Context, namespace string) (int64, error)
}

// triggerCounter reads the tenant's trigger count from kora-triggers.
type triggerCounter interface {
	CountTriggers(ctx context.Context, tenantID string) (int64, error)
}

// roleCounter reads the tenant's role count from policy-service.
type roleCounter interface {
	CountRoles(ctx context.Context, tenantID string) (int64, error)
}

// usageStatus reads and patches the usage in the status of a tenant's KoraTenant.
type usageStatus interface {
	TenantUsage(ctx context.Context, tenantID string) (map[string]limits.Usage, error)
	PatchTenantUsage(ctx context.Context, tenantID string, set map[string]limits.Usage, remove []string) error
}

// UsageSources are the counts the reporter reads. The agents, runs and sandboxes
// come from kora-agents itself, the triggers and roles from the services that own them.
type UsageSources struct {
	Rows      usageRows
	Sandboxes sandboxCounter
	Triggers  triggerCounter
	Roles     roleCounter
	// Namespace maps a tenant id to the namespace of its pods.
	Namespace func(tenantID string) string
}

// UsageReporter is the single writer of status.usage on KoraTenant
// (docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 10).
// For each tenant that sets a count limit it counts the use of the limit and
// merge-patches the entry. It reads the status first, so a restart, a second
// replica or a hand edit never leaves a stale entry behind. The operator
// requeues no reconcile for a status write.
//
// requests_per_minute has no entry. The inference gateway counts it in
// one-minute windows in Redis and keeps no total to read, and the sandbox size
// cap is not a count.
type UsageReporter struct {
	tenants usageTenants
	src     UsageSources
	status  usageStatus
	logger  logging.Logger
	now     func() time.Time
	// countTimeout bounds one count.
	countTimeout time.Duration
	// empty holds when each tenant's status was last read with no usage while the tenant set no limit.
	// A tenant that never sets one costs no read until usageHeartbeat has passed since, and then one
	// read again, so an entry a hand edit or an older writer left in the status is still removed.
	// emptyMu guards it, because a pass reports several tenants at once.
	emptyMu sync.Mutex
	empty   map[string]time.Time
}

// NewUsageReporter builds a reporter. Start runs it.
func NewUsageReporter(tenants usageTenants, src UsageSources, status usageStatus, logger logging.Logger) *UsageReporter {
	return &UsageReporter{tenants: tenants, src: src, status: status, logger: logger, now: time.Now, countTimeout: usageCountTimeout, empty: map[string]time.Time{}}
}

// Start reports every usageReportInterval until ctx ends. It runs a pass at once.
func (u *UsageReporter) Start(ctx context.Context) {
	ticker := time.NewTicker(usageReportInterval)
	defer ticker.Stop()
	for {
		u.pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// pass reports every tenant. A tenant that fails is logged and the pass goes on.
func (u *UsageReporter) pass(ctx context.Context) {
	ids := u.tenants.TenantIDs()
	// A tenant that left the registry is forgotten, so one that returns is read afresh.
	u.emptyMu.Lock()
	for id := range u.empty {
		if !slices.Contains(ids, id) {
			delete(u.empty, id)
		}
	}
	u.emptyMu.Unlock()

	var wg sync.WaitGroup
	slots := make(chan struct{}, usageWorkers)
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := u.report(ctx, id); err != nil {
				u.logger.Warn(ctx, "usage.report_failed",
					logging.Field{Key: "tenant_id", Value: id},
					logging.Field{Key: "error", Value: err.Error()},
				)
			}
		})
	}
	wg.Wait()
}

// reportedLimits returns the ceiling of each limit the tenant sets that has a count.
func reportedLimits(l declarative.Limits) map[string]int64 {
	out := map[string]int64{}
	for name, v := range map[string]*int32{
		limits.Agents:              l.Agents,
		limits.Triggers:            l.Triggers,
		limits.Roles:               l.Roles,
		limits.ConcurrentRuns:      l.ConcurrentRuns,
		limits.ConcurrentSandboxes: l.ConcurrentSandboxes,
	} {
		if v != nil {
			out[name] = int64(*v)
		}
	}
	return out
}

// report brings the usage of one tenant up to date.
func (u *UsageReporter) report(ctx context.Context, tenantID string) error {
	l, _ := u.tenants.TenantLimits(tenantID)
	wanted := reportedLimits(l)
	now := u.now()
	u.emptyMu.Lock()
	checked, seenEmpty := u.empty[tenantID]
	u.emptyMu.Unlock()
	if seenEmpty && len(wanted) == 0 && now.Sub(checked) < usageHeartbeat {
		return nil
	}
	current, err := u.status.TenantUsage(ctx, tenantID)
	if err != nil {
		return err
	}
	u.emptyMu.Lock()
	if len(wanted) == 0 && len(current) == 0 {
		u.empty[tenantID] = now
	} else {
		delete(u.empty, tenantID)
	}
	u.emptyMu.Unlock()

	next := map[string]limits.Usage{}
	for name, ceiling := range wanted {
		countCtx, cancel := context.WithTimeout(ctx, u.countTimeout)
		used, err := u.count(countCtx, tenantID, name)
		cancel()
		if err != nil {
			// The entry keeps its last value until the count answers again.
			u.logger.Warn(ctx, "usage.count_failed",
				logging.Field{Key: "tenant_id", Value: tenantID},
				logging.Field{Key: "limit", Value: name},
				logging.Field{Key: "error", Value: err.Error()},
			)
			continue
		}
		next[name] = limits.Usage{Used: used, Limit: ceiling, Level: limits.Level(used, ceiling), UpdatedAt: now}
	}

	var remove []string
	for name := range current {
		if _, kept := wanted[name]; !kept {
			remove = append(remove, name)
		}
	}
	slices.Sort(remove)

	if len(remove) == 0 && !usageNeedsWrite(current, next, now) {
		return nil
	}
	return u.status.PatchTenantUsage(ctx, tenantID, next, remove)
}

// usageNeedsWrite reports whether next differs from current in a value, a limit or a
// level, or whether an entry has gone usageHeartbeat without a write. An entry that is
// in next and not in current is a change.
func usageNeedsWrite(current, next map[string]limits.Usage, now time.Time) bool {
	for name, n := range next {
		c, ok := current[name]
		if !ok || c.Used != n.Used || c.Limit != n.Limit || c.Level != n.Level || now.Sub(c.UpdatedAt) >= usageHeartbeat {
			return true
		}
	}
	return false
}

// count reads the use of one limit.
func (u *UsageReporter) count(ctx context.Context, tenantID, name string) (int64, error) {
	var (
		n   int64
		err error
	)
	switch name {
	case limits.Agents:
		n, err = u.src.Rows.CountTenantAgents(ctx, tenantID)
	case limits.ConcurrentRuns:
		n, err = u.src.Rows.CountTenantLiveRuns(ctx, tenantID)
	case limits.ConcurrentSandboxes:
		n, err = u.src.Sandboxes.CountLiveSandboxes(ctx, u.src.Namespace(tenantID))
	case limits.Triggers:
		n, err = u.src.Triggers.CountTriggers(ctx, tenantID)
	case limits.Roles:
		n, err = u.src.Roles.CountRoles(ctx, tenantID)
	default:
		return 0, fmt.Errorf("no count for limit %q", name)
	}
	return n, err
}
