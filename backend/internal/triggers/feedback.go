package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Integration feedback: kora-triggers records the item a delivery came from,
// follows the runs it started on the event spine and writes their state back.
// See docs/adr/2026-12-05-integration-feedback.md.

// FeedbackStore is the storage of feedback origins and the follower's cursor,
// for wiring the follower and the writer.
type FeedbackStore interface {
	feedbackFollowStore
	feedbackWriteStore
	FeedbackCursor() EventCursorStore
}

// NewFeedbackStore returns the Postgres feedback store.
func NewFeedbackStore(pool *storage.Pool) FeedbackStore { return &postgresRepository{pool: pool} }

// feedbackOrigin is a stored origin with the state the writer sends next
// (Desired) and the one it sent last (Reported).
type feedbackOrigin struct {
	TenantID    string
	DeliveryID  string
	Integration string
	Provider    string
	Origin      integrations.Origin
	Desired     *integrations.OriginState
	Reported    *integrations.OriginState
	Attempts    int
	CreatedAt   time.Time
}

// The outcomes of a feedback write.
const (
	feedbackWritten = "written"
	feedbackFailed  = "failed"
)

// feedbackWrite is the record of one write. Origin.Desired is the state sent.
type feedbackWrite struct {
	Origin  feedbackOrigin
	Target  string
	Outcome string
	Reason  string
	// RetryAt is set for a failure the writer tries again.
	RetryAt *time.Time
	// Runs are the runs the write changed, one event each.
	Runs []integrations.RunState
	// Messages are the runs whose link the write posted, one message event each.
	Messages []integrations.RunState
}

// feedbackTargetMessage is the target of a posted message about a run.
const feedbackTargetMessage = "message"

// ─── Integration registry ────────────────────────────────────────────────────

// registeredIntegration is the part of an integrations.json entry feedback reads.
type registeredIntegration struct {
	TenantID     string            `json:"tenant_id"`
	Namespace    string            `json:"namespace"`
	Name         string            `json:"name"`
	Provider     string            `json:"provider"`
	Connection   string            `json:"connection"`
	EndpointPins map[string]string `json:"endpoint_pins"`
	Feedback     bool              `json:"feedback"`
	APIURL       string            `json:"api_url"`
}

// IntegrationRegistry reads the kora-integrations registry the operator
// writes. It re-reads the file when its modification time or size changes,
// and keeps the last good contents when the file fails to parse or disappears.
type IntegrationRegistry struct {
	path   string
	logger logging.Logger

	mu      sync.Mutex
	modTime time.Time
	size    int64
	entries []registeredIntegration
	// read is set by the first file that parsed.
	read bool
}

// NewIntegrationRegistry returns the registry at path.
func NewIntegrationRegistry(path string, logger logging.Logger) *IntegrationRegistry {
	return &IntegrationRegistry{path: path, logger: logger}
}

// get returns the tenant's integration with the name.
func (r *IntegrationRegistry) get(tenantID, name string) (registeredIntegration, bool) {
	for _, in := range r.load() {
		if in.TenantID == tenantID && in.Name == name {
			return in, true
		}
	}
	return registeredIntegration{}, false
}

func (r *IntegrationRegistry) load() []registeredIntegration {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, err := os.Stat(r.path)
	if err != nil || (info.ModTime().Equal(r.modTime) && info.Size() == r.size) {
		return r.entries
	}
	// A file that fails to parse is not read again until it changes.
	r.modTime, r.size = info.ModTime(), info.Size()
	var entries []registeredIntegration
	data, err := os.ReadFile(r.path)
	if err == nil {
		err = json.Unmarshal(data, &entries)
	}
	if err != nil {
		r.logger.Error(context.Background(), "integration registry is unreadable, keeping the last good contents",
			logging.Field{Key: "path", Value: r.path}, logging.Field{Key: "error", Value: err.Error()})
		return r.entries
	}
	r.entries, r.read = entries, true
	return entries
}

// loaded reports whether a registry file has parsed.
func (r *IntegrationRegistry) loaded() bool {
	r.load()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.read
}

// integrationLookup finds an integration in the registry.
type integrationLookup interface {
	get(tenantID, name string) (registeredIntegration, bool)
	loaded() bool
}

// feedbackFor returns the Feedback of a tenant's integration when the
// integration writes feedback and has a connection to mint from, which a
// Slack integration without a bot token lacks.
func feedbackFor(reg integrationLookup, tenantID, name string) (registeredIntegration, integrations.Feedback, bool) {
	if reg == nil || name == "" {
		return registeredIntegration{}, nil, false
	}
	entry, ok := reg.get(tenantID, name)
	if !ok || !entry.Feedback || entry.Connection == "" {
		return entry, nil, false
	}
	def, ok := integrations.ByProvider(entry.Provider)
	if !ok || def.Feedback == nil {
		return entry, nil, false
	}
	return entry, def.Feedback, true
}

// ─── Origin capture ──────────────────────────────────────────────────────────

// originOf reads the origin of a delivery from a source whose integration
// writes feedback, or nil for one that gets none.
func (s *Service) originOf(src WebhookSource, deliveryID, eventType string, doc any) *feedbackOrigin {
	if doc == nil {
		return nil
	}
	entry, fb, ok := feedbackFor(s.integrations, src.TenantID, src.Integration)
	if !ok {
		return nil
	}
	origin, ok := fb.Origin(eventType, doc)
	if !ok {
		return nil
	}
	origin.ID = uuid.NewString()
	return &feedbackOrigin{TenantID: src.TenantID, DeliveryID: deliveryID, Integration: entry.Name, Provider: entry.Provider, Origin: origin}
}

// SetFeedback turns on origin capture, the scheduling of an origin when a
// delivery starts or joins a run, and check button presses checked with eval.
// Unset, deliveries store no origin.
func (s *Service) SetFeedback(registry *IntegrationRegistry, follower *FeedbackFollower, eval scopeChecker) {
	s.integrations, s.feedback, s.pressEval = registry, follower, eval
}

// ─── Follower ────────────────────────────────────────────────────────────────

// feedbackFollowStore is what the follower reads and writes.
type feedbackFollowStore interface {
	RunFeedbackOrigins(ctx context.Context, tenantID, runID, deliveryID, triggerID string) ([]string, error)
	FeedbackOriginID(ctx context.Context, deliveryID string) (id string, found bool, err error)
	UpdateFeedbackState(ctx context.Context, id string, apply func(*integrations.OriginState) (changed, schedule bool)) error
}

// runReader reads a run's state, summary and cost from kora-agents.
type runReader interface {
	GetRun(ctx context.Context, bearer, runID, tenant string) (agentsclient.RunFeedback, error)
}

// FeedbackFollower follows run events and sets each run's state on its origins.
type FeedbackFollower struct {
	repo       feedbackFollowStore
	runs       runReader
	selfToken  func(context.Context) (string, error)
	consoleURL string
	logger     logging.Logger
}

// NewFeedbackFollower returns a follower. consoleURL is the base of run page links.
func NewFeedbackFollower(repo feedbackFollowStore, runs runReader, selfToken func(context.Context) (string, error), consoleURL string, logger logging.Logger) *FeedbackFollower {
	return &FeedbackFollower{repo: repo, runs: runs, selfToken: selfToken, consoleURL: consoleURL, logger: logger}
}

// runEvent is the part of a run event the follower reads.
type runEvent struct {
	Type   events.Type `json:"type"`
	Tenant string      `json:"koratenant"`
	Data   struct {
		Entity events.RunPayload `json:"entity"`
	} `json:"data"`
}

// HandleEvent sets the run's state on each of its origins and schedules a
// write when the state shows a change.
func (f *FeedbackFollower) HandleEvent(ctx context.Context, envelope []byte) error {
	var ev runEvent
	if err := json.Unmarshal(envelope, &ev); err != nil || ev.Tenant == "" || ev.Data.Entity.ID == "" {
		return nil
	}
	if handled, _ := applyRunEvent(ev.Type, &integrations.RunState{}); !handled {
		return nil
	}
	run := ev.Data.Entity
	ids, err := f.repo.RunFeedbackOrigins(ctx, ev.Tenant, run.ID, run.DeliveryID, run.TriggerID)
	if err != nil || len(ids) == 0 {
		return err
	}
	var details *agentsclient.RunFeedback
	if slices.Contains(detailRunEvents, ev.Type) {
		details = f.details(ctx, ev.Tenant, run.ID)
	}
	for _, id := range ids {
		err := f.repo.UpdateFeedbackState(ctx, id, func(s *integrations.OriginState) (bool, bool) {
			if slices.Contains(s.SupersededAgents, run.Agent) {
				return false, false
			}
			r := f.runIn(s, run.ID, run.Agent)
			before := *r
			_, schedule := applyRunEvent(ev.Type, r)
			if details != nil {
				r.Summary, r.Cost = deref(details.Summary), formatCost(details.CostUSD)
			}
			changed := *r != before
			return changed, changed && schedule
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// started gives a delivery's origin the run it started or joined, at the
// run's current state. A run the follower already set keeps its state.
func (f *FeedbackFollower) started(ctx context.Context, tenantID, deliveryID, runID string) {
	id, found, err := f.repo.FeedbackOriginID(ctx, deliveryID)
	if err != nil || !found {
		return
	}
	details := f.details(ctx, tenantID, runID)
	if details == nil {
		return
	}
	err = f.repo.UpdateFeedbackState(ctx, id, func(s *integrations.OriginState) (bool, bool) {
		if slices.Contains(s.SupersededAgents, details.Agent) || slices.ContainsFunc(s.Runs, func(r integrations.RunState) bool { return r.RunID == runID }) {
			return false, false
		}
		r := f.runIn(s, runID, details.Agent)
		r.Phase, r.Outcome = phaseOfState(details.State)
		r.Summary, r.Cost = deref(details.Summary), formatCost(details.CostUSD)
		return true, true
	})
	if err != nil {
		f.logger.Error(ctx, "failed to schedule feedback for a started run",
			logging.Field{Key: "delivery_id", Value: deliveryID}, logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "error", Value: err.Error()})
	}
}

// details reads the run from kora-agents, or nil when it cannot.
func (f *FeedbackFollower) details(ctx context.Context, tenantID, runID string) *agentsclient.RunFeedback {
	tok, err := f.selfToken(ctx)
	if err == nil {
		var run agentsclient.RunFeedback
		if run, err = f.runs.GetRun(ctx, tok, runID, tenantID); err == nil {
			return &run
		}
	}
	f.logger.Warn(ctx, "feedback could not read the run",
		logging.Field{Key: "run_id", Value: runID}, logging.Field{Key: "error", Value: err.Error()})
	return nil
}

// runIn returns the state's entry for runID, adding it when it has none.
func (f *FeedbackFollower) runIn(s *integrations.OriginState, runID, agent string) *integrations.RunState {
	for i := range s.Runs {
		if s.Runs[i].RunID == runID {
			return &s.Runs[i]
		}
	}
	s.Runs = append(s.Runs, integrations.RunState{
		RunID: runID, Agent: agent, URL: f.consoleURL + "/agents/" + url.PathEscape(agent) + "/runs/" + url.PathEscape(runID),
	})
	return &s.Runs[len(s.Runs)-1]
}

// detailRunEvents are the events after which the run's summary and cost are read.
var detailRunEvents = []events.Type{
	events.RunCompleted, events.RunFailed, events.RunBudgetExhausted, events.RunTerminated, events.RunSummarized,
}

// applyRunEvent sets the phase and outcome a run event gives a run, and
// reports whether the change is written.
func applyRunEvent(t events.Type, r *integrations.RunState) (handled, schedule bool) {
	turn := func() integrations.Outcome {
		if r.Outcome == "" {
			return integrations.OutcomeSuccess
		}
		return r.Outcome
	}
	switch t {
	case events.RunCreated:
		r.Phase = integrations.PhaseQueued
	case events.RunStarted, events.RunResumed:
		r.Phase, r.Outcome = integrations.PhaseWorking, integrations.OutcomeSuccess
	case events.RunErrored:
		r.Outcome = integrations.OutcomeFailure
		return true, false
	case events.RunGuardrailPaused:
		r.Outcome = integrations.OutcomeActionRequired
		return true, false
	case events.RunIdle:
		r.Phase, r.Outcome = integrations.PhaseWaiting, turn()
	case events.RunCompleted:
		r.Phase, r.Outcome = integrations.PhaseEnded, turn()
	case events.RunFailed:
		r.Phase, r.Outcome = integrations.PhaseEnded, integrations.OutcomeFailure
	case events.RunBudgetExhausted:
		r.Phase, r.Outcome = integrations.PhaseEnded, integrations.OutcomeActionRequired
	case events.RunTerminated:
		r.Phase, r.Outcome = integrations.PhaseEnded, integrations.OutcomeCancelled
	case events.RunSummarized:
	default:
		return false, false
	}
	return true, true
}

// phaseOfState is the phase and outcome of a run kora-agents reports in state.
func phaseOfState(state string) (integrations.Phase, integrations.Outcome) {
	switch state {
	case "active", "completing":
		return integrations.PhaseWorking, integrations.OutcomeSuccess
	case "idle":
		return integrations.PhaseWaiting, integrations.OutcomeSuccess
	case "completed":
		return integrations.PhaseEnded, integrations.OutcomeSuccess
	case "failed":
		return integrations.PhaseEnded, integrations.OutcomeFailure
	case "budget_exhausted":
		return integrations.PhaseEnded, integrations.OutcomeActionRequired
	case "terminated":
		return integrations.PhaseEnded, integrations.OutcomeCancelled
	default:
		return integrations.PhaseQueued, ""
	}
}

func formatCost(usd float64) string {
	if usd <= 0 {
		return ""
	}
	return fmt.Sprintf("$%.4f", usd)
}

// ─── Writer ──────────────────────────────────────────────────────────────────

// Writer bounds: a claim holds an origin for feedbackLease, a failure retries
// with backoff from feedbackBackoff up to feedbackMaxBackoff, and an origin
// gets feedbackMaxAttempts unless its state is settled.
const (
	feedbackInterval    = 2 * time.Second
	feedbackBatch       = 20
	feedbackLease       = 2 * time.Minute
	feedbackTimeout     = 15 * time.Second
	feedbackBackoff     = 10 * time.Second
	feedbackMaxAttempts = 6
	feedbackMaxBackoff  = 30 * time.Minute
)

// feedbackWriteStore is what the writer reads and writes.
type feedbackWriteStore interface {
	ClaimFeedbackOrigins(ctx context.Context, limit int, lease time.Duration) ([]feedbackOrigin, error)
	RecordFeedbackWrite(ctx context.Context, w feedbackWrite) error
	DropFeedbackWrite(ctx context.Context, id string) error
	SupersedeFeedbackOrigins(ctx context.Context, o feedbackOrigin, agents []string, sha string) error
	ThreadRunMessages(ctx context.Context, o feedbackOrigin) (map[string]string, error)
}

// connectionMinter asks the egress gateway for a token minted from a connection.
type connectionMinter interface {
	MintNarrowedToken(ctx context.Context, tenantID, connection string, permissions map[string]string) (egressgateway.Token, error)
}

// FeedbackWriter sends each due origin's state to its provider. It runs on
// every replica: a claim holds an origin for one writer at a time.
type FeedbackWriter struct {
	repo     feedbackWriteStore
	registry integrationLookup
	minter   connectionMinter
	product  string
	logger   logging.Logger
	now      func() time.Time
	// client builds the address-checked client for an integration's API.
	client  func(registeredIntegration) *http.Client
	stopped chan struct{}
}

// NewFeedbackWriter returns a writer that has not started. product is the
// product name the written text starts with.
func NewFeedbackWriter(repo feedbackWriteStore, registry *IntegrationRegistry, minter connectionMinter, product string, logger logging.Logger) *FeedbackWriter {
	return &FeedbackWriter{
		repo: repo, registry: registry, minter: minter, product: product, logger: logger, now: time.Now, stopped: make(chan struct{}),
		client: func(e registeredIntegration) *http.Client {
			return httpclient.NewDeclaredEndpointClient(e.Namespace, e.EndpointPins, feedbackTimeout)
		},
	}
}

// Start writes due origins until ctx ends.
func (w *FeedbackWriter) Start(ctx context.Context) {
	go func() {
		defer close(w.stopped)
		ticker := time.NewTicker(feedbackInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.writeDue(ctx)
			}
		}
	}()
}

// Wait blocks until the writer has stopped or ctx ends.
func (w *FeedbackWriter) Wait(ctx context.Context) {
	select {
	case <-w.stopped:
	case <-ctx.Done():
	}
}

// writeDue claims and writes one origin at a time, so each claim's lease
// outlasts its own write and never a queue of others.
func (w *FeedbackWriter) writeDue(ctx context.Context) {
	// Before the registry is read, no write could find its integration.
	if !w.registry.loaded() {
		return
	}
	for range feedbackBatch {
		origins, err := w.repo.ClaimFeedbackOrigins(ctx, 1, feedbackLease)
		if err != nil {
			if ctx.Err() == nil {
				w.logger.Error(ctx, "failed to claim feedback origins", logging.Field{Key: "error", Value: err.Error()})
			}
			return
		}
		if len(origins) == 0 {
			return
		}
		// Every origin a claim returns is written: one left out would wait out its lease.
		for _, o := range origins {
			w.write(ctx, o)
		}
	}
}

// write mints a token, reports the origin's unsent state and records the
// result. A write for an integration with feedback off is dropped.
func (w *FeedbackWriter) write(ctx context.Context, o feedbackOrigin) {
	entry, fb, ok := feedbackFor(w.registry, o.TenantID, o.Integration)
	if !ok {
		if err := w.repo.DropFeedbackWrite(ctx, o.Origin.ID); err != nil {
			w.logger.Error(ctx, "failed to drop a feedback write", logging.Field{Key: "origin_id", Value: o.Origin.ID},
				logging.Field{Key: "error", Value: err.Error()})
		}
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, feedbackLease/2)
	defer cancel()
	o, err := w.withThreadMessages(writeCtx, o)
	if err != nil {
		// The claim's lease runs out and the origin is claimed again.
		w.logger.Error(ctx, "failed to read the run messages of a feedback thread", logging.Field{Key: "origin_id", Value: o.Origin.ID},
			logging.Field{Key: "error", Value: err.Error()})
		return
	}
	rec := feedbackWrite{Origin: o, Target: feedbackTarget(o.Origin.Kind), Outcome: feedbackWritten, Runs: changedRuns(o)}
	tok, err := w.minter.MintNarrowedToken(writeCtx, o.TenantID, entry.Connection, fb.Permissions())
	if err != nil {
		err = fmt.Errorf("mint feedback token: %w", err)
		rec.Outcome, rec.Reason, rec.RetryAt = feedbackFailed, "mint_failed", w.retryAt(o, err)
	} else {
		var origin integrations.Origin
		origin, err = fb.Report(writeCtx, integrations.Writer{
			Token: tok.Token, APIURL: entry.APIURL, Client: w.client(entry), Product: w.product, Logger: w.logger,
		}, o.Origin, *o.Desired)
		rec.Origin.Origin, rec.Messages = origin, postedMessages(o, origin)
		if err != nil {
			rec.Outcome, rec.Reason, rec.RetryAt = feedbackFailed, feedbackReason(err), w.retryAt(o, err)
			if errors.As(err, new(*integrations.MessageError)) {
				rec.Target = feedbackTargetMessage
			}
		}
	}
	w.log(ctx, rec, err)
	if recErr := w.repo.RecordFeedbackWrite(ctx, rec); recErr != nil {
		w.logger.Error(ctx, "failed to record a feedback write", logging.Field{Key: "origin_id", Value: o.Origin.ID},
			logging.Field{Key: "error", Value: recErr.Error()})
		return
	}
	if err == nil {
		w.supersede(ctx, o)
	}
}

// withThreadMessages adds to the origin the messages other origins of its
// thread posted about its runs, so a thread gets one message per run.
func (w *FeedbackWriter) withThreadMessages(ctx context.Context, o feedbackOrigin) (feedbackOrigin, error) {
	if o.Origin.Thread == "" {
		return o, nil
	}
	sent, err := w.repo.ThreadRunMessages(ctx, o)
	if err != nil {
		return o, fmt.Errorf("read thread run messages: %w", err)
	}
	created := maps.Clone(o.Origin.Created)
	for _, r := range o.Desired.Runs {
		key := integrations.CreatedMessagePrefix + r.RunID
		if sent[key] != "" && created[key] == "" {
			if created == nil {
				created = map[string]string{}
			}
			created[key] = sent[key]
		}
	}
	o.Origin.Created = created
	return o, nil
}

// supersede marks older check origins of the same subject superseded when a
// check origin first reports a run of an agent.
func (w *FeedbackWriter) supersede(ctx context.Context, o feedbackOrigin) {
	sent := o.Desired
	if o.Origin.Kind != integrations.OriginCheck {
		return
	}
	var agents []string
	for _, r := range sent.Runs {
		if (o.Reported == nil || !slices.ContainsFunc(o.Reported.Runs, func(p integrations.RunState) bool { return p.Agent == r.Agent })) &&
			!slices.Contains(agents, r.Agent) {
			agents = append(agents, r.Agent)
		}
	}
	if len(agents) == 0 {
		return
	}
	if err := w.repo.SupersedeFeedbackOrigins(ctx, o, agents, o.Origin.Fields[integrations.FieldHeadSHA]); err != nil {
		w.logger.Error(ctx, "failed to supersede older feedback origins", logging.Field{Key: "origin_id", Value: o.Origin.ID},
			logging.Field{Key: "error", Value: err.Error()})
	}
}

// retryAt is when a failed write runs again, or nil when it does not. A rate
// limit, a provider failure, an unavailable mint and a write past its deadline
// retry, within the attempt cap. A refused mint and any other refusal do not.
func (w *FeedbackWriter) retryAt(o feedbackOrigin, err error) *time.Time {
	retryable := errors.Is(err, integrations.ErrFeedbackRateLimited) || errors.Is(err, integrations.ErrFeedbackUnavailable) ||
		errors.Is(err, egressgateway.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded)
	if !retryable || o.Attempts+1 >= feedbackMaxAttempts && !settled(o) {
		return nil
	}
	wait := min(feedbackBackoff<<min(o.Attempts, 8), feedbackMaxBackoff)
	var ra *integrations.RetryAfterError
	if errors.As(err, &ra) && ra.After > 0 {
		wait = ra.After
	}
	at := w.now().Add(wait)
	return &at
}

// settled reports whether the origin's unsent state is the last one its runs
// give it: every check run completed, or every run of a reaction ended. No
// later run event would schedule it again, so its write retries past
// feedbackMaxAttempts until it is sent or the origin is deleted with its delivery.
func settled(o feedbackOrigin) bool {
	if o.Desired == nil || len(o.Desired.Runs) == 0 {
		return false
	}
	for _, r := range o.Desired.Runs {
		if r.Phase != integrations.PhaseEnded && (o.Origin.Kind != integrations.OriginCheck || r.Phase != integrations.PhaseWaiting) {
			return false
		}
	}
	return true
}

// log records the write with the integration, the origin and its runs. The
// token is never logged.
func (w *FeedbackWriter) log(ctx context.Context, rec feedbackWrite, err error) {
	runs := make([]string, len(rec.Runs))
	for i, r := range rec.Runs {
		runs[i] = r.RunID
	}
	fields := []logging.Field{
		{Key: "integration", Value: rec.Origin.Integration}, {Key: "origin_id", Value: rec.Origin.Origin.ID},
		{Key: "delivery_id", Value: rec.Origin.DeliveryID}, {Key: "run_ids", Value: runs}, {Key: "outcome", Value: rec.Outcome},
	}
	if err != nil {
		w.logger.Warn(ctx, "feedback write failed", append(fields, logging.Field{Key: "reason", Value: rec.Reason},
			logging.Field{Key: "retry", Value: rec.RetryAt != nil}, logging.Field{Key: "error", Value: err.Error()})...)
		return
	}
	w.logger.Info(ctx, "feedback written", fields...)
}

// feedbackReason is the reason a failed Report records.
func feedbackReason(err error) string {
	switch {
	case errors.Is(err, integrations.ErrFeedbackForbidden):
		return "permission_denied"
	case errors.Is(err, integrations.ErrFeedbackNotFound):
		return "not_found"
	case errors.Is(err, integrations.ErrFeedbackRateLimited):
		return "rate_limited"
	default:
		return "upstream_error"
	}
}

func feedbackTarget(kind integrations.OriginKind) string {
	if kind == integrations.OriginCheck {
		return "check_run"
	}
	return "reaction"
}

// changedRuns are the runs whose state differs from the state last sent, or
// every run when none does.
func changedRuns(o feedbackOrigin) []integrations.RunState {
	var out []integrations.RunState
	for _, r := range o.Desired.Runs {
		if o.Reported == nil || !slices.Contains(o.Reported.Runs, r) {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return o.Desired.Runs
	}
	return out
}

// postedMessages are the runs that Report gave a message key in after.
func postedMessages(o feedbackOrigin, after integrations.Origin) []integrations.RunState {
	var out []integrations.RunState
	for _, r := range o.Desired.Runs {
		key := integrations.CreatedMessagePrefix + r.RunID
		if after.Created[key] != "" && o.Origin.Created[key] == "" {
			out = append(out, r)
		}
	}
	return out
}
