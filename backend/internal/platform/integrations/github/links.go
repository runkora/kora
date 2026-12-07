package github

import (
	"net/url"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Run source kinds, as kora-agents stores them.
const (
	sourceKindTrigger     = "trigger"
	sourceKindPullRequest = "pull_request"
	sourceKindRepository  = "repository"
	sourceKindBranch      = "branch"
)

// Objects links the comment, pull request or issue the event is about, plus
// the pull request, repository and branch when the payload names them. Each
// object sits on one source: a comment carries its issue or pull request only
// when no pull request source follows.
func (a *githubAdapter) Objects(_ string, doc any) []integrations.LinkedSource {
	var out []integrations.LinkedSource
	repo, hasRepo := ParseRepoURL(integrations.ResolvePath(doc, "repository.html_url"))
	prURL := integrations.ResolvePath(doc, "pull_request.html_url")
	prNumber := integrations.ResolvePath(doc, "pull_request.number")
	prLabel := "Pull request"
	if prNumber != "" {
		prLabel = "PR #" + prNumber
	}
	prObject := objectOf(hasRepo, repo.PullRequest, prNumber)

	switch commentURL, issueURL := integrations.ResolvePath(doc, "comment.html_url"), integrations.ResolvePath(doc, "issue.html_url"); {
	case commentURL != "":
		var obj *integrations.Object
		if prURL == "" {
			obj = issueObject(doc, repo, hasRepo)
		}
		out = append(out, integrations.LinkedSource{Kind: sourceKindTrigger, URL: commentURL, Label: "GitHub comment", Object: obj})
	case prURL != "":
		out = append(out, integrations.LinkedSource{Kind: sourceKindTrigger, URL: prURL, Label: prLabel, Object: prObject})
	case issueURL != "":
		out = append(out, integrations.LinkedSource{Kind: sourceKindTrigger, URL: issueURL, Label: "GitHub issue", Object: issueObject(doc, repo, hasRepo)})
	}
	// A pull request event's trigger link is the pull request itself, so the
	// pull request gets its own link only when something else on it fired.
	if prURL != "" && out[0].URL != prURL {
		out = append(out, integrations.LinkedSource{Kind: sourceKindPullRequest, URL: prURL, Label: prLabel, Object: prObject})
	}
	if repoURL := integrations.ResolvePath(doc, "repository.html_url"); repoURL != "" {
		label := integrations.ResolvePath(doc, "repository.full_name")
		if label == "" {
			label = "Repository"
		}
		var obj *integrations.Object
		if hasRepo {
			r := repo.Repository()
			obj = &r
		}
		out = append(out, integrations.LinkedSource{Kind: sourceKindRepository, URL: repoURL, Label: label, Object: obj})
		if b, ok := headBranch(doc, repoURL); ok {
			out = append(out, b)
		}
	}
	for i := range out {
		out[i].Provider = Provider
	}
	return out
}

// headBranch links a pull request's head branch in the head repository, which
// differs from the base repository for a pull request from a fork.
func headBranch(doc any, baseURL string) (integrations.LinkedSource, bool) {
	ref := integrations.ResolvePath(doc, "pull_request.head.ref")
	if ref == "" {
		return integrations.LinkedSource{}, false
	}
	// A deleted fork has no head repository, and its branch gets no object.
	headURL := integrations.ResolvePath(doc, "pull_request.head.repo.html_url")
	linkURL := headURL
	if linkURL == "" {
		linkURL = baseURL
	}
	src := integrations.LinkedSource{
		Kind:  sourceKindBranch,
		URL:   strings.TrimRight(linkURL, "/") + "/tree/" + escapeRefPath(ref),
		Label: "branch " + ref,
	}
	if repo, ok := ParseRepoURL(headURL); ok {
		if obj, ok := repo.Branch(ref, ref == integrations.ResolvePath(doc, "pull_request.head.repo.default_branch")); ok {
			src.Object = &obj
		}
	}
	return src, true
}

// issueObject is the issue an issue or issue_comment event names, or its pull
// request when the issue is one.
func issueObject(doc any, repo Repo, hasRepo bool) *integrations.Object {
	n := integrations.ResolvePath(doc, "issue.number")
	if integrations.ResolvePath(doc, "issue.pull_request.html_url") != "" {
		return objectOf(hasRepo, repo.PullRequest, n)
	}
	return objectOf(hasRepo, repo.Issue, n)
}

func objectOf(ok bool, build func(string) (integrations.Object, bool), n string) *integrations.Object {
	if !ok {
		return nil
	}
	obj, ok := build(n)
	if !ok {
		return nil
	}
	return &obj
}

// escapeRefPath escapes each segment of a git ref, keeping the slashes.
func escapeRefPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// ReferenceText offers a delivery's branch names and pull request title for
// matching references to other integrations' objects, such as a Jira key.
func (a *githubAdapter) ReferenceText(_ string, doc any) []integrations.TextField {
	var out []integrations.TextField
	add := func(field, value string) {
		if value != "" {
			out = append(out, integrations.TextField{Field: field, Value: value})
		}
	}
	add(integrations.TextBranch, integrations.ResolvePath(doc, "pull_request.head.ref"))
	add(integrations.TextTitle, integrations.ResolvePath(doc, "pull_request.title"))
	if integrations.ResolvePath(doc, "issue.pull_request.html_url") != "" {
		add(integrations.TextTitle, integrations.ResolvePath(doc, "issue.title"))
	}
	ref := integrations.ResolvePath(doc, "ref")
	if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		add(integrations.TextBranch, branch)
	} else if integrations.ResolvePath(doc, "ref_type") == "branch" {
		add(integrations.TextBranch, ref)
	}
	add(integrations.TextBranch, integrations.ResolvePath(doc, "workflow_run.head_branch"))
	add(integrations.TextBranch, integrations.ResolvePath(doc, "check_suite.head_branch"))
	add(integrations.TextBranch, integrations.ResolvePath(doc, "check_run.check_suite.head_branch"))
	return out
}
