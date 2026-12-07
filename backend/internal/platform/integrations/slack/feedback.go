package slack

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Origin fields and the State keys Render keeps.
const (
	fieldChannel = "channel"
	fieldTS      = "ts"
	fieldThread  = "thread_ts"
	fieldSender  = "sender"

	stateReaction        = "reaction"
	stateReactionPending = "reaction_pending"
	stateLink            = "link/"
)

// reactions is the emoji that shows each state.
var reactions = map[integrations.ReactionState]string{
	integrations.ReactionWorking:   "eyes",
	integrations.ReactionWaiting:   "hourglass_flowing_sand",
	integrations.ReactionSucceeded: "white_check_mark",
	integrations.ReactionFailed:    "x",
}

// unavailableCodes are the ok false codes of a Slack outage.
var unavailableCodes = []string{"internal_error", "fatal_error", "service_unavailable", "request_timeout"}

// Origin reads the message of a mention or a direct message. A reply in a
// thread is an origin of its own. The adapter gives a bot's message no event type.
func (definition) Origin(eventType string, doc any) (integrations.Origin, bool) {
	if eventType != "mention" && eventType != "direct_message" {
		return integrations.Origin{}, false
	}
	channel, ts, sender := integrations.ResolvePath(doc, "event.channel"), integrations.ResolvePath(doc, "event.ts"), integrations.ResolvePath(doc, "event.user")
	if channel == "" || ts == "" || sender == "" {
		return integrations.Origin{}, false
	}
	thread := cmp.Or(integrations.ResolvePath(doc, "event.thread_ts"), ts)
	return integrations.Origin{Fields: map[string]string{fieldChannel: channel, fieldTS: ts, fieldThread: thread, fieldSender: sender}}, true
}

// Permissions is nil: a bot token cannot be narrowed.
func (definition) Permissions(integrations.Origin) map[string]string { return nil }

// Author is "": a bot's messages already match no trigger.
func (definition) Author(integrations.Spec) string { return "" }

// Authored is false: see Author.
func (definition) Authored(string, any, string) bool { return false }

// newClient is the address-checked Slack client. Tests replace it to reach a local server.
var newClient = slackclient.NewClient

// Render sets one reaction for all the runs when it changed, then posts the
// sender a link once per started run past queued, kept in State against repeats.
func (definition) Render(ctx context.Context, w integrations.Writer, origin integrations.Origin, runs []integrations.RunView) (integrations.State, error) {
	state := maps.Clone(origin.State)
	if state == nil {
		state = integrations.State{}
	}
	client := newClient(w.Logger, w.Namespace, w.Pins)
	channel, ts := origin.Fields[fieldChannel], origin.Fields[fieldTS]
	r := reacter{client: client, w: w, channel: channel, ts: ts}
	if err := r.set(ctx, state, reactions[integrations.Reaction(runs)]); err != nil {
		return state, feedbackError(err)
	}

	for _, run := range runs {
		if !run.Started || run.Phase == integrations.PhaseQueued || state[stateLink+run.RunID] != "" {
			continue
		}
		text := fmt.Sprintf("Follow the <%s|%s run> in %s.", run.URL, run.Agent, w.Product)
		if err := client.PostEphemeral(ctx, w.APIURL, w.Token, channel, origin.Fields[fieldSender], origin.Fields[fieldThread], text); err != nil {
			return state, feedbackError(err)
		}
		state[stateLink+run.RunID] = "sent"
	}
	return state, nil
}

// reacter writes the bot's reaction on one message.
type reacter struct {
	client      *slackclient.Client
	w           integrations.Writer
	channel, ts string
}

// set swaps the bot's reaction for name when it changed. After an add whose
// answer was lost it removes the bot's other reactions; Slack removes only its own.
func (r reacter) set(ctx context.Context, state integrations.State, name string) error {
	recovering := state[stateReactionPending] != ""
	if state[stateReaction] == name && !recovering {
		return nil
	}
	if old := state[stateReaction]; old != "" {
		if err := r.remove(ctx, old); err != nil {
			return err
		}
		delete(state, stateReaction)
	}
	state[stateReactionPending] = "true"
	if err := r.client.ReactionsAdd(ctx, r.w.APIURL, r.w.Token, r.channel, r.ts, name); err != nil && !refused(err, "already_reacted") {
		return err
	}
	for _, other := range slices.Sorted(maps.Values(reactions)) {
		if recovering && other != name {
			if err := r.remove(ctx, other); err != nil {
				return err
			}
		}
	}
	delete(state, stateReactionPending)
	state[stateReaction] = name
	return nil
}

func (r reacter) remove(ctx context.Context, name string) error {
	if err := r.client.ReactionsRemove(ctx, r.w.APIURL, r.w.Token, r.channel, r.ts, name); err != nil && !refused(err, "no_reaction") {
		return err
	}
	return nil
}

// refused reports whether Slack answered err with ok false and code.
func refused(err error, code string) bool {
	var re *slackclient.RefusedError
	return errors.As(err, &re) && re.Code == code
}

// feedbackError classes an outage, a rate limit or a call with no answer as
// retryable and any other failure as a refusal.
func feedbackError(err error) error {
	var re *slackclient.RefusedError
	outage := errors.As(err, &re) && slices.Contains(unavailableCodes, re.Code)
	if outage || errors.Is(err, slackclient.ErrUnavailable) || errors.Is(err, slackclient.ErrRateLimited) {
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackUnavailable, err)
	}
	return fmt.Errorf("%w: %w", integrations.ErrFeedbackRefused, err)
}
