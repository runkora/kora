package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
)

// fakeLimits serves the limits of the tenants in it.
type fakeLimits map[string]declarative.Limits

func (f fakeLimits) TenantLimits(tenantID string) (declarative.Limits, bool) {
	l, ok := f[tenantID]
	return l, ok
}

func manualRequest(name string) CreateTriggerRequest {
	return CreateTriggerRequest{Kind: KindManual, Name: name, AgentTypeID: "at-1", PromptTemplate: "go"}
}

func TestTriggersLimitUnsetChangesNothing(t *testing.T) {
	for name, l := range map[string]fakeLimits{
		"no entry":      {},
		"other limits":  {testTenant: {Agents: new(int32(1))}},
		"other tenants": {"globex": {Triggers: new(int32(0))}},
	} {
		t.Run(name, func(t *testing.T) {
			_, deps := newTestService(t)
			deps.triggers.SetTenantLimits(l)
			for _, n := range []string{"a", "b", "c"} {
				if _, err := deps.triggers.CreateTrigger(context.Background(), testTenant, nil, manualRequest(n)); err != nil {
					t.Fatalf("create %s: %v", n, err)
				}
			}
			for i, got := range deps.repo.createLimits {
				if got != nil {
					t.Errorf("create %d passed limit %d, want none", i, *got)
				}
			}
		})
	}
}

func TestTriggersLimitRefusesAtTheLimit(t *testing.T) {
	_, deps := newTestService(t)
	deps.triggers.SetTenantLimits(fakeLimits{testTenant: {Triggers: new(int32(2))}})
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		if _, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, manualRequest(n)); err != nil {
			t.Fatalf("create %s below the limit: %v", n, err)
		}
	}
	deps.policy.mu.Lock()
	granted := deps.policy.counter
	deps.policy.mu.Unlock()

	_, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, manualRequest("c"))
	var exceeded *limits.ExceededError
	if !errors.As(err, &exceeded) || exceeded.Limit != limits.Triggers || exceeded.Max != 2 || exceeded.Current != 2 {
		t.Fatalf("create at the limit = %v, want a triggers ExceededError of 2 of 2", err)
	}
	if len(deps.repo.triggers) != 2 {
		t.Errorf("%d triggers stored, want 2", len(deps.repo.triggers))
	}
	if len(deps.repo.refusals) != 1 || deps.repo.refusals[0] != exceeded {
		t.Errorf("recorded refusals = %v, want the refusal", deps.repo.refusals)
	}
	// The pre-check refuses before any grant exists.
	deps.policy.mu.Lock()
	made := deps.policy.counter - granted
	deps.policy.mu.Unlock()
	if made != 0 || len(deps.policy.created) != granted {
		t.Errorf("refused create made %d grants; %d remain, want none made and the %d of the stored triggers", made, len(deps.policy.created), granted)
	}
}

// A count that is stale at the pre-check still meets the locked check in the insert, and the grants made
// before it are removed with the refusal.
func TestTriggersLimitLockedCheckRefusesAfterAStalePrecheck(t *testing.T) {
	_, deps := newTestService(t)
	deps.triggers.SetTenantLimits(fakeLimits{testTenant: {Triggers: new(int32(2))}})
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		if _, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, manualRequest(n)); err != nil {
			t.Fatalf("create %s below the limit: %v", n, err)
		}
	}
	deps.policy.mu.Lock()
	granted := deps.policy.counter
	deps.policy.mu.Unlock()
	deps.repo.countTriggersOverride = new(int64(1))

	_, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, manualRequest("c"))
	if !errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("create past a stale pre-check = %v, want the locked check to refuse", err)
	}
	deps.policy.mu.Lock()
	made := deps.policy.counter - granted
	deps.policy.mu.Unlock()
	if made == 0 || len(deps.policy.created) != granted {
		t.Errorf("refused create made %d grants; %d remain, want the %d of the stored triggers", made, len(deps.policy.created), granted)
	}
}

func TestTriggersLimitOfZeroRefusesEveryCreate(t *testing.T) {
	_, deps := newTestService(t)
	deps.triggers.SetTenantLimits(fakeLimits{testTenant: {Triggers: new(int32(0))}})
	if _, err := deps.triggers.CreateTrigger(context.Background(), testTenant, nil, manualRequest("a")); !errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("create = %v, want a limit refusal", err)
	}
}

// A declared trigger over the limit is reported invalid with the message of the refusal.
func TestTriggersLimitRefusesADeclaredTrigger(t *testing.T) {
	_, deps := newTestService(t)
	src := projectedSource(t, deps, "uid-s")
	deps.triggers.SetTenantLimits(fakeLimits{testTenant: {Triggers: new(int32(0))}})
	res, err := deps.triggers.Apply(context.Background(), triggerItem(t, "uid-t", webhookSpec("code-reviewer"), agentRefs(src.ID)))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.Outcome != declarative.OutcomeInvalid || res.Message != "the tenant limit of 0 triggers is reached" {
		t.Errorf("result = %+v, want OutcomeInvalid naming the limit", res)
	}
}

func TestTriggersLimitHandlerWritesARefusal(t *testing.T) {
	c, deps, _ := newTestController(t)
	deps.triggers.SetTenantLimits(fakeLimits{testTenant: {Triggers: new(int32(0))}})
	w := call(t, c.handleCreateTrigger, http.MethodPost, "/triggers", nil, manualRequest("a"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d body %s, want 403", w.Code, w.Body.String())
	}
	var out api.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != api.ErrCodeLimitExceeded || out.Message != "the tenant limit of 0 triggers is reached" || out.Details["limit"] != "triggers" {
		t.Errorf("body = %+v", out)
	}
}

// limitEvents returns the limit events a tenant recorded, as type and payload.
func limitEvents(t *testing.T, r *postgresRepository, tenant string) (types []events.Type, payloads []events.LimitPayload) {
	t.Helper()
	rows, err := r.pool.Query(context.Background(), `
		SELECT envelope FROM (
		    SELECT envelope FROM event_outbox WHERE tenant_id = $1
		    UNION ALL SELECT envelope FROM events WHERE tenant_id = $1) e
		ORDER BY envelope->>'id'`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var env events.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != events.LimitThresholdCrossed && env.Type != events.LimitExceeded {
			continue
		}
		entity, err := json.Marshal(env.Data.Entity)
		if err != nil {
			t.Fatal(err)
		}
		var p events.LimitPayload
		if err := json.Unmarshal(entity, &p); err != nil {
			t.Fatal(err)
		}
		types, payloads = append(types, env.Type), append(payloads, p)
	}
	return types, payloads
}

func limitTrigger(tenant, name string) *Trigger {
	return &Trigger{
		ID: name + "-" + tenant, TenantID: tenant, Kind: KindManual, Name: name, Enabled: true,
		AgentTypeID: "at-1", PromptTemplate: "go", MaxParallel: 1, MaxQueueDepth: 1,
		Overflow: DefaultOverflowForKind(KindManual),
	}
}

func TestPostgres_TriggerLimit(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	max := new(int64(5))

	for _, n := range []string{"a", "b", "c", "d", "e"} {
		if err := r.CreateTrigger(ctx, limitTrigger(tenant, n), max); err != nil {
			t.Fatalf("create %s below the limit: %v", n, err)
		}
	}
	types, payloads := limitEvents(t, r, tenant)
	var levels []int
	for i, p := range payloads {
		levels = append(levels, p.Level)
		if types[i] != events.LimitThresholdCrossed || p.Limit != limits.Triggers || p.Max != 5 {
			t.Errorf("event %d = %s %+v", i, types[i], p)
		}
	}
	if !slices.Equal(levels, []int{50, 80, 100}) {
		t.Errorf("threshold levels = %v, want [50 80 100]", levels)
	}

	err := r.CreateTrigger(ctx, limitTrigger(tenant, "f"), max)
	var exceeded *limits.ExceededError
	if !errors.As(err, &exceeded) || exceeded.Max != 5 || exceeded.Current != 5 || exceeded.Limit != limits.Triggers {
		t.Fatalf("create at the limit = %v, want ExceededError 5 of 5", err)
	}
	if list, _ := r.ListTriggers(ctx, tenant, ""); len(list) != 5 {
		t.Errorf("%d triggers, want 5", len(list))
	}
	if types, _ = limitEvents(t, r, tenant); len(types) != 3 {
		t.Errorf("%d limit events after a refusal, want the 3 thresholds", len(types))
	}

	for range 3 {
		if err := r.RecordLimitExceeded(ctx, tenant, exceeded); err != nil {
			t.Fatalf("RecordLimitExceeded: %v", err)
		}
	}
	types, payloads = limitEvents(t, r, tenant)
	if len(types) != 4 || types[3] != events.LimitExceeded || payloads[3].Used != 5 {
		t.Errorf("events after three refusals = %v %+v, want one exceeded event", types, payloads)
	}

	// A deleted trigger frees its place; trigger sources never counted.
	if err := r.DeleteTrigger(ctx, tenant, limitTrigger(tenant, "a").ID); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateTrigger(ctx, limitTrigger(tenant, "g"), max); err != nil {
		t.Errorf("create after a delete: %v", err)
	}
	seedSource(t, r, tenant)
	if err := r.CreateTrigger(ctx, limitTrigger(tenant, "h"), max); !errors.Is(err, limits.ErrLimitExceeded) {
		t.Errorf("create at the limit again = %v", err)
	}
	if err := r.CreateTrigger(ctx, limitTrigger(tenant, "i"), nil); err != nil {
		t.Errorf("create with no limit: %v", err)
	}
}

func TestPostgres_TriggerLimitConcurrentCreates(t *testing.T) {
	r, tenant := testRepo(t)
	const attempts, max = 16, 5
	var admitted, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			err := r.CreateTrigger(context.Background(), limitTrigger(tenant, "t"+string(rune('a'+i))), new(int64(max)))
			switch {
			case err == nil:
				admitted.Add(1)
			case errors.Is(err, limits.ErrLimitExceeded):
				refused.Add(1)
			default:
				t.Errorf("create: %v", err)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != max || refused.Load() != attempts-max {
		t.Errorf("admitted %d and refused %d, want %d and %d", admitted.Load(), refused.Load(), max, attempts-max)
	}
	if list, _ := r.ListTriggers(context.Background(), tenant, ""); len(list) != max {
		t.Errorf("%d triggers stored, want %d", len(list), max)
	}
	if _, payloads := limitEvents(t, r, tenant); len(payloads) != 3 {
		t.Errorf("%d threshold events, want 3", len(payloads))
	}
}
