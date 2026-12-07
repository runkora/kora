package gitlab

import (
	"strings"
	"unicode/utf8"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Objects links the issue or merge request an issue, merge request or comment
// event is about, labeled with its reference, such as example-org/platform!12.
// A push links nothing.
func (a *gitlabAdapter) Objects(eventType string, doc any) []integrations.LinkedSource {
	project := integrations.ResolvePath(doc, "project.path_with_namespace")
	var link, iid string
	mr := false
	switch eventType {
	case "issue", "confidential_issue":
		link, iid = integrations.ResolvePath(doc, "object_attributes.url"), integrations.ResolvePath(doc, "object_attributes.iid")
	case "merge_request":
		link, iid, mr = integrations.ResolvePath(doc, "object_attributes.url"), integrations.ResolvePath(doc, "object_attributes.iid"), true
	case "note", "confidential_note":
		if n := integrations.ResolvePath(doc, "merge_request.iid"); n != "" {
			link, iid, mr = integrations.ResolvePath(doc, "merge_request.url"), n, true
		} else if n := integrations.ResolvePath(doc, "issue.iid"); n != "" {
			link, iid = integrations.ResolvePath(doc, "issue.url"), n
		}
	}
	label := "#" + iid
	if mr {
		label = "!" + iid
	}
	if project == "" || iid == "" || !agentsclient.ValidRunSourceURL(link) || len(link) > agentsclient.MaxRunSourceURLBytes {
		return nil
	}
	src := integrations.LinkedSource{Kind: "trigger", URL: link, Provider: Provider}
	// The host comes from the link, and the path from the payload's project, which names a subgroup exactly.
	if u, ok := ParseProjectURL(link); ok {
		p := Project{Host: u.Host, Path: strings.ToLower(project)}
		obj, ok := p.Issue(iid)
		if mr {
			obj, ok = p.MergeRequest(iid)
		}
		if ok {
			src.Object = &obj
		}
	}
	// kora-agents refuses a label over its limit. A long project path is dropped from it.
	if utf8.RuneCountInString(project+label) <= agentsclient.MaxRunSourceLabelRunes {
		label = project + label
	}
	src.Label = label
	return []integrations.LinkedSource{src}
}

// ReferenceText offers a merge request's source branch and title, and a push's
// branch, for matching references to other integrations' objects.
func (a *gitlabAdapter) ReferenceText(eventType string, doc any) []integrations.TextField {
	var out []integrations.TextField
	add := func(field, value string) {
		if value != "" {
			out = append(out, integrations.TextField{Field: field, Value: value})
		}
	}
	switch eventType {
	case "merge_request":
		add(integrations.TextBranch, integrations.ResolvePath(doc, "object_attributes.source_branch"))
		add(integrations.TextTitle, integrations.ResolvePath(doc, "object_attributes.title"))
	case "note", "confidential_note":
		add(integrations.TextBranch, integrations.ResolvePath(doc, "merge_request.source_branch"))
		add(integrations.TextTitle, integrations.ResolvePath(doc, "merge_request.title"))
	case "push":
		if ref, ok := strings.CutPrefix(integrations.ResolvePath(doc, "ref"), "refs/heads/"); ok {
			add(integrations.TextBranch, ref)
		}
	}
	return out
}
