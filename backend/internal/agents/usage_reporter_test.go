package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/limits/limitstest"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// usageRegistry is the registry fake the limit tests share.
type usageRegistry = limitstest.Limits

// fakeCounts answers every count from a table keyed by limit name, and fails the names in fail.
type fakeCounts struct {
	mu     sync.Mutex
	n      map[string]int64
	fail   map[string]bool
	tenant string
}

func (f *fakeCounts) answer(name string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail[name] {
		return 0, errors.New("unavailable")
	}
	return f.n[name], nil
}

// counters answers each limit from the fake and notes the tenant it was asked about.
func (f *fakeCounts) counters() map[string]limits.Counter {
	out := map[string]limits.Counter{}
	for _, name := range []string{limits.Agents, limits.ConcurrentRuns, limits.ConcurrentSandboxes, limits.Triggers, limits.Roles} {
		out[name] = func(_ context.Context, tenantID string) (int64, error) {
			f.mu.Lock()
			f.tenant = tenantID
			f.mu.Unlock()
			return f.answer(name)
		}
	}
	return out
}

// fakeStatus holds the usage of each KoraTenant and records the patches.
type fakeStatus struct {
	mu      sync.Mutex
	usage   map[string]map[string]limits.Usage
	readErr error
	reads   int
	patches []usagePatch
	patch   error
	// failOnly limits readErr and patch to one tenant when it is set.
	failOnly string
	// readBlock and patchBlock make a call wait until its context ends, as a hung API call does.
	readBlock, patchBlock bool
}

type usagePatch struct {
	tenant string
	set    map[string]limits.Usage
	remove []string
}

func (f *fakeStatus) TenantUsage(ctx context.Context, id string) (map[string]limits.Usage, error) {
	f.mu.Lock()
	f.reads++
	block := f.readBlock
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOnly != "" && f.failOnly != id {
		return f.usage[id], nil
	}
	return f.usage[id], f.readErr
}

func (f *fakeStatus) PatchTenantUsage(ctx context.Context, id string, set map[string]limits.Usage, remove []string) error {
	f.mu.Lock()
	block := f.patchBlock
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.patch != nil && (f.failOnly == "" || f.failOnly == id) {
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

// fakeUsageEvents records the threshold events the reporter publishes, and fails when err is set.
type fakeUsageEvents struct {
	mu     sync.Mutex
	events []usageEvent
	err    error
}

type usageEvent struct {
	tenant, limit string
	usage         limits.Usage
}

func (f *fakeUsageEvents) PublishLimitThreshold(ctx context.Context, tenantID, name string, u limits.Usage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("publish without a deadline")
	}
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, usageEvent{tenantID, name, u})
	return nil
}

var usageStart = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

type reporterFixture struct {
	reporter *UsageReporter
	counts   *fakeCounts
	status   *fakeStatus
	events   *fakeUsageEvents
	now      time.Time
}

func newReporter(t *testing.T, registry usageRegistry) *reporterFixture {
	t.Helper()
	f := &reporterFixture{counts: &fakeCounts{n: map[string]int64{}, fail: map[string]bool{}}, status: &fakeStatus{}, events: &fakeUsageEvents{}, now: usageStart}
	f.reporter = NewUsageReporter(registry, f.counts.counters(), f.status, f.events, nil, logging.NewLoggerWithOutput(io.Discard))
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
	if f.counts.tenant != "acme" {
		t.Errorf("counts asked about tenant %q, want acme", f.counts.tenant)
	}
}

// A pass publishes one event for each level a limit rises to, and nothing while the level holds, on a heartbeat
// write or when it falls.
func TestUsageReporterPublishesOneEventPerLevelChange(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
	step := func(used int64) {
		f.counts.n[limits.Agents] = used
		f.now = f.now.Add(time.Second)
		f.pass()
	}
	levels := func() []int32 {
		var out []int32
		for _, e := range f.events.events {
			if e.tenant != "acme" || e.limit != limits.Agents || e.usage.Limit != 10 {
				t.Errorf("event = %+v, want acme, agents, max 10", e)
			}
			out = append(out, e.usage.Level)
		}
		return out
	}

	step(2)
	if len(f.events.events) != 0 {
		t.Fatalf("events at level 0 = %v, want none", levels())
	}
	step(5)
	step(6)
	step(8)
	step(10)
	if got := levels(); !slices.Equal(got, []int32{50, 80, 100}) {
		t.Fatalf("levels = %v, want 50, 80, 100", got)
	}
	if last := f.events.events[2].usage; last.Used != 10 {
		t.Errorf("last event = %+v, want used 10", last)
	}

	// The same level again, a count change inside it and a heartbeat write publish nothing.
	step(10)
	f.now = f.now.Add(usageHeartbeat)
	f.pass()
	step(9)
	if got := levels(); len(got) != 3 {
		t.Errorf("levels = %v, want no event for an unchanged or a falling level", got)
	}

	// A level that fell and climbs again publishes again.
	step(8)
	step(10)
	if got := levels(); !slices.Equal(got, []int32{50, 80, 100, 100}) {
		t.Errorf("levels = %v, want the climb back to 100 published", got)
	}
}

// A jump over several levels publishes one event, for the level reached. An entry the status lacks starts at 0.
func TestUsageReporterPublishesOneEventForAJump(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
	f.counts.n[limits.Agents] = 8
	f.pass()
	if len(f.events.events) != 1 || f.events.events[0].usage.Level != 80 {
		t.Fatalf("events = %+v, want one for level 80", f.events.events)
	}
}

// A limit of 0 reports level 100 in the status and publishes no event, since it refuses every create from the start.
func TestUsageReporterPublishesNothingForALimitOfZero(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(0))}})
	f.pass()
	if got := f.status.usage["acme"][limits.Agents].Level; got != 100 {
		t.Fatalf("level = %d, want 100", got)
	}
	if len(f.events.events) != 0 {
		t.Fatalf("events = %+v, want none", f.events.events)
	}
}

// A patch that fails publishes nothing, and the next pass publishes once. A publish that fails is logged and the
// pass goes on.
func TestUsageReporterPublishesAfterThePatch(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
	f.counts.n[limits.Agents] = 5
	f.status.patch = errors.New("api down")
	f.pass()
	if len(f.events.events) != 0 {
		t.Fatalf("events = %+v after a failed patch, want none", f.events.events)
	}
	f.status.patch = nil
	f.pass()
	if len(f.events.events) != 1 {
		t.Fatalf("events = %+v, want one at the next pass", f.events.events)
	}

	f.events.err = errors.New("outbox down")
	f.counts.n[limits.Agents] = 8
	f.now = f.now.Add(time.Second)
	f.pass()
	if got := f.status.usage["acme"][limits.Agents].Level; got != 80 {
		t.Errorf("stored level = %d, want 80 written although the publish failed", got)
	}
	f.events.err = nil
	f.now = f.now.Add(time.Second)
	f.pass()
	if len(f.events.events) != 1 {
		t.Errorf("events = %+v, want the failed publish not retried", f.events.events)
	}
}

// A missing KoraTenant has no status to hold the level, so nothing is published for it.
func TestUsageReporterPublishesNothingWithoutAKoraTenant(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
	f.counts.n[limits.Agents] = 8
	f.status.patch = apierrors.NewNotFound(schema.GroupResource{Resource: "koratenants"}, "acme")
	f.pass()
	if len(f.events.events) != 0 {
		t.Errorf("events = %+v, want none", f.events.events)
	}
}

func TestUsageReporterTreatsAMissingKoraTenantAsNothingToReport(t *testing.T) {
	f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
	f.status.patch = fmt.Errorf("patch KoraTenant acme usage: %w", apierrors.NewNotFound(schema.GroupResource{Resource: "koratenants"}, "acme"))
	if err := f.reporter.report(context.Background(), "acme"); err != nil {
		t.Errorf("report = %v, want nil for a missing KoraTenant", err)
	}
	f.status.patch = errors.New("api down")
	if err := f.reporter.report(context.Background(), "acme"); err == nil {
		t.Error("report of another patch failure returned nil")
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

	// The same value is written again once the minute is up, and a pass that comes a second early writes it.
	f.now = f.now.Add(usageHeartbeat - usageReportInterval)
	f.pass()
	if len(f.status.patches) != 2 {
		t.Fatalf("patches = %d, want none before the minute", len(f.status.patches))
	}
	f.now = f.now.Add(usageReportInterval - time.Second)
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

	// With every limit gone the last entry goes too. The tenant is read once more before it is skipped.
	registry["acme"] = declarative.Limits{}
	f.now = f.now.Add(time.Second)
	f.pass()
	if got := f.status.usage["acme"]; len(got) != 0 {
		t.Errorf("status usage = %+v, want empty", got)
	}
	// One more pass reads the empty status and notes it. After that the tenant is not read within the heartbeat.
	f.now = f.now.Add(time.Second)
	f.pass()
	reads := f.status.reads
	f.now = f.now.Add(time.Second)
	f.pass()
	if f.status.reads != reads {
		t.Errorf("status reads grew from %d to %d, want the tenant left unread within the heartbeat", reads, f.status.reads)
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

// TestUsageReporterOneStatusPass holds what a single pass writes for a tenant that reports nothing, and
// what it removes from a status an earlier writer left behind.
func TestUsageReporterOneStatusPass(t *testing.T) {
	staleRoles := map[string]map[string]limits.Usage{"acme": {limits.Roles: {Used: 1, Limit: 2, UpdatedAt: usageStart}}}
	for name, tc := range map[string]struct {
		limits     declarative.Limits
		usage      map[string]map[string]limits.Usage
		wantRemove []string // nil: no patch at all
	}{
		"a tenant that sets no limit is left alone": {limits: declarative.Limits{}},
		"requests per minute has no counter":        {limits: declarative.Limits{RequestsPerMinute: new(int32(60))}},
		// A status written before a restart still names a limit the tenant dropped meanwhile.
		"a stale entry of a tenant not seen before": {limits: declarative.Limits{}, usage: staleRoles, wantRemove: []string{limits.Roles}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReporter(t, usageRegistry{"acme": tc.limits})
			f.status.usage = tc.usage
			f.pass()
			f.pass()
			if tc.wantRemove == nil {
				if len(f.status.patches) != 0 {
					t.Errorf("patches = %+v, want none", f.status.patches)
				}
				return
			}
			if len(f.status.patches) != 1 || !slices.Equal(f.status.patches[0].remove, tc.wantRemove) {
				t.Fatalf("patches = %+v, want the entries %v removed", f.status.patches, tc.wantRemove)
			}
		})
	}
}

// A tenant whose status cannot be read or patched is logged, and the other tenant of the pass is still
// reported.
func TestUsageReporterFailuresDoNotStopThePass(t *testing.T) {
	registry := usageRegistry{
		"a-broken": {Agents: new(int32(10))},
		"b-ok":     {Agents: new(int32(10))},
	}
	f := newReporter(t, registry)
	f.counts.n[limits.Agents] = 1
	written := func() []string {
		var out []string
		for _, p := range f.status.patches {
			out = append(out, p.tenant)
		}
		slices.Sort(out)
		return out
	}

	f.status.failOnly = "a-broken"
	f.status.readErr = errors.New("api down")
	f.pass()
	if got := written(); !slices.Equal(got, []string{"b-ok"}) {
		t.Fatalf("written = %v, want only b-ok while a-broken cannot be read", got)
	}
	f.status.readErr = nil

	f.now = f.now.Add(usageHeartbeat)
	f.status.patch = errors.New("forbidden")
	f.pass()
	if got := written(); !slices.Equal(got, []string{"b-ok", "b-ok"}) {
		t.Fatalf("written = %v, want b-ok written again while the patch of a-broken fails", got)
	}

	f.status.patch = nil
	f.now = f.now.Add(usageHeartbeat)
	f.pass()
	if got := written(); !slices.Equal(got, []string{"a-broken", "b-ok", "b-ok", "b-ok"}) {
		t.Errorf("written = %v, want a-broken written once its patch works", got)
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

// barrierCount stands in for a source that does not answer. A call waits until
// every tenant that counts on the source is waiting at once, or until its own
// deadline, so the pass can only finish early if the counts ran concurrently.
type barrierCount struct {
	want     int
	mu       sync.Mutex
	inflight int
	peak     int
	released chan struct{}
	once     sync.Once
}

func newBarrierCount(want int) *barrierCount {
	return &barrierCount{want: want, released: make(chan struct{})}
}

func (b *barrierCount) count(ctx context.Context, _ string) (int64, error) {
	b.mu.Lock()
	b.inflight++
	b.peak = max(b.peak, b.inflight)
	if b.inflight == b.want {
		b.once.Do(func() { close(b.released) })
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.inflight--
		b.mu.Unlock()
	}()

	select {
	case <-b.released:
		return 0, errors.New("the source did not answer")
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// TestUsageReporterCountsConcurrently holds that counts do not wait on one another. A barrier releases only
// when every count that shares it waits at once, so a serial reporter would hold the first count until its
// deadline and never reach the peak, and the test needs no wall-clock bound. Slow tenants wait together
// without delaying a healthy one, and the limits of one tenant are counted together, so dead count sources
// cost the tenant one timeout.
func TestUsageReporterCountsConcurrently(t *testing.T) {
	slow := limitstest.Limits{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		slow[id] = declarative.Limits{Triggers: new(int32(5))}
	}
	slow["healthy"] = declarative.Limits{Agents: new(int32(5))}
	for _, tc := range []struct {
		name     string
		registry usageRegistry
		blocked  []string // the limits whose counts wait on the barrier
		peak     int
		written  string // a tenant that is still written in the same pass, if any
	}{
		{"slow tenants of one source", slow, []string{limits.Triggers}, 6, "healthy"},
		{"the limits of one tenant", usageRegistry{"acme": {Agents: new(int32(5)), Triggers: new(int32(5)), Roles: new(int32(5))}},
			[]string{limits.Agents, limits.Triggers, limits.Roles}, 3, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReporter(t, tc.registry)
			f.counts.n[limits.Agents] = 1
			barrier := newBarrierCount(tc.peak)
			for _, name := range tc.blocked {
				f.reporter.counters[name] = barrier.count
			}
			f.reporter.countTimeout = 30 * time.Second

			f.pass()

			if barrier.peak != tc.peak {
				t.Errorf("%d counts waited at once, want %d", barrier.peak, tc.peak)
			}
			if _, ok := f.status.usage[tc.written][limits.Agents]; tc.written != "" && !ok {
				t.Errorf("usage = %+v, want the %s tenant written", f.status.usage, tc.written)
			}
		})
	}
}

// A status read or patch that never answers ends at its deadline, fails that tenant for the pass and leaves
// the other tenant reported. The fake blocks until its context ends, so the test sets no clock bound: a call
// without a deadline would never return.
func TestUsageReporterBoundsTheStatusCalls(t *testing.T) {
	for _, tc := range []struct {
		name string
		hang func(*fakeStatus)
	}{
		{"read", func(s *fakeStatus) { s.readBlock = true }},
		{"patch", func(s *fakeStatus) { s.patchBlock = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(5))}})
			f.reporter.statusTimeout = 20 * time.Millisecond
			tc.hang(f.status)
			f.pass()
			if len(f.status.patches) != 0 {
				t.Errorf("patches = %+v, want none from a hung status call", f.status.patches)
			}
		})
	}
}

// usageLockFake grants or refuses the reporter lock and records its release.
type usageLockFake struct {
	grant    bool
	released atomic.Bool
}

func (l *usageLockFake) TryLock(ctx context.Context, _ string) (context.Context, func(), bool, error) {
	if !l.grant {
		return nil, nil, false, nil
	}
	return ctx, func() { l.released.Store(true) }, true, nil
}

// A replica that does not hold the lock reports nothing, and the holder reports and gives the lock up when it ends.
func TestUsageReporterReportsOnlyWhileHoldingTheLock(t *testing.T) {
	for _, grant := range []bool{false, true} {
		t.Run(fmt.Sprintf("lock granted %v", grant), func(t *testing.T) {
			f := newReporter(t, usageRegistry{"acme": {Agents: new(int32(10))}})
			f.counts.n = map[string]int64{limits.Agents: 5}
			lock := &usageLockFake{grant: grant}
			f.reporter.locker = lock
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				f.reporter.reportWhileHeld(ctx)
			}()
			if !grant {
				<-done
			} else {
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					f.status.mu.Lock()
					n := len(f.status.patches)
					f.status.mu.Unlock()
					if n > 0 {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				cancel()
				<-done
			}
			f.status.mu.Lock()
			defer f.status.mu.Unlock()
			if got := len(f.status.patches) > 0; got != grant {
				t.Errorf("reported = %v, want %v", got, grant)
			}
			if lock.released.Load() != grant {
				t.Errorf("released = %v, want %v", lock.released.Load(), grant)
			}
		})
	}
}
