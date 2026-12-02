package gitlab

import (
	"unicode/utf8"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// SourceLinks links the issue or merge request an issue, merge request or
// comment event is about, labeled with its reference, such as
// example-org/platform!12. A push links nothing.
func (a *gitlabAdapter) SourceLinks(eventType string, doc any) []agentsclient.RunSource {
	project := integrations.ResolvePath(doc, "project.path_with_namespace")
	var url, label string
	switch eventType {
	case "issue", "confidential_issue":
		url, label = integrations.ResolvePath(doc, "object_attributes.url"), "#"+integrations.ResolvePath(doc, "object_attributes.iid")
	case "merge_request":
		url, label = integrations.ResolvePath(doc, "object_attributes.url"), "!"+integrations.ResolvePath(doc, "object_attributes.iid")
	case "note", "confidential_note":
		if iid := integrations.ResolvePath(doc, "merge_request.iid"); iid != "" {
			url, label = integrations.ResolvePath(doc, "merge_request.url"), "!"+iid
		} else if iid := integrations.ResolvePath(doc, "issue.iid"); iid != "" {
			url, label = integrations.ResolvePath(doc, "issue.url"), "#"+iid
		}
	}
	if project == "" || len(label) < 2 || !agentsclient.ValidRunSourceURL(url) || len(url) > agentsclient.MaxRunSourceURLBytes {
		return nil
	}
	// kora-agents refuses a label over its limit. A long project path is dropped from it.
	if utf8.RuneCountInString(project+label) <= agentsclient.MaxRunSourceLabelRunes {
		label = project + label
	}
	return []agentsclient.RunSource{{Kind: "trigger", URL: url, Label: label, Provider: Provider}}
}
