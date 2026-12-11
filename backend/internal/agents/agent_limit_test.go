package agents

import (
	"bytes"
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

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/limits/limitstest"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// fakeLimits is the registry fake the limit tests share.
type fakeLimits = limitstest.Limits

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

// A limit of 0 refuses every create, and a failure to record the refusal event never changes the refusal.
func TestAgentsLimitOfZeroRefusesEveryCreate(t *testing.T) {
	for name, recordErr := range map[string]error{"event recorded": nil, "event failed": errors.New("outbox down")} {
		t.Run(name, func(t *testing.T) {
			svc, _ := limitedAgentService(fakeLimits{"acme": {Agents: new(int32(0))}}, &fakeRefusals{err: recordErr})
			if err := createDeclared(t, svc, "a"); !errors.Is(err, limits.ErrLimitExceeded) {
				t.Fatalf("create = %v, want a limit refusal", err)
			}
		})
	}
}

// The applier reports a refusal as invalid, with the message that names the limit.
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

	limitstest.AssertRefusalBody(t, rec, "agents", "the tenant limit of 0 agents is reached")
}

// limitEvents returns the limit events a tenant recorded, as type and payload.
func limitEvents(t *testing.T, r *PostgresRepository, tenant string) ([]events.Type, []events.LimitPayload) {
	t.Helper()
	return limitstest.Events(t, r.pool, tenant)
}

func TestPostgres_AgentLimit(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	max := new(int64(5))

	// Five creates fill the limit and cross 50, 80 and 100.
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
	limitstest.RunConcurrentCreates(t, attempts, max, func(int) error {
		return r.CreateAgentType(ctx, testAgentType(tenant), new(int64(max)))
	})
	if list, _ := r.ListAgentTypes(ctx, tenant); len(list) != max {
		t.Errorf("%d agents stored, want %d", len(list), max)
	}
	_, payloads := limitEvents(t, r, tenant)
	if len(payloads) != 3 {
		t.Errorf("%d threshold events, want 3", len(payloads))
	}
}

// A replacement at the limit succeeds and keeps exactly one agent in its place. No concurrent create
// takes the place the delete frees: the delete and the insert commit together under the agents lock.
func TestPostgres_AgentReplaceHoldsItsPlaceAtTheLimit(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	max := new(int64(2))
	current := testAgentType(tenant)
	if err := r.CreateAgentType(ctx, current, max); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateAgentType(ctx, testAgentType(tenant), max); err != nil {
		t.Fatal(err)
	}
	before, _ := limitEvents(t, r, tenant)

	const rounds, creators = 10, 6
	for round := range rounds {
		next := testAgentType(tenant)
		var (
			wg      sync.WaitGroup
			created atomic.Int32
		)
		for range creators {
			wg.Go(func() {
				if err := r.CreateAgentType(ctx, testAgentType(tenant), max); err == nil {
					created.Add(1)
				} else if !errors.Is(err, limits.ErrLimitExceeded) {
					t.Errorf("create: %v", err)
				}
			})
		}
		if err := r.ReplaceAgentType(ctx, current.ID, next, max); err != nil {
			t.Fatalf("replace at the limit, round %d: %v", round, err)
		}
		wg.Wait()
		if created.Load() != 0 {
			t.Fatalf("round %d: %d creates took a place at the limit", round, created.Load())
		}
		if list, _ := r.ListAgentTypes(ctx, tenant); len(list) != 2 {
			t.Fatalf("round %d: %d agents, want 2", round, len(list))
		}
		current = next
	}

	// A replacement publishes no threshold crossing.
	if after, _ := limitEvents(t, r, tenant); len(after) != len(before) {
		t.Errorf("%d limit events after replacements, want the %d from before", len(after), len(before))
	}

	// A limit lowered below the count still lets the replacement through.
	lowered := testAgentType(tenant)
	if err := r.ReplaceAgentType(ctx, current.ID, lowered, new(int64(1))); err != nil {
		t.Errorf("replace under a lowered limit: %v", err)
	}
	// A new create over that limit is still refused.
	if err := r.CreateAgentType(ctx, testAgentType(tenant), new(int64(1))); !errors.Is(err, limits.ErrLimitExceeded) {
		t.Errorf("create over the lowered limit = %v, want a refusal", err)
	}
}

// A replacement whose insert fails leaves the stored agent in place.
func TestPostgres_AgentReplaceKeepsTheOldAgentOnFailure(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	max := new(int64(2))
	old, other := testAgentType(tenant), testAgentType(tenant)
	for _, at := range []AgentType{old, other} {
		if err := r.CreateAgentType(ctx, at, max); err != nil {
			t.Fatal(err)
		}
	}

	clash := testAgentType(tenant)
	clash.Slug = other.Slug
	if err := r.ReplaceAgentType(ctx, old.ID, clash, max); !errors.Is(err, ErrSlugTaken) {
		t.Fatalf("replace with a taken slug = %v, want ErrSlugTaken", err)
	}
	if err := r.ReplaceAgentType(ctx, "missing", testAgentType(tenant), max); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace of a missing agent = %v, want ErrNotFound", err)
	}
	list, _ := r.ListAgentTypes(ctx, tenant)
	if len(list) != 2 {
		t.Fatalf("%d agents after failed replacements, want 2", len(list))
	}
	if kept, err := r.GetAgentType(ctx, old.ID); err != nil || kept.State == AgentTypeStateDeleted {
		t.Errorf("old agent = %+v, %v, want it live", kept, err)
	}
}
