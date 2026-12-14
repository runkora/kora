package agents

import (
	"context"
	"maps"
	"slices"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/runkora/kora/backend/internal/platform/declarative"
)

// fakeTenantRuns serves weights and limits for the tenants in it.
type fakeTenantRuns struct {
	weights map[string]int32
	limits  map[string]declarative.Limits
}

func (f fakeTenantRuns) TenantScheduling() []declarative.TenantScheduling {
	ids := map[string]bool{}
	for id := range f.weights {
		ids[id] = true
	}
	for id := range f.limits {
		ids[id] = true
	}
	var out []declarative.TenantScheduling
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		out = append(out, declarative.TenantScheduling{ID: id, Weight: f.TenantWeight(id), Limits: f.limits[id]})
	}
	return out
}

func (f fakeTenantRuns) TenantWeight(id string) int32 {
	if w, ok := f.weights[id]; ok {
		return w
	}
	return declarative.DefaultTenantWeight
}

func (f fakeTenantRuns) TenantLimits(id string) (declarative.Limits, bool) {
	l, ok := f.limits[id]
	return l, ok
}

// The claim receives an entry for each tenant that sets a weight or a limit and none for the rest.
func TestClaimConfigs(t *testing.T) {
	f, repo, _, _ := schedulerService(t)
	if got := f.run.claimConfigs(); got != nil {
		t.Fatalf("without a registry claimConfigs = %v, want none", got)
	}
	f.run.SetTenantRuns(fakeTenantRuns{
		weights: map[string]int32{"heavy": 3, "plain": 1},
		limits:  map[string]declarative.Limits{"capped": {ConcurrentRuns: new(int32(2))}, "plain": {}},
	}, repo)
	got := f.run.claimConfigs()
	want := []TenantClaimConfig{
		{TenantID: "capped", Weight: 1, ConcurrentRuns: new(int32(2))},
		{TenantID: "heavy", Weight: 3},
	}
	if len(got) != len(want) {
		t.Fatalf("claimConfigs = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].TenantID != want[i].TenantID || got[i].Weight != want[i].Weight ||
			(got[i].ConcurrentRuns == nil) != (want[i].ConcurrentRuns == nil) ||
			got[i].ConcurrentRuns != nil && *got[i].ConcurrentRuns != *want[i].ConcurrentRuns {
			t.Errorf("claimConfigs[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A poll hands the registry's configs to the claim, and a tenant the registry does not know still claims.
func TestPollQueue_PassesTenantConfigs(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	f.run.SetTenantRuns(fakeTenantRuns{weights: map[string]int32{"other": 4}}, repo)
	if _, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"}); err != nil {
		t.Fatal(err)
	}
	f.run.pollQueue(context.Background(), make(chan struct{}, 2))
	f.run.attempts.Wait()
	if len(repo.claimTenants) != 1 || repo.claimTenants[0].TenantID != "other" || repo.claimTenants[0].Weight != 4 {
		t.Errorf("claim tenants = %+v, want the one entry for other at weight 4", repo.claimTenants)
	}
	if len(sm.sessions) != 1 {
		t.Errorf("a run of a tenant with no entry started %d sessions, want 1", len(sm.sessions))
	}
}

// A claimed run starts under its tenant's lock when the tenant is below its concurrent run limit. At the limit
// the run is released and queued, with no refusal and no failure, and the release keeps the claim charge so the
// capacity wait is not refunded. A tenant with no run limit takes no lock and counts nothing.
func TestStartClaimed_TenantRunLimit(t *testing.T) {
	for _, tc := range []struct {
		name         string
		registry     fakeTenantRuns
		live         int64
		wantState    RunState
		wantReleased int
		wantSessions int
		wantLocks    []string
	}{
		{"at the limit stays queued", fakeTenantRuns{limits: map[string]declarative.Limits{"t1": {ConcurrentRuns: new(int32(2))}}}, 2, RunStatePending, 1, 0, []string{"t1"}},
		{"below the limit starts under the lock", fakeTenantRuns{limits: map[string]declarative.Limits{"t1": {ConcurrentRuns: new(int32(2))}}}, 1, RunStateActive, 0, 1, []string{"t1"}},
		{"no limit takes no lock", fakeTenantRuns{weights: map[string]int32{"t1": 2}}, 0, RunStateActive, 0, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, repo, _, sm := schedulerService(t)
			f.run.SetTenantRuns(tc.registry, repo)
			repo.tenantLive = tc.live
			run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"})
			if err != nil {
				t.Fatalf("StartRun: %v", err)
			}
			claimed, claimedAt := claimRun(repo, run.ID)
			f.run.startClaimed(context.Background(), claimed, claimedAt)

			if got := repo.runs[run.ID].State; got != tc.wantState {
				t.Errorf("state = %s, want %s", got, tc.wantState)
			}
			if repo.released != tc.wantReleased || len(sm.sessions) != tc.wantSessions {
				t.Errorf("released=%d sessions=%d, want %d %d", repo.released, len(sm.sessions), tc.wantReleased, tc.wantSessions)
			}
			if repo.keptCharge != tc.wantReleased {
				t.Errorf("releases that kept the claim charge = %d, want %d", repo.keptCharge, tc.wantReleased)
			}
			if !slices.Equal(repo.tenantLocks, tc.wantLocks) {
				t.Errorf("tenant locks = %v, want %v", repo.tenantLocks, tc.wantLocks)
			}
		})
	}
}

// A claim that finds the claim lock busy is counted and logged, and the poll starts nothing.
func TestPollQueue_ClaimLockBusyStartsNothing(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	if _, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"}); err != nil {
		t.Fatal(err)
	}
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	m, err := NewMetrics(provider.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	f.run.SetMetrics(m)
	repo.claimErr = errClaimLockBusy
	f.run.pollQueue(context.Background(), make(chan struct{}, 2))
	f.run.attempts.Wait()
	if len(sm.sessions) != 0 {
		t.Errorf("a busy claim lock started %d sessions, want 0", len(sm.sessions))
	}
	skipped, ok := collectRunMetrics(t, reader)["kora.agents.claim.skipped"].Data.(metricdata.Sum[int64])
	if !ok || len(skipped.DataPoints) != 1 || skipped.DataPoints[0].Value != 1 {
		t.Errorf("claim skipped = %#v, want one point of 1", skipped)
	}
}
