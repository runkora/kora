package slack

import (
	"net/url"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// SourceLinks links the Slack thread the message belongs to. It opens the
// thread, not a specific reply; a top-level message opens the thread rooted at
// it. DMs use the same form. doc is the chat document; with no workspace id
// there is no link.
func (a *slackAdapter) SourceLinks(_ string, doc any) []agentsclient.RunSource {
	workspace := integrations.ResolvePath(doc, "workspace.id")
	conversation := integrations.ResolvePath(doc, "conversation.id")
	thread := integrations.ResolvePath(doc, "thread.id")
	if workspace == "" || conversation == "" || thread == "" {
		return nil
	}
	return []agentsclient.RunSource{{
		// The run source kind of the thing that fired, as kora-agents stores it.
		Kind: "trigger",
		URL: "https://app.slack.com/client/" + url.PathEscape(workspace) + "/" + url.PathEscape(conversation) +
			"/thread/" + url.PathEscape(conversation+"-"+thread),
		Label:    "Slack thread",
		Provider: Provider,
	}}
}
