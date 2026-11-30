package github

import (
	"net/url"
	"strings"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Run source kinds, as kora-agents stores them.
const (
	sourceKindTrigger     = "trigger"
	sourceKindPullRequest = "pull_request"
	sourceKindRepository  = "repository"
	sourceKindBranch      = "branch"
)

// SourceLinks links the comment, pull request or issue the event is about, plus
// the pull request, repository and branch when the payload names them.
func (a *githubAdapter) SourceLinks(_ string, doc any) []agentsclient.RunSource {
	var out []agentsclient.RunSource
	prURL := integrations.ResolvePath(doc, "pull_request.html_url")
	repoURL := integrations.ResolvePath(doc, "repository.html_url")
	prLabel := "Pull request"
	if n := integrations.ResolvePath(doc, "pull_request.number"); n != "" {
		prLabel = "PR #" + n
	}

	switch {
	case integrations.ResolvePath(doc, "comment.html_url") != "":
		out = append(out, agentsclient.RunSource{Kind: sourceKindTrigger, URL: integrations.ResolvePath(doc, "comment.html_url"), Label: "GitHub comment"})
	case prURL != "":
		out = append(out, agentsclient.RunSource{Kind: sourceKindTrigger, URL: prURL, Label: prLabel})
	case integrations.ResolvePath(doc, "issue.html_url") != "":
		out = append(out, agentsclient.RunSource{Kind: sourceKindTrigger, URL: integrations.ResolvePath(doc, "issue.html_url"), Label: "GitHub issue"})
	}
	// A pull request event's trigger link is the pull request itself, so the
	// pull request gets its own link only when something else on it fired.
	if prURL != "" && out[0].URL != prURL {
		out = append(out, agentsclient.RunSource{Kind: sourceKindPullRequest, URL: prURL, Label: prLabel})
	}
	if repoURL != "" {
		label := integrations.ResolvePath(doc, "repository.full_name")
		if label == "" {
			label = "Repository"
		}
		out = append(out, agentsclient.RunSource{Kind: sourceKindRepository, URL: repoURL, Label: label})
		if ref := integrations.ResolvePath(doc, "pull_request.head.ref"); ref != "" {
			out = append(out, agentsclient.RunSource{
				Kind:  sourceKindBranch,
				URL:   strings.TrimRight(repoURL, "/") + "/tree/" + escapeRefPath(ref),
				Label: "branch " + ref,
			})
		}
	}
	for i := range out {
		out[i].Provider = Provider
	}
	return out
}

// escapeRefPath escapes each segment of a git ref, keeping the slashes.
func escapeRefPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}
