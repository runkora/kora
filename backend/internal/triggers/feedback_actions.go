package triggers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Stop and Re-run on a check run, and the check events about kora's own check
// runs. See docs/adr/2026-12-05-integration-feedback.md, section 9.

// checkEventStore is the storage a check event and a press read and write.
type checkEventStore interface {
	FeedbackOrigin(ctx context.Context, tenantID, id string) (*feedbackOrigin, error)
	FeedbackSuiteOwned(ctx context.Context, tenantID, integration, suite string) (bool, error)
	RunDispatch(ctx context.Context, tenantID, runID string) (deliveryID, triggerID string, found bool, err error)
	RecordFeedbackAction(ctx context.Context, a feedbackAction) error
}

// The outcomes of a press.
const (
	pressStopped          = "stopped"
	pressRerun            = "rerun"
	pressRerunNoRun       = "rerun_no_run"
	pressRefusedUnlinked  = "refused_unlinked"
	pressRefusedForbidden = "refused_forbidden"
	pressRefusedNotFound  = "refused_not_found"
	pressFailed           = "failed"
)

// errNoSenderLinks fails a press when kora-triggers cannot ask identity who pressed.
var errNoSenderLinks = errors.New("sender resolution is not configured")

// feedbackAction is the record of one press.
type feedbackAction struct {
	TenantID       string
	Integration    string
	DeliveryID     string
	Action         integrations.ActionKind
	RunID          string
	Agent          string
	ExternalUserID string
	UserID         string
	Outcome        string
}

// buttonPress is a press of a check button on one of the integration's check runs.
type buttonPress struct {
	kind integrations.ActionKind
	run  integrations.RunState
	// presser is the account the event names, for the trigger's sender restriction.
	presser Sender
	named   bool
}

// checkEvent reports whether a delivery is about a check run or check suite
// that feedback created, a press of its buttons included. Such a delivery
// matches no trigger. A press is acted on at its first arrival only. A failed
// lookup returns an error, and the delivery matches nothing.
func (s *Service) checkEvent(ctx context.Context, src WebhookSource, adapter SourceAdapter, a arrival, doc any) (bool, error) {
	actions, ok := s.feedbackActions(src)
	if !ok {
		return false, nil
	}
	ref, ok := actions.Check(a.eventType, doc)
	if !ok {
		return false, nil
	}
	if ref.Suite != "" {
		return s.repo.FeedbackSuiteOwned(ctx, src.TenantID, src.Integration, ref.Suite)
	}
	run, own, err := s.ownCheckRun(ctx, src, ref)
	if err != nil || !own {
		return false, err
	}
	if action, pressed := actions.Action(a.eventType, doc); pressed && a.pressable {
		presser, named := identifySender(adapter, a.eventType, doc)
		s.press(ctx, src, a, buttonPress{kind: action.Kind, run: run, presser: presser, named: named})
	}
	return true, nil
}

// feedbackActions returns the buttons of the source's integration.
func (s *Service) feedbackActions(src WebhookSource) (integrations.FeedbackActions, bool) {
	if s.integrations == nil || src.Integration == "" {
		return nil, false
	}
	entry, ok := s.integrations.get(src.TenantID, src.Integration)
	if !ok {
		return nil, false
	}
	def, ok := integrations.ByProvider(entry.Provider)
	if !ok || def.Feedback == nil {
		return nil, false
	}
	actions, ok := def.Feedback.(integrations.FeedbackActions)
	return actions, ok
}

// ownCheckRun reads a check run's external id, "<origin id>/<run id>", as a
// run of the source integration's origin. The check run is kora's only when
// its id is the one the origin created for the run's agent, so another
// check run that copies the external id is not.
func (s *Service) ownCheckRun(ctx context.Context, src WebhookSource, ref integrations.CheckRef) (integrations.RunState, bool, error) {
	originID, runID, ok := strings.Cut(ref.ExternalID, "/")
	if !ok || uuid.Validate(originID) != nil {
		return integrations.RunState{}, false, nil
	}
	o, err := s.repo.FeedbackOrigin(ctx, src.TenantID, originID)
	if err != nil || o == nil || o.Integration != src.Integration {
		return integrations.RunState{}, false, err
	}
	run, ok := originRun(o, runID)
	if !ok || o.Origin.Created[integrations.CreatedCheckRun(run.Agent)] != ref.ID {
		return integrations.RunState{}, false, nil
	}
	return run, true, nil
}

// press acts on a press and records it.
func (s *Service) press(ctx context.Context, src WebhookSource, a arrival, p buttonPress) {
	rec := feedbackAction{TenantID: src.TenantID, Integration: src.Integration, DeliveryID: a.deliveryID, Action: p.kind}
	presser, err := s.act(ctx, src, a, p, &rec)
	fields := []logging.Field{
		{Key: "delivery_id", Value: a.deliveryID}, {Key: "run_id", Value: rec.RunID},
		{Key: "action", Value: string(p.kind)}, {Key: "outcome", Value: rec.Outcome},
	}
	if err != nil {
		s.logger.Warn(ctx, "check button press failed", append(fields, logging.Field{Key: "error", Value: err.Error()})...)
	} else {
		s.logger.Info(ctx, "check button pressed", fields...)
	}
	if presser != nil {
		ctx = token.WithClaims(ctx, presser)
	}
	if err := s.repo.RecordFeedbackAction(ctx, rec); err != nil {
		s.logger.Error(ctx, "failed to record a check button press", logging.Field{Key: "delivery_id", Value: a.deliveryID},
			logging.Field{Key: "error", Value: err.Error()})
	}
}

// act runs the press as the presser's linked account and sets its outcome on
// rec. It returns the presser's claims once they are known.
func (s *Service) act(ctx context.Context, src WebhookSource, a arrival, p buttonPress, rec *feedbackAction) (*token.PlatformClaims, error) {
	run := p.run
	rec.RunID, rec.Agent = run.RunID, run.Agent
	if a.sender == nil {
		rec.Outcome = pressRefusedUnlinked
		return nil, nil
	}
	rec.ExternalUserID = a.sender.ExternalID

	who, err := s.resolvePresser(ctx, src, a.deliveryID, *a.sender)
	if err != nil {
		rec.Outcome = pressFailed
		return nil, err
	}
	if who.Method != identityclient.SenderMatchLink || who.UserID == "" {
		rec.Outcome = pressRefusedUnlinked
		return nil, nil
	}
	rec.UserID = who.UserID
	// A person with no profile or no live session in the tenant is no longer known to be a member.
	if !who.Member {
		rec.Outcome = pressRefusedForbidden
		return nil, nil
	}
	presser := presserClaims(src.TenantID, who)
	t, deliveryID, refused, err := s.authorizePress(ctx, src.TenantID, p, run, presser)
	if err != nil || refused != "" {
		rec.Outcome = cmp.Or(refused, pressFailed)
		return presser, err
	}
	if p.kind == integrations.ActionStop {
		rec.Outcome, err = pressStopped, s.stopRun(ctx, *t, run.RunID)
	} else {
		var started bool
		started, err = s.rerun(ctx, src, *t, deliveryID, DeliverySender{
			ExternalID: a.sender.ExternalID, Name: a.sender.Name, UserID: who.UserID, UserName: who.DisplayName, Match: who.Method,
		})
		rec.Outcome = pressRerun
		if !started {
			rec.Outcome = pressRerunNoRun
		}
	}
	if err != nil {
		rec.Outcome = pressFailed
	}
	return presser, err
}

// authorizePress finds the trigger that started the run and checks the
// presser may act through it. refused is the outcome of a refusal.
func (s *Service) authorizePress(ctx context.Context, tenantID string, p buttonPress, run integrations.RunState, presser *token.PlatformClaims) (
	t *Trigger, deliveryID, refused string, err error) {
	deliveryID, triggerID, found, err := s.repo.RunDispatch(ctx, tenantID, run.RunID)
	if err != nil {
		return nil, "", "", err
	}
	if !found {
		return nil, "", pressRefusedNotFound, nil
	}
	if t, err = s.repo.GetTrigger(ctx, tenantID, triggerID); err != nil {
		return nil, "", "", err
	}
	// A Re-run fires the trigger as it is now, so the presser needs every agent
	// it can start and must pass its sender restriction.
	scopes := []string{runWriteScope(run.Agent)}
	if p.kind == integrations.ActionRerun {
		if !senderAllowed(t.SenderRestriction, p.presser, p.named) {
			return nil, "", pressRefusedForbidden, nil
		}
		for _, slug := range triggerSlugs(*t) {
			scopes = append(scopes, runWriteScope(slug))
		}
	}
	missing, err := missingScopes(ctx, s.pressEval, presser, scopes)
	if err != nil {
		return nil, "", "", err
	}
	if len(missing) > 0 {
		return nil, "", pressRefusedForbidden, nil
	}
	return t, deliveryID, "", nil
}

func runWriteScope(slug string) string { return "agents:runs:" + slug + ":write" }

// triggerSlugs are the agents a trigger can start: its agent, or each candidate of a routed trigger.
func triggerSlugs(t Trigger) []string {
	if t.TargetKind != TargetKindRouted {
		return []string{t.AgentSlug}
	}
	if t.Routing == nil {
		return nil
	}
	slugs := make([]string, 0, len(t.Routing.Candidates))
	for _, id := range t.Routing.Candidates {
		slugs = append(slugs, t.Routing.candidateSlugs[id])
	}
	return slugs
}

// originRun returns the origin's run with runID.
func originRun(o *feedbackOrigin, runID string) (integrations.RunState, bool) {
	if o == nil {
		return integrations.RunState{}, false
	}
	state := o.Desired
	if state == nil {
		state = o.Reported
	}
	if state == nil {
		return integrations.RunState{}, false
	}
	i := slices.IndexFunc(state.Runs, func(r integrations.RunState) bool { return r.RunID == runID })
	if i < 0 || state.Runs[i].Agent == "" {
		return integrations.RunState{}, false
	}
	return state.Runs[i], true
}

// resolvePresser asks identity who the presser is and records the answer on
// the press's delivery.
func (s *Service) resolvePresser(ctx context.Context, src WebhookSource, deliveryID string, sender DeliverySender) (identityclient.ResolvedSender, error) {
	if s.senderLinks == nil || s.senderToken == nil {
		return identityclient.ResolvedSender{}, errNoSenderLinks
	}
	who, err := s.lookUpSender(ctx, src, sender.ExternalID)
	if err != nil {
		return who, fmt.Errorf("resolve the presser: %w", err)
	}
	sender.Match = identityclient.SenderMatchNone
	if who.UserID != "" && (who.Method == identityclient.SenderMatchLink || who.Method == identityclient.SenderMatchEmail) {
		sender.UserID, sender.UserName, sender.Match = who.UserID, who.DisplayName, who.Method
	}
	if err := s.repo.SetDeliverySender(ctx, deliveryID, sender); err != nil {
		s.logger.Error(ctx, "failed to record the presser", logging.Field{Key: "delivery_id", Value: deliveryID},
			logging.Field{Key: "error", Value: err.Error()})
	}
	return who, nil
}

// presserClaims are the claims the presser's grants are evaluated with: the
// linked user, the tenant and the roles of their last sign-in.
func presserClaims(tenantID string, who identityclient.ResolvedSender) *token.PlatformClaims {
	return &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: who.UserID},
		Kora: token.KoraClaims{
			PrincipalType: token.PrincipalTypeHuman, TenantID: tenantID, DisplayName: who.DisplayName,
			Claims: map[string]string{"roles": strings.Join(who.Roles, ",")},
		},
	}
}

// stopRun terminates the run under the token of the trigger that started it.
func (s *Service) stopRun(ctx context.Context, t Trigger, runID string) error {
	tok, err := s.triggerToken(ctx, t)
	if err != nil {
		return err
	}
	if err := s.agents.TerminateRun(ctx, tok, runID); err != nil {
		return fmt.Errorf("terminate run: %w", err)
	}
	return nil
}

// rerun replays the run's delivery to the trigger that started the run only,
// with the presser as the new delivery's sender. started is false when the
// trigger refused the replay, such as a paused trigger or a match condition
// that now excludes the event.
func (s *Service) rerun(ctx context.Context, src WebhookSource, t Trigger, deliveryID string, presser DeliverySender) (started bool, err error) {
	original, err := s.repo.GetDelivery(ctx, src.TenantID, deliveryID)
	if err != nil {
		return false, err
	}
	if original.SourceID != src.ID {
		return false, fmt.Errorf("%w: the run's delivery arrived on another source", ErrNotRedeliverable)
	}
	rootID := original.ID
	if original.RedeliveryOf != nil {
		rootID = *original.RedeliveryOf
	}
	if err = s.checkRedeliveryBudget(ctx, rootID); err != nil {
		return false, err
	}
	replaySrc, adapter, err := s.replaySource(ctx, src.TenantID, original)
	if err != nil {
		return false, err
	}
	dup, err := s.replayWebhook(ctx, replaySrc, adapter, original, rootID, presser.UserID, &presser,
		func(c Trigger) bool { return c.ID == t.ID })
	if err != nil {
		return false, err
	}
	// A fire waiting in the queue has no outcome yet and starts its run later.
	outcomes, err := s.repo.ListDeliveryRunsForDeliveries(ctx, src.TenantID, []string{dup.ID})
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(outcomes[dup.ID], func(r DeliveryRun) bool {
		return r.TriggerID == t.ID && r.Status != RunStatusDispatched && r.Status != RunStatusJoined
	}), nil
}
