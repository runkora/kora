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

// Origin fields: the repository's full name, the reaction target and the item's id.
const (
	fieldRepository = "repository"
	fieldOn         = "on"
	fieldID         = "id"
)

// Created keys beside integrations.CreatedCheckRun: the sha that superseded an
// agent's check run, and the reaction with its content.
const (
	createdSupersededPrefix = "superseded/"
	createdReaction         = "reaction"
	createdReactionContent  = "reaction_content"
)

// reactionTargets maps a reaction origin's event to the item the reaction is
// on and the path of that item's id.
var reactionTargets = map[string]struct{ on, idPath string }{
	"issues":                      {ghclient.ReactionOnIssue, "issue.number"},
	"issue_comment":               {ghclient.ReactionOnIssueComment, "comment.id"},
	"pull_request_review_comment": {ghclient.ReactionOnReviewComment, "comment.id"},
}

// reactions is the reaction that shows each state. GitHub has no check or cross mark.
var reactions = map[integrations.ReactionState]string{
	integrations.ReactionWorking:   "eyes",
	integrations.ReactionWaiting:   "rocket",
	integrations.ReactionSucceeded: "rocket",
	integrations.ReactionFailed:    "confused",
}

// stopAction is the button a working run's check run carries. GitHub caps
// the label and identifier at 20 characters and the description at 40.
var stopAction = ghclient.CheckRunAction{Label: "Stop run", Description: "Terminate the run", Identifier: "stop"}

// Origin reads a check origin from a pull request event and a reaction origin
// from an issue, an issue comment or a review comment.
func (definition) Origin(eventType string, doc any) (integrations.Origin, bool) {
	repo := integrations.ResolvePath(doc, "repository.full_name")
	repoID := integrations.ResolvePath(doc, "repository.id")
	if repo == "" || repoID == "" {
		return integrations.Origin{}, false
	}
	fields := map[string]string{fieldRepository: repo, "sender": integrations.ResolvePath(doc, "sender.login")}
	if eventType == "pull_request" || eventType == "pull_request_review" {
		sha, number := integrations.ResolvePath(doc, "pull_request.head.sha"), integrations.ResolvePath(doc, "pull_request.number")
		if sha == "" || number == "" {
			return integrations.Origin{}, false
		}
		fields[integrations.FieldHeadSHA], fields[fieldID] = sha, number
		return integrations.Origin{Kind: integrations.OriginCheck, Subject: repoID + "#" + number, Fields: fields}, true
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
	return integrations.Origin{Kind: integrations.OriginReaction, Subject: repoID + "/" + eventType + "/" + id, Fields: fields}, true
}

// Action reads a press of the Stop button (requested_action with the stop
// identifier) or of Re-run (rerequested) on a check run.
func (definition) Action(eventType string, doc any) (integrations.Action, bool) {
	if eventType != "check_run" {
		return integrations.Action{}, false
	}
	switch integrations.ResolvePath(doc, "action") {
	case "requested_action":
		if integrations.ResolvePath(doc, "requested_action.identifier") == stopAction.Identifier {
			return integrations.Action{Kind: integrations.ActionStop}, true
		}
	case "rerequested":
		return integrations.Action{Kind: integrations.ActionRerun}, true
	}
	return integrations.Action{}, false
}

// Check reads a check run's id and external id, or a check suite's id. A
// check run with no external id is not one kora created.
func (definition) Check(eventType string, doc any) (integrations.CheckRef, bool) {
	switch eventType {
	case "check_run":
		ref := integrations.CheckRef{
			ID: integrations.ResolvePath(doc, "check_run.id"), ExternalID: integrations.ResolvePath(doc, "check_run.external_id"),
		}
		return ref, ref.ID != "" && ref.ExternalID != ""
	case "check_suite":
		ref := integrations.CheckRef{Suite: integrations.ResolvePath(doc, "check_suite.id")}
		return ref, ref.Suite != ""
	}
	return integrations.CheckRef{}, false
}

// Permissions are FeedbackPermissions, the ones the egress gateway lets
// kora-triggers mint.
func (definition) Permissions() map[string]string {
	return FeedbackPermissions
}

// Report writes one check run per agent to a check origin, and one reaction
// for all runs to a reaction origin.
func (definition) Report(ctx context.Context, w integrations.Writer, origin integrations.Origin, state integrations.OriginState) (integrations.Origin, error) {
	owner, repo, ok := strings.Cut(origin.Fields[fieldRepository], "/")
	if !ok {
		return origin, fmt.Errorf("%w: origin has no repository", integrations.ErrFeedbackNotFound)
	}
	origin.Created = cloneCreated(origin.Created)
	r := reporter{client: ghclient.NewDeclaredClient(w.APIURL, w.Client, w.Logger), token: w.Token, owner: owner, repo: repo}
	var err error
	if origin.Kind == integrations.OriginCheck {
		err = r.checks(ctx, w.Product, origin, state)
	} else {
		err = r.reaction(ctx, origin, state)
	}
	return origin, feedbackError(err)
}

type reporter struct {
	client      *ghclient.Client
	token       string
	owner, repo string
}

// checks creates or updates each agent's check run. A superseded agent's
// check run that is not completed is completed as skipped once, and then
// gets no more writes.
func (r reporter) checks(ctx context.Context, product string, origin integrations.Origin, state integrations.OriginState) error {
	for _, agent := range agentsOf(state.Runs) {
		runs := runsOf(state.Runs, agent)
		key := integrations.CreatedCheckRun(agent)
		id := origin.Created[key]
		if origin.Created[createdSupersededPrefix+agent] != "" {
			continue
		}
		if slices.Contains(state.SupersededAgents, agent) {
			if id != "" && !checkCompleted(runs) {
				if err := r.updateCheck(ctx, id, supersededCheck(state.SupersededBy)); err != nil {
					return err
				}
			}
			origin.Created[createdSupersededPrefix+agent] = state.SupersededBy
			continue
		}
		run := checkRun(origin.ID, runs)
		if id != "" {
			if err := r.updateCheck(ctx, id, run); err != nil {
				return err
			}
			continue
		}
		run.Name, run.HeadSHA = product+" / "+agent, origin.Fields[integrations.FieldHeadSHA]
		created, suite, err := r.client.CreateCheckRun(ctx, r.token, r.owner, r.repo, run)
		if err != nil {
			return err
		}
		origin.Created[key] = strconv.FormatInt(created, 10)
		if suite != 0 {
			origin.Created[integrations.CreatedCheckSuite] = strconv.FormatInt(suite, 10)
		}
	}
	return nil
}

func (r reporter) updateCheck(ctx context.Context, id string, run ghclient.CheckRun) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: check run id %q", integrations.ErrFeedbackNotFound, id)
	}
	return r.client.UpdateCheckRun(ctx, r.token, r.owner, r.repo, n, run)
}

// reaction replaces the reaction it created when the origin's state changes.
func (r reporter) reaction(ctx context.Context, origin integrations.Origin, state integrations.OriginState) error {
	content := reactions[integrations.Reaction(state.Runs)]
	if len(state.Runs) == 0 || origin.Created[createdReactionContent] == content {
		return nil
	}
	on, id := origin.Fields[fieldOn], origin.Fields[fieldID]
	if old := origin.Created[createdReaction]; old != "" {
		err := r.client.DeleteReaction(ctx, r.token, r.owner, r.repo, on, id, old)
		if err != nil && !errors.Is(err, ghclient.ErrNotFound) {
			return err
		}
		delete(origin.Created, createdReaction)
		delete(origin.Created, createdReactionContent)
	}
	created, err := r.client.CreateReaction(ctx, r.token, r.owner, r.repo, on, id, content)
	if err != nil {
		return err
	}
	origin.Created[createdReaction] = strconv.FormatInt(created, 10)
	origin.Created[createdReactionContent] = content
	return nil
}

// checkRun is the check run of one agent's runs. A run that waits completes
// the check with its turn's outcome. The external id names the working run
// while one works, so Stop stops it, and the latest run otherwise.
func checkRun(originID string, runs []integrations.RunState) ghclient.CheckRun {
	target := runs[len(runs)-1]
	working := slices.IndexFunc(runs, phaseIs(integrations.PhaseWorking))
	if working >= 0 {
		target = runs[working]
	}
	run := ghclient.CheckRun{
		DetailsURL: target.URL,
		ExternalID: originID + "/" + target.RunID,
		Actions:    []ghclient.CheckRunAction{},
		Output:     &ghclient.CheckRunOutput{Summary: checkSummary(runs)},
	}
	switch {
	case working >= 0:
		run.Status, run.Output.Title = "in_progress", "Working"
		run.Actions = []ghclient.CheckRunAction{stopAction}
	case slices.ContainsFunc(runs, phaseIs(integrations.PhaseQueued)):
		run.Status, run.Output.Title = "queued", "Queued"
	default:
		run.Status, run.Conclusion = "completed", string(conclusion(runs))
		run.Output.Title = conclusionTitles[integrations.Outcome(run.Conclusion)]
		if slices.ContainsFunc(runs, phaseIs(integrations.PhaseWaiting)) {
			run.Output.Title = "Waiting for a reply"
		}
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
func conclusion(runs []integrations.RunState) integrations.Outcome {
	for _, o := range []integrations.Outcome{integrations.OutcomeFailure, integrations.OutcomeActionRequired, integrations.OutcomeSuccess} {
		if slices.ContainsFunc(runs, func(r integrations.RunState) bool { return r.Outcome == o }) {
			return o
		}
	}
	return integrations.OutcomeCancelled
}

// checkSummary is each run's summary, cost and link.
func checkSummary(runs []integrations.RunState) string {
	parts := make([]string, 0, len(runs))
	for _, r := range runs {
		var lines []string
		if r.Summary != "" {
			lines = append(lines, r.Summary)
		}
		if r.Cost != "" {
			lines = append(lines, "Cost: "+r.Cost)
		}
		lines = append(lines, "[View the run]("+r.URL+")")
		parts = append(parts, strings.Join(lines, "\n\n"))
	}
	return strings.Join(parts, "\n\n---\n\n")
}

func supersededCheck(sha string) ghclient.CheckRun {
	return ghclient.CheckRun{
		Status: "completed", Conclusion: "skipped", Actions: []ghclient.CheckRunAction{},
		Output: &ghclient.CheckRunOutput{Title: "Superseded", Summary: "Superseded by `" + sha + "`"},
	}
}

// checkCompleted reports whether an agent's check run is completed: no run
// is queued or working.
func checkCompleted(runs []integrations.RunState) bool {
	return !slices.ContainsFunc(runs, func(r integrations.RunState) bool {
		return r.Phase == integrations.PhaseQueued || r.Phase == integrations.PhaseWorking
	})
}

func phaseIs(p integrations.Phase) func(integrations.RunState) bool {
	return func(r integrations.RunState) bool { return r.Phase == p }
}

// agentsOf lists the agents of runs in the order they first appear.
func agentsOf(runs []integrations.RunState) []string {
	var out []string
	for _, r := range runs {
		if !slices.Contains(out, r.Agent) {
			out = append(out, r.Agent)
		}
	}
	return out
}

func runsOf(runs []integrations.RunState, agent string) []integrations.RunState {
	var out []integrations.RunState
	for _, r := range runs {
		if r.Agent == agent {
			out = append(out, r)
		}
	}
	return out
}

func cloneCreated(created map[string]string) map[string]string {
	if created == nil {
		return map[string]string{}
	}
	return maps.Clone(created)
}

// feedbackError puts a client error in the class the writer retries on.
func feedbackError(err error) error {
	var class error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ghclient.ErrRateLimited):
		class = integrations.ErrFeedbackRateLimited
	case errors.Is(err, ghclient.ErrUnavailable):
		class = integrations.ErrFeedbackUnavailable
	case errors.Is(err, ghclient.ErrUnauthorized):
		class = integrations.ErrFeedbackForbidden
	case errors.Is(err, ghclient.ErrNotFound):
		class = integrations.ErrFeedbackNotFound
	default:
		return err
	}
	return fmt.Errorf("%w: %w", class, err)
}
