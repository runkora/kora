package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Integration feedback: a delivery keeps its origin and a view of its runs from
// their events (docs/adr/2026-12-05-integration-feedback.md).

const (
	feedbackInterval     = 2 * time.Second
	feedbackBatch        = 20
	feedbackRetry        = time.Minute
	feedbackWriteTimeout = 30 * time.Second
)

// deliveryFeedback is a delivery's feedback column.
type deliveryFeedback struct {
	Integration string `json:"integration"`
	integrations.Origin
	Runs map[string]runEntry `json:"runs,omitempty"`
	// Failed is the reason of the current failure streak, recorded once per streak.
	Failed string `json:"failed,omitempty"`
}

// runEntry is a run as its events last showed it. Outcome is a last turn
// that failed or needs attention, and Started marks the starting delivery.
type runEntry struct {
	Agent     string `json:"agent,omitempty"`
	State     string `json:"state"`
	Outcome   string `json:"outcome,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	Started   bool   `json:"started,omitempty"`
}

// feedbackOrigin is a due delivery. DueAt is the due time the sweep read.
type feedbackOrigin struct {
	TenantID, DeliveryID string
	Feedback             deliveryFeedback
	DueAt                *time.Time
}

// turnChange is what a run event does to the outcome of the run's last turn.
type turnChange struct {
	Clear bool
	Set   integrations.Outcome
}

// feedbackWrite is one render's result. Reason is set for a failure, and
// RetryAt for one that is tried again.
type feedbackWrite struct {
	Origin           feedbackOrigin
	State            integrations.State
	RetryAt          *time.Time
	Provider, Reason string
}

// feedbackStore is the storage of delivery feedback.
type feedbackStore interface {
	SetDeliveryFeedback(ctx context.Context, tenantID, deliveryID string, f deliveryFeedback) error
	MarkRunFeedback(ctx context.Context, tenantID, runID, deliveryID string, entry runEntry, turn turnChange) error
	SeedRunFeedback(ctx context.Context, tenantID, deliveryID, runID, agent string, started bool) error
	DueFeedback(ctx context.Context, limit int) ([]feedbackOrigin, error)
	RecordFeedback(ctx context.Context, w feedbackWrite) error
}

// registeredIntegration is the part of an integrations.json entry feedback reads.
type registeredIntegration struct {
	TenantID     string            `json:"tenant_id"`
	Namespace    string            `json:"namespace"`
	Name         string            `json:"name"`
	Provider     string            `json:"provider"`
	Connection   string            `json:"connection"`
	EndpointPins map[string]string `json:"endpoint_pins"`
	Feedback     bool              `json:"feedback"`
	Author       string            `json:"feedback_author"`
	APIURL       string            `json:"api_url"`
}

// IntegrationRegistry reads the operator's integrations.json.
type IntegrationRegistry struct {
	file *integrations.Registry[registeredIntegration]
}

// NewIntegrationRegistry returns the registry at path.
func NewIntegrationRegistry(path string) IntegrationRegistry {
	return IntegrationRegistry{file: integrations.NewRegistry[registeredIntegration](path, nil)}
}

// get finds an entry. A registry that cannot be read has none.
func (r IntegrationRegistry) get(tenantID, name string) (registeredIntegration, bool) {
	entries, err := r.file.Entries()
	if err != nil {
		return registeredIntegration{}, false
	}
	i := slices.IndexFunc(entries, func(e registeredIntegration) bool { return e.TenantID == tenantID && e.Name == name })
	if i < 0 {
		return registeredIntegration{}, false
	}
	return entries[i], true
}

type integrationLookup interface {
	get(tenantID, name string) (registeredIntegration, bool)
}

type connectionMinter interface {
	MintNarrowedToken(ctx context.Context, tenantID, connection string, permissions map[string]string) (egressgateway.Token, error)
}

// Feedback stores a delivery's origin, follows its runs and renders it.
type Feedback struct {
	repo       feedbackStore
	registry   integrationLookup
	minter     connectionMinter
	consoleURL string
	product    string
	logger     logging.Logger
	byProvider func(provider string) (integrations.Definition, bool)
}

// NewFeedback returns the feedback host. consoleURL is the base of run page
// links and product the product name the written text starts with.
func NewFeedback(repo feedbackStore, registry IntegrationRegistry, minter connectionMinter, consoleURL, product string, logger logging.Logger) *Feedback {
	return &Feedback{repo: repo, registry: registry, minter: minter, consoleURL: consoleURL, product: product, logger: logger, byProvider: integrations.ByProvider}
}

// SetFeedback turns on feedback, and button presses checked with eval.
// Unset, deliveries keep no origin.
func (s *Service) SetFeedback(f *Feedback, eval scopeChecker) { s.feedback, s.pressEval = f, eval }

// feedbackFor returns the Feedback of an integration that writes feedback and
// has a connection to mint from.
func (f *Feedback) feedbackFor(tenantID, name string) (registeredIntegration, integrations.Feedback, bool) {
	entry, ok := f.registry.get(tenantID, name)
	if !ok || !entry.Feedback || entry.Connection == "" {
		return entry, nil, false
	}
	def, ok := f.byProvider(entry.Provider)
	return entry, def.Feedback, ok && def.Feedback != nil
}

// originOf reads a delivery's origin, or nil for one that gets no feedback.
func (f *Feedback) originOf(src WebhookSource, eventType string, doc any) *deliveryFeedback {
	if f == nil || doc == nil || src.Integration == "" {
		return nil
	}
	if _, fb, ok := f.feedbackFor(src.TenantID, src.Integration); ok {
		if origin, ok := fb.Origin(eventType, doc); ok {
			return &deliveryFeedback{Integration: src.Integration, Origin: origin}
		}
	}
	return nil
}

// authored reports whether a delivery is about an item the integration's
// feedback wrote, which matches no trigger, and returns a press of a button on it.
func (f *Feedback) authored(src WebhookSource, eventType string, doc any) (authored bool, press *integrations.Interaction) {
	if f == nil || doc == nil || src.Integration == "" {
		return false, nil
	}
	entry, ok := f.registry.get(src.TenantID, src.Integration)
	def, known := f.byProvider(entry.Provider)
	if !ok || !known || def.Feedback == nil || entry.Author == "" || !def.Feedback.Authored(eventType, doc, entry.Author) {
		return false, nil
	}
	if buttons, ok := def.Feedback.(integrations.Interactions); ok {
		if in, ok := buttons.Interaction(eventType, doc); ok {
			return true, &in
		}
	}
	return true, nil
}

// capture stores the origin of a delivery that queued a fire. A failure costs no fire.
func (f *Feedback) capture(ctx context.Context, tenantID, deliveryID string, d *deliveryFeedback) {
	if d != nil {
		f.logFailure(ctx, "store a delivery's feedback origin", deliveryID, f.repo.SetDeliveryFeedback(ctx, tenantID, deliveryID, *d))
	}
}

// started gives a delivery the run it started or joined, whose events may
// precede the run row or never follow it.
func (f *Feedback) started(ctx context.Context, tenantID, deliveryID, runID, agent string, started bool) {
	if f != nil {
		f.logFailure(ctx, "give a delivery its run's feedback", deliveryID, f.repo.SeedRunFeedback(ctx, tenantID, deliveryID, runID, agent, started))
	}
}

func (f *Feedback) logFailure(ctx context.Context, what, deliveryID string, err error) {
	if err != nil {
		f.logger.Error(ctx, "failed to "+what, logging.Field{Key: "delivery_id", Value: deliveryID}, logging.Field{Key: "error", Value: err.Error()})
	}
}

// runEventTurns are the run events feedback follows, with each one's effect on the last turn's outcome.
var runEventTurns = map[events.Type]turnChange{
	events.RunCreated: {}, events.RunIdle: {}, events.RunCompleted: {}, events.RunFailed: {},
	events.RunBudgetExhausted: {}, events.RunTerminated: {},
	events.RunStarted: {Clear: true}, events.RunResumed: {Clear: true},
	events.RunErrored:         {Set: integrations.OutcomeFailure},
	events.RunGuardrailPaused: {Set: integrations.OutcomeActionRequired},
}

// HandleRunEvent writes the run's view on the deliveries that hold the run.
// The event consumer calls it for every event in order.
func (f *Feedback) HandleRunEvent(ctx context.Context, head eventHead, envelope []byte) error {
	turn, ok := runEventTurns[events.Type(head.Type)]
	if f == nil || !ok {
		return nil
	}
	var ev struct {
		Data struct {
			Entity events.RunPayload `json:"entity"`
		} `json:"data"`
	}
	if json.Unmarshal(envelope, &ev) != nil || ev.Data.Entity.ID == "" {
		return nil
	}
	run := ev.Data.Entity
	entry := runEntry{Agent: run.Agent, State: run.State}
	if run.StartedAt != nil {
		entry.StartedAt = run.StartedAt.UTC().Format(time.RFC3339Nano)
	}
	return f.repo.MarkRunFeedback(ctx, head.Tenant, run.ID, run.DeliveryID, entry, turn)
}

// Sweep renders due deliveries until ctx ends. The event consumer runs it only
// while it holds its lock, keeping one writer.
func (f *Feedback) Sweep(ctx context.Context) {
	ticker := time.NewTicker(feedbackInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.sweepOnce(ctx)
		}
	}
}

func (f *Feedback) sweepOnce(ctx context.Context) {
	due, err := f.repo.DueFeedback(ctx, feedbackBatch)
	if err != nil {
		f.logFailure(ctx, "read due feedback", "", err)
		return
	}
	for _, o := range due {
		if ctx.Err() != nil {
			return
		}
		// The record outlives a lost lock: the provider already holds what the render wrote.
		f.logFailure(ctx, "record a feedback write", o.DeliveryID, f.repo.RecordFeedback(context.WithoutCancel(ctx), f.render(ctx, o)))
	}
}

// render writes the delivery's runs to its origin. A passing failure is retried
// after feedbackRetry; any other waits for a run to change.
func (f *Feedback) render(ctx context.Context, o feedbackOrigin) feedbackWrite {
	rec := feedbackWrite{Origin: o, State: o.Feedback.State}
	entry, fb, ok := f.feedbackFor(o.TenantID, o.Feedback.Integration)
	runs := f.views(o.Feedback.Runs)
	if !ok || len(runs) == 0 {
		return rec
	}
	rec.Provider, rec.Reason = entry.Provider, "unavailable"
	ctx, cancel := context.WithTimeout(ctx, feedbackWriteTimeout)
	defer cancel()
	origin := o.Feedback.Origin
	origin.ID = o.DeliveryID
	tok, err := f.minter.MintNarrowedToken(ctx, o.TenantID, entry.Connection, fb.Permissions(origin))
	if err != nil {
		rec.Reason = "mint_failed"
	} else {
		rec.State, err = fb.Render(ctx, integrations.Writer{Token: tok.Token, APIURL: entry.APIURL, Namespace: entry.Namespace,
			Pins: entry.EndpointPins, Product: f.product, Author: entry.Author, Logger: f.logger}, origin, runs)
	}
	switch {
	case errors.Is(err, context.Canceled):
		// The lock was lost or the replica stops: the delivery stays due for the next writer.
		rec.Reason, rec.RetryAt = "", new(time.Now())
		return rec
	case err == nil:
		rec.Reason = ""
		f.logger.Info(ctx, "feedback written", logging.Field{Key: "integration", Value: o.Feedback.Integration}, logging.Field{Key: "delivery_id", Value: o.DeliveryID})
		return rec
	case errors.Is(err, integrations.ErrFeedbackUnavailable) || errors.Is(err, egressgateway.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded):
		rec.RetryAt = new(time.Now().Add(feedbackRetry))
	case rec.Reason == "unavailable":
		rec.Reason = "refused"
	}
	f.logger.Warn(ctx, "feedback write failed", logging.Field{Key: "delivery_id", Value: o.DeliveryID},
		logging.Field{Key: "reason", Value: rec.Reason}, logging.Field{Key: "retry", Value: rec.RetryAt != nil}, logging.Field{Key: "error", Value: err.Error()})
	return rec
}

// views are the runs with a known agent, oldest first.
func (f *Feedback) views(entries map[string]runEntry) []integrations.RunView {
	var runs []integrations.RunView
	for id, e := range entries {
		if e.Agent == "" {
			continue
		}
		turn := integrations.Outcome(e.Outcome)
		if turn == "" {
			turn = integrations.OutcomeSuccess
		}
		v := integrations.RunView{RunID: id, Agent: e.Agent, Started: e.Started,
			URL: f.consoleURL + "/agents/" + url.PathEscape(e.Agent) + "/runs/" + url.PathEscape(id)}
		v.Phase, v.Outcome = runPhase(e.State, turn)
		runs = append(runs, v)
	}
	slices.SortFunc(runs, func(a, b integrations.RunView) int {
		return strings.Compare(entries[a.RunID].StartedAt+"|"+a.RunID, entries[b.RunID].StartedAt+"|"+b.RunID)
	})
	return runs
}

// runPhase maps a run state to its phase and outcome. turn is the last turn's outcome.
func runPhase(state string, turn integrations.Outcome) (integrations.Phase, integrations.Outcome) {
	switch state {
	case "active", "completing":
		return integrations.PhaseWorking, integrations.OutcomeSuccess
	case "idle":
		return integrations.PhaseWaiting, turn
	case "completed":
		return integrations.PhaseEnded, turn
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
