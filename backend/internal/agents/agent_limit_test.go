package agents

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// fakeLimits serves the limits of the tenants in it.
type fakeLimits map[string]declarative.Limits

func (f fakeLimits) TenantLimits(tenantID string) (declarative.Limits, bool) {
	l, ok := f[tenantID]
	return l, ok
}

// fakeRefusals records the refusals the service reports.
type fakeRefusals struct {
	mu   sync.Mutex
	seen []*limits.ExceededError
	err  error
}

func (f *fakeRefusals) RecordLimitExceeded(_ context.Context, _ string, e *limits.ExceededError) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, e)
	return f.err
}

func limitedAgentService(l fakeLimits, refusals *fakeRefusals) (*AgentTypeService, *mockRepository) {
	repo := newMockRepository()
	svc := newDenyingAgentTypeService(repo, lockedTenants{"acme": true})
	svc.SetTenantLimits(l, refusals)
	return svc, repo
}

func createDeclared(t *testing.T, svc *AgentTypeService, slug string) error {
	t.Helper()
	req := declaredCreateRequest()
	req.Slug = slug
	_, err := svc.CreateAgentType(declaredCtx(), req)
	return err
}

func TestAgentsLimitUnsetChangesNothing(t *testing.T) {
	for name, l := range map[string]fakeLimits{
		"no entry":      {},
		"other limits":  {"acme": {Triggers: new(int32(1))}},
		"no limit set":  {"acme": {}},
		"other tenants": {"globex": {Agents: new(int32(0))}},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo := limitedAgentService(l, &fakeRefusals{})
			for _, slug := range []string{"a", "b", "c"} {
				if err := createDeclared(t, svc, slug); err != nil {
					t.Fatalf("create %s: %v", slug, err)
				}
			}
			for i, got := range repo.createLimits {
				if got != nil {
					t.Errorf("create %d passed limit %d, want none", i, *got)
				}
			}
		})
	}
}

func TestAgentsLimitRefusesAtTheLimit(t *testing.T) {
	refusals := &fakeRefusals{}
	svc, repo := limitedAgentService(fakeLimits{"acme": {Agents: new(int32(2))}}, refusals)
	for _, slug := range []string{"a", "b"} {
		if err := createDeclared(t, svc, slug); err != nil {
			t.Fatalf("create %s below the limit: %v", slug, err)
		}
	}

	err := createDeclared(t, svc, "c")
	var exceeded *limits.ExceededError
	if !errors.As(err, &exceeded) || exceeded.Limit != limits.Agents || exceeded.Max != 2 || exceeded.Current != 2 {
		t.Fatalf("create at the limit = %v, want an agents ExceededError of 2 of 2", err)
	}
	if len(repo.agentTypes) != 2 {
		t.Errorf("%d agents stored, want 2", len(repo.agentTypes))
	}
	if len(refusals.seen) != 1 || refusals.seen[0] != exceeded {
		t.Errorf("recorded refusals = %v, want the refusal", refusals.seen)
	}
	if got := *repo.createLimits[2]; got != 2 {
		t.Errorf("limit passed to the repository = %d, want 2", got)
	}
}

// A failure to record the refusal event never changes the refusal.
func TestAgentsLimitRefusalSurvivesAnEventFailure(t *testing.T) {
	svc, _ := limitedAgentService(fakeLimits{"acme": {Agents: new(int32(0))}}, &fakeRefusals{err: errors.New("outbox down")})
	if err := createDeclared(t, svc, "a"); !errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("create = %v, want a limit refusal", err)
	}
}

func TestAgentsLimitOfZeroRefusesEveryCreate(t *testing.T) {
	svc, _ := limitedAgentService(fakeLimits{"acme": {Agents: new(int32(0))}}, &fakeRefusals{})
	if err := createDeclared(t, svc, "a"); !errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("create = %v, want a limit refusal", err)
	}
}

// The applier reports a refusal as invalid, with the message that names the limit.
func TestAgentApplierMapsALimitRefusalToInvalid(t *testing.T) {
	res, err := agentWriteResult("reviewer", nil, &limits.ExceededError{Limit: limits.Agents, Max: 20, Current: 20})
	if err != nil {
		t.Fatalf("err = %v, want a result", err)
	}
	if res.Outcome != declarative.OutcomeInvalid || res.Message != "the tenant limit of 20 agents is reached" {
		t.Errorf("result = %+v", res)
	}
}

func TestAgentApplierRefusedByTheLimit(t *testing.T) {
	applier, _, writer := newAgentApplier()
	writer.SetTenantLimits(fakeLimits{applierTenant: {Agents: new(int32(0))}}, &fakeRefusals{})
	res, err := applier.Apply(context.Background(), item(t, "reviewer", "uid-1", 1, agentSpec(), agentRefs))
	if err != nil || res.Outcome != declarative.OutcomeInvalid || !strings.Contains(res.Message, "0 agents") {
		t.Errorf("Apply = %+v, %v; want OutcomeInvalid naming the limit", res, err)
	}
}

func TestCreateAgentTypeHandlerWritesALimitRefusal(t *testing.T) {
	c, _, _, _ := newTestController(t)
	c.agentTypes.SetTenantLimits(fakeLimits{defaultTestTenant: {Agents: new(int32(0))}}, &fakeRefusals{})
	raw, _ := json.Marshal(map[string]any{"name": "Bot", "slug": "bot", "model_id": "anthropic/claude"})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	req = req.WithContext(withPrincipalCtx(req.Context(), defaultTestTenant, token.PrincipalTypePAT, "user-1"))
	rec := httptest.NewRecorder()
	c.handleCreateAgentType(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body %s, want 403", rec.Code, rec.Body.String())
	}
	var out api.APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != api.ErrCodeLimitExceeded || out.Message != "the tenant limit of 0 agents is reached" || out.Details["limit"] != "agents" {
		t.Errorf("body = %+v", out)
	}
}

// limitEvents returns the limit events a tenant recorded, as type and payload.
func limitEvents(t *testing.T, r *PostgresRepository, tenant string) (types []events.Type, payloads []events.LimitPayload) {
	var found []limitEvent
	t.Helper()
	for _, env := range recorded(t, r, tenant) {
		if env.Type != events.LimitThresholdCrossed && env.Type != events.LimitExceeded {
			continue
		}
		raw, err := json.Marshal(env.Data.Entity)
		if err != nil {
			t.Fatal(err)
		}
		var p events.LimitPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		found = append(found, limitEvent{env.Type, p})
	}
	// Event ids are UUIDv7 for a threshold and a hash for a refusal, so the store order says nothing about
	// which came first. Thresholds come first by level, then refusals, which is the order the tests assert.
	slices.SortStableFunc(found, func(a, b limitEvent) int {
		if ra, rb := a.typ == events.LimitExceeded, b.typ == events.LimitExceeded; ra != rb {
			if ra {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.payload.Used, b.payload.Used)
	})
	for _, e := range found {
		types, payloads = append(types, e.typ), append(payloads, e.payload)
	}
	return types, payloads
}

// limitEvent is one recorded limit event.
type limitEvent struct {
	typ     events.Type
	payload events.LimitPayload
}

func TestPostgres_AgentLimit(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	max := new(int64(5))

	// Five creates fill the limit and cross 50, 80 and 100. A draft is not an agent and counts for nothing.
	for i := range 5 {
		if err := r.CreateAgentType(ctx, testAgentType(tenant), max); err != nil {
			t.Fatalf("create %d below the limit: %v", i+1, err)
		}
	}
	types, payloads := limitEvents(t, r, tenant)
	levels := make([]int, len(payloads))
	for i, p := range payloads {
		levels[i] = p.Level
		if types[i] != events.LimitThresholdCrossed || p.Limit != limits.Agents || p.Max != 5 {
			t.Errorf("event %d = %s %+v", i, types[i], p)
		}
	}
	// 1 of 5 is 20%, 3 of 5 is 60% (crosses 50), 4 of 5 is 80%, 5 of 5 is 100%.
	if !slices.Equal(levels, []int{50, 80, 100}) {
		t.Errorf("threshold levels = %v, want [50 80 100]", levels)
	}
	if payloads[0].Used != 3 || payloads[2].Used != 5 {
		t.Errorf("used = %d and %d, want 3 and 5", payloads[0].Used, payloads[2].Used)
	}

	// The sixth is refused and writes no row and no event.
	err := r.CreateAgentType(ctx, testAgentType(tenant), max)
	var exceeded *limits.ExceededError
	if !errors.As(err, &exceeded) || exceeded.Max != 5 || exceeded.Current != 5 || exceeded.Limit != limits.Agents {
		t.Fatalf("create at the limit = %v, want ExceededError 5 of 5", err)
	}
	if list, _ := r.ListAgentTypes(ctx, tenant); len(list) != 5 {
		t.Errorf("%d agents, want 5", len(list))
	}
	if types, _ = limitEvents(t, r, tenant); len(types) != 3 {
		t.Errorf("%d limit events after a refusal, want the 3 thresholds", len(types))
	}

	// The refusal event records once a minute.
	for range 3 {
		if err := r.RecordLimitExceeded(ctx, tenant, exceeded); err != nil {
			t.Fatalf("RecordLimitExceeded: %v", err)
		}
	}
	types, payloads = limitEvents(t, r, tenant)
	if len(types) != 4 || types[3] != events.LimitExceeded || payloads[3].Used != 5 || payloads[3].Max != 5 {
		t.Errorf("events after three refusals = %v %+v, want one exceeded event", types, payloads)
	}

	// A soft-deleted agent frees its place, and a create into it is admitted.
	list, _ := r.ListAgentTypes(ctx, tenant)
	if err := r.SoftDeleteAgentType(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateAgentType(ctx, testAgentType(tenant), max); err != nil {
		t.Fatalf("create after a delete: %v", err)
	}
	if err := r.CreateAgentType(ctx, testAgentType(tenant), max); !errors.Is(err, limits.ErrLimitExceeded) {
		t.Errorf("create over the limit again = %v", err)
	}

	// A nil limit applies none.
	if err := r.CreateAgentType(ctx, testAgentType(tenant), nil); err != nil {
		t.Errorf("create with no limit: %v", err)
	}
}

// Concurrent creates against a limit admit exactly the limit.
func TestPostgres_AgentLimitConcurrentCreates(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	const attempts, max = 16, 5
	var admitted, refused atomic.Int32
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			err := r.CreateAgentType(ctx, testAgentType(tenant), new(int64(max)))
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
		t.Errorf("admitted %d and refused %d of %d, want %d and %d", admitted.Load(), refused.Load(), attempts, max, attempts-max)
	}
	if list, _ := r.ListAgentTypes(ctx, tenant); len(list) != max {
		t.Errorf("%d agents stored, want %d", len(list), max)
	}
	_, payloads := limitEvents(t, r, tenant)
	if len(payloads) != 3 {
		t.Errorf("%d threshold events, want 3", len(payloads))
	}
}
