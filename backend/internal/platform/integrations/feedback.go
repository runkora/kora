package integrations

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Feedback writes the state of a delivery's runs to the item the event came from.
//
// See docs/adr/2026-12-05-integration-feedback.md.
type Feedback interface {
	// Origin reads the item a delivery came from. ok is false for an event
	// that gets no feedback.
	Origin(eventType string, doc any) (origin Origin, ok bool)
	// Report writes state to origin and returns origin with the ids it created.
	// It returns the ids created before a failure with the error.
	Report(ctx context.Context, w Writer, origin Origin, state OriginState) (Origin, error)
	// Permissions are the permissions the minted token asks for, or nil.
	Permissions() map[string]string
}

// OriginKind is how an origin shows the state of its runs.
type OriginKind string

// The origin kinds.
const (
	OriginCheck    OriginKind = "check"
	OriginReaction OriginKind = "reaction"
)

// FieldHeadSHA is the Fields key of the commit a check origin reports on.
const FieldHeadSHA = "head_sha"

// CreatedMessagePrefix starts the Created key of the message Report posted
// about a run, followed by the run id. The writer records a message write for it.
const CreatedMessagePrefix = "message/"

// MessageError is a Report that failed on the message about its runs, so the
// writer records the failure against the message.
type MessageError struct {
	Err error
}

func (e *MessageError) Error() string { return "post the run message: " + e.Err.Error() }

func (e *MessageError) Unwrap() error { return e.Err }

// Origin is the item an event came from.
type Origin struct {
	// Kind is OriginCheck for a pull request and OriginReaction for a message.
	Kind OriginKind `json:"-"`
	// Subject identifies the item across deliveries, such as a pull request.
	Subject string `json:"-"`
	// ID is the stored origin's id.
	ID string `json:"-"`
	// Fields are the provider's ids: repository, head sha, comment id,
	// channel, message ts and sender.
	Fields map[string]string `json:"fields"`
	// Thread identifies the conversation the item is in, or "". The origins
	// of one thread share the message about each run.
	Thread string `json:"thread,omitempty"`
	// Created are the ids Report created on the item, keyed by the
	// integration: a check run id per agent, a reaction id.
	Created map[string]string `json:"created,omitempty"`
}

// OriginState is what Report writes.
type OriginState struct {
	Runs []RunState `json:"runs"`
	// SupersededBy is the head sha of a newer push, or "".
	SupersededBy string `json:"superseded_by,omitempty"`
	// SupersededAgents are the agents whose check runs the newer push
	// replaced. Report writes nothing more to their check runs.
	SupersededAgents []string `json:"superseded_agents,omitempty"`
}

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

// RunState is one run of the origin.
type RunState struct {
	RunID   string  `json:"run_id"`
	Agent   string  `json:"agent"`
	URL     string  `json:"url"`
	Phase   Phase   `json:"phase"`
	Outcome Outcome `json:"outcome,omitempty"`
	Summary string  `json:"summary,omitempty"`
	Cost    string  `json:"cost,omitempty"`
}

// Writer is how Report reaches the provider.
type Writer struct {
	Token  string
	APIURL string
	// Client is address-checked for the integration's namespace and pins.
	Client *http.Client
	// Product is the product name text on the item starts with.
	Product string
	Logger  logging.Logger
}

// ReactionState is the one state a reaction origin shows for all its runs.
type ReactionState string

// The reaction states, in the order their rules apply.
const (
	ReactionWorking   ReactionState = "working"
	ReactionFailed    ReactionState = "failed"
	ReactionWaiting   ReactionState = "waiting"
	ReactionSucceeded ReactionState = "succeeded"
)

// Reaction returns the state a reaction origin shows: the first rule that
// matches of working, failed, waiting and succeeded. A waiting run whose turn
// failed counts as failed.
func Reaction(runs []RunState) ReactionState {
	has := func(match func(RunState) bool) bool {
		return slices.ContainsFunc(runs, match)
	}
	switch {
	case has(func(r RunState) bool { return r.Phase == PhaseQueued || r.Phase == PhaseWorking }):
		return ReactionWorking
	case has(func(r RunState) bool { return r.Outcome == OutcomeFailure || r.Outcome == OutcomeActionRequired }):
		return ReactionFailed
	case has(func(r RunState) bool { return r.Phase == PhaseWaiting }):
		return ReactionWaiting
	default:
		return ReactionSucceeded
	}
}

// The classes of a failed Report. The writer retries ErrFeedbackRateLimited
// and ErrFeedbackUnavailable, and no other.
var (
	ErrFeedbackForbidden   = errors.New("the provider refused the feedback write")
	ErrFeedbackNotFound    = errors.New("the feedback target was not found")
	ErrFeedbackRateLimited = errors.New("the provider rate-limited the feedback write")
	ErrFeedbackUnavailable = errors.New("the provider failed the feedback write")
)

// RetryAfterError carries the wait a provider asked for with a rate limit.
type RetryAfterError struct {
	After time.Duration
	Err   error
}

func (e *RetryAfterError) Error() string { return e.Err.Error() }

func (e *RetryAfterError) Unwrap() error { return e.Err }

// FeedbackActions is implemented by a Feedback whose origin carries buttons.
type FeedbackActions interface {
	// Action reads a button press. ok is false for every other event.
	Action(eventType string, doc any) (action Action, ok bool)
	// Check reads the check run or check suite an event is about. ok is false
	// for every other event.
	Check(eventType string, doc any) (ref CheckRef, ok bool)
}

// ActionKind is the button a person pressed.
type ActionKind string

// The buttons.
const (
	ActionStop  ActionKind = "stop"
	ActionRerun ActionKind = "rerun"
)

// Action is a press of Stop or Re-run. The check run it is on is the event's CheckRef.
type Action struct {
	Kind ActionKind
}

// CheckRef is the check run or check suite an event is about: a check run's
// id and the external id kora set on it, or a check suite's id.
type CheckRef struct {
	ID         string
	ExternalID string
	Suite      string
}

// CreatedCheckSuite is the Created key of the check suite an origin's check runs are in.
const CreatedCheckSuite = "check_suite"

// CreatedCheckRun is the Created key of an agent's check run.
func CreatedCheckRun(agent string) string { return "check/" + agent }
