package slack

import (
	"net/url"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Thread is the Slack thread rooted at message ts in a workspace's conversation.
func Thread(workspace, conversation, ts string) integrations.Object {
	return integrations.Object{
		Provider: Provider, Instance: workspace, Kind: integrations.ObjectThread,
		Path: conversation + "/" + ts, Linkable: true,
	}
}

// Objects links the Slack thread the message belongs to. It opens the
// thread, not a specific reply; a top-level message opens the thread rooted at
// it. DMs use the same form. doc is the chat document; with no workspace id
// there is no link.
func (a *slackAdapter) Objects(_ string, doc any) []integrations.LinkedSource {
	workspace := integrations.ResolvePath(doc, "workspace.id")
	conversation := integrations.ResolvePath(doc, "conversation.id")
	thread := integrations.ResolvePath(doc, "thread.id")
	if workspace == "" || conversation == "" || thread == "" {
		return nil
	}
	obj := Thread(workspace, conversation, thread)
	return []integrations.LinkedSource{{
		// The run source kind of the thing that fired, as kora-agents stores it.
		Kind: "trigger",
		URL: "https://app.slack.com/client/" + url.PathEscape(workspace) + "/" + url.PathEscape(conversation) +
			"/thread/" + url.PathEscape(conversation+"-"+thread),
		Label:    "Slack thread",
		Provider: Provider,
		Object:   &obj,
	}}
}
