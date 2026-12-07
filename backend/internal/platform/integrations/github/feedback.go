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
	stateCheck           = "check/"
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

// stopAction is a working check run's button. GitHub caps the label at 20 characters.
var stopAction = ghclient.CheckRunAction{Label: "Stop run", Description: "Terminate the run", Identifier: "stop"}

// Origin reads a check origin from a pull request event and a reaction origin
// from an issue or a comment. A push to a pull request supersedes its older check origins.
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

// Author is the GitHub App id: kora's check runs carry it as app.id.
func (definition) Author(spec integrations.Spec) string {
	if spec.GitHub == nil {
		return ""
	}
	return spec.GitHub.AppID
}

// Authored reports whether a check_run or check_suite event is about a check
// run or suite of the App author.
func (definition) Authored(eventType string, doc any, author string) bool {
	return (eventType == "check_run" || eventType == "check_suite") && author != "" &&
		integrations.ResolvePath(doc, eventType+".app.id") == author
}

// Interaction reads Stop (requested_action stop) or Re-run (rerequested) on a
// check run whose external id is "<delivery id>/<run id>".
func (definition) Interaction(eventType string, doc any) (integrations.Interaction, bool) {
	if eventType != "check_run" {
		return integrations.Interaction{}, false
	}
	var kind integrations.InteractionKind
	switch integrations.ResolvePath(doc, "action") {
	case "requested_action":
		if integrations.ResolvePath(doc, "requested_action.identifier") == stopAction.Identifier {
			kind = integrations.InteractionStop
		}
	case "rerequested":
		kind = integrations.InteractionRerun
	}
	delivery, run, ok := strings.Cut(integrations.ResolvePath(doc, "check_run.external_id"), "/")
	if kind == "" || !ok || delivery == "" || run == "" {
		return integrations.Interaction{}, false
	}
	return integrations.Interaction{DeliveryID: delivery, RunID: run, Kind: kind}, true
}

// Permissions ask only for what the origin's writes need: an App without
// checks: write still writes reactions.
func (definition) Permissions(origin integrations.Origin) map[string]string {
	switch {
	case origin.Fields[fieldHeadSHA] != "":
		return map[string]string{"checks": "write"}
	case origin.Fields[fieldOn] == ghclient.ReactionOnReviewComment:
		return map[string]string{"pull_requests": "write"}
	default:
		return map[string]string{"issues": "write"}
	}
}

// Render writes one check run per agent to a pull request's head commit, and
// one reaction for all runs to an issue or a comment.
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
		err = r.checks(ctx, w, origin, runs)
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

// checks writes each agent's check run that changed since it was last sent, found
// by kept id or else looked up to avoid a second create. A superseded origin skips its open ones once.
// Only the runs the origin's delivery started get a check run: a joined run has one from its own delivery.
func (r renderer) checks(ctx context.Context, w integrations.Writer, origin integrations.Origin, runs []integrations.RunView) error {
	if r.state[stateSuperseded] != "" {
		return nil
	}
	sha := origin.Fields[fieldHeadSHA]
	agents, byAgent := groupByAgent(slices.DeleteFunc(slices.Clone(runs), func(r integrations.RunView) bool { return !r.Started }))
	for _, agent := range agents {
		name := w.Product + " / " + agent
		id, err := r.checkID(ctx, sha, name, w.Author, origin.ID, agent)
		if err != nil {
			return err
		}
		run := checkRun(origin.ID, w.Product, byAgent[agent])
		sent := run.Status + "|" + run.Conclusion + "|" + run.ExternalID + "|" + run.Output.Title
		switch {
		case origin.Superseded && (id == 0 || strings.HasPrefix(r.state[stateSent+agent], "completed|")):
			continue
		case origin.Superseded:
			err = r.client.UpdateCheckRun(ctx, r.token, r.owner, r.repo, id, supersededCheck)
		case id != 0 && r.state[stateSent+agent] == sent:
			continue
		case id != 0:
			err = r.client.UpdateCheckRun(ctx, r.token, r.owner, r.repo, id, run)
		default:
			run.Name, run.HeadSHA = name, sha
			var ref ghclient.CheckRunRef
			ref, err = r.client.CreateCheckRun(ctx, r.token, r.owner, r.repo, run)
			id = ref.ID
		}
		if err != nil {
			return err
		}
		r.state[stateCheck+agent], r.state[stateSent+agent] = strconv.FormatInt(id, 10), sent
	}
	if origin.Superseded {
		r.state[stateSuperseded] = "true"
	}
	return nil
}

// checkID returns the agent's check run id from State, or the id of the
// App's check run named name on sha with the origin's external id prefix, or 0.
func (r renderer) checkID(ctx context.Context, sha, name, appID, originID, agent string) (int64, error) {
	if id, err := strconv.ParseInt(r.state[stateCheck+agent], 10, 64); err == nil {
		return id, nil
	}
	refs, err := r.client.ListCheckRuns(ctx, r.token, r.owner, r.repo, sha, name, appID)
	if err != nil {
		return 0, err
	}
	for _, ref := range refs {
		if strings.HasPrefix(ref.ExternalID, originID+"/") {
			return ref.ID, nil
		}
	}
	return 0, nil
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

// checkRun is the check run of one agent's runs. Its external id names the
// working run for Stop, or else the waiting run, or else the latest run. A
// waiting run keeps the check in progress: GitHub never reopens a completed check run.
func checkRun(originID, product string, runs []integrations.RunView) ghclient.CheckRun {
	target := runs[len(runs)-1]
	working := slices.IndexFunc(runs, phaseIs(integrations.PhaseWorking))
	waiting := slices.IndexFunc(runs, phaseIs(integrations.PhaseWaiting))
	if working >= 0 {
		target = runs[working]
	} else if waiting >= 0 {
		target = runs[waiting]
	}
	run := ghclient.CheckRun{
		DetailsURL: target.URL,
		ExternalID: originID + "/" + target.RunID,
		Actions:    []ghclient.CheckRunAction{},
		Output:     &ghclient.CheckRunOutput{Summary: "[View the run](" + target.URL + ")"},
	}
	switch {
	case working >= 0:
		run.Status, run.Output.Title = "in_progress", "Working"
		run.Actions = []ghclient.CheckRunAction{stopAction}
	case waiting >= 0:
		run.Status, run.Output.Title = "in_progress", "Waiting in "+product
	case slices.ContainsFunc(runs, phaseIs(integrations.PhaseQueued)):
		run.Status, run.Output.Title = "queued", "Queued"
	default:
		run.Status, run.Conclusion = "completed", string(conclusion(runs))
		run.Output.Title = conclusionTitles[integrations.Outcome(run.Conclusion)]
	}
	return run
}

var conclusionTitles = map[integrations.Outcome]string{
	integrations.OutcomeSuccess:        "Succeeded",
	integrations.OutcomeFailure:        "Failed",
	integrations.OutcomeActionRequired: "Needs attention",
	integrations.OutcomeCancelled:      "Cancelled",
}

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

var supersededCheck = ghclient.CheckRun{
	Status: "completed", Conclusion: "skipped", Actions: []ghclient.CheckRunAction{},
	Output: &ghclient.CheckRunOutput{Title: "Superseded", Summary: "Superseded by a newer commit."},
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
