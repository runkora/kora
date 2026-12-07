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
