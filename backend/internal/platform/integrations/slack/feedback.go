package slack

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Origin fields: the message's channel and ts, the thread it is in, and who sent it.
const (
	fieldChannel = "channel"
	fieldTS      = "ts"
	fieldThread  = "thread_ts"
	fieldSender  = "sender"
)

// createdReaction is the Created key of the emoji Report last added.
const createdReaction = "reaction"

// reactions is the emoji that shows each state.
var reactions = map[integrations.ReactionState]string{
	integrations.ReactionWorking:   "eyes",
	integrations.ReactionWaiting:   "hourglass_flowing_sand",
	integrations.ReactionSucceeded: "white_check_mark",
	integrations.ReactionFailed:    "x",
}

// Slack error codes by the class of failure they are.
var (
	unavailableCodes = []string{"internal_error", "fatal_error", "service_unavailable", "request_timeout"}
	forbiddenCodes   = []string{"not_authed", "invalid_auth", "account_inactive", "token_revoked", "token_expired", "missing_scope", "not_in_channel"}
	notFoundCodes    = []string{"channel_not_found", "message_not_found", "user_not_found", "user_not_in_channel"}
)

// Origin reads a reaction origin from a mention or a direct message. A reply
// in a thread is an origin of its own.
func (definition) Origin(eventType string, doc any) (integrations.Origin, bool) {
	if eventType != "mention" && eventType != "direct_message" {
		return integrations.Origin{}, false
	}
	channel, ts, sender := integrations.ResolvePath(doc, "event.channel"), integrations.ResolvePath(doc, "event.ts"), integrations.ResolvePath(doc, "event.user")
	if channel == "" || ts == "" || sender == "" {
		return integrations.Origin{}, false
	}
	team, thread := integrations.ResolvePath(doc, "team_id"), integrations.ResolvePath(doc, "event.thread_ts")
	return integrations.Origin{
		Kind:    integrations.OriginReaction,
		Subject: team + "/" + channel + "/" + ts,
		Fields:  map[string]string{fieldChannel: channel, fieldTS: ts, fieldThread: thread, fieldSender: sender},
		Thread:  team + "/" + channel + "/" + cmp.Or(thread, ts),
	}, true
}

// Permissions is nil: the bot token is minted whole.
func (definition) Permissions() map[string]string { return nil }

// Report sets one reaction for all the runs, then posts the sender one
// ephemeral message with the link of each run that started since the last.
func (definition) Report(ctx context.Context, w integrations.Writer, origin integrations.Origin, state integrations.OriginState) (integrations.Origin, error) {
	if origin.Created = maps.Clone(origin.Created); origin.Created == nil {
		origin.Created = map[string]string{}
	}
	r := reporter{client: slackclient.NewDeclaredClient(w.Client, w.Logger), apiURL: w.APIURL, token: w.Token, fields: origin.Fields}
	err := r.reaction(ctx, origin, state)
	if err == nil {
		err = r.links(ctx, w.Product, origin, state)
	}
	return origin, feedbackError(err)
}

type reporter struct {
	client        *slackclient.Client
	apiURL, token string
	fields        map[string]string
}

// reaction replaces the emoji it added when the origin's state changes.
func (r reporter) reaction(ctx context.Context, origin integrations.Origin, state integrations.OriginState) error {
	name, old := reactions[integrations.Reaction(state.Runs)], origin.Created[createdReaction]
	if len(state.Runs) == 0 || name == old {
		return nil
	}
	channel, ts := r.fields[fieldChannel], r.fields[fieldTS]
	if old != "" {
		if err := r.client.ReactionsRemove(ctx, r.apiURL, r.token, channel, ts, old); err != nil && !refused(err, "no_reaction") {
			return err
		}
		delete(origin.Created, createdReaction)
	}
	if err := r.client.ReactionsAdd(ctx, r.apiURL, r.token, channel, ts, name); err != nil && !refused(err, "already_reacted") {
		return err
	}
	origin.Created[createdReaction] = name
	return nil
}

// links posts the link of every run past queued that has no message yet, in
// the message's thread.
func (r reporter) links(ctx context.Context, product string, origin integrations.Origin, state integrations.OriginState) error {
	var lines, keys []string
	for _, run := range state.Runs {
		key := integrations.CreatedMessagePrefix + run.RunID
		if run.Phase == integrations.PhaseQueued || origin.Created[key] != "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("Follow the <%s|%s run> in %s.", run.URL, run.Agent, product))
		keys = append(keys, key)
	}
	if len(lines) == 0 {
		return nil
	}
	thread := cmp.Or(r.fields[fieldThread], r.fields[fieldTS])
	ts, err := r.client.PostEphemeral(ctx, r.apiURL, r.token, r.fields[fieldChannel], r.fields[fieldSender], thread, strings.Join(lines, "\n"))
	if err != nil {
		return &integrations.MessageError{Err: err}
	}
	for _, key := range keys {
		origin.Created[key] = cmp.Or(ts, "sent")
	}
	return nil
}

// refused reports whether Slack answered err with ok false and code.
func refused(err error, code string) bool {
	var re *slackclient.RefusedError
	return errors.As(err, &re) && re.Code == code
}

// feedbackError puts a client error in the class the writer retries on.
func feedbackError(err error) error {
	var limited *slackclient.RateLimitError
	var re *slackclient.RefusedError
	code := ""
	if errors.As(err, &re) {
		code = re.Code
	}
	switch {
	case err == nil:
		return nil
	case errors.As(err, &limited):
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackRateLimited, &integrations.RetryAfterError{After: limited.RetryAfter, Err: err})
	case errors.Is(err, slackclient.ErrUnavailable) || slices.Contains(unavailableCodes, code):
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackUnavailable, err)
	case slices.Contains(forbiddenCodes, code):
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackForbidden, err)
	case slices.Contains(notFoundCodes, code):
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackNotFound, err)
	}
	return err
}
