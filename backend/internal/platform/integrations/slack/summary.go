package slack

import (
	"regexp"
	"strings"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// EventSummary describes a message or a thread reply. doc is the chat
// document, which names the user by id only.
func (a *slackAdapter) EventSummary(eventType string, doc any) *agentsclient.RunEventSummary {
	user := integrations.ResolvePath(doc, "user.id")
	if user == "" {
		return nil
	}
	verb := "wrote in"
	if integrations.ResolvePath(doc, "message.id") != integrations.ResolvePath(doc, "thread.id") {
		verb = "replied in"
	}
	object := agentsclient.RunEventObject{Label: "Slack thread"}
	if links := a.SourceLinks("", doc); len(links) > 0 {
		object.URL = links[0].URL
	}
	return &agentsclient.RunEventSummary{
		Actor:  agentsclient.RunEventActor{Name: user, Kind: "person", ExternalID: user},
		Verb:   verb,
		Object: object,
		Quote:  slackQuote(integrations.ResolvePath(doc, "text"), eventType == "mention"),
	}
}

var (
	slackLeadingMention = regexp.MustCompile(`^<@[^>|]+(?:\|[^>]*)?>\s*[:,]?\s*`)
	slackUserMention    = regexp.MustCompile(`<@[^>|]+(?:\|([^>]*))?>`)
	slackChannelMention = regexp.MustCompile(`<#[^>|]+(?:\|([^>]*))?>`)
	slackLink           = regexp.MustCompile(`<((?:https?://|mailto:)[^>|]+)(?:\|([^>]*))?>`)
)

// slackQuote turns Slack message markup into plain text. trimBot removes one
// leading user mention, which on a channel mention is the bot (the chat
// document does not carry the bot's id). Names are not resolved: a mention
// without a name reads @user.
func slackQuote(text string, trimBot bool) string {
	text = strings.TrimSpace(text)
	if trimBot {
		text = slackLeadingMention.ReplaceAllString(text, "")
	}
	text = slackUserMention.ReplaceAllStringFunc(text, func(m string) string {
		if name := slackUserMention.FindStringSubmatch(m)[1]; name != "" {
			return "@" + name
		}
		return "@user"
	})
	text = slackChannelMention.ReplaceAllStringFunc(text, func(m string) string {
		if name := slackChannelMention.FindStringSubmatch(m)[1]; name != "" {
			return "#" + name
		}
		return "#channel"
	})
	text = slackLink.ReplaceAllStringFunc(text, func(m string) string {
		sub := slackLink.FindStringSubmatch(m)
		if sub[2] != "" {
			return sub[2]
		}
		return sub[1]
	})
	return strings.TrimSpace(text)
}
