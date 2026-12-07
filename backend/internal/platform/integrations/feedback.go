package integrations

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Feedback writes the state of a delivery's runs back to the item the event
// came from. The host stores the origin on the delivery, keeps a view of each
// run from its events and calls Render whenever one of them changes.
//
// See docs/adr/2026-12-05-integration-feedback.md.
type Feedback interface {
	// Origin reads the item an event came from. ok is false for an event
	// that gets no feedback.
	Origin(eventType string, doc any) (origin Origin, ok bool)
	// Render writes the state of runs to the origin and returns the state it
	// keeps there. Every write is idempotent: the host calls Render again
	// after a failure. Render returns the state it kept with the error of a
	// write that failed part way.
	Render(ctx context.Context, w Writer, origin Origin, runs []RunView) (State, error)
	// Permissions are the permissions the minted token asks for, or nil.
	Permissions() map[string]string
	// Author returns the provider's id of the account the writes act as,
	// such as a GitHub App id, or "".
	Author(spec Spec) string
	// Authored reports whether an event is about an item written as author.
	// Such a delivery matches no trigger.
	Authored(eventType string, doc any, author string) bool
}

// Origin is the item an event came from.
type Origin struct {
	// ID is the delivery's id.
	ID string `json:"-"`
	// Fields are the provider's ids the writes need.
	Fields map[string]string `json:"fields"`
	// State is what Render kept on the origin, such as a reaction's id.
	State State `json:"state,omitempty"`
	// Supersede groups the origins of one item, such as a pull request.
	Supersede string `json:"supersede,omitempty"`
	// Replaces marks an origin that supersedes the origins of its group with
	// a lower Order, such as a new push.
	Replaces bool `json:"replaces,omitempty"`
	// Order orders the origins of a group by the provider's time of the item.
	// A replay of an old event keeps the old Order.
	Order string `json:"order,omitempty"`
	// Superseded is set on an origin that a newer one of its group replaced.
	Superseded bool `json:"superseded,omitempty"`
}

// State is what an integration keeps on an origin between renders.
type State map[string]string

// Phase is where a run is in its life.
type Phase string

// The run phases.
const (
	PhaseQueued  Phase = "queued"
	PhaseWorking Phase = "working"
	PhaseWaiting Phase = "waiting"
	PhaseEnded   Phase = "ended"
)

// Outcome is how a run's last turn, or the run, went.
type Outcome string

// The run outcomes.
const (
	OutcomeSuccess        Outcome = "success"
	OutcomeFailure        Outcome = "failure"
	OutcomeActionRequired Outcome = "action_required"
	OutcomeCancelled      Outcome = "cancelled"
)

// RunView is one run of an origin, oldest first.
type RunView struct {
	RunID   string
	Agent   string
	URL     string
	Phase   Phase
	Outcome Outcome
	// Started is set for a run the origin's delivery started, and unset for
	// one it joined.
	Started bool
}

// Writer is how Render reaches the provider.
type Writer struct {
	Token  string
	APIURL string
	// Client is address-checked for the integration's namespace and pins.
	Client *http.Client
	// Product is the product name text on the item starts with.
	Product string
	// Author is the id Feedback.Author returned for the integration.
	Author string
	Logger logging.Logger
}

// ReactionState is the one state a reaction shows for all the runs of an origin.
type ReactionState string

// The reaction states, in the order their rules apply.
const (
	ReactionWorking   ReactionState = "working"
	ReactionFailed    ReactionState = "failed"
	ReactionWaiting   ReactionState = "waiting"
	ReactionSucceeded ReactionState = "succeeded"
)

// Reaction returns the first rule that matches of working, failed, waiting
// and succeeded. A waiting run whose turn failed counts as failed.
func Reaction(runs []RunView) ReactionState {
	has := func(match func(RunView) bool) bool { return slices.ContainsFunc(runs, match) }
	switch {
	case has(func(r RunView) bool { return r.Phase == PhaseQueued || r.Phase == PhaseWorking }):
		return ReactionWorking
	case has(func(r RunView) bool { return r.Outcome == OutcomeFailure || r.Outcome == OutcomeActionRequired }):
		return ReactionFailed
	case has(func(r RunView) bool { return r.Phase == PhaseWaiting }):
		return ReactionWaiting
	default:
		return ReactionSucceeded
	}
}

// The classes of a failed Render. The host tries ErrFeedbackUnavailable again
// and stops at ErrFeedbackRefused until a run changes.
var (
	ErrFeedbackUnavailable = errors.New("the provider failed or rate-limited the feedback write")
	ErrFeedbackRefused     = errors.New("the provider refused the feedback write")
)
