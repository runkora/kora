package agents

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// usageRegistry serves the limits of the tenants in it.
type usageRegistry map[string]declarative.Limits

func (r usageRegistry) TenantIDs() []string {
	ids := make([]string, 0, len(r))
	for id := range r {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (r usageRegistry) TenantLimits(id string) (declarative.Limits, bool) {
	l, ok := r[id]
	return l, ok
}

// fakeCounts answers every count from a table keyed by limit name, and fails the names in fail.
type fakeCounts struct {
	mu        sync.Mutex
	n         map[string]int64
	fail      map[string]bool
	namespace string
}

func (f *fakeCounts) answer(name string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail[name] {
		return 0, errors.New("unavailable")
	}
	return f.n[name], nil
}

func (f *fakeCounts) CountTenantAgents(context.Context, string) (int64, error) {
	return f.answer(limits.Agents)
}

func (f *fakeCounts) CountTenantLiveRuns(context.Context, string) (int64, error) {
	return f.answer(limits.ConcurrentRuns)
}

func (f *fakeCounts) CountLiveSandboxes(_ context.Context, namespace string) (int64, error) {
	f.mu.Lock()
	f.namespace = namespace
	f.mu.Unlock()
	return f.answer(limits.ConcurrentSandboxes)
}

func (f *fakeCounts) CountTriggers(context.Context, string) (int64, error) {
	return f.answer(limits.Triggers)
}

func (f *fakeCounts) CountRoles(context.Context, string) (int64, error) {
	return f.answer(limits.Roles)
}

// fakeStatus holds the usage of each KoraTenant and records the patches.
type fakeStatus struct {
	mu      sync.Mutex
	usage   map[string]map[string]limits.Usage
	readErr error
	reads   int
	patches []usagePatch
	patch   error
}

type usagePatch struct {
	tenant string
	set    map[string]limits.Usage
	remove []string
}

func (f *fakeStatus) TenantUsage(_ context.Context, id string) (map[string]limits.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.usage[id], f.readErr
}

func (f *fakeStatus) PatchTenantUsage(_ context.Context, id string, set map[string]limits.Usage, remove []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.patch != nil {
		return f.patch
	}
	f.patches = append(f.patches, usagePatch{id, set, remove})
	if f.usage == nil {
		f.usage = map[string]map[string]limits.Usage{}
	}
	cur := map[string]limits.Usage{}
	for name, u := range f.usage[id] {
		if !slices.Contains(remove, name) {
			cur[name] = u
		}
	}
	maps.Copy(cur, set)
	f.usage[id] = cur
	return nil
}

var usageStart = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

type reporterFixture struct {
	reporter *UsageReporter
	counts   *fakeCounts
	status   *fakeStatus
	now      time.Time
}

func newReporter(t *testing.T, registry usageRegistry) *reporterFixture {
	t.Helper()
	f := &reporterFixture{counts: &fakeCounts{n: map[string]int64{}, fail: map[string]bool{}}, status: &fakeStatus{}, now: usageStart}
	f.reporter = NewUsageReporter(registry, UsageSources{
		Rows: f.counts, Sandboxes: f.counts, Triggers: f.counts, Roles: f.counts,
		Namespace: func(id string) string { return "ns-" + id },
	}, f.status, logging.NewLoggerWithOutput(io.Discard))
	f.reporter.now = func() time.Time { return f.now }
	return f
}

func (f *reporterFixture) pass() { f.reporter.pass(context.Background()) }

func TestUsageReporterWritesEachSetLimit(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {
		Agents: new(int32(10)), Triggers: new(int32(4)), Roles: new(int32(5)),
		ConcurrentRuns: new(int32(20)), ConcurrentSandboxes: new(int32(3)),
	}})
	f.counts.n = map[string]int64{
		limits.Agents: 5, limits.Triggers: 4, limits.Roles: 1, limits.ConcurrentRuns: 17, limits.ConcurrentSandboxes: 0,
	}

	f.pass()

	if len(f.status.patches) != 1 {
		t.Fatalf("patches = %d, want 1", len(f.status.patches))
	}
	want := map[string]limits.Usage{
		limits.Agents:              {Used: 5, Limit: 10, Level: 50, UpdatedAt: usageStart},
		limits.Triggers:            {Used: 4, Limit: 4, Level: 100, UpdatedAt: usageStart},
		limits.Roles:               {Used: 1, Limit: 5, Level: 0, UpdatedAt: usageStart},
		limits.ConcurrentRuns:      {Used: 17, Limit: 20, Level: 80, UpdatedAt: usageStart},
		limits.ConcurrentSandboxes: {Used: 0, Limit: 3, Level: 0, UpdatedAt: usageStart},
	}
	got := f.status.patches[0]
	if got.tenant != "acme" || len(got.remove) != 0 {
		t.Errorf("patch = %+v, want tenant acme and nothing removed", got)
	}
	for name, w := range want {
		if got.set[name] != w {
			t.Errorf("%s = %+v, want %+v", name, got.set[name], w)
		}
	}
	if len(got.set) != len(want) {
		t.Errorf("patched %d entries, want %d", len(got.set), len(want))
	}
	if f.counts.namespace != "ns-acme" {
		t.Errorf("sandbox count read namespace %q, want the tenant's", f.counts.namespace)
	}
}

func TestUsageReporterLeavesRequestsPerMinuteOut(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {RequestsPerMinute: new(int32(60))}})
	f.pass()
	if len(f.status.patches) != 0 {
		t.Errorf("patches = %+v, want none: requests_per_minute has no counter to report", f.status.patches)
	}
}

func TestUsageReporterWritesOnlyOnChangeOrHeartbeat(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
	f.counts.n[limits.Agents] = 2
	f.pass()

	// A pass with nothing changed, inside the minute, writes nothing.
	f.now = f.now.Add(15 * time.Second)
	f.pass()
	f.now = f.now.Add(15 * time.Second)
	f.pass()
	if len(f.status.patches) != 1 {
		t.Fatalf("patches = %d, want 1 while nothing changes", len(f.status.patches))
	}

	// A new count writes at the next pass, below any level change.
	f.counts.n[limits.Agents] = 3
	f.now = f.now.Add(15 * time.Second)
	f.pass()
	if len(f.status.patches) != 2 || f.status.patches[1].set[limits.Agents].Used != 3 {
		t.Fatalf("patches = %+v, want the new count written", f.status.patches)
	}

	// The same value is written again once the minute has passed.
	f.now = f.now.Add(usageHeartbeat - time.Second)
	f.pass()
	if len(f.status.patches) != 2 {
		t.Fatalf("patches = %d, want none before the minute", len(f.status.patches))
	}
	f.now = f.now.Add(time.Second)
	f.pass()
	if len(f.status.patches) != 3 || !f.status.patches[2].set[limits.Agents].UpdatedAt.Equal(f.now) {
		t.Fatalf("patches = %+v, want a heartbeat write with the new time", f.status.patches)
	}
}

func TestUsageReporterWritesALimitChange(t *testing.T) {
	registry := usageRegistry{"acme": {Agents: new(int32(10))}}
	f := newReporter(t, registry)
	f.counts.n[limits.Agents] = 2
	f.pass()

	registry["acme"] = declarative.Limits{Agents: new(int32(4))}
	f.now = f.now.Add(time.Second)
	f.pass()
	if len(f.status.patches) != 2 {
		t.Fatalf("patches = %d, want the new limit written", len(f.status.patches))
	}
	if got := f.status.patches[1].set[limits.Agents]; got.Limit != 4 || got.Level != 50 {
		t.Errorf("entry = %+v, want limit 4 at level 50", got)
	}
}

func TestUsageReporterRemovesKeysOfLimitsNoLongerSet(t *testing.T) {
	registry := usageRegistry{"acme": {Agents: new(int32(10)), Triggers: new(int32(4))}}
	f := newReporter(t, registry)
	f.pass()

	registry["acme"] = declarative.Limits{Agents: new(int32(10))}
	f.now = f.now.Add(time.Second)
	f.pass()
	last := f.status.patches[len(f.status.patches)-1]
	if !slices.Equal(last.remove, []string{limits.Triggers}) {
		t.Fatalf("removed %v, want [triggers]", last.remove)
	}
	if _, kept := f.status.usage["acme"][limits.Triggers]; kept {
		t.Error("the triggers entry is still in the status")
	}

	// With every limit gone the last entry goes too, and the tenant is not read again.
	registry["acme"] = declarative.Limits{}
	f.now = f.now.Add(time.Second)
	f.pass()
	if got := f.status.usage["acme"]; len(got) != 0 {
		t.Errorf("status usage = %+v, want empty", got)
	}
}

func TestUsageReporterLeavesTenantWithoutLimitsAlone(t *testing.T) {
	f := newReporter(t, usageRegistry{"plain": {}})
	f.pass()
	f.pass()
	if len(f.status.patches) != 0 {
		t.Errorf("patches = %+v, want none for a tenant that sets no limit", f.status.patches)
	}
}

// A tenant with no limit and an empty status costs no read within a heartbeat. After it the status is read
// again, so an entry left by a hand edit is removed.
func TestUsageReporterReReadsAnEmptyTenantAfterTheHeartbeat(t *testing.T) {
	f := newReporter(t, usageRegistry{"plain": {}})
	f.pass()
	f.pass()
	if f.status.reads != 1 {
		t.Fatalf("status reads = %d after two passes, want 1", f.status.reads)
	}

	f.status.usage = map[string]map[string]limits.Usage{"plain": {limits.Roles: {Used: 1, Limit: 2, UpdatedAt: usageStart}}}
	f.now = f.now.Add(usageHeartbeat)
	f.pass()
	if f.status.reads != 2 {
		t.Errorf("status reads = %d after the heartbeat, want 2", f.status.reads)
	}
	if len(f.status.patches) != 1 || !slices.Equal(f.status.patches[0].remove, []string{limits.Roles}) {
		t.Errorf("patches = %+v, want the entry the hand edit left removed", f.status.patches)
	}
}

func TestUsageReporterRemovesAStaleEntryOfATenantItHasNotSeen(t *testing.T) {
	// A status written before a restart still names a limit the tenant dropped meanwhile.
	f := newReporter(t, usageRegistry{"acme": {}})
	f.status.usage = map[string]map[string]limits.Usage{"acme": {limits.Roles: {Used: 1, Limit: 2, UpdatedAt: usageStart}}}
	f.pass()
	if len(f.status.patches) != 1 || !slices.Equal(f.status.patches[0].remove, []string{limits.Roles}) {
		t.Fatalf("patches = %+v, want the stale roles entry removed", f.status.patches)
	}
}

func TestUsageReporterFailuresDoNotStopThePass(t *testing.T) {
	registry := usageRegistry{
		"a-broken": {Agents: new(int32(10))},
		"b-ok":     {Agents: new(int32(10))},
	}
	f := newReporter(t, registry)
	f.counts.n[limits.Agents] = 1

	// A status that cannot be read skips that tenant and goes on.
	f.status.readErr = errors.New("api down")
	f.pass()
	if len(f.status.patches) != 0 {
		t.Fatalf("patches = %d, want none while the status cannot be read", len(f.status.patches))
	}
	f.status.readErr = nil

	// A failed patch is logged, and the next tenant is still written.
	f.status.patch = errors.New("forbidden")
	f.pass()
	f.status.patch = nil
	f.pass()
	if len(f.status.patches) != 2 {
		t.Errorf("patches = %d, want both tenants written once the patch works", len(f.status.patches))
	}
}

func TestUsageReporterFailedCountKeepsTheEntry(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10)), Triggers: new(int32(4))}})
	f.counts.n = map[string]int64{limits.Agents: 1, limits.Triggers: 2}
	f.pass()

	f.counts.fail[limits.Triggers] = true
	f.counts.n[limits.Agents] = 6
	f.now = f.now.Add(time.Second)
	f.pass()

	last := f.status.patches[len(f.status.patches)-1]
	if _, wrote := last.set[limits.Triggers]; wrote || len(last.remove) != 0 {
		t.Errorf("patch = %+v, want the triggers entry left as it was", last)
	}
	if f.status.usage["acme"][limits.Triggers].Used != 2 {
		t.Errorf("triggers entry = %+v, want the earlier value kept", f.status.usage["acme"][limits.Triggers])
	}
	if f.status.usage["acme"][limits.Agents].Used != 6 {
		t.Error("the agents count was not written")
	}
}

// slowTriggers never answers until its context ends.
type slowTriggers struct{}

func (slowTriggers) CountTriggers(ctx context.Context, _ string) (int64, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

// A source that does not answer delays only the tenants that wait on it: the others are written in the same
// pass, and the slow tenants fail at the count deadline instead of one after another.
func TestUsageReporterSlowSourceDoesNotDelayOtherTenants(t *testing.T) {
	registry := usageRegistry{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		registry[id] = declarative.Limits{Triggers: new(int32(5))}
	}
	registry["healthy"] = declarative.Limits{Agents: new(int32(5))}
	f := newReporter(t, registry)
	f.counts.n[limits.Agents] = 1
	f.reporter.src.Triggers = slowTriggers{}
	f.reporter.countTimeout = 200 * time.Millisecond

	start := time.Now()
	f.pass()
	elapsed := time.Since(start)

	// Serial reporting would take six deadlines.
	if elapsed > 600*time.Millisecond {
		t.Errorf("pass took %s, want the slow tenants to wait their deadlines at once", elapsed)
	}
	if _, ok := f.status.usage["healthy"][limits.Agents]; !ok {
		t.Errorf("usage = %+v, want the healthy tenant written", f.status.usage)
	}
}
