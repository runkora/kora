package triggers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	jwt "github.com/golang-jwt/jwt/v5"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Stop and Re-run on an item feedback wrote, acted on as the presser's linked
// account. See docs/adr/2026-12-05-integration-feedback.md, section 9.

// The outcomes of a press.
const (
	pressStopped          = "stopped"
	pressRerun            = "rerun"
	pressRerunNoRun       = "rerun_no_run"
	pressRefusedUnlinked  = "refused_unlinked"
	pressRefusedForbidden = "refused_forbidden"
	pressRefusedNotFound  = "refused_not_found"
	pressRefusedNotLive   = "refused_not_live"
	pressFailed           = "failed"
)

// endedRunStates are the run states Stop refuses: terminating an ended run
// would only delete it.
var endedRunStates = []string{"completed", "failed", "budget_exhausted", "terminated"}

// errNoSenderLinks fails a press when kora-triggers cannot ask identity who pressed.
var errNoSenderLinks = errors.New("sender resolution is not configured")

// pressStore reads the run a press names and records the press.
type pressStore interface {
	PressTarget(ctx context.Context, tenantID, integration, deliveryID, runID string) (pressTarget, bool, error)
	RecordFeedbackAction(ctx context.Context, tenantID, agent string, press events.FeedbackActionPayload) error
}

// pressTarget is the run a press names. Agent is empty for a run the delivery
// did not start or join, and TriggerID for a run no trigger started.
// State is the run's state as its events last showed it. DeliveryID is the
// delivery that started the run.
type pressTarget struct {
	Agent, State, DeliveryID, TriggerID string
}

// press acts on a press of a button on an item the source's integration
// wrote, at its first arrival, and records it. A press on a delivery of
// another integration or tenant is no press and records nothing.
func (s *Service) press(ctx context.Context, src WebhookSource, a arrival, press *integrations.Interaction, presser Sender, named bool) {
	if press == nil || !a.first {
		return
	}
	in := *press
	target, found, err := s.repo.PressTarget(ctx, src.TenantID, src.Integration, in.DeliveryID, in.RunID)
	if err == nil && !found {
		return
	}
	rec := events.FeedbackActionPayload{Integration: src.Integration, DeliveryID: a.deliveryID, RunID: in.RunID, Action: string(in.Kind)}
	var claims *token.PlatformClaims
	if err == nil {
		claims, rec.Outcome, err = s.actOnPress(ctx, src, a, in, target, presser, named, &rec)
	}
	fields := []logging.Field{{Key: "delivery_id", Value: a.deliveryID}, {Key: "run_id", Value: in.RunID}, {Key: "action", Value: string(in.Kind)}}
	if err != nil {
		rec.Outcome = pressFailed
		s.logger.Warn(ctx, "check button press failed", append(fields, logging.Field{Key: "error", Value: err.Error()})...)
	}
	// The presser's claims make them the event's actor.
	if claims != nil {
		ctx = token.WithClaims(ctx, claims)
	}
	if err := s.repo.RecordFeedbackAction(ctx, src.TenantID, target.Agent, rec); err != nil {
		s.logger.Error(ctx, "failed to record a check button press", append(fields, logging.Field{Key: "error", Value: err.Error()})...)
	}
}

// actOnPress authorizes the press as the presser's linked account and acts on
// it. It returns the presser's claims once they are known, and the outcome.
func (s *Service) actOnPress(ctx context.Context, src WebhookSource, a arrival, in integrations.Interaction, target pressTarget,
	presser Sender, named bool, rec *events.FeedbackActionPayload) (*token.PlatformClaims, string, error) {
	if target.Agent == "" || target.TriggerID == "" {
		return nil, pressRefusedNotFound, nil
	}
	who, claims, refused, err := s.presserClaims(ctx, src, a, rec)
	if claims == nil {
		return nil, refused, err
	}
	t, err := s.repo.GetTrigger(ctx, src.TenantID, target.TriggerID)
	if err != nil {
		return claims, "", err
	}
	// A Re-run fires the trigger as it is now, so the presser needs every agent
	// it can start and must be one of the ids its sender restriction names. A
	// check_run event carries no repository role, so a role restriction is
	// left to the replay, which applies the whole restriction to the event's sender.
	scopes := []string{runWriteScope(target.Agent)}
	if in.Kind == integrations.InteractionRerun {
		if t.SenderRestriction != nil && !senderAllowed(&SenderRestriction{IDs: t.SenderRestriction.IDs}, presser, named) {
			return claims, pressRefusedForbidden, nil
		}
		for _, slug := range triggerSlugs(*t) {
			scopes = append(scopes, runWriteScope(slug))
		}
	}
	missing, err := missingScopes(ctx, s.pressEval, claims, scopes)
	if err != nil {
		return claims, "", err
	}
	if len(missing) > 0 {
		return claims, pressRefusedForbidden, nil
	}
	if in.Kind == integrations.InteractionStop {
		outcome, stopErr := s.stopRun(ctx, *t, in.RunID, target.State)
		return claims, outcome, stopErr
	}
	queued, err := s.rerun(ctx, src, *t, target.DeliveryID, DeliverySender{
		ExternalID: a.sender.ExternalID, Name: a.sender.Name, UserID: who.UserID, UserName: who.DisplayName, Match: who.Method,
	})
	if !queued {
		return claims, pressRerunNoRun, err
	}
	return claims, pressRerun, err
}

// presserClaims resolves the presser to a linked member of the tenant and
// returns the claims their grants are evaluated with: the user, the tenant
// and the roles of their last sign-in. claims is nil with the outcome of a refusal.
func (s *Service) presserClaims(ctx context.Context, src WebhookSource, a arrival, rec *events.FeedbackActionPayload) (
	who identityclient.ResolvedSender, claims *token.PlatformClaims, refused string, err error) {
	if a.sender == nil {
		return who, nil, pressRefusedUnlinked, nil
	}
	rec.ExternalUserID = a.sender.ExternalID
	if who, err = s.resolvePresser(ctx, src, a.deliveryID, *a.sender); err != nil {
		return who, nil, "", err
	}
	if who.Method != identityclient.SenderMatchLink || who.UserID == "" {
		return who, nil, pressRefusedUnlinked, nil
	}
	rec.UserID = who.UserID
	if !who.Member {
		return who, nil, pressRefusedForbidden, nil
	}
	return who, &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: who.UserID},
		Kora: token.KoraClaims{
			PrincipalType: token.PrincipalTypeHuman, TenantID: src.TenantID, DisplayName: who.DisplayName,
			Claims: map[string]string{"roles": strings.Join(who.Roles, ",")},
		},
	}, "", nil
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

// stopRun terminates a run that has not ended under the token of the trigger
// that started it. state is the run's state as its events last showed it.
func (s *Service) stopRun(ctx context.Context, t Trigger, runID, state string) (string, error) {
	if slices.Contains(endedRunStates, state) {
		return pressRefusedNotLive, nil
	}
	tok, err := s.triggerToken(ctx, t)
	if err != nil {
		return "", err
	}
	if err := s.agents.TerminateRun(ctx, tok, runID); err != nil {
		return "", fmt.Errorf("terminate run: %w", err)
	}
	return pressStopped, nil
}

// rerun replays the delivery that started the run to the trigger that
// started it, with the presser as the new delivery's sender. queued is false
// when the trigger queued no fire: a paused trigger or a match condition that
// now excludes the event starts none.
func (s *Service) rerun(ctx context.Context, src WebhookSource, t Trigger, deliveryID string, presser DeliverySender) (queued bool, err error) {
	original, err := s.repo.GetDelivery(ctx, src.TenantID, deliveryID)
	if err != nil {
		return false, err
	}
	if original.SourceID != src.ID {
		return false, fmt.Errorf("%w: the run's delivery arrived on another source", ErrNotRedeliverable)
	}
	rootID := cmp.Or(deref(original.RedeliveryOf), original.ID)
	if err = s.checkRedeliveryBudget(ctx, rootID); err != nil {
		return false, err
	}
	_, queued, err = s.redeliverWebhook(ctx, src.TenantID, original, rootID, presser.UserID, &presser,
		func(c Trigger) bool { return c.ID == t.ID })
	return queued, err
}
