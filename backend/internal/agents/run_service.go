package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/platform/brand"
	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/clients/inference"
	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"

	"github.com/runkora/kora/backend/internal/agents/sandbox/kubeconfig"
	"github.com/runkora/kora/backend/internal/platform/observability"
)

// RunServiceConfig holds runtime parameters for RunService.
type RunServiceConfig struct {
	// SandboxGuardrails are the install's sandbox provisioning settings, sent
	// with every run (docs/adr/2026-09-29-agent-run-guardrails.md).
	SandboxGuardrails SandboxGuardrails
	// IdleTimeouts are the install's idle timeouts by how a run started; the
	// run's own is sent with its session.
	IdleTimeouts      IdleTimeouts
	TenantNamespaceFn func(tenantID string) string // maps tenant ID → k8s namespace
	// StaleRunTimeout is how long a run may stay pending, starting or active without a state update
	// before the background reaper marks it failed. Defaults to 30 minutes if zero.
	StaleRunTimeout time.Duration
	// ActiveSilenceTimeout is how long an active run may record no events before the
	// reaper fails it with run_stalled. Defaults to 15 minutes if zero.
	ActiveSilenceTimeout time.Duration
	// ReaperInterval controls how often the reaper polls. Defaults to 1 minute if zero.
	// Override in tests to speed up reaper cycles.
	ReaperInterval time.Duration
	// StartBudget is how long a run may stay pending with no agent pod Ready or coming up,
	// measured from its created_at or from when its agent last became active,
	// whichever is later, before the scheduler fails it. A run waiting for a pod that
	// is not Ready yet, for room on a Ready pod or for its agent's total does not fail.
	// A Running pod not Ready for longer than StartBudget no longer counts as not Ready yet.
	// Defaults to 3 minutes.
	StartBudget time.Duration
	// ProvisionBudget is how long a run may wait for its agent to finish
	// provisioning, measured from the run's created_at. Defaults to 10 minutes.
	ProvisionBudget time.Duration
	// StartPollInterval is how often the scheduler claims pending runs and how
	// long a released run waits before it can be claimed again. Defaults to 1 second.
	StartPollInterval time.Duration
	// WorkerConcurrency is how many runs the scheduler starts at once. Defaults to 1.
	WorkerConcurrency int
	// PlacementWatermark is the fraction of a pod's memory.max below which it takes a run.
	PlacementWatermark float64
	// StartingRunAllowances is the memory a starting run is assumed to take before the next memory reading, by harness.
	StartingRunAllowances StartingRunAllowances
	// StartingRunWindow is how long after its pod assignment a live run still counts as starting.
	StartingRunWindow time.Duration
	// DefaultEnvironmentSize sizes the built-in default environment.
	DefaultEnvironmentSize EnvironmentSize
	// SandboxMount tells the agent, in its brief, to work in the sandbox's local folder.
	SandboxMount bool
	// Brand supplies the product name for the capabilities brief and default environment.
	Brand brand.Brand
}

// RunService is the single state machine authority for agent runs.
// Every run state transition anywhere in the system goes through RunService.
type RunService struct {
	repo       RunRepository
	atRepo     AgentTypeRepository
	sm         smClient
	k8s        k8sProvisioner
	pubsub     *PubSub
	authz      *Authz
	cfg        RunServiceConfig
	logger     logging.Logger
	resolver   *ScopeResolver    // resolves the runtime-environment brief; nil = no brief
	delegation *DelegationBroker // mints/revokes run delegations; nil = issuer not wired (delegated runs fail closed)
	envs       runEnvironmentStore
	images     sandboxImageLookup
	missing    missingProvisioner
	pods       livePods
	waker      podWaker // grows a warm pod before its run; nil = no grow
	queue      runQueue
	placement  podPlacementStore
	metrics    *Metrics // run outcome and duration; nil = not recorded
	budgets    runBudgetReader
	names      personNames // reads a joined message sender's display name; nil = the agent reads the outside account
	selfToken  ServiceTokenSource
	grades     gradeReader
	chains     linkChainReader
	skills     runSkillResolver // resolves the agent's bundles at run start; nil = no skills
	// tenantLimits and sandboxLimiter enforce the concurrent sandbox limit and the sandbox size cap; nil = no limit.
	tenantLimits   limitSource
	sandboxLimiter sandboxLimiter
	// sandboxSlots holds, per tenant, the one-place queue in front of the sandbox lock; see holdSandboxSlot.
	sandboxSlots sync.Map
	// tenantRuns and tenantRunStore give the claim its weights and enforce the concurrent run limit at placement; nil = weight 1, no limit.
	tenantRuns     tenantRunSource
	tenantRunStore tenantRunStore
	// wakes holds, per run ID, when this replica started the run's cold wake, until the run's first model event.
	wakes sync.Map
	// attempts and schedulerDone track the scheduler started by StartScheduler.
	attempts      sync.WaitGroup
	schedulerDone chan struct{}
}

// missingProvisioner creates an agent type's missing k8s resources without changing existing ones.
type missingProvisioner interface {
	ProvisionMissing(ctx context.Context, at AgentType, namespace string) error
}

// SetScopeResolver installs the resolver used to render the runtime-environment
// brief appended to an agent's system prompt at run start. When unset, runs start
// without the brief.
func (s *RunService) SetScopeResolver(r *ScopeResolver) { s.resolver = r }

// SetDelegationBroker installs the broker that mints a delegation issuance at
// delegated-run start and revokes it on terminal state
// (docs/adr/2026-07-23-delegated-agent-identity.md, Decision 3). When unset,
// starting a run of a delegated agent fails closed with ErrDelegationUnavailable.
func (s *RunService) SetDelegationBroker(b *DelegationBroker) { s.delegation = b }

// SetBudgetReader installs the gateway lookup that names the ceiling a
// budget_exhausted run reached, called with kora-agents' own token. When unset,
// the run_state event of a budget stop has no budget.
func (s *RunService) SetBudgetReader(r runBudgetReader, selfToken ServiceTokenSource) {
	s.budgets, s.selfToken = r, selfToken
}

// SetPodWaker installs the grow of a warm pod before a run starts on it. When unset, runs start on the pod as it is.
func (s *RunService) SetPodWaker(w podWaker) { s.waker = w }

// SetMetrics installs the instruments that record a run's outcome and duration
// when it reaches a terminal state. When unset, nothing is recorded.
func (s *RunService) SetMetrics(m *Metrics) { s.metrics = m }

// briefAccess resolves the access the runtime-environment brief describes.
// Best-effort: a nil resolver, a resolution error or no access yields nil, and the run starts without the brief.
func (s *RunService) briefAccess(ctx context.Context, at AgentType, runID string) *EffectiveAccess {
	if s.resolver == nil {
		return nil
	}
	access, err := s.resolver.EffectiveAccess(ctx, at)
	if err != nil {
		s.logger.Warn(ctx, "render capabilities brief failed; starting run without it",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil
	}
	return access
}

// systemPromptWithBrief returns the agent's system prompt with the runtime-
// environment brief for access appended (governed network + injected credentials), so the
// agent works with its guardrails rather than around them. A nil access yields the prompt unchanged.
func (s *RunService) systemPromptWithBrief(at AgentType, access *EffectiveAccess, runID string) string {
	if access == nil {
		return at.SystemPrompt
	}
	return at.SystemPrompt + renderCapabilitiesBrief(access, runWorkspaceDir(runID), s.cfg.SandboxMount, s.cfg.Brand.ProductName())
}

// ErrRunServiceProductNameEmpty is returned when the run service is built with no product name.
var ErrRunServiceProductNameEmpty = errors.New("run service: product name is empty")

// NewRunService creates a RunService with the given dependencies. It rejects an empty product name.
func NewRunService(
	repo RunRepository,
	atRepo AgentTypeRepository,
	sm smClient,
	k8s k8sProvisioner,
	pubsub *PubSub,
	authz *Authz,
	envs runEnvironmentStore,
	images sandboxImageLookup,
	missing missingProvisioner,
	pods livePods,
	queue runQueue,
	placement podPlacementStore,
	cfg RunServiceConfig,
	logger logging.Logger,
) (*RunService, error) {
	if strings.TrimSpace(cfg.Brand.ProductName()) == "" {
		return nil, ErrRunServiceProductNameEmpty
	}
	return &RunService{
		repo:      repo,
		atRepo:    atRepo,
		sm:        sm,
		k8s:       k8s,
		pubsub:    pubsub,
		authz:     authz,
		envs:      envs,
		images:    images,
		missing:   missing,
		pods:      pods,
		queue:     queue,
		placement: placement,
		cfg:       cfg,
		logger:    logger,
	}, nil
}

// authorizeStart resolves the target agent type and decides whether this caller
// may start a run of it at all: the type is theirs, its scope permits the start,
// and the identity model allows this kind of principal to initiate it.
//
// Scoped to that one question deliberately. Whether the caller may also attach a
// trigger to the run is a separate decision about a separate thing, made by
// authorizeAttribution: this one gates the action, that one gates a label on an
// action already permitted. Both run before the first write, so a refused start
// leaves nothing behind.
func (s *RunService) authorizeStart(ctx context.Context, span trace.Span, req StartRunRequest, tenantID string) (*AgentType, error) {
	at, err := s.atRepo.GetAgentType(ctx, req.AgentTypeID)
	if err != nil {
		observability.RecordFailure(span, err, errSpanGetAgentType)
		return nil, fmt.Errorf("get agent type: %w", err)
	}
	if at.TenantID != tenantID {
		return nil, ErrNotFound
	}
	if err = s.authz.checkRun(ctx, *at, "write"); err != nil {
		if errors.Is(err, ErrForbidden) {
			return nil, &runStartDeniedError{slug: at.Slug, delegated: at.IsDelegated(), deleted: at.IsDeleted()}
		}
		return nil, err
	}

	// Delegated identity model (docs/adr/2026-07-23-delegated-agent-identity.md,
	// Decision 6): only the person — a HUMAN or PAT principal — may start a run
	// of a delegated agent, because the run executes with THEIR authority.
	if err = s.authorizeDelegatedStart(ctx, span, at.IsDelegated()); err != nil {
		return nil, err
	}
	return at, nil
}

// authorizeStartRun runs StartRun's authorization steps in order: may this
// caller start this agent, may it also say a trigger is why, is the causal chain
// valid, and may it record the sources and event.
func (s *RunService) authorizeStartRun(ctx context.Context, span trace.Span, req StartRunRequest, tenantID string) (*AgentType, *StartedByTrigger, runChain, []RunSource, error) {
	at, err := s.authorizeStart(ctx, span, req, tenantID)
	if err != nil {
		return nil, nil, runChain{}, nil, err
	}
	startedBy, err := s.authorizeAttribution(ctx, span, req)
	if err != nil {
		return nil, nil, runChain{}, nil, err
	}
	chain, err := requestChain(ctx, s.repo, startedBy, req.CausedBy, req.ChainDepth, "")
	if err != nil {
		observability.RecordFailure(span, err, errSpanAuthorizeTriggerAttribution)
		return nil, nil, runChain{}, nil, err
	}
	sources, err := authorizeRunRecord(ctx, span, req.Sources, req.Event)
	if err != nil {
		return nil, nil, runChain{}, nil, err
	}
	return at, startedBy, chain, sources, nil
}

// StartRun writes a pending run and returns it. A RunScheduler starts it on a
// pod (docs/adr/2026-10-12-run-scheduling.md). A repeat call for the same trigger
// delivery (docs/adr/2026-11-08-start-run-idempotent-on-delivery.md) starts nothing:
// it returns the first run with AlreadyStarted set, after the same authorization. Tenant and created_by are
// derived from the verified platform claims in ctx; request-body values are
// ignored.
//
// Returns ErrForbidden (a *runStartDeniedError naming the missing scope) if Authz.checkRun refuses the write: no
// agents:runs:{slug}:write, no agents:runs:delegated:write for a delegated
// agent, and no owner access. The handler maps that to 403, not 404 and not 500: a refusal is the
// caller's answer, and kora-triggers relies on being able to tell it apart
// from a broken service — it retries a 403 while a freshly created trigger's
// grant propagates into the policy bundle, which it cannot do if a refusal
// reads as an internal error.
func (s *RunService) StartRun(ctx context.Context, req StartRunRequest) (started *Run, retErr error) {
	tenantID := tenantFromContext(ctx)
	ctx, span := agentsTracer.Start(ctx, "agents.StartRun",
		trace.WithAttributes(observability.AgentIDKey.String(req.AgentTypeID)),
	)
	defer span.End()

	// Once the run row exists, a later failure fails it at once and revokes a
	// delegation minted before the failure.
	var createdRunID, mintedJTI string
	defer func() {
		if retErr != nil {
			s.cleanupFailedStart(ctx, createdRunID, mintedJTI)
		}
	}()
	req.TenantID = tenantID
	// created_by is always the verified token subject — the request body cannot set
	// it (prevents attribution spoofing).
	createdBy := ""
	if claims, ok := token.ClaimsFromContext(ctx); ok {
		createdBy = claims.Subject
	}

	at, startedBy, chain, sources, err := s.authorizeStartRun(ctx, span, req, tenantID)
	if err != nil {
		return nil, err
	}
	linkRunID, err := s.linkRunOf(ctx, span, startedBy, req.CausedBy, req.LinkRunID, req.LinkRunAgent, tenantID)
	if err != nil {
		return nil, err
	}
	if err = authorizeRunReferences(ctx, req.References); err != nil {
		observability.RecordFailure(span, err, errSpanAuthorizeRunSources)
		return nil, err
	}

	run := Run{
		ID:          uuid.NewString(),
		TenantID:    req.TenantID,
		AgentTypeID: req.AgentTypeID,
		State:       RunStatePending,
		CreatedBy:   createdBy,
		// Derived from the agent type (reads join it); carried on the response
		// so run surfaces know the governance posture without a second lookup.
		IdentityMode: at.IdentityMode.OrDefault(),
		// Nil unless a trigger started this run, which is what its absence means
		// everywhere downstream.
		StartedBy:      startedBy,
		Sources:        sources,
		InitialMessage: req.InitialMessage,
		TraceParent:    observability.TraceParent(ctx),
		CausedBy:       chain.causedBy,
		ChainDepth:     chain.depth,
		TriggerIDs:     chain.triggers,
		LinkRunID:      linkRunID,
		References:     req.References,
	}
	run.TraceID = observability.SampledTraceID(run.TraceParent)
	span.SetAttributes(observability.RunIDKey.String(run.ID), observability.AgentSlugKey.String(at.Slug))
	ctx = observability.WithRun(ctx, run.ID)
	if startedBy != nil {
		span.SetAttributes(observability.TriggerIDKey.String(startedBy.TriggerID))
		if startedBy.TriggerName != "" {
			span.SetAttributes(observability.TriggerNameKey.String(startedBy.TriggerName))
		}
	}

	inserted, linkErr, err := s.repo.CreateRun(ctx, run)
	if err != nil {
		observability.RecordFailure(span, err, errSpanCreateRun)
		return nil, fmt.Errorf("create run: %w", err)
	}
	s.recordLinkFailure(ctx, span, run.ID, linkErr)
	if !inserted {
		return s.existingRunForDelivery(ctx, span, startedBy)
	}
	createdRunID = run.ID

	// Mint the run's delegation from the CALLER's own bearer token (ADR Leg 1):
	// identity never mints delegated authority the caller does not hold, and the
	// response carries only the issuance record — the token never transits
	// kora-agents. Mint failure fails the run start (fail closed). The caller's
	// token exists only in this request, so the mint happens here.
	if at.IsDelegated() {
		jti, mintErr := s.mintRunDelegation(ctx, span, run.ID, *at, s.cfg.TenantNamespaceFn(at.TenantID))
		if mintErr != nil {
			return nil, mintErr
		}
		mintedJTI = jti
		run.DelegationJTI = &jti
	}

	// Recorded before the run is queued, so it is the run's first event. The
	// starter's claims are only in this request.
	if run.InitialMessage != "" {
		s.emitHumanMessage(ctx, run.ID, humanMessagePayload{Content: run.InitialMessage, Sender: messageSender(ctx), Event: req.Event})
	}

	// Queued last, so the scheduler never claims a run whose delegation is not yet stored.
	if err := s.queue.QueueRun(ctx, run.ID, time.Now().UTC()); err != nil {
		observability.RecordFailure(span, err, errSpanQueueRun)
		return nil, fmt.Errorf("queue run: %w", err)
	}

	s.logger.Info(ctx, "Run queued",
		logging.Field{Key: "run_id", Value: run.ID},
		logging.Field{Key: "agent_type_id", Value: run.AgentTypeID},
	)
	// The stored row carries the timestamps the caller shows.
	if stored, err := s.repo.GetRun(ctx, run.ID); err == nil {
		return stored, nil
	}
	return &run, nil
}

// errNoRowWithoutDelivery reports that CreateRun inserted no row for a run that has no trigger delivery.
var errNoRowWithoutDelivery = errors.New("no row inserted for a run without a trigger delivery")

// existingRunForDelivery returns the run an earlier call created for the same trigger
// delivery. It is StartRun's dedup path, which returns before anything is minted or
// queued; createdRunID stays empty so the failed-start cleanup cannot touch the run.
func (s *RunService) existingRunForDelivery(ctx context.Context, span trace.Span, startedBy *StartedByTrigger) (*Run, error) {
	if startedBy == nil {
		return nil, fmt.Errorf("create run: %w", errNoRowWithoutDelivery)
	}
	existing, err := s.repo.GetRunByDelivery(ctx, tenantFromContext(ctx), startedBy.TriggerID, startedBy.DeliveryID)
	if err != nil {
		observability.RecordFailure(span, err, errSpanGetRun)
		return nil, fmt.Errorf("get run by delivery: %w", err)
	}
	s.logger.Info(ctx, "Run already started for delivery",
		logging.Field{Key: "run_id", Value: existing.ID},
		logging.Field{Key: "delivery_id", Value: startedBy.DeliveryID},
	)
	existing.AlreadyStarted = true
	return existing, nil
}

// loadRunForAction loads a run together with its agent type, enforcing tenant
// scoping and an authz check for the given action ("read" or "write"). It returns
// ErrNotFound when the run is missing, belongs to another tenant, or the principal
// is forbidden (forbidden is mapped to not-found to avoid leaking existence). This
// is the single guard shared by GetRun/SendMessage/InterruptRun/TerminateRun;
// errors are recorded on the caller's active span.
func (s *RunService) loadRunForAction(ctx context.Context, runID, action string) (*Run, *AgentType, error) {
	span := trace.SpanFromContext(ctx)
	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			observability.RecordFailure(span, err, errSpanGetRun)
		}
		return nil, nil, err
	}
	if run.TenantID != tenantFromContext(ctx) {
		return nil, nil, ErrNotFound
	}
	// A read shows the runs of a deleted agent. Any other action needs a live agent.
	getAgentType := s.atRepo.GetAgentType
	if action == "read" {
		getAgentType = s.atRepo.GetAgentTypeWithDeleted
	}
	at, err := getAgentType(ctx, run.AgentTypeID)
	if err != nil {
		observability.RecordFailure(span, err, errSpanGetAgentType)
		return nil, nil, fmt.Errorf("get agent type: %w", err)
	}
	if action != "read" || !readsOwnRuns(ctx) || !isRunStarter(ctx, run) {
		if err = s.authz.checkRun(ctx, *at, action); err != nil {
			if errors.Is(err, ErrForbidden) {
				return nil, nil, ErrNotFound
			}
			return nil, nil, err
		}
	}
	// The delegated:read check runs only for a delegated run the caller did not start.
	seeAll := false
	if at.IdentityMode.OrDefault() == IdentityModeDelegated && !isRunStarter(ctx, run) {
		if seeAll, err = s.authz.canReadDelegatedRuns(ctx); err != nil {
			return nil, nil, err
		}
	}
	if err = checkDelegatedRunVisibility(ctx, at, run, seeAll); err != nil {
		return nil, nil, err
	}
	return run, at, nil
}

// loadRunToAct is loadRunForAction for a write, linking the caller's span to the run's trace.
func (s *RunService) loadRunToAct(ctx context.Context, runID string) (*Run, *AgentType, error) {
	run, at, err := s.loadRunForAction(ctx, runID, "write")
	if err == nil {
		observability.LinkToTraceParent(ctx, run.TraceParent)
	}
	return run, at, err
}

// GetRun retrieves a run by ID. Enforces tenant scoping against ctx claims and
// runs an authz check; returns ErrNotFound when the run belongs to another
// tenant (avoiding existence leak) and the same on authz deny.
func (s *RunService) GetRun(ctx context.Context, id string) (*Run, error) {
	ctx, span := agentsTracer.Start(ctx, "agents.GetRun")
	defer span.End()
	run, _, err := s.loadRunForAction(ctx, id, "read")
	if err != nil {
		return nil, err
	}
	return run, nil
}

// GetRunWithUsage is GetRun plus the run's inference usage. Existence checks
// use GetRun so they skip the usage query and its failure mode.
func (s *RunService) GetRunWithUsage(ctx context.Context, id string) (*Run, error) {
	run, err := s.GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	// The read check in GetRun is the only gate: cost follows the run's visibility.
	usage, err := s.repo.RunUsageTotals(ctx, run.TenantID, []string{run.ID})
	if err != nil {
		return nil, fmt.Errorf("get run usage: %w", err)
	}
	run.Usage = usage[run.ID]
	return run, nil
}

// ListRuns returns a page of the runs the caller may read, newest first, with both visibility rules applied in SQL.
func (s *RunService) ListRuns(ctx context.Context, agentTypeIDs []string, p RunListQuery) (RunPage, error) {
	tenantID := tenantFromContext(ctx)
	ctx, span := agentsTracer.Start(ctx, "agents.ListRuns",
		trace.WithAttributes(
			observability.AgentIDsKey.StringSlice(agentTypeIDs),
			observability.PageLimitKey.Int(p.Limit),
		),
	)
	defer span.End()
	page, err := s.listRuns(ctx, tenantID, agentTypeIDs, p)
	if err != nil {
		observability.RecordFailure(span, err, errSpanListRuns)
	}
	return page, err
}

func (s *RunService) listRuns(ctx context.Context, tenantID string, agentTypeIDs []string, p RunListQuery) (RunPage, error) {
	scope, err := s.readableRunScope(ctx, tenantID)
	if err != nil {
		return RunPage{}, err
	}
	scope.OnlyAgentTypeIDs = agentTypeIDs
	q := p
	q.Scope = scope
	// One row past the page says whether another page follows.
	q.Limit = p.Limit + 1
	runs, err := s.repo.ListRuns(ctx, tenantID, q)
	if err != nil {
		return RunPage{}, fmt.Errorf("list runs: %w", err)
	}
	page := RunPage{Runs: runs}
	if len(runs) > p.Limit {
		page.Runs = runs[:p.Limit]
	}
	// One query covers the page. The runs are already scoped to what the caller may read.
	ids := make([]string, len(page.Runs))
	for i, run := range page.Runs {
		ids[i] = run.ID
	}
	usage, err := s.repo.RunUsageTotals(ctx, tenantID, ids)
	if err != nil {
		return RunPage{}, fmt.Errorf("list run usage: %w", err)
	}
	for i := range page.Runs {
		page.Runs[i].Usage = usage[page.Runs[i].ID]
	}
	if len(runs) > p.Limit {
		last := page.Runs[len(page.Runs)-1]
		page.NextCursor = runCursor{CreatedAt: last.CreatedAt, ID: last.ID}.encode()
	}
	return page, nil
}

// readableRunScope is every agent type in the tenant whose runs the caller may
// read, plus the caller's own runs (readsOwnRuns), under the caller's delegated-run visibility.
func (s *RunService) readableRunScope(ctx context.Context, tenantID string) (RunScope, error) {
	// Deleted agents stay in scope so their runs remain readable.
	ats, err := s.atRepo.ListAgentTypesWithDeleted(ctx, tenantID)
	if err != nil {
		return RunScope{}, fmt.Errorf("list agent types: %w", err)
	}
	ids, err := s.authz.readableRunAgentTypes(ctx, ats)
	if err != nil {
		return RunScope{}, err
	}
	vis, err := s.runVisibility(ctx)
	if err != nil {
		return RunScope{}, err
	}
	return RunScope{AgentTypeIDs: ids, Vis: vis, Own: readsOwnRuns(ctx)}, nil
}

// RunOutcomes counts the caller's visible completed and failed runs in [from, to).
func (s *RunService) RunOutcomes(ctx context.Context, from, to time.Time) (RunOutcomes, error) {
	tenantID := tenantFromContext(ctx)
	ctx, span := agentsTracer.Start(ctx, "agents.RunOutcomes")
	defer span.End()
	scope, err := s.readableRunScope(ctx, tenantID)
	if err != nil {
		observability.RecordFailure(span, err, errSpanRunScope)
		return RunOutcomes{}, err
	}
	out, err := s.repo.CountRunOutcomes(ctx, tenantID, scope, from, to)
	if err != nil {
		observability.RecordFailure(span, err, errSpanCountRunOutcomes)
	}
	return out, err
}

// TerminateRun signals the session-manager to stop the subprocess and ends a live run as
// terminated. The run and its events stay, and it leaves the run lists.
// Enforces tenant scoping and authz write on the run's agent type.
func (s *RunService) TerminateRun(ctx context.Context, id string) error {
	ctx, span := agentsTracer.Start(ctx, "agents.TerminateRun")
	defer span.End()

	run, at, err := s.loadRunToAct(ctx, id)
	if err != nil {
		return err
	}
	if run.DeletedAt != nil {
		return ErrNotFound
	}
	span.SetAttributes(observability.RunStateKey.String(string(run.State)))

	// The state changes before the session closes. A closing session reports the run completed,
	// and that report must lose its compare-and-swap to terminated.
	terminated, err := s.repo.TerminateRun(ctx, id)
	if err != nil {
		observability.RecordFailure(span, err, errSpanTerminateRun)
		return err
	}
	// A live run placed on a pod may hold a session, whatever state it was read in.
	// An idle run still holds its session, and a draining pod waits for it.
	if terminated.State == RunStateTerminated && terminated.PodName != "" {
		namespace := s.cfg.TenantNamespaceFn(run.TenantID)
		target, err := s.podTarget(ctx, at.Slug, namespace, terminated.PodName)
		if err == nil {
			err = s.sm.CloseSession(ctx, target, id)
		}
		if err != nil && !errors.Is(err, sessionmanager.ErrSessionNotFound) {
			// Pod may be gone (agent type deleted, pod crashed); log and proceed with cleanup.
			s.logger.Warn(ctx, "session-manager unreachable during termination, proceeding with cleanup",
				logging.Field{Key: "run_id", Value: id},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
	}
	if terminated.State == RunStateTerminated {
		if err := recordRunState(ctx, s.repo, s.pubsub, id, RunStateTerminated, nil); err != nil {
			s.logger.Warn(ctx, "failed to persist run_state event",
				logging.Field{Key: "run_id", Value: id},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
		s.metrics.recordRunTerminal(ctx, terminated, RunStateTerminated, time.Now())
	}
	// Termination ends the delegation and the sandbox whatever state the run was in.
	s.revokeRunDelegation(ctx, terminated)
	s.deprovisionSandbox(ctx, terminated)
	return nil
}

// errSetRunState is the static span status for a run state write that failed.
var errSetRunState = errors.New("set run state")

// Transition is the canonical state machine authority for run state changes.
// It updates DB state via CAS, publishes a run_state SSE event, and on terminal
// states (completed/failed) deprovisions the sandbox pod.
func (s *RunService) Transition(ctx context.Context, runID string, from, to RunState) error {
	ctx, span := agentsTracer.Start(ctx, "agents.Transition",
		trace.WithAttributes(
			observability.RunStateFromKey.String(string(from)),
			observability.RunStateToKey.String(string(to)),
		),
	)
	defer span.End()

	if err := s.repo.SetRunState(ctx, runID, from, to); err != nil {
		// A CAS conflict is an expected race and leaves the span unset.
		if !errors.Is(err, ErrConflict) {
			observability.RecordFailure(span, err, errSetRunState)
		}
		return fmt.Errorf("transition run state %s→%s: %w", from, to, err)
	}
	s.logger.Info(ctx, "Run state transition",
		logging.Field{Key: "run_id", Value: runID},
		logging.Field{Key: "from", Value: string(from)},
		logging.Field{Key: "to", Value: string(to)},
	)
	var budget *inference.RunBudget
	if to == RunStateBudgetExhausted {
		budget = s.reachedBudget(ctx, runID)
	}
	if err := recordRunState(ctx, s.repo, s.pubsub, runID, to, budget); err != nil {
		// Log and continue. The event was still published unsequenced, and live
		// subscribers see the transition. The DB write failure is durable
		// state loss that we surface in traces; if we returned early here the
		// caller would believe the transition didn't happen, even though
		// SetRunState above already committed it.
		span.RecordError(err)
		s.logger.Error(ctx, "failed to persist run_state event",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "from", Value: string(from)},
			logging.Field{Key: "to", Value: string(to)},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}

	if to.Terminal() {
		run, err := s.repo.GetRun(ctx, runID)
		if err != nil {
			s.logger.Warn(ctx, "get run for sandbox cleanup failed",
				logging.Field{Key: "run_id", Value: runID},
				logging.Field{Key: "error", Value: err.Error()},
			)
			// The outcome is still known; only the starter and age are not.
			s.metrics.recordRunTerminal(ctx, nil, to, time.Now())
			return nil
		}
		s.metrics.recordRunTerminal(ctx, run, to, time.Now())
		// The delegation ends with the run (delegated-agent-identity ADR,
		// Decision 3): tombstone the issuance so no access survives terminal state.
		s.revokeRunDelegation(ctx, run)
		s.deprovisionSandbox(ctx, run)
	}
	return nil
}

// TransitionRunState applies a state transition signaled by the session-manager callback.
// It delegates to Transition, which is the single state machine authority.
// The name TransitionRunState is part of the session-manager HTTP callback contract.
//
// idle to active is idempotent: SendMessage already makes it for a user
// message, and the session-manager, which cannot tell a message turn from a
// turn the agent started itself, reports it again when the turn begins.
func (s *RunService) TransitionRunState(ctx context.Context, runID string, from, to RunState) error {
	err := s.Transition(ctx, runID, from, to)
	if errors.Is(err, ErrConflict) && from == RunStateIdle && to == RunStateActive {
		if run, getErr := s.repo.GetRun(ctx, runID); getErr == nil && run.State == RunStateActive {
			return nil
		}
	}
	return err
}

// deprovisionSandbox deletes the sandbox pod for a run. Best-effort — logs on
// failure but never returns an error so callers are not blocked.
func (s *RunService) deprovisionSandbox(ctx context.Context, run *Run) {
	deleteRunSandbox(ctx, s.k8s, s.repo, s.logger, *run, s.cfg.TenantNamespaceFn(run.TenantID))
}

// sandboxRemover deletes a run's sandbox pod.
type sandboxRemover interface {
	DeleteSandbox(ctx context.Context, runID, namespace string) (bool, error)
}

// sandboxDeletionRecorder records agents.sandbox.deleted.v1.
type sandboxDeletionRecorder interface {
	RecordSandboxDeleted(ctx context.Context, run Run) error
}

// deleteRunSandbox deletes the run's sandbox pod and records the deletion when there was a pod. Best-effort.
func deleteRunSandbox(ctx context.Context, k8s sandboxRemover, recorder sandboxDeletionRecorder, logger logging.Logger, run Run, namespace string) {
	deleted, err := k8s.DeleteSandbox(ctx, run.ID, namespace)
	if err != nil {
		logger.Warn(ctx, "Sandbox pod deletion failed",
			logging.Field{Key: "run_id", Value: run.ID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return
	}
	if !deleted {
		return
	}
	logger.Info(ctx, "Sandbox pod deleted",
		logging.Field{Key: "run_id", Value: run.ID},
		logging.Field{Key: "namespace", Value: namespace},
	)
	if err := recorder.RecordSandboxDeleted(ctx, run); err != nil {
		logger.Warn(ctx, "Recording the sandbox deletion failed",
			logging.Field{Key: "run_id", Value: run.ID},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// PublishEvent persists a pushed event from a session-manager pod and fans it
// out to live SSE subscribers. Durable types are written to run_events and
// carry the assigned sequence number; replay-only types are persisted and
// withheld from subscribers, who receive the same content through the delta
// events. A failed write is returned so the pushing session-manager learns the
// event was not recorded.
func (s *RunService) PublishEvent(ctx context.Context, runID string, ev PushedEvent) error {
	var writeErr error
	ev.At = eventTime()
	if durableEventType(ev.Type) {
		seqNo, err := s.repo.AppendRunEvent(ctx, RunEvent{RunID: runID, EventType: ev.Type, Payload: ev.Payload, CreatedAt: ev.At})
		if err != nil {
			// Fan out anyway, unsequenced, and report the failure. Subscribers keep
			// seeing the run while the database is down, and the pusher learns the
			// row is missing. Same shape as a failed run_state write.
			writeErr = fmt.Errorf("persist %s event: %w", ev.Type, err)
		} else {
			ev.SequenceNo = seqNo
		}
	}
	if !replayOnlyEventType(ev.Type) {
		s.pubsub.Publish(runID, ev)
	}
	s.noteFirstModelEvent(ctx, runID, ev)
	return writeErr
}

// ListRunEvents returns persisted events for a run after the given sequence number.
func (s *RunService) ListRunEvents(ctx context.Context, runID string, afterSeqNo int64) ([]RunEvent, error) {
	return s.repo.ListRunEvents(ctx, runID, afterSeqNo)
}

// SubscribeRun registers an SSE subscriber for the given run. See PubSub.Subscribe.
func (s *RunService) SubscribeRun(runID string) (<-chan PushedEvent, func()) {
	return s.pubsub.Subscribe(runID)
}

// SendMessage relays a message to the active session-manager for this run.
// Enforces tenant scoping and authz write on the run's agent type. A message
// from a trigger's SERVICE principal leaves the run's idle timeout and is
// recorded as a trigger_message (trigger routing ADR, Decision 14).
func (s *RunService) SendMessage(ctx context.Context, runID string, req SendMessageRequest) error {
	ctx, span := agentsTracer.Start(ctx, "agents.SendMessage")
	defer span.End()

	content := req.Content
	from, err := messageTrigger(ctx, req)
	if err == nil {
		err = messageSenderOf(from, req.Sender)
	}
	var chain runChain
	if err == nil {
		chain, err = requestChain(ctx, s.repo, from, req.CausedBy, req.ChainDepth, runID)
	}
	if err != nil {
		observability.RecordFailure(span, err, errSpanAuthorizeTriggerAttribution)
		return err
	}
	sources, err := authorizeRunRecord(ctx, span, req.Sources, req.Event)
	if err != nil {
		return err
	}
	run, at, err := s.loadRunToAct(ctx, runID)
	if err != nil {
		return err
	}
	if err = checkRunAcceptsMessage(ctx, at, run); err != nil {
		return err
	}
	s.nameMessageSender(ctx, run.TenantID, from)
	linkRunID, err := s.messageLinkRun(ctx, span, from, req, run)
	if err != nil {
		return err
	}

	// The message's person or agent sender. A trigger's SERVICE principal is neither, and its delivery's sender rides on from.
	sender := messageSender(ctx)
	linkErr, err := s.repo.AppendRunMessage(ctx, RunMessage{
		RunID: runID, TenantID: run.TenantID, Content: content, From: from, CausedBy: chain.causedBy, ChainDepth: chain.depth,
		Triggers: chain.triggers, Sender: sender, Sources: sources, LinkRunID: linkRunID,
		References: req.References,
	})
	if err != nil {
		observability.RecordFailure(span, err, errSpanAppendRunMessage)
		return fmt.Errorf("append run message: %w", err)
	}
	s.recordLinkFailure(ctx, span, runID, linkErr)

	// When sending to an idle run (resumed after interrupt), proactively transition
	// idle → active so the frontend sees isBusy=true and shows the stop button
	// immediately. The session-manager's disarmIdle only fires when idleTimer != nil
	// (i.e. after a full turn), so resumed sessions never get this transition otherwise.
	if run.State == RunStateIdle {
		if transErr := s.Transition(ctx, runID, RunStateIdle, RunStateActive); transErr != nil {
			s.logger.Warn(ctx, "failed to activate run before message",
				logging.Field{Key: "run_id", Value: runID},
				logging.Field{Key: "error", Value: transErr.Error()},
			)
		}
	}

	namespace := s.cfg.TenantNamespaceFn(run.TenantID)
	target, err := s.podTarget(ctx, at.Slug, namespace, run.PodName)
	if err != nil {
		observability.RecordFailure(span, err, errSpanForwardMessageToSessionManager)
		return fmt.Errorf("target pod %s: %w", run.PodName, err)
	}
	idleTimeout, fromPerson := s.messageIdleTimeout(run, at, from, sender)
	if err := s.sm.SendMessage(ctx, target, runID, content, idleTimeout, fromPerson, messageFrom(from, sender)); err != nil {
		observability.RecordFailure(span, err, errSpanForwardMessageToSessionManager)
		return fmt.Errorf("forward message to pod %s: %w", run.PodName, err)
	}

	if from != nil {
		s.emitTriggerMessage(ctx, runID, content, *from, req.Event)
		return nil
	}
	s.emitHumanMessage(ctx, runID, humanMessagePayload{Content: content, Sender: sender, Event: req.Event})
	return nil
}

// messageIdleTimeout is the idle timeout a message sends and whether a person sent it. A person's message makes
// the turn manual: a trigger run takes the agent's idle timeout, else the manual one, from here on. A message
// from a trigger or another agent sends zero, which leaves the run's timeout as it is.
func (s *RunService) messageIdleTimeout(run *Run, at *AgentType, from *StartedByTrigger, sender *MessageSender) (int, bool) {
	if from != nil || (sender != nil && sender.Type == events.PrincipalAgent) {
		return 0, false
	}
	return s.cfg.IdleTimeouts.ForPersonMessage(run.StartedBy, at.IdleTimeoutSecs), true
}

// checkRunAcceptsMessage refuses a message the run cannot take: one to a
// delegated run from anyone but its starter, or one to a run that is starting
// or has ended.
func checkRunAcceptsMessage(ctx context.Context, at *AgentType, run *Run) error {
	// Steer constraint (Decision 6): only the starter may message a delegated
	// run — tenant admins included, because the message executes with the
	// starter's authority under the starter's name.
	if err := checkDelegatedRunSteer(ctx, at, run); err != nil {
		return err
	}
	if run.State == RunStatePending || run.State == RunStateStarting {
		return ErrRunStarting
	}
	if run.State != RunStateActive && run.State != RunStateIdle {
		return fmt.Errorf("%w (state: %s)", ErrRunNotAcceptingMessages, run.State)
	}
	return checkRunHasPod(run)
}

// checkRunHasPod refuses a run with no pod name: an earlier release placed it on an agent StatefulSet pod,
// and the cutover to pool pods ends it (docs/adr/2026-11-22-agent-cold-tier.md).
func checkRunHasPod(run *Run) error {
	if run.PodName == "" {
		return fmt.Errorf("%w: the run is on no pool pod", ErrRunNotAcceptingMessages)
	}
	return nil
}

// authorizeRunRecord validates the sources and event summary a start or join
// request records on the run, and returns the de-duplicated sources.
func authorizeRunRecord(ctx context.Context, span trace.Span, sources []RunSource, event *RunEventSummary) ([]RunSource, error) {
	sources, err := authorizeRunSources(ctx, sources)
	if err != nil {
		observability.RecordFailure(span, err, errSpanAuthorizeRunSources)
		return nil, err
	}
	if err = authorizeRunEvent(ctx, event); err != nil {
		observability.RecordFailure(span, err, errSpanAuthorizeRunEvent)
		return nil, err
	}
	span.SetAttributes(sourceSpanAttributes(sources)...)
	return sources, nil
}

// messageLinkRun checks what a join links: the emitting run it names, and its references.
// An event of the run itself, routed back to it, links nothing.
func (s *RunService) messageLinkRun(ctx context.Context, span trace.Span, from *StartedByTrigger, req SendMessageRequest, run *Run) (string, error) {
	linkRunID, err := s.linkRunOf(ctx, span, from, req.CausedBy, req.LinkRunID, req.LinkRunAgent, run.TenantID)
	if err != nil {
		return "", err
	}
	if err = authorizeRunReferences(ctx, req.References); err != nil {
		observability.RecordFailure(span, err, errSpanAuthorizeRunSources)
		return "", err
	}
	if linkRunID == run.ID {
		return "", nil
	}
	return linkRunID, nil
}

// linkRunOf is the emitting run a trigger names for the run to join, "" for
// none. Only a trigger that reports the event may name one. A run that is not
// in the tenant, is not agent's when agent is set, or cannot be read, is left
// out and the start or join goes on.
func (s *RunService) linkRunOf(ctx context.Context, span trace.Span, from *StartedByTrigger, causedBy, linkRunID, agent, tenantID string) (string, error) {
	if linkRunID == "" {
		return "", nil
	}
	if from == nil || causedBy == "" {
		err := fmt.Errorf("%w: link_run_id needs a trigger and caused_by", ErrInvalidChain)
		observability.RecordFailure(span, err, errSpanAuthorizeTriggerAttribution)
		return "", err
	}
	run, err := s.repo.GetRun(ctx, linkRunID)
	if err != nil || run.TenantID != tenantID || (agent != "" && run.AgentSlug != agent) {
		reason := "the run is in another tenant or of another agent"
		if err != nil {
			reason = err.Error()
		}
		s.logger.Warn(ctx, "emitting run left out of the link",
			logging.Field{Key: "link_run_id", Value: linkRunID}, logging.Field{Key: "reason", Value: reason})
		return "", nil
	}
	return linkRunID, nil
}

// recordLinkFailure logs a link that failed while its start or join committed (docs/adr/2026-12-07-run-linking.md).
func (s *RunService) recordLinkFailure(ctx context.Context, span trace.Span, runID string, err error) {
	if err == nil {
		return
	}
	observability.RecordFailure(span, err, errSpanLinkRun)
	s.logger.Warn(ctx, "failed to link run", logging.Field{Key: "run_id", Value: runID}, logging.Field{Key: "error", Value: err.Error()})
}

// tryInitialMessage sends the initial message to the session-manager. StartRun
// already recorded it as the run's first human_message, while the starter's
// claims were in hand. The session-manager generates the run's task summary
// from this first message over its own authorized inference path (see
// internal/agents/sessionmanager/summarizer.go) and reports it back via the
// /internal/runs/{id}/summary callback.
//
// The message is the run's task, so a failed send is retried with backoff, up
// to initialMessageAttempts tries, and the last error is returned. A send that
// reached the pod but lost its reply may be delivered twice. Session-manager
// sends are not idempotent, and a duplicated task is far less harmful than a
// run with no task. The scheduler's attempt context is never canceled, only
// timed out. The timeout does not cut the retries short: the session already
// exists, and a slow session-manager gets initialMessageWindow to take the message.
func (s *RunService) tryInitialMessage(ctx context.Context, target sessionmanager.Pod, run Run) error {
	runID, msg := run.ID, run.InitialMessage
	if msg == "" {
		return nil
	}
	from := s.initialSender(ctx, run)
	// The attempt deadline may have been spent creating a slow session.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), initialMessageWindow)
	defer cancel()
	var err error
	backoff := initialMessageBackoff
	for attempt := 1; attempt <= initialMessageAttempts; attempt++ {
		// The first message is the run's task, not a person's turn: the timeout set at creation stands.
		if err = s.sm.SendMessage(ctx, target, runID, msg, 0, false, from); err == nil {
			return nil
		}
		if ctx.Err() != nil || attempt == initialMessageAttempts {
			break
		}
		s.logger.Warn(ctx, "failed to send initial message; retrying",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "attempt", Value: attempt},
			logging.Field{Key: "error", Value: err.Error()},
		)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		backoff *= 2
	}
	return err
}

// messageFrom is the sender the agent is told about: the trigger for a trigger's
// message, else the person or agent the token names. Both are nil for a platform-internal caller.
func messageFrom(trigger *StartedByTrigger, sender *MessageSender) *sessionmanager.From {
	if trigger != nil {
		return trigger.agentFrom()
	}
	return sender.agentFrom()
}

// initialSender is the sender of a run's first message. The scheduler has no
// request claims, so it reads what StartRun recorded: the trigger on the run, or
// the sender of the run's first human_message. Nil when neither exists.
func (s *RunService) initialSender(ctx context.Context, run Run) *sessionmanager.From {
	if run.StartedBy != nil {
		return run.StartedBy.agentFrom()
	}
	events, err := s.repo.ListRunEvents(ctx, run.ID, 0)
	if err != nil {
		s.logger.Warn(ctx, "could not read the first message's sender; sending it without one",
			logging.Field{Key: "run_id", Value: run.ID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil
	}
	for _, e := range events {
		if e.EventType != eventHumanMessage {
			continue
		}
		var p humanMessagePayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil
		}
		return p.Sender.agentFrom()
	}
	return nil
}

// Event types for a message sent to a run: a person's, or a trigger's.
const (
	eventHumanMessage   = "human_message"
	eventTriggerMessage = "trigger_message"
)

// triggerMessagePayload is a trigger_message event: the content, the trigger
// that sent it and the event behind it.
type triggerMessagePayload struct {
	Content     string           `json:"content"`
	TriggerID   string           `json:"trigger_id,omitempty"`
	TriggerName string           `json:"trigger_name,omitempty"`
	DeliveryID  string           `json:"delivery_id,omitempty"`
	Event       *RunEventSummary `json:"event,omitempty"`
	// Sender is who caused the delivery that sent the message, with the matched person's name when it was sent.
	Sender *RunSender `json:"sender,omitempty"`
}

// humanMessagePayload is a human_message event: the content and who sent it.
// A trigger-started run's first message has no sender and carries the event behind it.
type humanMessagePayload struct {
	Content string           `json:"content"`
	Sender  *MessageSender   `json:"sender,omitempty"`
	Event   *RunEventSummary `json:"event,omitempty"`
}

// emitHumanMessage persists a human message to run_events and fans it out via
// PubSub so live SSE subscribers and future replays both see it.
func (s *RunService) emitHumanMessage(ctx context.Context, runID string, payload humanMessagePayload) {
	s.emitMessage(ctx, runID, eventHumanMessage, payload)
}

// emitTriggerMessage records a message a trigger sent to a run that is already working.
func (s *RunService) emitTriggerMessage(ctx context.Context, runID, content string, from StartedByTrigger, event *RunEventSummary) {
	s.emitMessage(ctx, runID, eventTriggerMessage, triggerMessagePayload{
		Content:     content,
		TriggerID:   from.TriggerID,
		TriggerName: from.TriggerName,
		DeliveryID:  from.DeliveryID,
		Event:       event,
		Sender:      from.Sender,
	})
}

// personNames reads a person's display name, the one lookup a joined message's sender needs.
type personNames interface {
	PersonName(ctx context.Context, tenantID, userID string) (string, error)
}

// SetPersonNames installs the display name lookup for the sender of a joined message.
func (s *RunService) SetPersonNames(names personNames) {
	s.names = names
}

// nameMessageSender sets the display name of the person a message's sender was
// matched to. A failed lookup leaves it empty, and the agent reads the outside account.
func (s *RunService) nameMessageSender(ctx context.Context, tenantID string, from *StartedByTrigger) {
	if from == nil || from.Sender == nil || from.Sender.UserID == "" || s.names == nil {
		return
	}
	name, err := s.names.PersonName(ctx, tenantID, from.Sender.UserID)
	if err != nil {
		s.logger.Warn(ctx, "could not read the message sender's name; the agent reads the outside account",
			logging.Field{Key: "error", Value: err.Error()},
		)
		return
	}
	from.Sender.UserName = name
}

func (s *RunService) emitMessage(ctx context.Context, runID, eventType string, body any) {
	payload, err := json.Marshal(body)
	if err != nil {
		return
	}
	at := eventTime()
	seqNo, err := s.repo.AppendRunEvent(ctx, RunEvent{
		RunID:     runID,
		EventType: eventType,
		Payload:   payload,
		CreatedAt: at,
	})
	if err != nil {
		s.logger.Warn(ctx, "Failed to persist message event",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "event_type", Value: eventType},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return
	}
	s.pubsub.Publish(runID, PushedEvent{Type: eventType, Payload: payload, SequenceNo: seqNo, At: at})
}

// InterruptRun asks the session-manager to stop the agent's current turn.
// Enforces tenant scoping and authz write on the run's agent type.
func (s *RunService) InterruptRun(ctx context.Context, runID string) error {
	ctx, span := agentsTracer.Start(ctx, "agents.InterruptRun")
	defer span.End()

	run, at, err := s.loadRunToAct(ctx, runID)
	if err != nil {
		return err
	}
	// Interrupt steers the run (it redirects the agent mid-turn), so it follows
	// the same starter-only rule as SendMessage. Terminate does not: it follows
	// the visibility rule in loadRunForAction.
	if err = checkDelegatedRunSteer(ctx, at, run); err != nil {
		return err
	}
	if run.State != RunStateActive {
		return fmt.Errorf("%w (state: %s)", ErrRunNotAcceptingMessages, run.State)
	}
	if err = checkRunHasPod(run); err != nil {
		return err
	}
	namespace := s.cfg.TenantNamespaceFn(run.TenantID)
	target, err := s.podTarget(ctx, at.Slug, namespace, run.PodName)
	if err != nil {
		observability.RecordFailure(span, err, errSpanInterruptSession)
		return fmt.Errorf("target pod %s: %w", run.PodName, err)
	}
	if err = s.sm.InterruptSession(ctx, target, runID); err != nil {
		observability.RecordFailure(span, err, errSpanInterruptSession)
		return fmt.Errorf("interrupt session on pod %s: %w", run.PodName, err)
	}
	return nil
}

// AuthorizeAgentCallback verifies that the agent principal in ctx owns the
// given run before an internal callback (state transition, event push, sandbox
// provisioning) is allowed to act on it.
//
// Internal endpoints are authenticated by the agent's platform JWT, which the
// identity-proxy ext_proc sidecar injects on every outbound request from the
// agent pod (docs/adr/2026-06-04-orbit-agents-authorization-model.md). That token alone proves "an agent in this mesh", not
// "the agent that owns this run" — so this method binds the verified identity
// to the specific run: the caller must be an AGENT principal whose tenant
// matches the run's tenant and whose agent-type slug matches the run's agent
// type. Without this, any agent pod could drive another agent's runs or cross
// tenant boundaries via the otherwise-unauthenticated callback surface.
//
// Returns ErrNotFound if the run does not exist (existence is not leaked) and
// ErrForbidden on any identity mismatch.
func (s *RunService) AuthorizeAgentCallback(ctx context.Context, runID string) error {
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil || claims.Kora.PrincipalType != token.PrincipalTypeAgent {
		return ErrForbidden
	}
	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	// A terminated run takes no callbacks from the session it left behind.
	if run.DeletedAt != nil {
		return ErrNotFound
	}
	if run.TenantID != claims.Kora.TenantID {
		return ErrForbidden
	}
	at, err := s.atRepo.GetAgentType(ctx, run.AgentTypeID)
	if err != nil {
		return fmt.Errorf("get agent type for callback authz: %w", err)
	}
	if token.AgentSlug(claims) != at.Slug {
		return ErrForbidden
	}
	return nil
}

// ErrRunObjectsInvalid is returned for observed objects kora-agents cannot record.
var ErrRunObjectsInvalid = errors.New("invalid run objects")

// RecordRunObjects records the objects the egress gateway saw a run of the
// tenant create, as observed sources, and links the run
// (docs/adr/2026-12-07-run-linking.md, T5). The caller is authorized by the
// handler. A run of another tenant is ErrNotFound.
func (s *RunService) RecordRunObjects(ctx context.Context, runID, tenantID string, sources []RunSource) error {
	ctx, span := agentsTracer.Start(ctx, "agents.RecordRunObjects", trace.WithAttributes(observability.RunIDKey.String(runID)))
	defer span.End()
	if len(sources) == 0 || len(sources) > agentsclient.MaxRunSourcesPerRequest {
		err := fmt.Errorf("%w: send 1 to %d objects", ErrRunObjectsInvalid, agentsclient.MaxRunSourcesPerRequest)
		observability.RecordFailure(span, err, errSpanAuthorizeRunSources)
		return err
	}
	for i, src := range sources {
		if err := validateRunSource(src); err != nil || src.Object == nil {
			err = fmt.Errorf("%w: object %d: %w", ErrRunObjectsInvalid, i, errors.Join(err, errRunObjectInvalid))
			observability.RecordFailure(span, err, errSpanAuthorizeRunSources)
			return err
		}
		sources[i].Origin = RunSourceObserved
	}
	span.SetAttributes(sourceSpanAttributes(sources)...)
	linkErr, err := s.repo.LinkRunSources(ctx, tenantID, runID, sources)
	if err != nil {
		observability.RecordFailure(span, err, errSpanLinkRun)
		return err
	}
	s.recordLinkFailure(ctx, span, runID, linkErr)
	return nil
}

// TraceParent returns the run's stored traceparent, empty when it has none. The caller is
// authorized by the handler: the lookup is by run ID alone.
func (s *RunService) TraceParent(ctx context.Context, runID string) (string, error) {
	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		return "", err
	}
	return run.TraceParent, nil
}

// RunChain is the chain of a run of agent in tenant, empty when the run is
// not that agent's (docs/adr/2026-11-06-event-spine.md, section 7).
func (s *RunService) RunChain(ctx context.Context, runID, tenant, agent string) (runChain, error) {
	return agentRunChain(ctx, s.repo, runID, tenant, agent)
}

// ErrNoSandbox reports that a run has no sandbox. Distinct from a lookup
// failure: the caller routes work locally for the former and refuses for the
// latter.
var ErrNoSandbox = errors.New("run has no sandbox")

// GetSandbox returns the run's sandbox without creating one. The session-manager
// asks when its own memory has none, which happens after a restart, and the
// answer comes from the live pod rather than the run's workspace, which the
// agent can delete.
func (s *RunService) GetSandbox(ctx context.Context, runID string) (Sandbox, error) {
	ctx, span := agentsTracer.Start(ctx, "agents.GetSandbox")
	defer span.End()

	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		observability.RecordFailure(span, err, errSpanGetRun)
		return Sandbox{}, err
	}

	sandbox, ok, err := s.k8s.LookupSandbox(ctx, runID, s.cfg.TenantNamespaceFn(run.TenantID))
	if err != nil {
		observability.RecordFailure(span, err, errSpanLookupSandbox)
		return Sandbox{}, err
	}
	if !ok {
		return Sandbox{}, ErrNoSandbox
	}
	span.SetAttributes(observability.SandboxEndpointKey.String(sandbox.Endpoint))
	return sandbox, nil
}

// ProvisionSandbox is called by the session-manager (via kora-runtime-mcp) to
// request a sandbox pod for a run. Returns the gRPC endpoint ("podIP:port") and
// the exec token that sandbox requires.
//
// An empty environment keeps the run's current one, or the agent's default before the first sandbox.
// replace switches a live sandbox to the named environment and ends its commands; a pod already in it is reused.
func (s *RunService) ProvisionSandbox(ctx context.Context, runID string, environment string, replace bool) (Sandbox, error) {
	environment = strings.TrimSpace(environment)
	ctx, span := agentsTracer.Start(ctx, "agents.ProvisionSandbox",
		trace.WithAttributes(
			observability.EnvironmentNameKey.String(environment),
			observability.EnvironmentReplaceKey.Bool(replace),
		),
	)
	defer span.End()

	if replace && environment == "" {
		return Sandbox{}, failSpan(span, errResolveEnvironment, ErrEnvironmentRequired)
	}
	run, at, err := s.runAndAgent(ctx, runID)
	if err != nil {
		return Sandbox{}, failSpan(span, errLoadRun, err)
	}
	// A run that ended has no sandbox to come back to.
	if run.State.Terminal() || run.DeletedAt != nil {
		return Sandbox{}, failSpan(span, errLoadRun, fmt.Errorf("%w: run %s", ErrNotFound, run.State))
	}

	namespace := s.cfg.TenantNamespaceFn(run.TenantID)
	// No kubeconfig beats no sandbox, so an unresolved registry still provisions.
	kubeClusters, _ := s.sandboxKubeClusters(ctx, *at)

	spec, switching, err := s.chooseSandbox(ctx, span, *run, *at, namespace, environment, replace)
	if err != nil {
		return Sandbox{}, err
	}
	spec.KubeClusters = kubeClusters
	spec.PlaceholderEnvs = s.sandboxPlaceholderEnvs(ctx, *at)
	spec.Limit = s.sandboxLimit(run.TenantID)

	if switching {
		// Under a limit the provision removes the old pod itself, after the limit has admitted the
		// successor. A refusal then leaves the run the sandbox it has.
		if spec.Limit != nil {
			spec.Limit.ReplaceExisting = true
		} else if _, err = s.k8s.DeleteSandbox(ctx, runID, namespace); err != nil {
			return Sandbox{}, failSpan(span, errProvisionPod, fmt.Errorf("delete sandbox: %w", err))
		}
		// The target is recorded before the start to keep a failed start on the requested environment.
		if err = s.envs.SetRunEnvironment(ctx, runID, environmentIDPtr(spec.EnvironmentID)); err != nil {
			return Sandbox{}, failSpan(span, errProvisionPod, fmt.Errorf("record environment: %w", err))
		}
	}
	sandbox, err := s.k8s.ProvisionSandbox(ctx, *run, at.Slug, namespace, spec)
	s.recordSandboxRefusal(ctx, run, spec.Limit, switching, err)
	if err != nil {
		return Sandbox{}, failSpan(span, errProvisionPod, fmt.Errorf("provision sandbox pod: %w", err))
	}
	// A retry finds the pod an earlier attempt started but did not record.
	if sandbox.Created || recordedEnvironment(*run) != spec.EnvironmentID {
		action := "start"
		if replace {
			action = "replace"
		}
		s.recordSandboxEnvironment(ctx, runID, action, spec)
	}

	sandbox.CanaryHost = s.egressCanaryHost(ctx, *at)

	span.SetAttributes(observability.SandboxEndpointKey.String(sandbox.Endpoint))
	s.logger.Info(ctx, "Sandbox provisioned",
		logging.Field{Key: "run_id", Value: runID},
		logging.Field{Key: "tenant_id", Value: run.TenantID},
		logging.Field{Key: "environment", Value: spec.Environment},
		logging.Field{Key: "endpoint", Value: sandbox.Endpoint},
	)
	return sandbox, nil
}

// restoreRunEnvironment writes the environment the run record held before a replacement recorded its target.
func (s *RunService) restoreRunEnvironment(ctx context.Context, run *Run) {
	if err := s.envs.SetRunEnvironment(ctx, run.ID, run.EnvironmentID); err != nil {
		s.logger.Warn(ctx, "restoring the run's environment failed",
			logging.Field{Key: "run_id", Value: run.ID},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// chooseSandbox resolves the environment and spec of the run's next sandbox.
// switching reports a live sandbox in another environment that a replacement removes first.
func (s *RunService) chooseSandbox(ctx context.Context, span trace.Span, run Run, at AgentType, namespace, environment string, replace bool) (spec SandboxSpec, switching bool, err error) {
	envs, err := s.agentEnvironments(ctx, at)
	if err != nil {
		return SandboxSpec{}, false, failSpan(span, errResolveEnvironment, err)
	}
	current, live, err := s.currentEnvironment(ctx, run, namespace)
	if err != nil {
		return SandboxSpec{}, false, failSpan(span, errResolveEnvironment, err)
	}
	env, err := pickEnvironment(envs, environment, current)
	if err != nil {
		return SandboxSpec{}, false, failSpan(span, errResolveEnvironment, err)
	}
	switching = live && env.ID != current
	if switching && !replace {
		return SandboxSpec{}, false, failSpan(span, errResolveEnvironment, fmt.Errorf("%w; call replace_environment to switch to %q", ErrEnvironmentSwitch, env.Slug))
	}
	if err = s.sandboxSizeRefusal(run.TenantID, env.Size); err != nil {
		return SandboxSpec{}, false, failSpan(span, limits.ErrLimitExceeded, err)
	}
	spec, err = s.sandboxSpec(ctx, namespace, env)
	if err != nil {
		return SandboxSpec{}, false, failSpan(span, errResolveSandboxImage, err)
	}
	return spec, switching, nil
}

// egressCanaryHost picks a host this agent may reach, so the egress probe tests
// the agent's own path. Open egress with no named host probes a fixed host; no
// egress returns empty, which skips the probe.
func (s *RunService) egressCanaryHost(ctx context.Context, at AgentType) string {
	if s.resolver == nil {
		return ""
	}
	access, err := s.resolver.EffectiveAccess(ctx, at)
	if err != nil || access == nil {
		s.logger.Warn(ctx, "Resolving the egress canary host failed; the sandbox skips the probe",
			logging.Field{Key: "agent_type", Value: at.Slug},
			logging.Field{Key: "error", Value: fmt.Sprint(err)},
		)
		return ""
	}
	// Connector hosts first: adapters declare HTTPS APIs, while a whitelisted
	// host may serve something other than HTTPS.
	// A base host that names a port comes first, so a :6443 API server is
	// probed on :6443 rather than on :443 where nothing answers.
	var hosts []string
	for _, ce := range access.ConnectorEgress {
		if canaryBaseHost.MatchString(ce.BaseHost) {
			hosts = append(hosts, ce.BaseHost)
		}
		hosts = append(hosts, ce.Hosts...)
	}
	hosts = append(hosts, access.EnvironmentHosts...)
	hosts = append(hosts, access.OwnHosts...)
	for _, h := range hosts {
		if !strings.Contains(h, "*") {
			return h
		}
	}
	if access.Open {
		return openEgressCanaryHost
	}
	return ""
}

// canaryBaseHost admits a connection base host that names a port, in the shape
// the session-manager's probe accepts. Anything else falls back to the hosts.
var canaryBaseHost = regexp.MustCompile(`^[A-Za-z0-9.-]+:[0-9]{1,5}$`)

// openEgressCanaryHost is probed for open-egress agents that name no host: any
// host is allowed, and this one reliably answers HTTPS.
const openEgressCanaryHost = "api.github.com"

// isRetryableSessionError reports whether err means the pod was unreachable or
// not yet serving, as opposed to a request the pod rejected.
func isRetryableSessionError(err error) bool {
	if errors.Is(err, sessionmanager.ErrSessionConflict) {
		return false
	}
	var statusErr *sessionmanager.StatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == http.StatusServiceUnavailable
	}
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, syscall.ECONNREFUSED)
}

// StartReaper runs a background goroutine that periodically marks runs stuck in
// pending, starting or active as failed. It exits when ctx is canceled.
func (s *RunService) StartReaper(ctx context.Context) {
	staleDuration := s.cfg.StaleRunTimeout
	if staleDuration <= 0 {
		staleDuration = 30 * time.Minute
	}
	silence := s.cfg.ActiveSilenceTimeout
	if silence <= 0 {
		silence = 15 * time.Minute
	}
	interval := s.cfg.ReaperInterval
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.EndStatefulSetRuns(ctx)
			reaped, err := s.repo.ReapStaleRuns(withFailureCode(ctx, events.RunErrorStalled), staleDuration, silence, s.claimConfigs())
			if err != nil {
				s.logger.Error(ctx, "stale run reaper failed", logging.Field{Key: "error", Value: err.Error()})
				continue
			}
			if len(reaped) == 0 {
				continue
			}
			var failedIDs, completedIDs []string
			for _, run := range reaped {
				if run.State == RunStateFailed {
					failedIDs = append(failedIDs, run.ID)
				} else {
					completedIDs = append(completedIDs, run.ID)
				}
			}
			s.logger.Info(ctx, "reaped stale runs",
				logging.Field{Key: "failed_count", Value: len(failedIDs)},
				logging.Field{Key: "completed_count", Value: len(completedIDs)},
				logging.Field{Key: "failed_ids", Value: failedIDs},
				logging.Field{Key: "completed_ids", Value: completedIDs},
			)
			// Emit a run_state event for each terminal transition (failed for
			// active/starting, completed for idle). The reaper bypasses Transition()
			// because ReapStaleRuns already committed the DB state atomically, but it
			// still persists+publishes the event so both live subscribers and SSE
			// replay observe the terminal state. (A bespoke "run_failed" type was not
			// handled by the frontend, leaving reaped runs stuck "busy".)
			for _, run := range reaped {
				if run.State == RunStateFailed {
					s.publishReapedError(ctx, run.ID, min(silence, staleDuration))
				}
				s.publishReapedState(ctx, run.ID, run.State)
				// Reaped runs reached a terminal state outside Transition —
				// tombstone their delegation issuances here too.
				s.revokeRunDelegation(ctx, &run)
				s.deprovisionSandbox(ctx, &run)
			}
		}
	}
}

// publishReapedError records the run_error of a run the reaper failed. Every
// reaped run was silent for at least the silence window.
func (s *RunService) publishReapedError(ctx context.Context, runID string, silence time.Duration) {
	msg := fmt.Sprintf("The run recorded no events for at least %d minutes and was ended by the platform.", int(silence.Minutes()))
	payload, _ := json.Marshal(map[string]string{"code": events.RunErrorStalled, "message": msg})
	if err := s.PublishEvent(ctx, runID, PushedEvent{Type: "run_error", Payload: payload}); err != nil {
		s.logger.Warn(ctx, "reaper: failed to record run_error",
			logging.Field{Key: "run_id", Value: runID}, logging.Field{Key: "error", Value: err.Error()})
	}
}

// publishReapedState persists and publishes a run_state event for a reaper-driven
// terminal transition. ReapStaleRuns already committed the runs.state column, so
// this only records the event (for SSE replay) and notifies live subscribers.
func (s *RunService) publishReapedState(ctx context.Context, runID string, state RunState) {
	if err := recordRunState(ctx, s.repo, s.pubsub, runID, state, nil); err != nil {
		s.logger.Error(ctx, "reaper: failed to persist run_state event",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "state", Value: string(state)},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// runEventAppender is the one repository method recordRunState needs.
type runEventAppender interface {
	AppendRunEvent(ctx context.Context, e RunEvent) (int64, error)
}

// runStatePayload is a run_state event: the new state and, for a budget stop, the ceiling reached.
type runStatePayload struct {
	State  RunState             `json:"state"`
	Budget *inference.RunBudget `json:"budget,omitempty"`
}

// recordRunState persists a run_state event and publishes it to live subscribers.
// A failed write still publishes the event unsequenced, and the error goes back for the caller to log.
func recordRunState(ctx context.Context, events runEventAppender, pubsub *PubSub, runID string, state RunState, budget *inference.RunBudget) error {
	payload, err := json.Marshal(runStatePayload{State: state, Budget: budget})
	if err != nil {
		return fmt.Errorf("encode run_state: %w", err)
	}
	at := eventTime()
	seqNo, err := events.AppendRunEvent(ctx, RunEvent{RunID: runID, EventType: "run_state", Payload: payload, CreatedAt: at})
	if err != nil {
		seqNo = 0
	}
	if pubsub != nil {
		pubsub.Publish(runID, PushedEvent{Type: "run_state", Payload: payload, SequenceNo: seqNo, At: at})
	}
	return err
}

// SetRunSummary persists the LLM-generated task summary reported by a
// session-manager pod (via the /internal/runs/{id}/summary callback). The
// session-manager generates it from the run's initial message over the agent's
// own authorized, budget-attributed inference path — the only context where the
// effective model and an inference grant both exist. The write is idempotent
// (set-once): the first summary wins, so a resumed session never overwrites it.
func (s *RunService) SetRunSummary(ctx context.Context, runID, summary string) error {
	if summary == "" {
		return nil
	}
	return s.repo.SetRunSummary(ctx, runID, summary)
}

// sandboxPlaceholderEnvs resolves the env vars the sandbox sets to the
// credential placeholder, one per granted apikey connection that names one. A
// failed lookup yields none: no placeholder beats no sandbox.
func (s *RunService) sandboxPlaceholderEnvs(ctx context.Context, at AgentType) []string {
	envs, err := s.resolver.PlaceholderEnvs(ctx, at.TenantID, at.Connectors)
	if err != nil {
		s.logger.Warn(ctx, "resolve placeholder env vars for sandbox",
			logging.Field{Key: "agent_type", Value: at.Slug},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil
	}
	return envs
}

// sandboxKubeClusters resolves the Kubernetes connections whose kubeconfig the
// sandbox materializes, and reports whether that answer is complete.
//
// ready is false when the connection registry has not loaded, which
// KubeClusters reports as unresolved > 0 and is a different answer from "this
// agent has no Kubernetes connection". The sandbox pod is reused for the whole
// run rather than rebuilt, so an incomplete answer persists.
func (s *RunService) sandboxKubeClusters(ctx context.Context, at AgentType) (clusters []kubeconfig.Cluster, ready bool) {
	clusters, unresolved, err := s.resolver.KubeClusters(ctx, at.TenantID, at.Connectors)
	if err != nil {
		s.logger.Warn(ctx, "resolve kubeconfig clusters for sandbox",
			logging.Field{Key: "agent_type", Value: at.Slug},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil, false
	}
	if unresolved > 0 {
		s.logger.Warn(ctx, "connection registry has not resolved every connector for this sandbox",
			logging.Field{Key: "agent_type", Value: at.Slug},
			logging.Field{Key: "unresolved_connectors", Value: unresolved},
		)
		return clusters, false
	}
	return clusters, true
}
