package triggers

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Who caused a delivery, and the person identity matched them to
// (docs/adr/2026-12-01-integration-account-links-and-run-attribution.md, section 7).
// The match is a record on the delivery and the run. The run's token, grant
// and budget come from the source and never from the sender.

// metaSender is the reserved meta key that carries a delivery's resolved
// sender, JSON-encoded, to the worker that starts the run. Like
// metaSourceLinks it is not a catalog field.
const metaSender = "meta.sender"

// senderResolveTimeout bounds the identity call a delivery waits on before it
// is acknowledged. A sender not resolved in time is recorded as unmatched.
const senderResolveTimeout = 2 * time.Second

// senderLinks is the one identity call sender resolution makes.
type senderLinks interface {
	ResolveIntegrationSender(ctx context.Context, bearer, tenantID, integration, externalUserID string) (identityclient.ResolvedSender, error)
}

// SetSenderLinks turns sender resolution on. selfToken is this binary's SYSTEM token.
func (s *Service) SetSenderLinks(links senderLinks, selfToken func(context.Context) (string, error)) {
	s.senderLinks, s.senderToken = links, selfToken
}

// deliverySender reads who caused a delivery of an integration's source. It is
// nil for a source no Integration owns and for an event that names no account.
func deliverySender(src WebhookSource, adapter SourceAdapter, eventType string, body []byte) *DeliverySender {
	if src.Integration == "" {
		return nil
	}
	sender, ok := identifySender(adapter, eventType, decodeBody(body))
	// kora-agents refuses a longer id. A cut id would be another account's.
	if !ok || sender.ExternalID == "" || utf8.RuneCountInString(sender.ExternalID) > agentsclient.MaxRunSenderFieldRunes {
		return nil
	}
	return &DeliverySender{ExternalID: sender.ExternalID, Name: clampRunes(sender.Name, agentsclient.MaxRunSenderFieldRunes)}
}

// attributeSender returns the delivery's resolved sender, nil when the delivery
// names nobody. Identity is asked once per delivery: a sender that already carries a match keeps it.
func (s *Service) attributeSender(ctx context.Context, src WebhookSource, deliveryID string, sender *DeliverySender) *DeliverySender {
	if sender == nil {
		return nil
	}
	who := *sender
	if who.Match == "" {
		who = s.resolveSender(ctx, src, deliveryID, who)
	}
	return &who
}

// addSenderFields puts a resolved sender into a matched trigger's fields: the
// metaSender value the run reads, and the template fields. The template never
// reads the outside user id, the matched user id or an email.
func addSenderFields(fields map[string]string, provider string, who DeliverySender) {
	encoded := encodeSender(who, provider)
	if encoded == "" {
		return
	}
	fields[metaSender] = encoded
	fields[metaSenderName], fields[metaSenderMatch] = who.Name, who.Match
	if who.Match == identityclient.SenderMatchLink || who.Match == identityclient.SenderMatchEmail {
		fields[metaSenderUserName] = who.UserName
	}
}

// resolveSender asks identity which person the sender is and records the
// answer on the delivery. A failed or slow lookup is counted and records no
// answer. The delivery proceeds either way.
func (s *Service) resolveSender(ctx context.Context, src WebhookSource, deliveryID string, sender DeliverySender) DeliverySender {
	sender.UserID, sender.Match = "", identityclient.SenderMatchNone
	failed := false
	if s.senderLinks != nil && s.senderToken != nil {
		resolved, err := s.lookUpSender(ctx, src, sender.ExternalID)
		switch {
		case err != nil:
			failed = true
			s.metrics.recordSenderResolution(ctx, src.Provider, senderResolutionFailed)
			s.logger.Warn(ctx, "sender resolution failed; the delivery proceeds unmatched",
				logging.Field{Key: "source_id", Value: src.ID},
				logging.Field{Key: "integration", Value: src.Integration},
				logging.Field{Key: "delivery_id", Value: deliveryID},
				logging.Field{Key: "error", Value: err.Error()},
			)
		case resolved.UserID != "" && (resolved.Method == identityclient.SenderMatchLink || resolved.Method == identityclient.SenderMatchEmail):
			sender.UserID, sender.Match, sender.UserName = resolved.UserID, resolved.Method, resolved.DisplayName
			s.metrics.recordSenderResolution(ctx, src.Provider, resolved.Method)
		default:
			s.metrics.recordSenderResolution(ctx, src.Provider, identityclient.SenderMatchNone)
		}
		// A Slack event names its sender by id only, so identity's name for the account fills the gap.
		if err == nil && sender.Name == "" {
			sender.Name = clampRunes(resolved.ExternalName, agentsclient.MaxRunSenderFieldRunes)
		}
	}
	// The run starts unmatched either way. A failed lookup leaves the delivery's
	// match unset, and a repeat or a replay of it asks identity again.
	stored := sender
	if failed {
		stored.Match = ""
	}
	if err := s.repo.SetDeliverySender(ctx, deliveryID, stored); err != nil {
		s.logger.Error(ctx, "failed to record the delivery's sender",
			logging.Field{Key: "delivery_id", Value: deliveryID},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
	return sender
}

// lookUpSender asks identity who the sender is.
func (s *Service) lookUpSender(ctx context.Context, src WebhookSource, externalID string) (identityclient.ResolvedSender, error) {
	return askIdentity(ctx, s.senderToken, func(ctx context.Context, tok string) (identityclient.ResolvedSender, error) {
		return s.senderLinks.ResolveIntegrationSender(ctx, tok, src.TenantID, src.Integration, externalID)
	})
}

// askIdentity fetches the token and makes one identity call, and returns
// after senderResolveTimeout whatever either is doing. The token source can
// wait on a lock that does not watch the context. A failed call returns the
// zero value.
func askIdentity[T any](ctx context.Context, token func(context.Context) (string, error), call func(context.Context, string) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, senderResolveTimeout)
	defer cancel()
	type answer struct {
		value T
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		tok, err := token(ctx)
		if err != nil {
			done <- answer{err: err}
			return
		}
		v, err := call(ctx, tok)
		done <- answer{v, err}
	}()
	var zero T
	select {
	case a := <-done:
		if a.err != nil {
			return zero, a.err
		}
		return a.value, nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// encodeSender renders a resolved sender and its source's provider as the metaSender value.
func encodeSender(sender DeliverySender, provider string) string {
	b, err := json.Marshal(agentsclient.RunSender{
		ExternalID: sender.ExternalID, Name: sender.Name, UserID: sender.UserID, Match: sender.Match,
		Provider: clampRunes(provider, agentsclient.MaxRunSenderFieldRunes),
	})
	if err != nil {
		return ""
	}
	return string(b)
}

// senderFromFields decodes the sender fanOut stored in a delivery's fields.
// A missing or malformed value yields none: a run never fails over its sender.
func senderFromFields(fields map[string]string) *agentsclient.RunSender {
	raw := fields[metaSender]
	if raw == "" {
		return nil
	}
	var sender agentsclient.RunSender
	if err := json.Unmarshal([]byte(raw), &sender); err != nil || sender.ExternalID == "" {
		return nil
	}
	return &sender
}
