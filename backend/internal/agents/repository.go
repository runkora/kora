package agents

import (
	"context"
	"encoding/json"
	"time"
)

// AgentTypeRepository is the persistence interface for agent type operations.
type AgentTypeRepository interface {
	// CreateAgentType inserts an agent type. A non-nil limit is the most live agents the tenant may
	// have; reaching it returns a *limits.ExceededError.
	CreateAgentType(ctx context.Context, at AgentType, limit *int64) error
	// ReplaceAgentType soft deletes oldID and inserts at in one transaction. Under a limit the tenant's
	// agents lock is taken first and held to the commit, so the place the delete frees cannot go to a
	// concurrent create. The insert adds no agent and takes no admission, so a lowered limit does not
	// refuse the replacement. A failure keeps the old agent.
	ReplaceAgentType(ctx context.Context, oldID string, at AgentType, limit *int64) error
	// GetAgentType, GetAgentTypeBySlug, ListAgentTypes and ListAgentTypesByEnvironment leave out deleted agent types.
	GetAgentType(ctx context.Context, id string) (*AgentType, error)
	// GetAgentTypeWithDeleted and ListAgentTypesWithDeleted include deleted agent types. Run reads use them.
	GetAgentTypeWithDeleted(ctx context.Context, id string) (*AgentType, error)
	ListAgentTypesWithDeleted(ctx context.Context, tenantID string) ([]AgentType, error)
	GetAgentTypeBySlug(ctx context.Context, tenantID, slug string) (*AgentType, error)
	ListAgentTypes(ctx context.Context, tenantID string) ([]AgentType, error)
	// ListAllAgentTypeSlugs returns the distinct set of live agent type slugs across all tenants.
	// Used by scope registration to build the per-agent-type vocabulary.
	ListAllAgentTypeSlugs(ctx context.Context) ([]string, error)
	// ListAgentTypesByEnvironment returns the agent types in a tenant that an
	// environment is attached to. An edit to the environment recompiles their grants.
	ListAgentTypesByEnvironment(ctx context.Context, tenantID, environmentID string) ([]AgentType, error)
	UpdateAgentType(ctx context.Context, at AgentType) error
	// SetAgentTypeState does a compare-and-swap: only updates if current state matches from.
	SetAgentTypeState(ctx context.Context, id string, from, to AgentTypeState) error
	// DeleteAgentType removes the row of an agent type whose first provisioning failed.
	DeleteAgentType(ctx context.Context, id string) error
	// SoftDeleteAgentType removes the agent's environment links and marks it deleted.
	SoftDeleteAgentType(ctx context.Context, id string) error
	// WithAgentLock runs fn holding the agent's lock, which placement and the scaler take before a bind.
	// Calls made with fn's ctx join its transaction.
	WithAgentLock(ctx context.Context, agentTypeID string, fn func(ctx context.Context) error) error
}

// RunRepository is the persistence interface for run operations, events, and messages.
type RunRepository interface {
	// CreateRun inserts a pending run. When the run carries a trigger and delivery id
	// and a run with the same (tenant, trigger, delivery) exists, it inserts nothing
	// and reports inserted=false.
	// A run with sources is linked, and a failed link is returned as linkErr with the run still created.
	CreateRun(ctx context.Context, r Run) (inserted bool, linkErr error, err error)
	// GetRunByDelivery returns the run started for a trigger delivery, or ErrNotFound.
	GetRunByDelivery(ctx context.Context, tenantID, triggerID, deliveryID string) (*Run, error)
	GetRun(ctx context.Context, id string) (*Run, error)
	// ListRuns returns up to q.Limit runs in q.Scope, newest first, after q.After.
	ListRuns(ctx context.Context, tenantID string, q RunListQuery) ([]Run, error)
	// RunUsageTotals returns the inference totals of the given runs in one
	// query, keyed by run id. A run with no usage rows is absent from the map.
	RunUsageTotals(ctx context.Context, tenantID string, runIDs []string) (map[string]RunUsage, error)
	// CountRunOutcomes counts the completed and failed runs in scope that
	// finished in [from, to).
	CountRunOutcomes(ctx context.Context, tenantID string, scope RunScope, from, to time.Time) (RunOutcomes, error)
	// RunStats returns the run counts and durations of the runs in scope for
	// [from, to): runs created in the window are counted by trigger, runs
	// finished in it by outcome and duration, and every run by current state.
	RunStats(ctx context.Context, tenantID string, scope RunScope, from, to time.Time) (RunStats, error)
	// SetRunState does a compare-and-swap on runs.state.
	SetRunState(ctx context.Context, id string, from, to RunState) error
	// AssignPod sets pod_name and transitions pending→starting atomically,
	// only while the run is still held under the claim taken at claimedAt.
	AssignPod(ctx context.Context, runID string, claimedAt time.Time, podName string) error
	// ListStatefulSetRuns returns the idle runs with a pod ordinal and no pod name: the idle runs an earlier
	// release placed on an agent StatefulSet pod.
	ListStatefulSetRuns(ctx context.Context) ([]Run, error)
	// MarkRunFailed transitions a run that has not ended to the failed terminal state
	// and stamps completed_at. Used to clean up synchronously when a run's start
	// fails after the row was created, so it never lingers in pending/starting
	// waiting for the stale-run reaper.
	MarkRunFailed(ctx context.Context, id string) error
	// ReleaseRunDelivery clears the delivery id of a run whose start failed, so a retry
	// of the same delivery can start a new run instead of resolving to the failed one.
	ReleaseRunDelivery(ctx context.Context, id string) error
	// SetRunDelegationJTI stamps the delegation issuance minted for a delegated
	// run at start (docs/adr/2026-07-23-delegated-agent-identity.md, Decision 3),
	// so terminal-state transitions can revoke it.
	SetRunDelegationJTI(ctx context.Context, runID, jti string) error
	// InitRunAgentConfig records the digest of the agent config a start attempt sends, when none is set.
	InitRunAgentConfig(ctx context.Context, runID, digest string) error
	// SetRunAgentConfig replaces the digest and the skills with those of the session a start attempt created.
	SetRunAgentConfig(ctx context.Context, runID, digest string, skills json.RawMessage) error
	// TerminateRun ends a live run as terminated and marks the run deleted. It returns the run.
	TerminateRun(ctx context.Context, id string) (*Run, error)
	// CancelRunsByAgentType moves every unfinished run of an agent type to a terminal state and
	// returns them. Agent deletion uses the IDs to delete sandbox pods and the JTIs to revoke delegations.
	CancelRunsByAgentType(ctx context.Context, agentTypeID string) ([]Run, error)
	// RecordSandboxDeleted records the removal of the run's sandbox once.
	RecordSandboxDeleted(ctx context.Context, run Run) error
	// ReapStaleRuns ends runs stuck in transient states for longer than
	// staleDuration and returns them in their new state:
	//   - failed:    runs transitioned pending|starting|active → failed. An unclaimed
	//                pending run of a tenant at its concurrent run limit, with the limit
	//                listed in tenants, waits for a slot and is not reaped.
	//   - completed: runs transitioned idle → completed (idle timeout missed
	//                due to a session-manager restart)
	//
	// An active run is ended after activeSilence with no events instead; zero, or a value
	// above staleDuration, means staleDuration.
	ReapStaleRuns(ctx context.Context, staleDuration, activeSilence time.Duration, tenants []TenantClaimConfig) ([]Run, error)

	// ── Events ────────────────────────────────────────────────────────────────

	AppendRunEvent(ctx context.Context, e RunEvent) (int64, error)
	ListRunEvents(ctx context.Context, runID string, afterSeqNo int64) ([]RunEvent, error)

	// SetRunSummary persists the LLM-generated task summary for a run.
	// Called asynchronously after run start; a failure does not affect the run.
	SetRunSummary(ctx context.Context, runID, summary string) error

	// ── Messages ──────────────────────────────────────────────────────────────

	// AppendRunMessage records the message and links the run with the message's sources.
	// A failed link is returned as linkErr with the message still recorded.
	AppendRunMessage(ctx context.Context, m RunMessage) (linkErr error, err error)
	// LinkRunSources adds sources to a run of the tenant and links it. A failed
	// link is returned as linkErr with the sources still recorded.
	LinkRunSources(ctx context.Context, tenantID, runID string, sources []RunSource) (linkErr error, err error)
}

// DraftRepository is the persistence interface for agent type draft operations.
// A draft has no invariants: the payload is opaque JSON. Ownership (tenant +
// created_by) is enforced by the service layer from verified claims;
// ListDrafts additionally filters at the query so a caller only ever sees
// their own drafts.
type DraftRepository interface {
	CreateDraft(ctx context.Context, d AgentTypeDraft) error
	GetDraft(ctx context.Context, id string) (*AgentTypeDraft, error)
	ListDrafts(ctx context.Context, tenantID, createdBy string) ([]AgentTypeDraft, error)
	// UpdateDraft fully replaces the draft payload and bumps updated_at.
	UpdateDraft(ctx context.Context, id string, payload json.RawMessage) error
	DeleteDraft(ctx context.Context, id string) error
	// DeleteDraftsOlderThan removes drafts whose updated_at predates cutoff and
	// returns how many were deleted. Used by the draft reaper.
	DeleteDraftsOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}

// EnvironmentRepository is the persistence interface for environment operations.
type EnvironmentRepository interface {
	CreateEnvironment(ctx context.Context, env Environment) error
	GetEnvironment(ctx context.Context, tenantID, id string) (*Environment, error)
	ListEnvironments(ctx context.Context, tenantID string) ([]Environment, error)
	UpdateEnvironment(ctx context.Context, env Environment) error
	DeleteEnvironment(ctx context.Context, tenantID, id string) error
}

// Repository is the combined persistence interface for kora-agents.
// It is retained for backward-compatibility; most new code should depend on
// AgentTypeRepository, RunRepository, or EnvironmentRepository directly.
type Repository interface {
	AgentTypeRepository
	RunRepository
	EnvironmentRepository
	DraftRepository
}
