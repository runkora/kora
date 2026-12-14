package agents

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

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
	// usageStatusTimeout bounds one read or one patch of a KoraTenant status. A hung API call fails that
	// tenant for the pass and frees its worker.
	usageStatusTimeout = 10 * time.Second
	// usageWorkers is how many tenants a pass reports at once, so a slow source delays only the
	// tenants that wait on it.
	usageWorkers = 8
)

// usageTenants lists the tenants and the limits each one sets.
type usageTenants interface {
	TenantIDs() []string
	TenantLimits(tenantID string) (declarative.Limits, bool)
}

// usageStatus reads and patches the usage in the status of a tenant's KoraTenant.
type usageStatus interface {
	TenantUsage(ctx context.Context, tenantID string) (map[string]limits.Usage, error)
	PatchTenantUsage(ctx context.Context, tenantID string, set map[string]limits.Usage, remove []string) error
}

// usageEvents records the threshold event of a limit whose level rose.
type usageEvents interface {
	PublishLimitThreshold(ctx context.Context, tenantID, name string, u limits.Usage) error
}

// UsageReporter is the single writer of status.usage on KoraTenant
// (docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 10).
// For each tenant that sets a count limit it counts the use of the limit and
// merge-patches the entry. It reads the status first, so a restart, a second
// replica or a hand edit never leaves a stale entry behind. The operator
// requeues no reconcile for a status write.
//
// It also publishes tenant.limit.threshold_crossed.v1. After a patch it compares the level of each entry
// with the level the status held before, and records one event for the new level of each entry whose level
// rose. A pass that finds the level unchanged records none, and neither does a heartbeat write or a level that
// falls. The event is best effort: a failed publish is logged and not retried. It arrives up to one pass
// after the use changed, and a use that rises and falls within one pass records none.
//
// requests_per_minute has no entry. The inference gateway counts it in
// one-minute windows in Redis and keeps no total to read, and the sandbox size
// cap is not a count.
type UsageReporter struct {
	tenants usageTenants
	// counters count each limit by name: the agents, runs and sandboxes from kora-agents itself, the
	// triggers and roles from the services that own them.
	counters map[string]limits.Counter
	status   usageStatus
	events   usageEvents
	locker   usageLocker
	logger   logging.Logger
	now      func() time.Time
	// countTimeout bounds one count, and statusTimeout bounds one status read or patch.
	countTimeout, statusTimeout time.Duration
	// empty holds when each tenant's status was last read with no usage while the tenant set no limit.
	// A tenant that never sets one costs no read until usageHeartbeat has passed since, and then one
	// read again, so an entry a hand edit or an older writer left in the status is still removed.
	// emptyMu guards it, because a pass reports several tenants at once.
	emptyMu sync.Mutex
	empty   map[string]time.Time
}

// usageLockKey names the advisory lock that admits one reporting replica at a time.
const usageLockKey = "kora_agents_usage_reporter"

// usageLocker takes a session-level advisory lock. held ends when the lock is lost.
type usageLocker interface {
	TryLock(ctx context.Context, key string) (held context.Context, release func(), ok bool, err error)
}

// NewUsageReporter builds a reporter. Start runs it. A non-nil locker lets one replica report at a time: the
// others wait and take over within a pass interval when the holder's lock is lost. A nil locker reports on
// every call to Start.
func NewUsageReporter(tenants usageTenants, counters map[string]limits.Counter, status usageStatus, events usageEvents, locker usageLocker, logger logging.Logger) *UsageReporter {
	return &UsageReporter{tenants: tenants, counters: counters, status: status, events: events, locker: locker, logger: logger, now: time.Now, countTimeout: usageCountTimeout, statusTimeout: usageStatusTimeout, empty: map[string]time.Time{}}
}

// Start reports every usageReportInterval until ctx ends. A replica that holds the lock runs a pass at once.
// Merge patches of equal values are harmless, so a moment with two writers during a handover costs a repeated
// patch and nothing more.
func (u *UsageReporter) Start(ctx context.Context) {
	if u.locker == nil {
		u.reportWhile(ctx)
		return
	}
	ticker := time.NewTicker(usageReportInterval)
	defer ticker.Stop()
	for {
		u.reportWhileHeld(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reportWhileHeld takes the lock and reports until the lock or ctx is lost. A replica that does not get
// the lock returns and tries again at the next interval.
func (u *UsageReporter) reportWhileHeld(ctx context.Context) {
	held, release, ok, err := u.locker.TryLock(ctx, usageLockKey)
	if err != nil {
		if ctx.Err() == nil {
			u.logger.Warn(ctx, "usage.lock_failed", logging.Field{Key: "error", Value: err.Error()})
		}
		return
	}
	if !ok {
		return
	}
	defer release()
	u.reportWhile(held)
}

// reportWhile runs a pass at once and then one every usageReportInterval until ctx ends.
func (u *UsageReporter) reportWhile(ctx context.Context) {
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
	readCtx, cancelRead := context.WithTimeout(ctx, u.statusTimeout)
	current, err := u.status.TenantUsage(readCtx, tenantID)
	cancelRead()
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

	next := u.countAll(ctx, tenantID, wanted, now)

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
	patchCtx, cancelPatch := context.WithTimeout(ctx, u.statusTimeout)
	defer cancelPatch()
	// A tenant without a KoraTenant, or a cluster without the CRD, has no status to write, so there is nothing to report.
	err = u.status.PatchTenantUsage(patchCtx, tenantID, next, remove)
	if apierrors.IsNotFound(err) || isNoKindMatchError(err) {
		return nil
	}
	if err != nil {
		return err
	}
	u.publishRises(ctx, tenantID, current, next)
	return nil
}

// publishRises records the threshold event of each entry with a limit above 0 whose level is above the level the status held, which is 0
// for an entry the status lacked. It runs after the patch, so a failed patch repeats no event at the next pass.
func (u *UsageReporter) publishRises(ctx context.Context, tenantID string, current, next map[string]limits.Usage) {
	for _, name := range slices.Sorted(maps.Keys(next)) {
		n := next[name]
		// A limit of 0 refuses every create, so its level of 100 is not a rise anyone needs told of.
		if n.Limit <= 0 || n.Level <= current[name].Level {
			continue
		}
		// A stalled events database must not hold a worker, so the publish has the deadline of a status call.
		pubCtx, cancel := context.WithTimeout(ctx, u.statusTimeout)
		err := u.events.PublishLimitThreshold(pubCtx, tenantID, name, n)
		cancel()
		if err != nil {
			u.logger.Warn(ctx, "usage.threshold_event_failed",
				logging.Field{Key: "tenant_id", Value: tenantID},
				logging.Field{Key: "limit", Value: name},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
	}
}

// countAll counts the tenant's limits at the same time, each under its own deadline, so several dead count
// sources cost the tenant one timeout and not one each. A count that fails is logged and left out, and its
// entry keeps its last value until the count answers again.
func (u *UsageReporter) countAll(ctx context.Context, tenantID string, wanted map[string]int64, now time.Time) map[string]limits.Usage {
	var mu sync.Mutex
	next := map[string]limits.Usage{}
	var wg sync.WaitGroup
	for name, ceiling := range wanted {
		wg.Go(func() {
			countCtx, cancel := context.WithTimeout(ctx, u.countTimeout)
			defer cancel()
			used, err := u.count(countCtx, tenantID, name)
			if err != nil {
				u.logger.Warn(ctx, "usage.count_failed",
					logging.Field{Key: "tenant_id", Value: tenantID},
					logging.Field{Key: "limit", Value: name},
					logging.Field{Key: "error", Value: err.Error()},
				)
				return
			}
			mu.Lock()
			next[name] = limits.Usage{Used: used, Limit: ceiling, Level: limits.Level(used, ceiling), UpdatedAt: now}
			mu.Unlock()
		})
	}
	wg.Wait()
	return next
}

// usageNeedsWrite reports whether next differs from current in a value, a limit or a
// level, or whether an entry is due its heartbeat write. The heartbeat is due half a
// pass early: a pass that comes a little before the minute is up would otherwise leave
// the entry for the next one, and the status would go a pass longer than usageHeartbeat
// unwritten. An entry that is in next and not in current is a change.
func usageNeedsWrite(current, next map[string]limits.Usage, now time.Time) bool {
	for name, n := range next {
		c, ok := current[name]
		if !ok || c.Used != n.Used || c.Limit != n.Limit || c.Level != n.Level || now.Sub(c.UpdatedAt) >= usageHeartbeat-usageReportInterval/2 {
			return true
		}
	}
	return false
}

// count reads the use of one limit.
func (u *UsageReporter) count(ctx context.Context, tenantID, name string) (int64, error) {
	count, ok := u.counters[name]
	if !ok {
		return 0, fmt.Errorf("no count for limit %q", name)
	}
	return count(ctx, tenantID)
}
