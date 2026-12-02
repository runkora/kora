package agents

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Trigger attribution: the run half of the trigger↔run backlink
// (docs/adr/2026-06-20-extended-trigger-types.md, US-004).
//
// A trigger-started run executes under the trigger's own SERVICE principal, so
// created_by names that principal and nothing else — an opaque id to a person
// reading the run. The attribution carried here is what turns that into "started
// by trigger Nightly review, delivery abc123".

// ErrTriggerAttributionRefused is returned when a caller supplies trigger
// attribution it is not entitled to claim.
//
// The run's own record of why it exists has to be trustworthy: a person who
// could label their run as trigger-started could manufacture evidence that an
// automated policy-governed path did something they did it themselves. Only a
// trigger's own principal may make the claim, and only about itself.
var ErrTriggerAttributionRefused = errors.New("only a trigger's own principal may attribute a run to that trigger")

// ErrTriggerAttributionIncomplete is returned when attribution names a delivery
// but no trigger. A delivery id alone is a dangling reference: nothing can be
// rendered from it, and it would quietly become a run that claims automation
// without naming what automated it.
var ErrTriggerAttributionIncomplete = errors.New("trigger attribution requires a trigger_id")

// ErrTriggerKindInvalid is returned when attribution names a trigger kind other
// than one of triggerKinds.
var ErrTriggerKindInvalid = errors.New("invalid trigger_kind")

// ErrTriggerIdleTimeoutInvalid is returned when a trigger's idle timeout is negative.
var ErrTriggerIdleTimeoutInvalid = errors.New("invalid trigger_idle_timeout_secs")

// triggerKinds are the trigger kinds a run may record. They are the triggers
// feature's kind values, repeated here because features do not import each other.
var triggerKinds = []string{"webhook", "scheduled", "manual", "event"}

// Principal-id prefixes the triggers feature mints its SERVICE principals under
// (internal/triggers/service.go). They are the wire contract this package checks
// attribution against: kora-agents never reads the triggers database, so the
// shape of the caller's own principal id is the only evidence available here
// without a cross-feature lookup.
const (
	// triggerPrincipalPrefix is a scheduled or manual trigger's own principal:
	// "trigger:<trigger id>". The id is the trigger's, so the claim is
	// self-verifying — it must name itself and nothing else.
	triggerPrincipalPrefix = "trigger:"
	// triggerSourcePrincipalPrefix is a webhook source's principal:
	// "trigger-source:<source id>". A source owns many triggers and the
	// binding lives in the triggers database, so the trigger id it names is
	// not derivable here.
	triggerSourcePrincipalPrefix = "trigger-source:"
)

// authorizeAttribution is the span-aware wrapper StartRun calls, mirroring
// authorizeDelegatedStart so the two gates on a start are shaped alike and each
// owns the span status for its own refusal. The guarantees live on
// authorizeTriggerAttribution below.
func (s *RunService) authorizeAttribution(ctx context.Context, span trace.Span, req StartRunRequest) (*StartedByTrigger, error) {
	startedBy, err := authorizeTriggerAttribution(ctx, req)
	if err != nil {
		// Neutral status: this covers both a refused and an incomplete claim, and err carries which.
		observability.RecordFailure(span, err, errSpanAuthorizeTriggerAttribution)
		return nil, err
	}
	return startedBy, nil
}

// authorizeTriggerAttribution validates a start request's trigger attribution
// and returns what should be stored, or nil when the request claims none.
//
// It deliberately mirrors requireDelegatorPrincipal: both answer "may this
// caller assert this about the run it is starting?", and both fail closed.
//
// What this guarantees, precisely:
//
//   - A SERVICE principal named "trigger:<id>" may attribute a run to trigger
//     <id> and to no other trigger: the principal id IS the trigger id, so the
//     claim carries its own proof.
//   - A SERVICE principal named "trigger-source:<id>" may attribute a run to a
//     trigger without naming which, because a source fans one delivery out to
//     the several triggers hanging off it and the binding is only knowable in
//     the triggers database. Tenancy is still enforced: the run is created in
//     the tenant on the caller's own claims (StartRun derives tenant_id from
//     the token, never the body), so a source can only ever point at a trigger
//     id inside its own tenant.
//   - Every other principal — a person, a PAT, a session-manager or any other
//     in-mesh SERVICE workload — is refused outright.
//
// Residual, stated rather than hidden: a webhook source principal could name a
// sibling trigger id in its own tenant. Closing that needs a triggers-database
// lookup from kora-agents, which the feature boundary deliberately forbids;
// the alternative is a trigger id stamped into the minted token's claims, which
// is the durable fix (see the ADR's Future Work).
func authorizeTriggerAttribution(ctx context.Context, req StartRunRequest) (*StartedByTrigger, error) {
	if req.TriggerIdleTimeoutSecs < 0 {
		return nil, fmt.Errorf("%w: must not be negative", ErrTriggerIdleTimeoutInvalid)
	}
	startedBy, err := authorizeTriggerClaim(ctx, req.TriggerID, req.TriggerName, req.TriggerKind, req.DeliveryID)
	if err == nil && startedBy != nil {
		startedBy.IdleTimeoutSecs = req.TriggerIdleTimeoutSecs
	} else if err == nil && req.TriggerIdleTimeoutSecs != 0 {
		return nil, ErrTriggerAttributionIncomplete
	}
	if err != nil || req.Sender == nil {
		return startedBy, err
	}
	// A sender needs a trigger claim that passed. Only a trigger principal holds one.
	if startedBy == nil {
		return nil, fmt.Errorf("%w (sender)", ErrTriggerAttributionRefused)
	}
	if startedBy.Sender, err = checkedSender(*req.Sender); err != nil {
		return nil, err
	}
	return startedBy, nil
}

// ErrRunSenderInvalid refuses a sender that is malformed or over its limits.
var ErrRunSenderInvalid = errors.New("invalid sender")

// maxRunSenderFieldRunes bounds each sender string. It is the limit kora-triggers keeps to.
const maxRunSenderFieldRunes = 255

// senderMatches are the ways a sender is matched to a person. senderMatchNone records no person.
var senderMatches = []string{"link", "email", senderMatchNone}

const senderMatchNone = "none"

// checkedSender returns the sender a run or a trigger message stores. A person is named exactly
// when the match is link or email. The display name is never taken from the request.
func checkedSender(s RunSender) (*RunSender, error) {
	for _, v := range []string{s.ExternalID, s.Name, s.UserID, s.Provider} {
		if utf8.RuneCountInString(v) > maxRunSenderFieldRunes {
			return nil, fmt.Errorf("%w: a field is over %d characters", ErrRunSenderInvalid, maxRunSenderFieldRunes)
		}
		// Postgres stores neither in a text column.
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("%w: a field holds a NUL byte or invalid UTF-8", ErrRunSenderInvalid)
		}
	}
	switch {
	case s.ExternalID == "":
		return nil, fmt.Errorf("%w: external_id is required", ErrRunSenderInvalid)
	case !slices.Contains(senderMatches, s.Match):
		return nil, fmt.Errorf("%w: match %q", ErrRunSenderInvalid, s.Match)
	case (s.Match == senderMatchNone) != (s.UserID == ""):
		return nil, fmt.Errorf("%w: user_id is set exactly when match is link or email", ErrRunSenderInvalid)
	}
	return &RunSender{ExternalID: s.ExternalID, Name: s.Name, UserID: s.UserID, Match: s.Match, Provider: s.Provider}, nil
}

// authorizeTriggerClaim applies the rules above to one trigger claim, for a run
// start or a message. It returns nil when the claim is empty.
func authorizeTriggerClaim(ctx context.Context, triggerID, name, kind, deliveryID string) (*StartedByTrigger, error) {
	triggerID = strings.TrimSpace(triggerID)
	deliveryID = strings.TrimSpace(deliveryID)
	name = strings.TrimSpace(name)
	kind = strings.TrimSpace(kind)

	if triggerID == "" {
		if deliveryID != "" || name != "" || kind != "" {
			return nil, ErrTriggerAttributionIncomplete
		}
		// The ordinary case: a person started this run.
		return nil, nil
	}
	if kind != "" && !slices.Contains(triggerKinds, kind) {
		return nil, fmt.Errorf("%w %q", ErrTriggerKindInvalid, kind)
	}

	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		return nil, ErrTriggerAttributionRefused
	}
	if claims.Kora.PrincipalType != token.PrincipalTypeService {
		return nil, fmt.Errorf("%w (principal type %s)", ErrTriggerAttributionRefused, claims.Kora.PrincipalType)
	}
	if err := triggerPrincipalMayClaim(claims.Subject, triggerID); err != nil {
		return nil, err
	}

	return &StartedByTrigger{
		TriggerID:   triggerID,
		TriggerName: name,
		TriggerKind: kind,
		DeliveryID:  deliveryID,
	}, nil
}

// triggerPrincipalMayClaim decides whether principal may attribute a run to
// triggerID. It is the whole of the check: SERVICE alone is not enough, because
// every in-mesh workload is a SERVICE principal and any of them could otherwise
// stamp a run as automation that a person can no longer tell from the real
// thing.
func triggerPrincipalMayClaim(principal, triggerID string) error {
	switch {
	case strings.HasPrefix(principal, triggerSourcePrincipalPrefix):
		// A source cannot be checked against the trigger id without reading the
		// triggers database. Tenancy is the bound that still holds.
		return nil
	case principal == triggerPrincipalPrefix+triggerID:
		return nil
	default:
		return fmt.Errorf("%w (principal %q may not claim trigger %q)", ErrTriggerAttributionRefused, principal, triggerID)
	}
}

// messageTrigger reports the trigger a message comes from, or nil for any other
// sender (trigger routing ADR, Decision 14). Only a trigger's or a webhook
// source's SERVICE principal is a trigger, and the trigger it names passes the
// same check as a run start. Any other caller that names a trigger is refused.
func messageTrigger(ctx context.Context, req SendMessageRequest) (*StartedByTrigger, error) {
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil || !isTriggerPrincipal(claims) {
		if req.TriggerID != "" || req.TriggerName != "" || req.DeliveryID != "" {
			return nil, ErrTriggerAttributionRefused
		}
		return nil, nil
	}
	triggerID := req.TriggerID
	if own, isTrigger := strings.CutPrefix(claims.Subject, triggerPrincipalPrefix); triggerID == "" && isTrigger {
		// A trigger's own principal names its trigger.
		triggerID = own
	}
	from, err := authorizeTriggerClaim(ctx, triggerID, req.TriggerName, "", req.DeliveryID)
	if err != nil || from != nil {
		return from, err
	}
	return &StartedByTrigger{}, nil
}

// messageSenderOf checks the sender a trigger's message carries and puts it on from.
// Only a trigger claim that names its trigger may carry one.
func messageSenderOf(from *StartedByTrigger, sender *RunSender) error {
	if sender == nil {
		return nil
	}
	if from == nil || from.TriggerID == "" {
		return fmt.Errorf("%w (sender)", ErrTriggerAttributionRefused)
	}
	checked, err := checkedSender(*sender)
	if err != nil {
		return err
	}
	from.Sender = checked
	return nil
}

// ErrInvalidChain refuses a caused_by that is not an event id, or a negative chain_depth.
var ErrInvalidChain = errors.New("invalid event chain")

// authorizeChain checks the event chain a run start or message reports. Only a
// trigger reports one, since the loop guards trust it. from is the authorized trigger, nil for anyone else.
func authorizeChain(from *StartedByTrigger, causedBy string, depth int) error {
	switch {
	case causedBy == "" && depth == 0:
		return nil
	case from == nil:
		return fmt.Errorf("%w (event chain)", ErrTriggerAttributionRefused)
	case depth < 0 || depth > math.MaxInt32:
		return fmt.Errorf("%w: chain_depth %d", ErrInvalidChain, depth)
	}
	// Postgres reads only the canonical form, and kora-events writes event ids in it.
	if id, err := uuid.Parse(causedBy); causedBy != "" && (err != nil || id.String() != causedBy) {
		return fmt.Errorf("%w: caused_by %q is not an event id", ErrInvalidChain, causedBy)
	}
	return nil
}

// isTriggerPrincipal reports whether the caller is a trigger's or a webhook source's SERVICE principal.
func isTriggerPrincipal(claims *token.PlatformClaims) bool {
	return claims.Kora.PrincipalType == token.PrincipalTypeService &&
		(strings.HasPrefix(claims.Subject, triggerPrincipalPrefix) || strings.HasPrefix(claims.Subject, triggerSourcePrincipalPrefix))
}
