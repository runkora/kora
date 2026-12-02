package github

import (
	"strconv"
	"strings"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Actor kinds and status tones, as kora-agents stores them.
const (
	actorPerson = "person"
	actorBot    = "bot"
	toneOK      = "ok"
	toneBad     = "bad"
	// toneNone marks a state that is neither good nor bad news, such as closed or draft.
	toneNone = ""
	// jsonTrue is how ResolvePath renders a JSON true.
	jsonTrue = "true"
)

// words turns an identifier such as review_requested into "review requested".
func words(s string) string { return strings.ReplaceAll(s, "_", " ") }

// capitalized is s with its first letter upper-cased.
func capitalized(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// intPtr parses a payload number, nil when the payload has none.
func intPtr(s string) *int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &n
}

// githubSummarizers build a summary per GitHub event type from the payload and its action.
var githubSummarizers = map[string]func(doc any, action string) *agentsclient.RunEventSummary{
	"pull_request":                githubPullRequest,
	"issues":                      githubIssues,
	"issue_comment":               githubIssueComment,
	"pull_request_review":         githubReview,
	"pull_request_review_comment": githubReviewComment,
	"workflow_run":                githubWorkflowRun,
}

// EventSummary describes pull request, issue, comment, review and workflow run deliveries.
func (a *githubAdapter) EventSummary(eventType string, doc any) *agentsclient.RunEventSummary {
	summarize, ok := githubSummarizers[eventType]
	if !ok {
		return nil
	}
	return summarize(doc, integrations.ResolvePath(doc, "action"))
}

func githubPullRequest(doc any, action string) *agentsclient.RunEventSummary {
	verb := map[string]string{
		"review_requested": "requested a review on",
		"ready_for_review": "marked ready for review",
		"synchronize":      "pushed to",
	}[action]
	switch {
	case action == "closed" && integrations.ResolvePath(doc, "pull_request.merged") == jsonTrue:
		verb = "merged"
	case verb == "":
		verb = actionVerb(action)
	}
	return githubSummary(doc, verb, githubPR(doc, "pull_request.html_url"), "", githubPRPreview(doc))
}

func githubIssues(doc any, action string) *agentsclient.RunEventSummary {
	quote := ""
	if action == "opened" {
		quote = integrations.ResolvePath(doc, "issue.body")
	}
	return githubSummary(doc, actionVerb(action), githubIssue(doc, "issue.html_url"), quote, githubIssuePreview(doc))
}

func githubIssueComment(doc any, action string) *agentsclient.RunEventSummary {
	if action != "created" {
		return nil
	}
	object := githubIssue(doc, "comment.html_url")
	if integrations.ResolvePath(doc, "issue.pull_request.url") != "" {
		object.Label = "PR #" + integrations.ResolvePath(doc, "issue.number")
	}
	// A comment on a pull request carries no branch or diff. Its preview is the issue view.
	return githubSummary(doc, "commented on", object, integrations.ResolvePath(doc, "comment.body"), githubIssuePreview(doc))
}

func githubReview(doc any, action string) *agentsclient.RunEventSummary {
	if action != "submitted" {
		return nil
	}
	preview := githubPRPreview(doc)
	verb := "reviewed"
	switch integrations.ResolvePath(doc, "review.state") {
	case "approved":
		verb, preview.Status = "approved", &agentsclient.RunEventStatus{Label: "Approved", Tone: toneNone}
	case "changes_requested":
		verb, preview.Status = "requested changes on", &agentsclient.RunEventStatus{Label: "Changes requested", Tone: toneBad}
	}
	return githubSummary(doc, verb, githubPR(doc, "review.html_url"), integrations.ResolvePath(doc, "review.body"), preview)
}

func githubReviewComment(doc any, action string) *agentsclient.RunEventSummary {
	if action != "created" {
		return nil
	}
	verb := "commented on"
	if path := integrations.ResolvePath(doc, "comment.path"); path != "" {
		if line := integrations.ResolvePath(doc, "comment.line"); line != "" {
			path += ":" + line
		}
		verb += " " + path + " in"
	}
	return githubSummary(doc, verb, githubPR(doc, "comment.html_url"), integrations.ResolvePath(doc, "comment.body"), githubPRPreview(doc))
}

// actionVerb is a webhook action in words, or "updated" when the payload names none.
func actionVerb(action string) string {
	if action == "" {
		return "updated"
	}
	return words(action)
}

func githubSummary(doc any, verb string, object agentsclient.RunEventObject, quote string, preview *agentsclient.RunEventPreview) *agentsclient.RunEventSummary {
	login := integrations.ResolvePath(doc, "sender.login")
	if login == "" {
		return nil
	}
	kind := actorPerson
	if integrations.ResolvePath(doc, "sender.type") == "Bot" {
		kind = actorBot
	}
	return &agentsclient.RunEventSummary{
		Actor:   agentsclient.RunEventActor{Name: login, Kind: kind, URL: integrations.ResolvePath(doc, "sender.html_url"), ExternalID: integrations.ResolvePath(doc, "sender.id")},
		Verb:    verb,
		Object:  object,
		Quote:   quote,
		Preview: preview,
	}
}

// githubPR is the pull request as the object, linked at urlPath.
func githubPR(doc any, urlPath string) agentsclient.RunEventObject {
	return agentsclient.RunEventObject{Label: "PR #" + integrations.ResolvePath(doc, "pull_request.number"), URL: integrations.ResolvePath(doc, urlPath)}
}

// githubIssue is the issue as the object, linked at urlPath.
func githubIssue(doc any, urlPath string) agentsclient.RunEventObject {
	return agentsclient.RunEventObject{Label: "issue #" + integrations.ResolvePath(doc, "issue.number"), URL: integrations.ResolvePath(doc, urlPath)}
}

// githubPRPreview is the pull request's title, repository, branches, diff and state.
// Review payloads carry no diff. Added and removed stay nil there.
func githubPRPreview(doc any) *agentsclient.RunEventPreview {
	p := &agentsclient.RunEventPreview{
		Title:   integrations.ResolvePath(doc, "pull_request.title"),
		Facts:   []string{integrations.ResolvePath(doc, "repository.full_name") + " #" + integrations.ResolvePath(doc, "pull_request.number")},
		Added:   intPtr(integrations.ResolvePath(doc, "pull_request.additions")),
		Removed: intPtr(integrations.ResolvePath(doc, "pull_request.deletions")),
	}
	if head, base := integrations.ResolvePath(doc, "pull_request.head.ref"), integrations.ResolvePath(doc, "pull_request.base.ref"); head != "" && base != "" {
		p.Facts = append(p.Facts, head+" → "+base)
	}
	switch {
	case integrations.ResolvePath(doc, "pull_request.merged") == jsonTrue:
		p.Status = &agentsclient.RunEventStatus{Label: "Merged", Tone: toneOK}
	case integrations.ResolvePath(doc, "pull_request.state") == "closed":
		p.Status = &agentsclient.RunEventStatus{Label: "Closed", Tone: toneNone}
	case integrations.ResolvePath(doc, "pull_request.draft") == jsonTrue:
		p.Status = &agentsclient.RunEventStatus{Label: "Draft", Tone: toneNone}
	case integrations.ResolvePath(doc, "pull_request.state") == "open":
		p.Status = &agentsclient.RunEventStatus{Label: "Open", Tone: toneOK}
	}
	return p
}

// githubIssuePreview is the issue's title, repository, labels and state.
func githubIssuePreview(doc any) *agentsclient.RunEventPreview {
	p := &agentsclient.RunEventPreview{
		Title: integrations.ResolvePath(doc, "issue.title"),
		Facts: []string{integrations.ResolvePath(doc, "repository.full_name") + " #" + integrations.ResolvePath(doc, "issue.number")},
	}
	// Only an issue lists its labels. A pull request's preview leaves them out.
	if integrations.ResolvePath(doc, "issue.pull_request.url") == "" {
		if labels, _ := integrations.ResolveNode(doc, "issue.labels").([]any); len(labels) > 0 {
			names := make([]string, 0, len(labels))
			for i := range labels {
				if name := integrations.ResolvePath(labels, strconv.Itoa(i)+".name"); name != "" {
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				p.Facts = append(p.Facts, strings.Join(names, ", "))
			}
		}
	}
	switch integrations.ResolvePath(doc, "issue.state") {
	case "open":
		p.Status = &agentsclient.RunEventStatus{Label: "Open", Tone: toneOK}
	case "closed":
		p.Status = &agentsclient.RunEventStatus{Label: "Closed", Tone: toneNone}
	}
	return p
}

// githubWorkflowRun describes a workflow run by GitHub Actions on its pull request, or else its branch.
func githubWorkflowRun(doc any, action string) *agentsclient.RunEventSummary {
	name := integrations.ResolvePath(doc, "workflow_run.name")
	repo := integrations.ResolvePath(doc, "repository.html_url")
	branch := integrations.ResolvePath(doc, "workflow_run.head_branch")
	if name == "" || repo == "" {
		return nil
	}
	object := agentsclient.RunEventObject{Label: branch, URL: strings.TrimRight(repo, "/") + "/tree/" + escapeRefPath(branch)}
	if n := integrations.ResolvePath(doc, "workflow_run.pull_requests.0.number"); n != "" {
		object = agentsclient.RunEventObject{Label: "PR #" + n, URL: strings.TrimRight(repo, "/") + "/pull/" + n}
	}
	if object.Label == "" {
		object = agentsclient.RunEventObject{Label: integrations.ResolvePath(doc, "repository.full_name"), URL: repo}
	}
	verb := "started " + name + " on"
	var status *agentsclient.RunEventStatus
	if action == "completed" {
		conclusion := integrations.ResolvePath(doc, "workflow_run.conclusion")
		switch conclusion {
		case "success":
			verb, status = "passed "+name+" on", &agentsclient.RunEventStatus{Label: "Passed", Tone: toneOK}
		case "failure", "timed_out", "startup_failure":
			verb, status = "failed "+name+" on", &agentsclient.RunEventStatus{Label: "Failed", Tone: toneBad}
		case "":
			verb = "finished " + name + " on"
		default:
			verb, status = "finished "+name+" on", &agentsclient.RunEventStatus{Label: capitalized(words(conclusion)), Tone: toneNone}
		}
	}
	facts := []string{integrations.ResolvePath(doc, "repository.full_name")}
	if branch != "" {
		facts = append(facts, branch)
	}
	return &agentsclient.RunEventSummary{
		Actor:  agentsclient.RunEventActor{Name: "GitHub Actions", Kind: actorBot},
		Verb:   verb,
		Object: object,
		Preview: &agentsclient.RunEventPreview{
			Title:  name + " · run " + integrations.ResolvePath(doc, "workflow_run.run_number"),
			Facts:  facts,
			Status: status,
		},
	}
}
