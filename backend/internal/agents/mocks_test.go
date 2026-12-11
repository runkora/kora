package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/agents/sandbox/kubeconfig"
	"github.com/runkora/kora/backend/internal/platform/brand"
	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	si "github.com/runkora/kora/backend/internal/platform/sandboximages/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/token"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Compile-time interface checks.
var _ AgentTypeRepository = (*mockRepository)(nil)
var _ RunRepository = (*mockRepository)(nil)
var _ k8sProvisioner = (*mockK8s)(nil)
var _ smClient = (*mockSMClient)(nil)

// ── mockRepository ────────────────────────────────────────────────────────────

type mockRepository struct {
	mu sync.Mutex
	// legacyRuns are the runs an earlier release placed on an agent StatefulSet pod.
	legacyRuns []string
	// failureCodes holds the run_error code each MarkRunFailed carried in its context.
	failureCodes map[string]string
	agentTypes   map[string]*AgentType
	slugIndex    map[string]*AgentType // tenantID+":"+slug → AgentType
	// deleted holds soft-deleted agent types. They leave agentTypes and slugIndex.
	deleted map[string]*AgentType
	runs    map[string]*Run
	// usage holds seeded run totals by run id and usageCalls counts RunUsageTotals calls.
	usage      map[string]RunUsage
	usageCalls int
	envs       map[string]*Environment
	events     map[string][]RunEvent
	messages   []RunMessage
	nextSeqNo  int64

	createAgentTypeErr   error
	createLimits         []*int64 // the limit each create passed, in order
	getAgentTypeErr      error
	listAgentTypesErr    error
	setAgentTypeStateErr error
	deleteAgentTypeErr   error
	createRunErr         error
	linkErr              error // returned as the link error of a start or join that still succeeds
	getRunErr            error
	listRunsErr          error
	// lastRunList is the query ListRuns last received. The SQL filters are tested against Postgres.
	lastRunList            RunListQuery
	setRunStateErr         error
	setRunDelegationJTIErr error
	initRunAgentConfigErr  error
	setRunAgentConfigErr   error
	terminateRunErr        error
	sandboxDeleted         []string
	// queued lists the runs QueueRun made claimable, and released counts ReleaseRunClaim calls.
	queued   []string
	released int
	// keptCharge counts the releases that kept the claim charge, a subset of released.
	keptCharge int
	// claimErr is returned by ClaimPendingRuns when set.
	claimErr error
	// claimTenants is the tenant configs of the latest claim.
	claimTenants []TenantClaimConfig
	// tenantLive, runCrossed and tenantLocks stand for the tenant run limit's store: the live count it returns,
	// the thresholds recorded and the tenants locked.
	tenantLive  int64
	runCrossed  [][2]int64
	tenantLocks []string
	// reclaims counts stale-claim sweeps.
	reclaims int
	// agentLock stands in for the agent's advisory lock, and agentLockHeld reports whether it is held.
	agentLock           sync.Mutex
	agentLockHeld       atomic.Bool
	agentLockCalls      atomic.Int32
	appendRunEventErr   error
	listRunEventsErr    error
	appendRunMessageErr error

	outcomesScope RunScope

	// Run stats: the canned result and the arguments the service passed.
	statsResult  RunStats
	statsScope   RunScope
	getBySlugErr error
}

func newMockRepository() *mockRepository {
	return &mockRepository{
		agentTypes: make(map[string]*AgentType),
		slugIndex:  make(map[string]*AgentType),
		deleted:    make(map[string]*AgentType),
		runs:       make(map[string]*Run),
		envs:       make(map[string]*Environment),
		events:     make(map[string][]RunEvent),
	}
}

func (m *mockRepository) CreateAgentType(_ context.Context, at AgentType, limit *int64) error {
	if m.createAgentTypeErr != nil {
		return m.createAgentTypeErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := at.TenantID + ":" + at.Slug
	if _, ok := m.slugIndex[key]; ok {
		return ErrSlugTaken
	}
	m.createLimits = append(m.createLimits, limit)
	if limit != nil {
		live := int64(0)
		for _, other := range m.agentTypes {
			if other.TenantID == at.TenantID {
				live++
			}
		}
		if live >= *limit {
			return &limits.ExceededError{Limit: limits.Agents, Max: *limit, Current: live}
		}
	}
	cp := at
	m.agentTypes[at.ID] = &cp
	m.slugIndex[key] = &cp
	return nil
}

func (m *mockRepository) GetAgentType(_ context.Context, id string) (*AgentType, error) {
	if m.getAgentTypeErr != nil {
		return nil, m.getAgentTypeErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.agentTypes[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *at
	return &cp, nil
}

func (m *mockRepository) GetAgentTypeWithDeleted(ctx context.Context, id string) (*AgentType, error) {
	m.mu.Lock()
	at, ok := m.deleted[id]
	m.mu.Unlock()
	if ok {
		cp := *at
		return &cp, nil
	}
	return m.GetAgentType(ctx, id)
}

func (m *mockRepository) ListAgentTypesWithDeleted(ctx context.Context, tenantID string) ([]AgentType, error) {
	out, err := m.ListAgentTypes(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, at := range m.deleted {
		if at.TenantID == tenantID {
			out = append(out, *at)
		}
	}
	return out, nil
}

func (m *mockRepository) GetAgentTypeBySlug(_ context.Context, tenantID, slug string) (*AgentType, error) {
	if m.getBySlugErr != nil {
		return nil, m.getBySlugErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.slugIndex[tenantID+":"+slug]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *at
	return &cp, nil
}

func (m *mockRepository) ListAgentTypes(_ context.Context, tenantID string) ([]AgentType, error) {
	if m.listAgentTypesErr != nil {
		return nil, m.listAgentTypesErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AgentType
	for _, at := range m.agentTypes {
		if at.TenantID == tenantID {
			out = append(out, *at)
		}
	}
	return out, nil
}

func (m *mockRepository) ListActiveAgentTypes(context.Context) ([]AgentType, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AgentType
	for _, at := range m.agentTypes {
		if at.State == AgentTypeStateActive {
			out = append(out, *at)
		}
	}
	return out, nil
}

func (m *mockRepository) ListAgentTypesByBundle(_ context.Context, tenantID, slug string) ([]AgentType, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AgentType
	for _, at := range m.agentTypes {
		if at.TenantID == tenantID && slices.Contains(at.Bundles, slug) {
			out = append(out, *at)
		}
	}
	return out, nil
}

func (m *mockRepository) ListAgentTypesByEnvironment(_ context.Context, tenantID, environmentID string) ([]AgentType, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AgentType
	for _, at := range m.agentTypes {
		if at.TenantID != tenantID {
			continue
		}
		for _, e := range at.Environments {
			if e.EnvironmentID == environmentID {
				out = append(out, *at)
			}
		}
	}
	return out, nil
}

func (m *mockRepository) ListAllAgentTypeSlugs(_ context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, at := range m.agentTypes {
		if !seen[at.Slug] {
			seen[at.Slug] = true
			out = append(out, at.Slug)
		}
	}
	return out, nil
}

func (m *mockRepository) UpdateAgentType(_ context.Context, at AgentType) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.agentTypes[at.ID]; !ok {
		return ErrNotFound
	}
	cp := at
	m.agentTypes[at.ID] = &cp
	return nil
}

func (m *mockRepository) SetAgentTypeState(_ context.Context, id string, from, to AgentTypeState) error {
	if m.setAgentTypeStateErr != nil {
		return m.setAgentTypeStateErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.agentTypes[id]
	if !ok {
		return ErrNotFound
	}
	if at.State != from {
		return ErrConflict
	}
	at.State = to
	if to == AgentTypeStateActive {
		at.ActivatedAt = time.Now().UTC()
	}
	return nil
}

func (m *mockRepository) DeleteAgentType(_ context.Context, id string) error {
	if m.deleteAgentTypeErr != nil {
		return m.deleteAgentTypeErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.agentTypes[id]
	if !ok {
		return ErrNotFound
	}
	delete(m.slugIndex, at.TenantID+":"+at.Slug)
	delete(m.agentTypes, id)
	return nil
}

// ReplaceAgentType keeps the old agent when the insert fails, as the transaction does, and takes no admission.
func (m *mockRepository) ReplaceAgentType(ctx context.Context, oldID string, at AgentType, _ *int64) error {
	if m.createAgentTypeErr != nil {
		return m.createAgentTypeErr
	}
	if err := m.SoftDeleteAgentType(ctx, oldID); err != nil {
		return err
	}
	return m.CreateAgentType(ctx, at, nil)
}

func (m *mockRepository) SoftDeleteAgentType(_ context.Context, id string) error {
	if m.deleteAgentTypeErr != nil {
		return m.deleteAgentTypeErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.agentTypes[id]
	if !ok {
		return ErrNotFound
	}
	delete(m.slugIndex, at.TenantID+":"+at.Slug)
	delete(m.agentTypes, id)
	cp := *at
	cp.State = AgentTypeStateDeleted
	cp.Environments = nil
	m.deleted[id] = &cp
	return nil
}

func (m *mockRepository) GetRunByDelivery(_ context.Context, tenantID, triggerID, deliveryID string) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		if r.TenantID == tenantID && r.StartedBy != nil && r.StartedBy.TriggerID == triggerID && r.StartedBy.DeliveryID == deliveryID {
			cp := *r
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *mockRepository) CreateRun(_ context.Context, r Run) (bool, error, error) {
	if m.createRunErr != nil {
		return false, nil, m.createRunErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.StartedBy != nil && r.StartedBy.TriggerID != "" && r.StartedBy.DeliveryID != "" {
		for _, e := range m.runs {
			if e.TenantID == r.TenantID && e.StartedBy != nil && e.StartedBy.TriggerID == r.StartedBy.TriggerID && e.StartedBy.DeliveryID == r.StartedBy.DeliveryID {
				return false, nil, nil
			}
		}
	}
	cp := r
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now()
	}
	m.runs[r.ID] = &cp
	return true, m.linkErr, nil
}

func (m *mockRepository) GetRun(_ context.Context, id string) (*Run, error) {
	if m.getRunErr != nil {
		return nil, m.getRunErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *r
	cp.IdentityMode = m.runIdentityModeLocked(r)
	// Postgres reads the initial message only when claiming a run.
	cp.InitialMessage = ""
	return &cp, nil
}

// runIdentityModeLocked mirrors the postgres agent_types join: run reads carry
// the agent type's identity mode. Callers must hold m.mu.
func (m *mockRepository) runIdentityModeLocked(r *Run) IdentityMode {
	if at, ok := m.agentTypes[r.AgentTypeID]; ok {
		return at.IdentityMode.OrDefault()
	}
	return r.IdentityMode.OrDefault()
}

// RunUsageTotals returns the seeded totals and counts the calls, so a test can
// assert a page costs one query.
func (m *mockRepository) RunUsageTotals(_ context.Context, _ string, runIDs []string) (map[string]RunUsage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usageCalls++
	out := map[string]RunUsage{}
	for _, id := range runIDs {
		if u, ok := m.usage[id]; ok {
			out[id] = u
		}
	}
	return out, nil
}

func (m *mockRepository) CountRunOutcomes(_ context.Context, _ string, scope RunScope, _, _ time.Time) (RunOutcomes, error) {
	m.outcomesScope = scope
	return RunOutcomes{}, nil
}

func (m *mockRepository) RunStats(_ context.Context, _ string, scope RunScope, _, _ time.Time) (RunStats, error) {
	m.statsScope = scope
	return m.statsResult, nil
}

// scopeMatches mirrors appendScope's agent-type and own-run clauses.
func scopeMatches(scope RunScope, r *Run) bool {
	if len(scope.OnlyAgentTypeIDs) > 0 && !slices.Contains(scope.OnlyAgentTypeIDs, r.AgentTypeID) {
		return false
	}
	own := scope.Own && scope.Vis.Subject != "" && r.CreatedBy == scope.Vis.Subject
	return own || slices.Contains(scope.AgentTypeIDs, r.AgentTypeID)
}

// ListRuns mirrors the SQL: scope (agent types and delegated visibility),
// states, the keyset cursor, ORDER BY created_at DESC, id DESC, and LIMIT.
func (m *mockRepository) ListRuns(_ context.Context, tenantID string, q RunListQuery) ([]Run, error) {
	if m.listRunsErr != nil {
		return nil, m.listRunsErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastRunList = q
	vis := q.Scope.Vis
	var out []Run
	for _, r := range m.runs {
		if r.TenantID != tenantID || !scopeMatches(q.Scope, r) {
			continue
		}
		if len(q.States) > 0 && !slices.Contains(q.States, r.State) {
			continue
		}
		if q.StartedByTrigger && r.StartedBy == nil {
			continue
		}
		if !q.CreatedAfter.IsZero() && r.CreatedAt.Before(q.CreatedAfter) {
			continue
		}
		if !q.CreatedBefore.IsZero() && !r.CreatedAt.Before(q.CreatedBefore) {
			continue
		}
		if a := q.After; a != nil && (r.CreatedAt.After(a.CreatedAt) || (r.CreatedAt.Equal(a.CreatedAt) && r.ID >= a.ID)) {
			continue
		}
		mode := m.runIdentityModeLocked(r)
		if !vis.SeeAll && mode == IdentityModeDelegated && (vis.Subject == "" || r.CreatedBy != vis.Subject) {
			continue
		}
		cp := *r
		cp.IdentityMode = mode
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func (m *mockRepository) SetRunState(_ context.Context, id string, from, to RunState) error {
	if m.setRunStateErr != nil {
		return m.setRunStateErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return ErrNotFound
	}
	if r.State != from || r.State.Terminal() || r.DeletedAt != nil {
		return ErrConflict
	}
	r.State = to
	return nil
}

// seedStatefulSetRun seeds a run an earlier release placed on an agent StatefulSet pod: it has no pod name.
func seedStatefulSetRun(t *testing.T, repo *mockRepository, r Run) {
	seedRun(t, repo, r)
	repo.runs[r.ID].PodName = ""
	repo.legacyRuns = append(repo.legacyRuns, r.ID)
}

// ListStatefulSetRuns returns the live runs seedStatefulSetRun seeded.
func (m *mockRepository) ListStatefulSetRuns(context.Context) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Run
	for _, id := range m.legacyRuns {
		if r, ok := m.runs[id]; ok && r.PodName == "" && r.State == RunStateIdle {
			out = append(out, *r)
		}
	}
	return out, nil
}

// AssignPod ignores the claim token. TestPostgres_AssignPodFencedByClaim covers the fence.
func (m *mockRepository) AssignPod(_ context.Context, runID string, _ time.Time, podName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.State != RunStatePending {
		return ErrConflict
	}
	now := time.Now()
	r.PodName = podName
	r.State = RunStateStarting
	r.StartedAt = &now
	return nil
}

// QueueRun records the run as queued.
func (m *mockRepository) QueueRun(_ context.Context, runID string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.State != RunStatePending {
		return ErrConflict
	}
	m.queued = append(m.queued, runID)
	return nil
}

// ReleaseRunClaim returns the run to pending and counts the release.
func (m *mockRepository) ReleaseRunClaim(_ context.Context, id string, _, _ time.Time, _ int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok || (r.State != RunStatePending && r.State != RunStateStarting) {
		return ErrConflict
	}
	r.State, r.PodName = RunStatePending, ""
	m.released++
	return nil
}

// ReleaseUnplacedRunClaim is ReleaseRunClaim in the mock, and counts the release as one that kept the charge.
func (m *mockRepository) ReleaseUnplacedRunClaim(ctx context.Context, id string, claimedAt, notBefore time.Time, weight int32) error {
	if err := m.ReleaseRunClaim(ctx, id, claimedAt, notBefore, weight); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keptCharge++
	return nil
}

// ClaimPendingRuns returns the queued runs that are still pending. It keeps no
// claim, so a run returned once comes back until it leaves pending.
func (m *mockRepository) ClaimPendingRuns(_ context.Context, limit int, _ time.Time, tenants []TenantClaimConfig) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claimTenants = tenants
	if m.claimErr != nil {
		return nil, m.claimErr
	}
	var out []Run
	for _, id := range m.queued {
		if r := m.runs[id]; r != nil && r.State == RunStatePending && len(out) < limit {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (m *mockRepository) ReclaimStaleRunClaims(context.Context, time.Time) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reclaims++
	return nil, nil
}

func (m *mockRepository) ReleaseRunDelivery(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[id]; ok && r.StartedBy != nil {
		sb := *r.StartedBy
		sb.DeliveryID = ""
		r.StartedBy = &sb
	}
	return nil
}

func (m *mockRepository) MarkRunFailed(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[id]; ok && !r.State.Terminal() {
		r.State = RunStateFailed
		if m.failureCodes == nil {
			m.failureCodes = map[string]string{}
		}
		m.failureCodes[id], _ = failureCode(ctx)
	}
	return nil
}

// ListEnvironmentsByIDs returns the seeded environments of a tenant in the order of ids.
func (m *mockRepository) ListEnvironmentsByIDs(_ context.Context, tenantID string, ids []string) ([]Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Environment{}
	for _, id := range ids {
		if e, ok := m.envs[id]; ok && e.TenantID == tenantID {
			out = append(out, *e)
		}
	}
	return out, nil
}

// GetEnvironment returns a seeded environment within its tenant.
func (m *mockRepository) GetEnvironment(_ context.Context, tenantID, id string) (*Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.envs[id]
	if !ok || e.TenantID != tenantID {
		return nil, ErrNotFound
	}
	cp := *e
	return &cp, nil
}

func (m *mockRepository) SetRunEnvironment(_ context.Context, runID string, environmentID *string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return ErrNotFound
	}
	r.EnvironmentID = environmentID
	return nil
}

func (m *mockRepository) InitRunAgentConfig(_ context.Context, runID, digest string) error {
	if m.initRunAgentConfigErr != nil {
		return m.initRunAgentConfigErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[runID]; ok && r.AgentConfig == nil {
		r.AgentConfig = &digest
	}
	return nil
}

func (m *mockRepository) SetRunAgentConfig(_ context.Context, runID, digest string, skills json.RawMessage) error {
	if m.setRunAgentConfigErr != nil {
		return m.setRunAgentConfigErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[runID]; ok {
		r.AgentConfig, r.Skills = &digest, skills
	}
	return nil
}

func (m *mockRepository) SetRunDelegationJTI(_ context.Context, runID, jti string) error {
	if m.setRunDelegationJTIErr != nil {
		return m.setRunDelegationJTIErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Mirror postgres: zero rows affected (run gone) is not an error.
	if r, ok := m.runs[runID]; ok {
		r.DelegationJTI = &jti
	}
	return nil
}

func (m *mockRepository) TerminateRun(_ context.Context, id string) (*Run, error) {
	if m.terminateRunErr != nil {
		return nil, m.terminateRunErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok || r.DeletedAt != nil {
		return nil, ErrNotFound
	}
	now := time.Now()
	if !r.State.Terminal() {
		r.State, r.CompletedAt = RunStateTerminated, &now
	}
	r.DeletedAt = &now
	cp := *r
	return &cp, nil
}

func (m *mockRepository) RecordSandboxDeleted(_ context.Context, run Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sandboxDeleted = append(m.sandboxDeleted, run.ID)
	return nil
}

func (m *mockRepository) CancelRunsByAgentType(_ context.Context, agentTypeID string) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var cancelled []Run
	for _, r := range m.runs {
		if r.AgentTypeID != agentTypeID {
			continue
		}
		switch r.State {
		case RunStateIdle, RunStateCompleting:
			r.State = RunStateCompleted
		case RunStatePending, RunStateStarting, RunStateActive:
			r.State = RunStateFailed
		default:
			continue
		}
		cancelled = append(cancelled, *r)
	}
	return cancelled, nil
}

func (m *mockRepository) StartingRunsPerPod(_ context.Context, agentTypeID string, assignedSince time.Time) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	for _, r := range m.runs {
		if r.AgentTypeID != agentTypeID {
			continue
		}
		occupies, _ := r.State.OccupiesPod()
		recent := occupies && r.State != RunStatePending && r.StartedAt != nil && r.StartedAt.After(assignedSince)
		if r.State == RunStateStarting || recent {
			counts[r.PodName]++
		}
	}
	return counts, nil
}

// podCounts counts the agent's runs whose state matches, keyed by pod name.
func (m *mockRepository) podCounts(agentTypeID string, match func(RunState) bool) map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	for _, r := range m.runs {
		if r.AgentTypeID == agentTypeID && match(r.State) {
			counts[r.PodName]++
		}
	}
	return counts
}

func (m *mockRepository) AgentRunCounts(_ context.Context, agentTypeID string) (AgentRunCounts, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var c AgentRunCounts
	for _, r := range m.runs {
		if r.AgentTypeID != agentTypeID {
			continue
		}
		switch r.State {
		case RunStatePending:
			c.Pending++
		case RunStateStarting:
			c.Starting++
		case RunStateActive, RunStateIdle, RunStateCompleting:
			c.Active++
		}
	}
	return c, nil
}

// WithAgentLock serialises fn per repository and records that the lock is held while it runs.
func (m *mockRepository) WithAgentLock(ctx context.Context, _ string, fn func(ctx context.Context) error) error {
	m.agentLockCalls.Add(1)
	m.agentLock.Lock()
	defer m.agentLock.Unlock()
	m.agentLockHeld.Store(true)
	defer m.agentLockHeld.Store(false)
	return fn(ctx)
}

func (m *mockRepository) ReapStaleRuns(_ context.Context, staleDuration, activeSilence time.Duration, _ []TenantClaimConfig) (reaped []Run, err error) {
	if activeSilence <= 0 || activeSilence > staleDuration {
		activeSilence = staleDuration
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		cutoff := time.Now().Add(-staleDuration)
		if r.State == RunStateActive {
			cutoff = time.Now().Add(-activeSilence)
		}
		if r.UpdatedAt.IsZero() || r.UpdatedAt.After(cutoff) {
			continue
		}
		// Recent events act as a liveness heartbeat (mirrors the NOT EXISTS clause in
		// PostgresRepository.ReapStaleRuns): an actively-streaming run is not reaped.
		recentEvent := false
		for _, e := range m.events[r.ID] {
			if e.CreatedAt.After(cutoff) {
				recentEvent = true
				break
			}
		}
		if recentEvent {
			continue
		}
		switch r.State {
		case RunStateActive, RunStateStarting, RunStatePending:
			r.State = RunStateFailed
		case RunStateIdle:
			r.State = RunStateCompleted
		default:
			continue
		}
		reaped = append(reaped, *r)
	}
	return reaped, nil
}

func (m *mockRepository) AppendRunEvent(_ context.Context, e RunEvent) (int64, error) {
	if m.appendRunEventErr != nil {
		return 0, m.appendRunEventErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextSeqNo++
	e.SequenceNo = m.nextSeqNo
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	m.events[e.RunID] = append(m.events[e.RunID], e)
	return e.SequenceNo, nil
}

func (m *mockRepository) ListRunEvents(_ context.Context, runID string, afterSeqNo int64) ([]RunEvent, error) {
	if m.listRunEventsErr != nil {
		return nil, m.listRunEventsErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RunEvent
	for _, e := range m.events[runID] {
		if e.SequenceNo > afterSeqNo {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *mockRepository) LinkRunSources(_ context.Context, tenantID, runID string, sources []RunSource) (error, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.TenantID != tenantID {
		return nil, ErrNotFound
	}
	r.Sources = mergeRunSources(r.Sources, sources)
	return nil, nil
}

func (m *mockRepository) AppendRunMessage(_ context.Context, msg RunMessage) (error, error) {
	if m.appendRunMessageErr != nil {
		return nil, m.appendRunMessageErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = append(m.messages, msg)
	if r, ok := m.runs[msg.RunID]; ok {
		r.Sources = mergeRunSources(r.Sources, msg.Sources)
	}
	return m.linkErr, nil
}

// SetRunSummary mirrors the real postgres set-once semantics: the first summary
// wins (WHERE summary IS NULL) and a missing run is a no-op returning nil
// (UPDATE affects 0 rows). Keep this in sync with PostgresRepository.SetRunSummary.
func (m *mockRepository) SetRunSummary(_ context.Context, runID, summary string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, r := range m.runs {
		if r.ID == runID {
			if m.runs[i].Summary == nil {
				m.runs[i].Summary = &summary
			}
			return nil
		}
	}
	return nil
}

// ── mockK8s ───────────────────────────────────────────────────────────────────

type mockK8s struct {
	mu sync.Mutex
	// podIPErr makes PodIP fail.
	podIPErr                error
	provisionedAgentTypes   []string
	provisionedMissing      []string
	deprovisionedAgentTypes []string
	deletedSandboxes        []string
	// noReadyPods makes AgentPods report no pod, and unreadyPods one live pod that is not Ready.
	noReadyPods, unreadyPods bool
	// livePod and livePodErr are what LivePod reports.
	livePod    bool
	livePodErr error

	provisionAgentTypeErr   error
	ensureAgentGrantErr     error
	deprovisionAgentTypeErr error
	// coldLive is what LiveAgentPods reports. bound records the pool pods BindPod bound. bindErr fails every
	// bind, and a nil bindErr with bindOK unset reports a tenant with no pool Deployment.
	coldLive []agentPod
	bound    []string
	// boundBusy records whether each bind labeled the pod busy, and busyPods the pods MarkPodBusy labeled.
	boundBusy []bool
	busyPods  []string
	bindErr   error
	bindOK    bool
	// onBind runs inside a successful BindPod when set.
	onBind func()
	// onDeprovision runs inside DeprovisionAgentType when set.
	onDeprovision func()
	// readyPods is how many pods AgentPods reports, named testPodName(i). Zero means one.
	readyPods int
	// warm and resizing are the indexes of the pods AgentPods reports warm and with a pending resize.
	warm, resizing []int
	// config is the agent config hash of the pods AgentPods reports, apart from oldPods, the indexes of pods on
	// another config.
	config  string
	oldPods []int
	// gonePods are the pods MarkPodBusy reports gone.
	gonePods              []string
	sandboxEndpoint       string
	lookupSandbox         Sandbox
	lookupFound           bool
	lookupErr             error
	provisionSandboxCalls int
	provisionKubeClusters []kubeconfig.Cluster
	provisionSpec         SandboxSpec
	provisionReused       bool
	// podEnv and podLive describe the run's sandbox pod for SandboxEnvironment.
	podEnv  string
	podLive bool
	// sandboxImages overrides the SandboxImages. Unset serves a valid kora-base.
	sandboxImages       map[string]*si.SandboxImage
	imageLookups        int
	provisionSandboxErr error
	deleteSandboxErr    error
}

func (m *mockK8s) ProvisionAgentType(_ context.Context, at AgentType, _ string) error {
	if m.provisionAgentTypeErr != nil {
		return m.provisionAgentTypeErr
	}
	m.mu.Lock()
	m.provisionedAgentTypes = append(m.provisionedAgentTypes, at.ID)
	m.mu.Unlock()
	return nil
}

// ProvisionMissing records a create-only provision of the agent type.
func (m *mockK8s) ProvisionMissing(_ context.Context, at AgentType, _ string) error {
	if m.provisionAgentTypeErr != nil {
		return m.provisionAgentTypeErr
	}
	m.mu.Lock()
	m.provisionedMissing = append(m.provisionedMissing, at.ID)
	m.mu.Unlock()
	return nil
}

func (m *mockK8s) DeprovisionAgentType(_ context.Context, at AgentType, _ string) error {
	if m.onDeprovision != nil {
		m.onDeprovision()
	}
	if m.deprovisionAgentTypeErr != nil {
		return m.deprovisionAgentTypeErr
	}
	m.mu.Lock()
	m.deprovisionedAgentTypes = append(m.deprovisionedAgentTypes, at.ID)
	m.mu.Unlock()
	return nil
}

func (m *mockK8s) AgentPods(_ context.Context, _ AgentType, _ string) (agentPods, error) {
	if m.noReadyPods {
		return agentPods{}, nil
	}
	if m.unreadyPods {
		return agentPods{Live: []agentPod{{Name: testPodName(0), Config: m.config}}}, nil
	}
	pods := agentPods{}
	for i := range max(m.readyPods, 1) {
		pods.Live = append(pods.Live, agentPod{
			Name: testPodName(i), IP: testPodIP(i), Ready: true,
			Warm: slices.Contains(m.warm, i), Resizing: slices.Contains(m.resizing, i), Config: m.config,
		})
		if slices.Contains(m.oldPods, i) {
			pods.Live[i].Config = "stale"
		}
	}
	return pods, nil
}

func (m *mockK8s) PodIP(_ context.Context, _, name string) (string, error) {
	if m.podIPErr != nil {
		return "", m.podIPErr
	}
	// A run seeded with no pod name reaches the first pod.
	var i int
	_, _ = fmt.Sscanf(name, "pod-%d", &i)
	return testPodIP(i), nil
}

func (m *mockK8s) MarkPodBusy(_ context.Context, _, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.gonePods, name) {
		return false, nil
	}
	m.busyPods = append(m.busyPods, name)
	return true, nil
}

// testPodName is the name of the mock pod at index i.
func testPodName(i int) string { return fmt.Sprintf("pod-%d", i) }

// testPodIP is the IP of the mock pod at index i.
func testPodIP(i int) string { return fmt.Sprintf("10.0.0.%d", i+1) }

// testPod is the session-manager target of the mock pod at index i.
func testPod(slug string, i int, namespace string) sessionmanager.Pod {
	return sessionmanager.PodAt(testPodIP(i), slug, namespace)
}

func (m *mockK8s) LiveAgentPods(context.Context, AgentType, string) (agentPods, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return agentPods{Live: m.coldLive}, nil
}

func (m *mockK8s) BindPod(_ context.Context, _ AgentType, _ string, busy bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.bindErr != nil:
		return "", m.bindErr
	case !m.bindOK:
		return "", errNoPoolDeployment
	}
	name := testPodName(len(m.bound))
	m.bound = append(m.bound, name)
	m.boundBusy = append(m.boundBusy, busy)
	if m.onBind != nil {
		m.onBind()
	}
	return name, nil
}

func (m *mockK8s) LivePod(_ context.Context, _ AgentType, _ string, _ time.Duration) (bool, error) {
	return m.livePod, m.livePodErr
}

func (m *mockK8s) ProvisionSandbox(ctx context.Context, _ Run, _, _ string, spec SandboxSpec) (Sandbox, error) {
	m.provisionKubeClusters = spec.KubeClusters
	m.provisionSpec = spec
	m.provisionSandboxCalls++
	if m.provisionSandboxErr != nil {
		return Sandbox{}, m.provisionSandboxErr
	}
	ep := m.sandboxEndpoint
	if ep == "" {
		ep = "10.0.0.1:50051"
	}
	return Sandbox{Endpoint: ep, ExecToken: "test-exec-token", Created: !m.provisionReused}, nil
}

// validSandboxImage is a SandboxImage the operator accepted.
func validSandboxImage(name, image, digest string) *si.SandboxImage {
	return &si.SandboxImage{
		ObjectMeta: metav1.ObjectMeta{Name: name, Generation: 1},
		Spec:       si.Spec{Image: image},
		Status: si.Status{Image: image, Digest: digest, ObservedGeneration: 1, Conditions: []metav1.Condition{
			{Type: si.ConditionValid, Status: metav1.ConditionTrue, Reason: "Validated"},
		}},
	}
}

func (m *mockK8s) SandboxImage(_ context.Context, _, name string) (*si.SandboxImage, error) {
	m.imageLookups++
	if m.sandboxImages == nil && name == si.BaseName {
		return validSandboxImage(si.BaseName, "ghcr.io/runkora/kora-sandbox-base:1", "sha256:base"), nil
	}
	img, ok := m.sandboxImages[name]
	if !ok {
		return nil, ErrNotFound
	}
	return img, nil
}

func (m *mockK8s) SandboxImages(_ context.Context, _ string) ([]si.SandboxImage, error) {
	out := make([]si.SandboxImage, 0, len(m.sandboxImages))
	for _, img := range m.sandboxImages {
		out = append(out, *img)
	}
	return out, nil
}

func (m *mockK8s) LookupSandbox(_ context.Context, _, _ string) (Sandbox, bool, error) {
	if m.lookupErr != nil {
		return Sandbox{}, false, m.lookupErr
	}
	return m.lookupSandbox, m.lookupFound, nil
}

func (m *mockK8s) SandboxEnvironment(_ context.Context, _, _ string) (string, bool, error) {
	return m.podEnv, m.podLive, nil
}

func (m *mockK8s) DeleteSandbox(_ context.Context, runID, _ string) (bool, error) {
	if m.deleteSandboxErr != nil {
		return false, m.deleteSandboxErr
	}
	m.mu.Lock()
	m.deletedSandboxes = append(m.deletedSandboxes, runID)
	m.mu.Unlock()
	return true, nil
}

func (m *mockK8s) GetAgentBudget(_ context.Context, _ AgentType, _ string) (*AgentBudget, error) {
	return nil, nil
}

func (m *mockK8s) EnsureAgentGrant(_ context.Context, _ AgentType, _ string) error {
	return m.ensureAgentGrantErr
}

// ── mockSMClient ──────────────────────────────────────────────────────────────

type mockSMClient struct {
	mu               sync.Mutex
	sessions         []sessionmanager.CreateSessionRequest
	sentMessages     []string
	sentIdleTimeouts []int
	sentFromPerson   []bool
	sentFrom         []*sessionmanager.From
	closedSessions   []string
	interruptedRuns  []string

	createSessionErr    error
	sendMessageErr      error
	sendMessageCalls    int
	interruptSessionErr error
	closeSessionErr     error
	// memory serves Memory by pod URL. A pod not in it reports an empty 1Gi pod.
	memory map[string]sessionmanager.Memory
	// memoryFn, when set, replaces Memory.
	memoryFn func(ctx context.Context, pod sessionmanager.Pod) (sessionmanager.Memory, error)
	// unboundChecks is how many bound checks answer unbound before the pod serves its agent.
	unboundChecks, boundChecks int
}

func (m *mockSMClient) CreateSession(_ context.Context, _ sessionmanager.Pod, req sessionmanager.CreateSessionRequest) error {
	if m.createSessionErr != nil {
		return m.createSessionErr
	}
	m.mu.Lock()
	m.sessions = append(m.sessions, req)
	m.mu.Unlock()
	return nil
}

func (m *mockSMClient) SendMessage(_ context.Context, _ sessionmanager.Pod, _, content string, idleTimeoutSecs int, fromPerson bool, from *sessionmanager.From) error {
	m.mu.Lock()
	m.sendMessageCalls++
	m.mu.Unlock()
	if m.sendMessageErr != nil {
		return m.sendMessageErr
	}
	m.mu.Lock()
	m.sentMessages = append(m.sentMessages, content)
	m.sentIdleTimeouts = append(m.sentIdleTimeouts, idleTimeoutSecs)
	m.sentFromPerson = append(m.sentFromPerson, fromPerson)
	m.sentFrom = append(m.sentFrom, from)
	m.mu.Unlock()
	return nil
}

func (m *mockSMClient) InterruptSession(_ context.Context, _ sessionmanager.Pod, runID string) error {
	if m.interruptSessionErr != nil {
		return m.interruptSessionErr
	}
	m.mu.Lock()
	m.interruptedRuns = append(m.interruptedRuns, runID)
	m.mu.Unlock()
	return nil
}

func (m *mockSMClient) CloseSession(_ context.Context, _ sessionmanager.Pod, runID string) error {
	if m.closeSessionErr != nil {
		return m.closeSessionErr
	}
	m.mu.Lock()
	m.closedSessions = append(m.closedSessions, runID)
	m.mu.Unlock()
	return nil
}

func (m *mockSMClient) Bound(_ context.Context, _ sessionmanager.Pod) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.boundChecks++
	return m.boundChecks > m.unboundChecks, nil
}

func (m *mockSMClient) Memory(ctx context.Context, pod sessionmanager.Pod) (sessionmanager.Memory, error) {
	if m.memoryFn != nil {
		return m.memoryFn(ctx, pod)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if mem, ok := m.memory[pod.URL]; ok {
		return mem, nil
	}
	return sessionmanager.Memory{LimitBytes: testPodMemory}, nil
}

// The memory.max of a mock pod, the placement watermark and the starting-run allowance.
const (
	testPodMemory    = 1 << 30
	testWatermark    = 0.5
	testRunAllowance = 100 << 20
)

// testAllowance is testRunAllowance as a quantity.
var testAllowance = *resource.NewQuantity(testRunAllowance, resource.BinarySI)

// ── test wiring helpers ───────────────────────────────────────────────────────

func newTestService(t *testing.T) (*testServiceFacade, *mockRepository, *mockK8s, *mockSMClient) {
	t.Helper()
	return newTestServiceWithEval(t, &allowAllEvaluator{})
}

func newTestServiceWithEval(t *testing.T, eval policy.Evaluator) (*testServiceFacade, *mockRepository, *mockK8s, *mockSMClient) {
	t.Helper()
	repo := newMockRepository()
	k8s := &mockK8s{}
	sm := &mockSMClient{}
	logger := logging.NewLoggerWithOutput(io.Discard)
	authz := NewAuthz(eval)
	pubsub := NewPubSub()
	atSvc := NewAgentTypeService(
		repo, repo, k8s, authz, pubsub, lockedTenants{},
		AgentTypeServiceConfig{
			MaxConcurrentRuns: 5,
			TenantNamespaceFn: func(tenantID string) string { return "kora-tenant-" + tenantID },
		},
		logger,
	)
	runSvc, err := NewRunService(
		repo, repo, sm, k8s, pubsub, authz, repo, k8s, k8s, k8s, repo, repo,
		RunServiceConfig{
			DefaultEnvironmentSize: testSizes.Default,
			TenantNamespaceFn:      func(tenantID string) string { return "kora-tenant-" + tenantID },
			SandboxGuardrails:      SandboxGuardrails{ProvisionAttempts: 2, ProvisionBackoffSecs: 1, ProvisionBudgetSecs: 60},
			Brand:                  brand.MustNew("kora"),
			PlacementWatermark:     testWatermark,
			StartingRunAllowances:  NewStartingRunAllowances(testAllowance, testAllowance, testAllowance),
			StartingRunWindow:      10 * time.Second,
		},
		logger,
	)
	if err != nil {
		t.Fatal(err)
	}
	atSvc.SetEnvironmentLookup(repo)
	atSvc.SetCallerScopes(broadScopes)
	return &testServiceFacade{at: atSvc, run: runSvc}, repo, k8s, sm
}

// testSizes are the environment sizes the test services run with.
var testSizes = EnvironmentSizes{
	Default: EnvironmentSize{CPU: "2", Memory: "4Gi", Disk: "10Gi"},
	Max:     EnvironmentSize{CPU: "8", Memory: "16Gi", Disk: "50Gi"},
}

// withTenantCtx attaches a minimal PlatformClaims to ctx so that
// tenantFromContext returns the given tenant ID. Used by the test facade to
// preserve the pre-auth method shapes (which took tenantID as a parameter)
// without requiring every test to construct PlatformClaims manually.
func withTenantCtx(ctx context.Context, tenantID string) context.Context {
	return token.WithClaims(ctx, &token.PlatformClaims{
		Kora: token.KoraClaims{TenantID: tenantID},
	})
}

// withAgentCtx injects AGENT platform claims mirroring what AuthMiddleware
// stores for an identity-proxy-issued agent token: principal type AGENT, the
// logical tenant, and the agent slug (surfaced both as DisplayName and as the
// final segment of the SPIFFE path). Used by internal-callback handler tests.
func withAgentCtx(ctx context.Context, tenantID, slug string) context.Context {
	return token.WithClaims(ctx, &token.PlatformClaims{
		Kora: token.KoraClaims{
			PrincipalType: token.PrincipalTypeAgent,
			TenantID:      tenantID,
			DisplayName:   slug,
			Claims:        map[string]string{"spiffe_path": "/tenant/kora-tenant-" + tenantID + "/agent/" + slug},
		},
	})
}

// allowAllEvaluator is a permissive stub policy.Evaluator used in tests that
// are not exercising authorization logic. Service-level authz tests should use
// stubEvaluator (defined in authz_test.go) which lets each test configure
// allow/deny per scope.
type allowAllEvaluator struct{}

func (allowAllEvaluator) Check(context.Context, policy.CheckInput) (policy.Result, error) {
	return policy.Result{Allow: true, Reason: "allow-all"}, nil
}

func (allowAllEvaluator) Query(_ context.Context, in policy.QueryInput) ([]string, error) {
	out := make([]string, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		out = append(out, c.ID)
	}
	return out, nil
}

func (allowAllEvaluator) Scopes(context.Context, policy.ScopesInput) ([]string, error) {
	return nil, nil
}

func (allowAllEvaluator) ScopesExplain(context.Context, policy.ScopesInput) (*policy.ScopesExplainResult, error) {
	return &policy.ScopesExplainResult{}, nil
}

func (allowAllEvaluator) CheckBudget(context.Context, string, policy.BudgetCheckRequest) (policy.BudgetResult, error) {
	return policy.BudgetResult{Allow: true}, nil
}

func (allowAllEvaluator) GetTenantBudget(context.Context, string) (*policy.TenantBudget, error) {
	return nil, nil
}

func (allowAllEvaluator) TenantDenied(context.Context, string) (bool, error) { return false, nil }

func (allowAllEvaluator) GetBudgetCategories(context.Context, string, string, string) ([]policy.BudgetCategory, error) {
	return nil, nil
}

func (allowAllEvaluator) GetRoleBudgets(context.Context, string, []string) ([]policy.BudgetCategory, error) {
	return nil, nil
}

func (allowAllEvaluator) ListBudgets(context.Context, string) (map[policy.BudgetKey]policy.PrincipalBudget, map[string]policy.RoleBudget, error) {
	return map[policy.BudgetKey]policy.PrincipalBudget{}, map[string]policy.RoleBudget{}, nil
}

func (allowAllEvaluator) Start(context.Context) {}

// testServiceFacade wraps AgentTypeService + RunService to expose the same method set
// as the former god-object Service, so existing service_test.go tests need no changes.
type testServiceFacade struct {
	at  *AgentTypeService
	run *RunService
}

// ── AgentType delegation ──────────────────────────────────────────────────────
//
// Facade methods auto-inject claims into ctx so existing tests do not need to
// construct PlatformClaims manually. For methods taking a request struct with
// TenantID, the request value is used; for methods taking a resource ID, the
// resource's stored tenant is read from the repository and injected.

func (f *testServiceFacade) SetAgentTypeHook(fn func()) { f.at.SetAgentTypeHook(fn) }

func (f *testServiceFacade) CreateAgentType(ctx context.Context, req CreateAgentTypeRequest) (*AgentType, error) {
	return f.at.CreateAgentType(withTenantCtx(ctx, req.TenantID), req)
}

func (f *testServiceFacade) GetAgentType(ctx context.Context, id string) (*AgentType, error) {
	return f.at.GetAgentType(f.withAgentTypeTenant(ctx, id), id)
}

func (f *testServiceFacade) ListAgentTypes(ctx context.Context, tenantID string) ([]AgentType, error) {
	return f.at.ListAgentTypes(withTenantCtx(ctx, tenantID))
}

func (f *testServiceFacade) UpdateAgentType(ctx context.Context, req UpdateAgentTypeRequest) (*AgentType, error) {
	return f.at.UpdateAgentType(f.withAgentTypeTenant(ctx, req.ID), req)
}

func (f *testServiceFacade) DeleteAgentType(ctx context.Context, id string) error {
	return f.at.DeleteAgentType(f.withAgentTypeTenant(ctx, id), id)
}

// ── Run delegation ────────────────────────────────────────────────────────────

// StartAndSchedule is startAndSchedule with the request's tenant in ctx.
func (f *testServiceFacade) StartAndSchedule(ctx context.Context, req StartRunRequest) (*Run, error) {
	return startAndSchedule(withTenantCtx(ctx, req.TenantID), f.run, req)
}

// startAndSchedule starts a run, claims it and makes one scheduler attempt on it,
// which is what a RunScheduler does on its next poll. It returns the run as stored after the attempt.
func startAndSchedule(ctx context.Context, svc *RunService, req StartRunRequest) (*Run, error) {
	run, err := svc.StartRun(ctx, req)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	claimed, err := svc.queue.ClaimPendingRuns(ctx, 100, now, svc.claimConfigs())
	if err != nil {
		return nil, err
	}
	for _, c := range claimed {
		svc.startClaimed(ctx, c, now)
	}
	return svc.repo.GetRun(ctx, run.ID)
}

// claimRun returns a seeded run and a claim time, as the scheduler would hold them.
func claimRun(repo *mockRepository, id string) (Run, time.Time) {
	repo.mu.Lock()
	defer repo.mu.Unlock()
	return *repo.runs[id], time.Now()
}

func (f *testServiceFacade) GetRun(ctx context.Context, id string) (*Run, error) {
	return f.run.GetRun(f.withRunTenant(ctx, id), id)
}

func (f *testServiceFacade) GetRunWithUsage(ctx context.Context, id string) (*Run, error) {
	return f.run.GetRunWithUsage(f.withRunTenant(ctx, id), id)
}

func (f *testServiceFacade) ListRuns(ctx context.Context, tenantID, agentTypeID string) ([]Run, error) {
	var ids []string
	if agentTypeID != "" {
		ids = []string{agentTypeID}
	}
	page, err := f.run.ListRuns(withTenantCtx(ctx, tenantID), ids, RunListQuery{Limit: maxRunsLimit})
	return page.Runs, err
}

func (f *testServiceFacade) TerminateRun(ctx context.Context, id string) error {
	return f.run.TerminateRun(f.withRunTenant(ctx, id), id)
}

// withAgentTypeTenant returns ctx with claims for the agent type's stored
// tenant. Falls through with no claims if the agent type is missing — the
// service-layer call will then return ErrNotFound as expected by existing tests.
func (f *testServiceFacade) withAgentTypeTenant(ctx context.Context, id string) context.Context {
	at, err := f.at.repo.GetAgentType(ctx, id)
	if err != nil || at == nil {
		return ctx
	}
	return withTenantCtx(ctx, at.TenantID)
}

func (f *testServiceFacade) withRunTenant(ctx context.Context, id string) context.Context {
	run, err := f.run.repo.GetRun(ctx, id)
	if err != nil || run == nil {
		return ctx
	}
	return withTenantCtx(ctx, run.TenantID)
}

func (f *testServiceFacade) TransitionRunState(ctx context.Context, runID string, from, to RunState) error {
	return f.run.TransitionRunState(ctx, runID, from, to)
}

func (f *testServiceFacade) SendMessage(ctx context.Context, runID, content string) error {
	return f.run.SendMessage(f.withRunTenant(ctx, runID), runID, SendMessageRequest{Content: content})
}

func (f *testServiceFacade) InterruptRun(ctx context.Context, runID string) error {
	return f.run.InterruptRun(f.withRunTenant(ctx, runID), runID)
}

func (f *testServiceFacade) ProvisionSandbox(ctx context.Context, runID string) (Sandbox, error) {
	return f.run.ProvisionSandbox(ctx, runID, "", false)
}

func (f *testServiceFacade) PublishEvent(ctx context.Context, runID string, ev PushedEvent) error {
	return f.run.PublishEvent(ctx, runID, ev)
}

func (f *testServiceFacade) ListRunEvents(ctx context.Context, runID string, afterSeqNo int64) ([]RunEvent, error) {
	return f.run.ListRunEvents(ctx, runID, afterSeqNo)
}

func (f *testServiceFacade) SubscribeRun(runID string) (<-chan PushedEvent, func()) {
	return f.run.SubscribeRun(runID)
}

func (f *testServiceFacade) StartReaper(ctx context.Context) {
	f.run.StartReaper(ctx)
}

// seedAgentType inserts an active AgentType directly into the mock repo.
func seedAgentType(_ *testing.T, repo *mockRepository, at AgentType) AgentType {
	at.State = AgentTypeStateActive
	cp := at
	repo.agentTypes[at.ID] = &cp
	repo.slugIndex[at.TenantID+":"+at.Slug] = &cp
	return at
}

// seedRun inserts a Run directly into the mock repo. If the run's AgentTypeID
// does not yet have a corresponding AgentType in the repo, a minimal stub is
// auto-seeded so the authz layer's slug lookup succeeds. Tests that need a
// specific AgentType configuration should call seedAgentType first.
func seedRun(t *testing.T, repo *mockRepository, r Run) Run {
	if r.UpdatedAt.IsZero() {
		r.UpdatedAt = time.Now()
	}
	// A run past pending is on a pod. seedStatefulSetRun seeds one on no pool pod.
	if occupies, _ := r.State.OccupiesPod(); occupies && r.State != RunStatePending && r.PodName == "" {
		r.PodName = testPodName(0)
	}
	if _, ok := repo.agentTypes[r.AgentTypeID]; !ok && r.AgentTypeID != "" {
		seedAgentType(t, repo, AgentType{
			ID:       r.AgentTypeID,
			TenantID: r.TenantID,
			Slug:     "stub-" + r.AgentTypeID,
		})
	}
	cp := r
	repo.runs[r.ID] = &cp
	return r
}

// AdmitTenantRun records the lock the real one takes and refuses at the live count the test set.
func (m *mockRepository) AdmitTenantRun(_ context.Context, tenantID string, max *int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tenantLocks = append(m.tenantLocks, tenantID)
	return m.tenantLive, limits.Check(limits.ConcurrentRuns, *max, m.tenantLive)
}

func (m *mockRepository) RecordRunsCrossed(_ context.Context, _ string, before, ceiling int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runCrossed = append(m.runCrossed, [2]int64{before, ceiling})
	return nil
}
