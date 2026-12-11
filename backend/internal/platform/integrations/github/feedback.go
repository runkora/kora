package github

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Origin fields and the State keys Render keeps.
const (
	fieldRepository = "repository"
	fieldHeadSHA    = "head_sha"
	fieldOn         = "on"
	fieldID         = "id"

	stateReaction        = "reaction"
	stateReactionContent = "reaction_content"
	stateReactionPending = "reaction_pending"
	stateSuperseded      = "superseded"
	stateSent            = "sent/"
)

// reactionTargets maps an event to the item a reaction is on and the path of its id.
var reactionTargets = map[string]struct{ on, idPath string }{
	"issues":                      {ghclient.ReactionOnIssue, "issue.number"},
	"issue_comment":               {ghclient.ReactionOnIssueComment, "comment.id"},
	"pull_request_review_comment": {ghclient.ReactionOnReviewComment, "comment.id"},
}

// reactions is the reaction that shows each state. GitHub has no check or cross
// mark, and no hourglass, so a waiting run keeps eyes.
var reactions = map[integrations.ReactionState]string{
	integrations.ReactionWorking:   "eyes",
	integrations.ReactionWaiting:   "eyes",
	integrations.ReactionSucceeded: "rocket",
	integrations.ReactionFailed:    "confused",
}

// Origin reads a status origin from a pull request event and a reaction origin
// from an issue or a comment. A push to a pull request supersedes its older status origins.
func (definition) Origin(eventType string, doc any) (integrations.Origin, bool) {
	repo := integrations.ResolvePath(doc, "repository.full_name")
	repoID := integrations.ResolvePath(doc, "repository.id")
	if repo == "" || repoID == "" {
		return integrations.Origin{}, false
	}
	fields := map[string]string{fieldRepository: repo}
	if eventType == "pull_request" || eventType == "pull_request_review" {
		sha, number := integrations.ResolvePath(doc, "pull_request.head.sha"), integrations.ResolvePath(doc, "pull_request.number")
		if sha == "" || number == "" {
			return integrations.Origin{}, false
		}
		fields[fieldHeadSHA], fields[fieldID] = sha, number
		return integrations.Origin{
			Fields: fields, Supersede: repoID + "#" + number, Order: integrations.ResolvePath(doc, "pull_request.updated_at"),
			Replaces: eventType == "pull_request" && integrations.ResolvePath(doc, "action") == "synchronize",
		}, true
	}
	target, ok := reactionTargets[eventType]
	if !ok {
		return integrations.Origin{}, false
	}
	id := integrations.ResolvePath(doc, target.idPath)
	if id == "" {
		return integrations.Origin{}, false
	}
	fields[fieldOn], fields[fieldID] = target.on, id
	return integrations.Origin{Fields: fields}, true
}

// Permissions ask only for what the origin's writes need: an App without
// statuses: write still writes reactions. An issue comment may be on a pull
// request, so its reaction asks for pull_requests: write as well as issues: write.
func (definition) Permissions(origin integrations.Origin) map[string]string {
	switch {
	case origin.Fields[fieldHeadSHA] != "":
		return map[string]string{"statuses": "write"}
	case origin.Fields[fieldOn] == ghclient.ReactionOnReviewComment:
		return map[string]string{"pull_requests": "write"}
	case origin.Fields[fieldOn] == ghclient.ReactionOnIssueComment:
		return map[string]string{"issues": "write", "pull_requests": "write"}
	default:
		return map[string]string{"issues": "write"}
	}
}

// Render writes one commit status per agent to a pull request's head commit,
// and one reaction for all runs to an issue or a comment.
func (definition) Render(ctx context.Context, w integrations.Writer, origin integrations.Origin, runs []integrations.RunView) (integrations.State, error) {
	state := maps.Clone(origin.State)
	if state == nil {
		state = integrations.State{}
	}
	owner, repo, ok := strings.Cut(origin.Fields[fieldRepository], "/")
	if !ok {
		return state, fmt.Errorf("%w: origin has no repository", integrations.ErrFeedbackRefused)
	}
	r := renderer{client: newClient(w.APIURL, w.Namespace, w.Pins, w.Logger), token: w.Token, owner: owner, repo: repo, state: state}
	var err error
	if origin.Fields[fieldHeadSHA] != "" {
		err = r.statuses(ctx, w.Product, origin, runs)
	} else {
		err = r.reaction(ctx, origin, runs)
	}
	return state, feedbackError(err)
}

// newClient is the address-checked GitHub client. Tests replace it to reach a local server.
var newClient = ghclient.NewEndpointClient

type renderer struct {
	client      *ghclient.Client
	token       string
	owner, repo string
	state       integrations.State
}

// statuses sets each agent's commit status that changed since it was last sent.
// GitHub keeps one status per context, so a repeated write replaces itself.
// A run the origin's delivery joined has a status from the delivery that started it,
// so it gets none here, unless the origin is a push: its new commit has no status yet.
// A superseded origin marks its pending statuses once.
func (r renderer) statuses(ctx context.Context, product string, origin integrations.Origin, runs []integrations.RunView) error {
	if r.state[stateSuperseded] != "" {
		return nil
	}
	agents, byAgent := groupByAgent(slices.DeleteFunc(slices.Clone(runs), func(r integrations.RunView) bool { return !r.Started && !origin.Replaces }))
	for _, agent := range agents {
		status := commitStatus(product, byAgent[agent])
		sent := r.state[stateSent+agent]
		switch {
		case origin.Superseded && !strings.HasPrefix(sent, "pending|"):
			continue
		case origin.Superseded:
			status.State, status.Description = "success", "Superseded by a newer commit."
		case sent == status.State+"|"+status.Description+"|"+status.TargetURL:
			continue
		}
		status.Context = product + " / " + agent
		if err := r.client.CreateCommitStatus(ctx, r.token, r.owner, r.repo, origin.Fields[fieldHeadSHA], status); err != nil {
			return err
		}
		r.state[stateSent+agent] = status.State + "|" + status.Description + "|" + status.TargetURL
	}
	if origin.Superseded {
		r.state[stateSuperseded] = "true"
	}
	return nil
}

// reaction replaces the reaction it added when the state it shows changes. After a
// create whose answer was lost, it also removes the App's other reactions on the item.
func (r renderer) reaction(ctx context.Context, origin integrations.Origin, runs []integrations.RunView) error {
	content := reactions[integrations.Reaction(runs)]
	recovering := r.state[stateReactionPending] != ""
	if r.state[stateReactionContent] == content && !recovering {
		return nil
	}
	on, id := origin.Fields[fieldOn], origin.Fields[fieldID]
	if old := r.state[stateReaction]; old != "" {
		err := r.client.DeleteReaction(ctx, r.token, r.owner, r.repo, on, id, old)
		if err != nil && !errors.Is(err, ghclient.ErrNotFound) {
			return err
		}
		delete(r.state, stateReaction)
		delete(r.state, stateReactionContent)
	}
	r.state[stateReactionPending] = "true"
	created, err := r.client.CreateReaction(ctx, r.token, r.owner, r.repo, on, id, content)
	if err == nil && recovering {
		err = r.removeStrays(ctx, on, id, created)
	}
	if err != nil {
		return err
	}
	delete(r.state, stateReactionPending)
	r.state[stateReaction] = strconv.FormatInt(created.ID, 10)
	r.state[stateReactionContent] = content
	return nil
}

// removeStrays removes the reactions the App added to the item other than kept.
func (r renderer) removeStrays(ctx context.Context, on, id string, kept ghclient.Reaction) error {
	all, err := r.client.ListReactions(ctx, r.token, r.owner, r.repo, on, id)
	for _, reaction := range all {
		if err == nil && reaction.User.ID == kept.User.ID && reaction.ID != kept.ID {
			err = r.client.DeleteReaction(ctx, r.token, r.owner, r.repo, on, id, strconv.FormatInt(reaction.ID, 10))
			if errors.Is(err, ghclient.ErrNotFound) {
				err = nil
			}
		}
	}
	return err
}

// commitStatus is the status of one agent's runs, linked to the working run, or
// else the waiting run, or else the latest run. It stays pending until every
// run ended, since a run that waits can resume.
func commitStatus(product string, runs []integrations.RunView) ghclient.CommitStatus {
	target := runs[len(runs)-1]
	working := slices.IndexFunc(runs, phaseIs(integrations.PhaseWorking))
	waiting := slices.IndexFunc(runs, phaseIs(integrations.PhaseWaiting))
	if working >= 0 {
		target = runs[working]
	} else if waiting >= 0 {
		target = runs[waiting]
	}
	status := ghclient.CommitStatus{State: "pending", TargetURL: target.URL}
	switch {
	case working >= 0:
		status.Description = "Working"
	case waiting >= 0:
		status.Description = "Waiting in " + product
	case slices.ContainsFunc(runs, phaseIs(integrations.PhaseQueued)):
		status.Description = "Queued"
	default:
		outcome := conclusion(runs)
		status.State, status.Description = endStates[outcome], endDescriptions[outcome]
	}
	return status
}

// endStates and endDescriptions are the status of the runs' worst outcome.
var (
	endStates = map[integrations.Outcome]string{
		integrations.OutcomeSuccess:        "success",
		integrations.OutcomeFailure:        "failure",
		integrations.OutcomeActionRequired: "error",
		integrations.OutcomeCancelled:      "error",
	}
	endDescriptions = map[integrations.Outcome]string{
		integrations.OutcomeSuccess:        "Succeeded",
		integrations.OutcomeFailure:        "Failed",
		integrations.OutcomeActionRequired: "Needs attention",
		integrations.OutcomeCancelled:      "Stopped",
	}
)

// conclusion is the worst outcome of the runs, where cancelled counts only
// when every run was cancelled.
func conclusion(runs []integrations.RunView) integrations.Outcome {
	for _, o := range []integrations.Outcome{integrations.OutcomeFailure, integrations.OutcomeActionRequired, integrations.OutcomeSuccess} {
		if slices.ContainsFunc(runs, func(r integrations.RunView) bool { return r.Outcome == o }) {
			return o
		}
	}
	return integrations.OutcomeCancelled
}

func phaseIs(p integrations.Phase) func(integrations.RunView) bool {
	return func(r integrations.RunView) bool { return r.Phase == p }
}

// groupByAgent returns the agents in the order they first appear, and each agent's runs.
func groupByAgent(runs []integrations.RunView) ([]string, map[string][]integrations.RunView) {
	var agents []string
	byAgent := map[string][]integrations.RunView{}
	for _, r := range runs {
		if byAgent[r.Agent] == nil {
			agents = append(agents, r.Agent)
		}
		byAgent[r.Agent] = append(byAgent[r.Agent], r)
	}
	return agents, byAgent
}

// feedbackError classes an outage, a rate limit or a timeout as retryable and
// any other failure as a refusal.
func feedbackError(err error) error {
	switch {
	case err == nil, errors.Is(err, integrations.ErrFeedbackRefused):
		return err
	case errors.Is(err, ghclient.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackUnavailable, err)
	default:
		return fmt.Errorf("%w: %w", integrations.ErrFeedbackRefused, err)
	}
}
