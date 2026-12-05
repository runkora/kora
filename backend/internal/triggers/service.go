package triggers

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/brand"
	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	inferenceclient "github.com/runkora/kora/backend/internal/platform/clients/inference"
	policyclient "github.com/runkora/kora/backend/internal/platform/clients/policy"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	// sourceTokenTTL bounds the JIT SERVICE token minted to start a run. It only
	// needs to outlive a single StartRun call to kora-agents.
	sourceTokenTTL = 2 * time.Minute
	// dispatchTimeout bounds the detached background dispatch of a delivery.
	dispatchTimeout = 60 * time.Second
	// payloadExcerptBytes caps the stored payload excerpt for debugging.
	payloadExcerptBytes = 512
)

// sourceRunScopes are granted to every source/trigger principal at provisioning
// time, before any agent is bound. It is deliberately only the agent-type read.
// CreateTrigger now reads the agent type as the caller, so nothing in this
// package uses this grant.
//
// The broad agents:runs:read/write pair is NOT granted. Scope hierarchy is by
// prefix, so agents:runs:write covers every agents:runs:<slug>:write — granting
// it would have made the per-agent narrowing in triggerRunScopes decorative, and
// a leaked source token could start any agent in the tenant. The route scope on
// POST /api/v1/runs is authenticated-only for exactly this reason (see
// cmd/kora-agents/main.go agentRoutes); the authoritative check is
// kora-agents' own per-slug Authz.checkRun.
var sourceRunScopes = []string{"agents:types:read"}

// triggerRunScopes are the per-agent run scopes a source/trigger principal needs
// to start runs for a specific agent slug. These are the ONLY run scopes a
// trigger principal ever holds, so its blast radius is the one agent it is bound
// to.
func triggerRunScopes(slug string) []string {
	return []string{"agents:runs:" + slug + ":read", "agents:runs:" + slug + ":write"}
}

// TokenMinter mints a short-lived platform token for a non-interactive principal.
// It is satisfied by the identity service and injected from main, so the triggers
// package never imports the identity feature package.
type TokenMinter interface {
	MintServiceToken(ctx context.Context, tenantID, principalID, displayName string, ttl time.Duration) (string, error)
}

// IngestOutcome is the result of accepting an inbound delivery.
type IngestOutcome int

const (
	// IngestAccepted means the delivery was verified, recorded, and queued for dispatch.
	IngestAccepted IngestOutcome = iota
	// IngestDuplicate means the delivery id was already processed (redelivery).
	IngestDuplicate
	// IngestHandshake means the request was a provider handshake and recorded nothing.
	IngestHandshake
)

// IngestResult is what Ingest returns: the outcome, and for a handshake the reply.
type IngestResult struct {
	Outcome IngestOutcome
	Reply   map[string]string
}

// pipelineStore is the storage a delivery passes through from arrival to
// dispatch: recording it, finding the triggers that match, and the counters
// auto-pause and retention keep.
type pipelineStore interface {
	// Recording an outcome and re-deriving the delivery, through outcomeRecorder.
	outcomeStore
	// The key-first lookup and the decision record of a routed trigger.
	RoutingStore

	AutoPause(ctx context.Context, triggerID string) error
	RecordDispatchFailure(ctx context.Context, dr *DeliveryRun, reason string) error
	HoldPending(ctx context.Context, pendingID, deliveryID string, delay time.Duration, reason string) error
	ClearDeliveryReason(ctx context.Context, deliveryID string) error
	BumpConsecutiveFailures(ctx context.Context, triggerID string) (int, error)
	ClaimReplayKey(ctx context.Context, sourceID string, bodyHash []byte, providerDeliveryID string, window time.Duration) (fresh bool, err error)
	CountRedeliveries(ctx context.Context, originalID string) (int, error)
	GetDelivery(ctx context.Context, tenantID, id string) (*Delivery, error)
	GetDeliveryByProviderID(ctx context.Context, sourceID, providerDeliveryID string) (*Delivery, error)
	GetRetention(ctx context.Context, tenantID string) (days int, configured bool, err error)
	GetSource(ctx context.Context, tenantID, id string) (*WebhookSource, error)
	GetSourceByID(ctx context.Context, id string) (*WebhookSource, error)
	GetTrigger(ctx context.Context, tenantID, id string) (*Trigger, error)
	InsertDelivery(ctx context.Context, d *Delivery) (inserted bool, err error)
	InsertScheduledDelivery(ctx context.Context, d *Delivery) (inserted bool, err error)
	InsertEventDelivery(ctx context.Context, d *Delivery) (inserted bool, err error)
	InTransaction(ctx context.Context, fn func(ctx context.Context) error) error
	InSavepoint(ctx context.Context, fn func(ctx context.Context) error) error
	ListMatchableEventTriggers(ctx context.Context, tenantID, eventType string) ([]Trigger, error)
	ListDeliveries(ctx context.Context, tenantID string, filter DeliveryFilter) ([]Delivery, bool, error)
	ListDeliveryRunsForDeliveries(ctx context.Context, tenantID string, deliveryIDs []string) (map[string][]DeliveryRun, error)
	ListDeliveryKeysForDeliveries(ctx context.Context, tenantID string, deliveryIDs []string) (map[string][]DeliveryKey, error)
	ListMatchableTriggersForSource(ctx context.Context, sourceID string) ([]Trigger, error)
	RecordAccepted(ctx context.Context, sourceID string) error
	RecordSourceRejection(ctx context.Context, sourceID, reason string) error
	ResetConsecutiveFailures(ctx context.Context, triggerID string) error
	SetDeliverySender(ctx context.Context, id string, sender DeliverySender) error
	SetRetention(ctx context.Context, tenantID string, days int) error
	UpdateDeliveryOutcome(ctx context.Context, id, status string, triggerID, runID, errMsg *string) error
	InsertFeedbackOrigin(ctx context.Context, o *feedbackOrigin) error
	checkEventStore
}

// Service implements the Triggers business logic.
type Service struct {
	repo      pipelineStore
	registry  *Registry
	cipher    *secretCipher
	policy    *policyclient.Client
	agents    *agentsclient.Client
	decisions decisionModel
	minter    TokenMinter
	admission *Admission
	brand     brand.Brand
	outcomes  outcomeRecorder
	logger    logging.Logger
	metrics   *Metrics // nil records nothing
	// runChains and selfToken resolve the chain of an event an agent caused
	// from a run. Unset leaves such an event out of its run's chain.
	runChains runChainReader
	selfToken func(context.Context) (string, error)
	// senderLinks resolves a delivery's sender to a person under senderToken,
	// this binary's SYSTEM token. Unset records every sender as unmatched.
	senderLinks senderLinks
	senderToken func(context.Context) (string, error)
	objectKeys  objectKeys
	// integrations and feedback capture a delivery's origin and give it the
	// runs the delivery starts. Unset, deliveries get no feedback.
	integrations integrationLookup
	feedback     *FeedbackFollower
	// pressEval checks a check button presser's run scope. Unset fails every press.
	pressEval scopeChecker
}

// decisionModel asks the inference gateway's decision model which agent or run
// a routed delivery goes to (trigger routing ADR, Decision 3).
type decisionModel interface {
	SystemOne(ctx context.Context, bearer string, req inferenceclient.SystemOneRequest) (inferenceclient.SystemOneResponse, error)
}

// NewService constructs the delivery pipeline: verifying an inbound webhook,
// firing a trigger, and dispatching what admission has queued.
//
// metrics may be nil, in which case nothing is recorded: instrumentation is
// injected rather than reached for globally, so a caller that has not wired a
// meter gets exactly the behavior it had before.
func NewService(
	repo pipelineStore,
	registry *Registry,
	cipher *secretCipher,
	policy *policyclient.Client,
	agents *agentsclient.Client,
	decisions decisionModel,
	minter TokenMinter,
	admission *Admission,
	b brand.Brand,
	logger logging.Logger,
	metrics *Metrics,
) *Service {
	return &Service{
		metrics:   metrics,
		repo:      repo,
		registry:  registry,
		cipher:    cipher,
		policy:    policy,
		agents:    agents,
		decisions: decisions,
		minter:    minter,
		admission: admission,
		brand:     b,
		outcomes:  outcomeRecorder{repo: repo, logger: logger, metrics: metrics, providers: newProviderCache()},
		logger:    logger,
	}
}

// NewSecretCipherFromKey exposes secretCipher construction to the binary wiring.
func NewSecretCipherFromKey(key []byte) (*secretCipher, error) { return newSecretCipher(key) }

// ─── Payload retention ────────────────────────────────────────────────────────

// GetRetention returns a tenant's payload retention window.
//
// A tenant who has never chosen one inherits the platform default, and says so:
// is_default is the difference between "we picked 30" and "we picked nothing",
// which decides whether a later change to the default moves this tenant.
func (s *Service) GetRetention(ctx context.Context, tenantID string) (*RetentionSettings, error) {
	days, configured, err := s.repo.GetRetention(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !configured {
		return &RetentionSettings{PayloadDays: DefaultPayloadRetentionDays, IsDefault: true}, nil
	}
	return &RetentionSettings{PayloadDays: days}, nil
}

// SetRetention chooses how long this tenant's delivery payloads are kept.
//
// The window can only be shortened relative to the platform default. That
// asymmetry is the point: retention is a promise about third-party payload data
// the platform is holding, and a tenant extending it would raise the platform's
// exposure rather than their own.
func (s *Service) SetRetention(ctx context.Context, tenantID string, req UpdateRetentionRequest) (*RetentionSettings, error) {
	if req.PayloadDays < MinPayloadRetentionDays || req.PayloadDays > DefaultPayloadRetentionDays {
		return nil, fmt.Errorf("%w: payload_days must be between %d and %d",
			ErrValidation, MinPayloadRetentionDays, DefaultPayloadRetentionDays)
	}
	if err := s.repo.SetRetention(ctx, tenantID, req.PayloadDays); err != nil {
		return nil, err
	}
	s.logger.Info(ctx, "payload retention updated",
		logging.Field{Key: "tenant_id", Value: tenantID},
		logging.Field{Key: "payload_days", Value: req.PayloadDays},
	)
	return &RetentionSettings{PayloadDays: req.PayloadDays}, nil
}

// ─── helpers ──────────────────────────────────────────────────────────────────

// Admission bounds. The ceilings are deliberately low: these settings exist to
// protect the platform from a trigger that fires faster than its agent runs, and
// a caller who needs more parallelism than this wants more triggers, not a
// bigger number here. maxParallelCeiling matches the triggers_max_parallel_check
// constraint in the admission_control migration — validating against a looser
// bound here would turn a caller's mistake into a database error.
const (
	minParallel        int16 = 1
	maxParallelCeiling int16 = 16
	minQueueDepth      int16 = 1
	maxQueueDepth      int16 = 500
	minTimeoutSeconds  int16 = 5
	maxTimeoutSeconds  int16 = 600
	// A run's idle timeout, in seconds. The ceiling is one day.
	minIdleTimeoutSecs = 1
	maxIdleTimeoutSecs = 24 * 60 * 60
)

// What a trigger gets when the caller tunes nothing. These are business policy,
// so they live here beside the bounds rather than in the storage layer: a create
// writes them explicitly, and the matching column defaults in the migration are
// only a backstop for rows this service did not write.
//
// The default overflow is per kind (DefaultOverflowForKind) because it is the
// one setting where the right answer depends on what fired.
const (
	defaultMaxParallel    int16 = 4
	defaultMaxQueueDepth  int16 = 32
	defaultTimeoutSeconds int16 = 30
)

// Text bounds on what a trigger stores.
//
// Both columns are unbounded TEXT, so without these an authenticated caller can
// write a row of any size and, in the template's case, have it rendered into
// every prompt the trigger ever starts. The numbers are chosen to be invisible
// to real use: a name is a label a person reads in a list, and eight kilobytes
// of prompt is far past the point where a template is doing templating.
const (
	maxNameLen           = 128
	maxPromptTemplateLen = 8 << 10 // 8 KiB
	// Every delivery scans a restriction's ids, so the list stays short.
	maxSenderIDs   = 100
	maxSenderIDLen = 100
	// Every delivery searches a field for each substring.
	maxContainsValues   = 20
	maxContainsValueLen = 256
)

// validateMatchLists rejects a key with an empty value list. Such a list used
// to match every event; an absent key or an empty map still means no condition.
func validateMatchLists(field string, m map[string][]string) error {
	for key, values := range m {
		if len(values) == 0 {
			return fmt.Errorf("%w: %s values for %q must not be empty", ErrValidation, field, key)
		}
	}
	return nil
}

// validateContains checks a match_contains map's keys and substring bounds.
func validateContains(contains map[string][]string) error {
	if err := validateMatchLists("match_contains", contains); err != nil {
		return err
	}
	if err := validateFieldKeys("", contains); err != nil {
		return err
	}
	for key, subs := range contains {
		if len(subs) > maxContainsValues {
			return fmt.Errorf("%w: match_contains lists at most %d values for %q", ErrValidation, maxContainsValues, key)
		}
		for _, sub := range subs {
			if sub == "" {
				return fmt.Errorf("%w: match_contains values for %q must not be empty", ErrValidation, key)
			}
			if len(sub) > maxContainsValueLen {
				return fmt.Errorf("%w: match_contains values must be %d characters or fewer", ErrValidation, maxContainsValueLen)
			}
		}
	}
	return nil
}

// validateTextBounds checks the free-text fields of a create or update. Applied
// identically to both, so a value that could not be created cannot be edited in
// either.
func validateTextBounds(name, promptTemplate string) error {
	if len(name) > maxNameLen {
		return fmt.Errorf("%w: name must be %d characters or fewer", ErrValidation, maxNameLen)
	}
	if len(promptTemplate) > maxPromptTemplateLen {
		return fmt.Errorf("%w: prompt_template must be %d bytes or fewer", ErrValidation, maxPromptTemplateLen)
	}
	return nil
}

// Validate checks the settings against the platform bounds. Nil fields are
// unset and always valid.
//
// One implementation for create and update deliberately: a value that could not
// be created must not be reachable by editing.
func (a AdmissionSettings) Validate() error {
	if a.Overflow != nil {
		switch *a.Overflow {
		case OverflowWait, OverflowReplace, OverflowRefuse:
		default:
			return fmt.Errorf("%w: overflow must be one of %q, %q or %q", ErrValidation, OverflowWait, OverflowReplace, OverflowRefuse)
		}
	}
	if err := inRange("max_parallel", a.MaxParallel, minParallel, maxParallelCeiling); err != nil {
		return err
	}
	if err := inRange("max_queue_depth", a.MaxQueueDepth, minQueueDepth, maxQueueDepth); err != nil {
		return err
	}
	if a.IdleTimeoutSecs != nil && *a.IdleTimeoutSecs != 0 && (*a.IdleTimeoutSecs < minIdleTimeoutSecs || *a.IdleTimeoutSecs > maxIdleTimeoutSecs) {
		return fmt.Errorf("%w: idle_timeout_secs must be 0 to use the install timeout, or between %d and %d", ErrValidation, minIdleTimeoutSecs, maxIdleTimeoutSecs)
	}
	return inRange("timeout_seconds", a.TimeoutSeconds, minTimeoutSeconds, maxTimeoutSeconds)
}

// applyTo copies the settings the caller actually sent onto a trigger. An unset
// field leaves whatever the trigger already carries: the platform default on a
// create, the stored value on an update.
func (a AdmissionSettings) applyTo(t *Trigger) {
	if a.MaxParallel != nil {
		t.MaxParallel = *a.MaxParallel
	}
	if a.Overflow != nil {
		t.Overflow = *a.Overflow
	}
	if a.MaxQueueDepth != nil {
		t.MaxQueueDepth = *a.MaxQueueDepth
	}
	if a.TimeoutSeconds != nil {
		t.TimeoutSeconds = *a.TimeoutSeconds
	}
	if a.IdleTimeoutSecs != nil {
		if *a.IdleTimeoutSecs == 0 {
			t.IdleTimeout = nil // explicit clear: back to the install's timeout
		} else {
			t.IdleTimeout = new(*a.IdleTimeoutSecs)
		}
	}
	if a.DedupeEnabled != nil {
		t.DedupeEnabled = *a.DedupeEnabled
	}
	if a.AutopauseEnabled != nil {
		t.AutopauseEnabled = *a.AutopauseEnabled
	}
}

// validateAdmissionCreate checks the free text and admission settings of a
// create request. It is called from each kind's validate* function so that a bad
// value is rejected before any principal or grant is provisioned: a rejected
// create must leave nothing behind.
func validateAdmissionCreate(req CreateTriggerRequest) error {
	if err := validateTextBounds(strings.TrimSpace(req.Name), req.PromptTemplate); err != nil {
		return err
	}
	return req.Validate()
}

// applyAdmissionUpdate validates and applies a PATCH's admission tuning, with
// exactly the create-time bounds. Omitted fields leave the stored value alone.
func applyAdmissionUpdate(t *Trigger, req UpdateTriggerRequest) error {
	// applyTriggerEdits has already copied the request's text onto t, so the
	// bounds are checked against what would actually be stored — an omitted
	// field keeps the stored value and is checked against that.
	if err := validateTextBounds(t.Name, t.PromptTemplate); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	req.applyTo(t)
	return nil
}

func inRange(field string, v *int16, lo, hi int16) error {
	if v == nil {
		return nil
	}
	if *v < lo || *v > hi {
		return fmt.Errorf("%w: %s must be between %d and %d", ErrValidation, field, lo, hi)
	}
	return nil
}

// applyAdmissionCreate writes a freshly built trigger's admission settings:
// every platform default first, then whatever the caller chose over the top.
//
// The row is fully determined here rather than half here and half in the
// storage layer. Defaulting is business policy, and a create that writes zeros
// for the repository to interpret means the settings a caller reads back depend
// on which write path stored them.
func applyAdmissionCreate(t *Trigger, req CreateTriggerRequest) error {
	if err := validateAdmissionCreate(req); err != nil {
		return err
	}
	t.MaxParallel = defaultMaxParallel
	t.Overflow = DefaultOverflowForKind(t.Kind)
	t.MaxQueueDepth = defaultMaxQueueDepth
	t.TimeoutSeconds = defaultTimeoutSeconds
	t.DedupeEnabled = true
	t.AutopauseEnabled = true

	req.applyTo(t)
	return nil
}

// validateCommonTriggerCreate checks what every kind requires — a name, an
// agent binding, a prompt — plus the free-text bounds and admission settings.
// Each kind's validator adds only its own clause on top, so a new common
// requirement is one edit here, not one per kind.
func validateCommonTriggerCreate(req CreateTriggerRequest) error {
	switch {
	case strings.TrimSpace(req.Name) == "":
		return fmt.Errorf("%w: name is required", ErrValidation)
	case req.TargetKind == TargetKindRouted && req.AgentTypeID != "":
		return fmt.Errorf("%w: a routed trigger names its agents in routing.candidates, not agent_type_id", ErrValidation)
	case req.TargetKind != TargetKindRouted && req.AgentTypeID == "":
		return fmt.Errorf("%w: agent_type_id is required", ErrValidation)
	case strings.TrimSpace(req.PromptTemplate) == "":
		return fmt.Errorf("%w: prompt_template is required", ErrValidation)
	}
	return validateAdmissionCreate(req)
}

func validateWebhookTriggerCreate(req CreateTriggerRequest) error {
	return validateMatchingTriggerCreate(req, func() error {
		switch {
		case req.SourceID == "":
			return fmt.Errorf("%w: source_id is required for webhook triggers", ErrValidation)
		case strings.TrimSpace(req.EventType) == "":
			return fmt.Errorf("%w: event_type is required for webhook triggers", ErrValidation)
		case req.IgnoreOwnRuns != nil:
			return errIgnoreOwnRunsEventOnly
		}
		return nil
	})
}

// validateEventTriggerCreate checks an event trigger: a webhook trigger's
// matching, coalescing and routing on a catalog event type, with no source.
func validateEventTriggerCreate(req CreateTriggerRequest) error {
	return validateMatchingTriggerCreate(req, func() error {
		switch {
		case req.SourceID != "":
			return fmt.Errorf("%w: source_id applies to webhook triggers only", ErrValidation)
		case req.SenderRestriction != nil:
			return errSenderRestrictionWebhookOnly
		}
		if err := validateEventType(req.EventType); err != nil {
			return err
		}
		return validateEventFields(Trigger{
			EventType: req.EventType, PromptTemplate: req.PromptTemplate, MatchCondition: req.MatchCondition,
			MatchContains: req.MatchContains, Coalesce: req.Coalesce, Routing: req.Routing,
		})
	})
}

// validateEventFields refuses a field an event trigger reads that its event
// type's schema lacks, and a match_condition value outside the field's enum.
// An empty value matches an absent field and is allowed.
func validateEventFields(t Trigger) error {
	eventType := strings.TrimSpace(t.EventType)
	fields, ok := events.Fields(events.Type(eventType))
	if !ok {
		return validateEventType(eventType)
	}
	byPath := make(map[string]events.Field, len(fields))
	for _, f := range fields {
		byPath[f.Path] = f
	}
	for _, k := range referencedKeys(t) {
		if _, ok := byPath[k]; !ok {
			paths := make([]string, len(fields))
			for i, f := range fields {
				paths[i] = f.Path
			}
			return fmt.Errorf("%w: %q is not a field of %s; use one of %s", ErrValidation, k, eventType, strings.Join(paths, ", "))
		}
	}
	for k, values := range t.MatchCondition {
		enum := byPath[k].Enum
		for _, v := range values {
			if len(enum) > 0 && v != "" && !slices.Contains(enum, v) {
				return fmt.Errorf("%w: %q is not a value of %s; use one of %s", ErrValidation, v, k, strings.Join(enum, ", "))
			}
		}
	}
	return nil
}

// validateMatchingTriggerCreate runs the checks webhook and event triggers
// share around kindChecks, which checks what the kind matches on.
func validateMatchingTriggerCreate(req CreateTriggerRequest, kindChecks func() error) error {
	if err := validateTargetKind(req.TargetKind, req.Routing); err != nil {
		return err
	}
	if err := validateCommonTriggerCreate(req); err != nil {
		return err
	}
	if req.TargetKind == TargetKindRouted {
		if _, err := normalizeRouting(req.Routing); err != nil {
			return err
		}
	}
	if err := kindChecks(); err != nil {
		return err
	}
	if err := validateMatchLists("match_condition", req.MatchCondition); err != nil {
		return err
	}
	if err := validateFieldKeys(req.PromptTemplate, req.MatchCondition); err != nil {
		return err
	}
	if err := validateContains(req.MatchContains); err != nil {
		return err
	}
	_, err := coalesceForCreate(req)
	return err
}

// validateEventType requires an event type from the event catalog.
func validateEventType(eventType string) error {
	if !events.Type(strings.TrimSpace(eventType)).Known() {
		return fmt.Errorf("%w: event_type %q is not a platform event type", ErrValidation, eventType)
	}
	return nil
}

// errIgnoreOwnRunsEventOnly refuses ignore_own_runs on a trigger that is not an event trigger.
var errIgnoreOwnRunsEventOnly = fmt.Errorf("%w: ignore_own_runs applies to event triggers only", ErrValidation)

// coalesceForCreate validates a create request's coalesce setting against the
// overflow the trigger will be stored with, and returns what to store.
func coalesceForCreate(req CreateTriggerRequest) (*CoalesceConfig, error) {
	coalesce, err := normalizeCoalesce(req.Coalesce)
	if err != nil {
		return nil, err
	}
	overflow := DefaultOverflowForKind(KindWebhook)
	if req.Overflow != nil {
		overflow = *req.Overflow
	}
	if err := validateCoalesceOverflow(coalesce, overflow); err != nil {
		return nil, err
	}
	return coalesce, nil
}

// validateTargetKind checks a webhook or event trigger's target kind and that routing
// is set exactly when it is routed.
func validateTargetKind(targetKind string, routing *RoutingConfig) error {
	switch targetKind {
	case "", TargetKindAgent:
		if routing != nil {
			return fmt.Errorf("%w: routing applies only when target_kind is %q", ErrValidation, TargetKindRouted)
		}
	case TargetKindRouted:
	default:
		return fmt.Errorf("%w: target_kind must be %q or %q", ErrValidation, TargetKindAgent, TargetKindRouted)
	}
	return nil
}

// Scheduled and manual triggers have no delivery to read a sender or field
// from. Only a webhook delivery has a sender.
var (
	errSenderRestrictionWebhookOnly = fmt.Errorf("%w: sender_restriction applies to webhook triggers only", ErrValidation)
	errMatchContainsWebhookOnly     = fmt.Errorf("%w: match_contains applies to webhook and event triggers only", ErrValidation)
	errCoalesceWebhookOnly          = fmt.Errorf("%w: coalesce applies to webhook and event triggers only", ErrValidation)
	errRoutingWebhookOnly           = fmt.Errorf("%w: routing applies to webhook and event triggers only", ErrValidation)
)

// refuseRouting rejects routing on a scheduled or manual trigger (ADR Decision 1).
func refuseRouting(targetKind string, routing *RoutingConfig) error {
	if routing != nil || (targetKind != "" && targetKind != TargetKindAgent) {
		return errRoutingWebhookOnly
	}
	return nil
}

// refuseWebhookOnly rejects the webhook-only fields on another kind of trigger.
func refuseWebhookOnly(restriction *SenderRestriction, contains map[string][]string, coalesce *CoalesceConfig) error {
	if restriction != nil {
		return errSenderRestrictionWebhookOnly
	}
	if contains != nil {
		return errMatchContainsWebhookOnly
	}
	if coalesce != nil {
		return errCoalesceWebhookOnly
	}
	return nil
}

func validateScheduledTriggerCreate(req CreateTriggerRequest) error {
	if err := refuseRouting(req.TargetKind, req.Routing); err != nil {
		return err
	}
	if req.IgnoreOwnRuns != nil {
		return errIgnoreOwnRunsEventOnly
	}
	if err := validateCommonTriggerCreate(req); err != nil {
		return err
	}
	if err := refuseWebhookOnly(req.SenderRestriction, req.MatchContains, req.Coalesce); err != nil {
		return err
	}
	if req.ScheduleConfig == nil {
		return fmt.Errorf("%w: schedule_config is required for scheduled triggers", ErrValidation)
	}
	return validateScheduleConfig(req.ScheduleConfig)
}

func validateManualTriggerCreate(req CreateTriggerRequest) error {
	if err := refuseRouting(req.TargetKind, req.Routing); err != nil {
		return err
	}
	if req.IgnoreOwnRuns != nil {
		return errIgnoreOwnRunsEventOnly
	}
	if err := validateCommonTriggerCreate(req); err != nil {
		return err
	}
	if err := refuseWebhookOnly(req.SenderRestriction, req.MatchContains, req.Coalesce); err != nil {
		return err
	}
	return validateManualInputs(req.ManualConfig)
}

// validateManualInputs checks an input declaration is usable before it is
// stored. A declaration that could never be satisfied is caught here rather than
// at fire time, when the caller has no way to fix it. Shared by create and
// update so the two cannot drift.
func validateManualInputs(mc *ManualConfig) error {
	if mc == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, f := range mc.Inputs {
		if err := f.Validate(); err != nil {
			return err
		}
		if seen[f.Name] {
			return fmt.Errorf("%w: input %q is declared more than once", ErrValidation, f.Name)
		}
		seen[f.Name] = true
	}
	return nil
}

func validateScheduleConfig(sc *ScheduleConfig) error {
	if sc == nil {
		return fmt.Errorf("%w: schedule_config is required", ErrValidation)
	}
	if strings.TrimSpace(sc.CronExpression) == "" {
		return fmt.Errorf("%w: schedule_config.cron_expression is required", ErrValidation)
	}
	if strings.TrimSpace(sc.Timezone) == "" {
		return fmt.Errorf("%w: schedule_config.timezone is required", ErrValidation)
	}
	// Parse the expression in its timezone. An unparseable cron previously
	// stored fine and then silently never fired, which is the worst failure
	// mode available: the trigger looks healthy and does nothing.
	if _, _, err := ParseSchedule(sc); err != nil {
		return err
	}
	return nil
}

// truncate cuts b to at most n bytes of text a Postgres TEXT column accepts.
func truncate(b []byte, n int) string {
	return cleanText(string(b[:min(len(b), n)]))
}

// cleanText drops the invalid UTF-8 and NUL bytes a Postgres TEXT column refuses.
func cleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}

// maxPayloadBytes caps what is stored per delivery. An oversized payload is
// truncated and flagged, never rejected: the trigger should still fire, and a
// sender must not be able to break its own automation by sending a large body.
const maxPayloadBytes = 1 << 20 // 1 MiB

// capturePayload returns the body to persist, bounded by maxPayloadBytes.
func capturePayload(body []byte) []byte {
	if len(body) > maxPayloadBytes {
		return body[:maxPayloadBytes]
	}
	return body
}

// recordSourceRejection counts an inbound request that failed authentication.
//
// Best-effort by design: the caller is already being refused, and failing to
// increment a counter must not change that outcome or slow the refusal down.
func (s *Service) recordSourceRejection(ctx context.Context, sourceID, reason string) {
	if err := s.repo.RecordSourceRejection(ctx, sourceID, reason); err != nil {
		s.logger.Error(ctx, "failed to record source rejection",
			logging.Field{Key: "source_id", Value: sourceID},
			logging.Field{Key: "reason", Value: reason},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// RecordMissedTick records a scheduled fire that was due while the platform was
// down, without running it.
//
// The record is the point: previously a missed fire left nothing at all, so
// "did my nightly job run?" was unanswerable after an outage. The same unique
// (trigger_id, scheduled_at) key that stops replicas double-firing also stops
// this from racing a real fire for the same minute.
func (s *Service) RecordMissedTick(ctx context.Context, t Trigger, scheduledAt time.Time) {
	minute := scheduledAtMinute(scheduledAt)
	triggerID := t.ID
	reason := "platform was not running when this fire was due; catch-up is off for this trigger"

	inserted, err := s.repo.InsertScheduledDelivery(ctx, &Delivery{
		ID:          uuid.NewString(),
		TenantID:    t.TenantID,
		TriggerID:   &triggerID,
		TriggerName: t.Name,
		Kind:        KindScheduled,
		Status:      StatusMissed,
		ScheduledAt: &minute,
		Reason:      &reason,
	})
	if err != nil {
		s.logger.Error(ctx, "failed to record missed scheduled fire",
			logging.Field{Key: "trigger_id", Value: t.ID},
			logging.Field{Key: "scheduled_at", Value: minute},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return
	}
	if inserted {
		s.logger.Info(ctx, "recorded missed scheduled fire",
			logging.Field{Key: "trigger_id", Value: t.ID},
			logging.Field{Key: "scheduled_at", Value: minute},
		)
	}
}
