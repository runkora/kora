package slack

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Message is one message as conversations.history and conversations.replies report it.
type Message struct {
	TS         string `json:"ts"`
	ThreadTS   string `json:"thread_ts"`
	User       string `json:"user"`
	BotID      string `json:"bot_id"`
	Username   string `json:"username"`
	Text       string `json:"text"`
	Subtype    string `json:"subtype"`
	ReplyCount int    `json:"reply_count"`
	BotProfile struct {
		Name string `json:"name"`
	} `json:"bot_profile"`
	Reactions []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"reactions"`
	Files []struct {
		ID string `json:"id"`
	} `json:"files"`
}

// Channel is one conversation as conversations.list reports it.
type Channel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsPrivate bool   `json:"is_private"`
	IsIM      bool   `json:"is_im"`
	IsMPIM    bool   `json:"is_mpim"`
	// User is the other member of a direct message.
	User       string `json:"user"`
	NumMembers int    `json:"num_members"`
	Topic      struct {
		Value string `json:"value"`
	} `json:"topic"`
	Purpose struct {
		Value string `json:"value"`
	} `json:"purpose"`
}

// Post is a chat.postMessage request. Set MarkdownText, or Text with optional Blocks.
type Post struct {
	Channel      string
	ThreadTS     string
	Text         string
	MarkdownText string
	// Blocks is a Block Kit JSON array.
	Blocks string
}

// MessagesQuery pages conversations.history or conversations.replies.
type MessagesQuery struct {
	Channel string
	// TS is the thread's parent, for conversations.replies only.
	TS     string
	Cursor string
	Limit  int
	// Oldest is a Unix time in seconds, or "".
	Oldest string
}

// responseMetadata carries the cursor of the next page.
type responseMetadata struct {
	NextCursor string `json:"next_cursor"`
}

// PostMessage posts a message (chat.postMessage) and returns its channel and ts.
func (c *Client) PostMessage(ctx context.Context, apiURL, token string, p Post) (channel, ts string, err error) {
	form := url.Values{"channel": {p.Channel}}
	set(form, "thread_ts", p.ThreadTS)
	set(form, "text", p.Text)
	set(form, "markdown_text", p.MarkdownText)
	set(form, "blocks", p.Blocks)
	var out struct {
		result
		Channel string `json:"channel"`
		TS      string `json:"ts"`
	}
	err = c.call(ctx, http.MethodPost, strings.TrimRight(apiURL, "/"), "/chat.postMessage", token, form, &out, &out.result)
	return out.Channel, out.TS, err
}

// ConversationsHistory reads a page of a channel's messages (conversations.history).
func (c *Client) ConversationsHistory(ctx context.Context, apiURL, token string, q MessagesQuery) ([]Message, string, error) {
	return c.messages(ctx, apiURL, "/conversations.history", token, q)
}

// ConversationsReplies reads a page of a thread (conversations.replies).
func (c *Client) ConversationsReplies(ctx context.Context, apiURL, token string, q MessagesQuery) ([]Message, string, error) {
	return c.messages(ctx, apiURL, "/conversations.replies", token, q)
}

func (c *Client) messages(ctx context.Context, apiURL, path, token string, q MessagesQuery) ([]Message, string, error) {
	args := url.Values{"channel": {q.Channel}}
	set(args, "ts", q.TS)
	set(args, "cursor", q.Cursor)
	set(args, "oldest", q.Oldest)
	if q.Limit > 0 {
		args.Set("limit", strconv.Itoa(q.Limit))
	}
	var out struct {
		result
		Messages         []Message        `json:"messages"`
		ResponseMetadata responseMetadata `json:"response_metadata"`
	}
	err := c.call(ctx, http.MethodGet, strings.TrimRight(apiURL, "/"), path, token, args, &out, &out.result)
	return out.Messages, out.ResponseMetadata.NextCursor, err
}

// ReactionsAdd adds an emoji reaction to a message (reactions.add).
func (c *Client) ReactionsAdd(ctx context.Context, apiURL, token, channel, ts, emoji string) error {
	var out result
	form := url.Values{"channel": {channel}, "timestamp": {ts}, "name": {emoji}}
	return c.call(ctx, http.MethodPost, strings.TrimRight(apiURL, "/"), "/reactions.add", token, form, &out, &out)
}

// ReactionsRemove removes the bot's emoji reaction from a message (reactions.remove).
func (c *Client) ReactionsRemove(ctx context.Context, apiURL, token, channel, ts, emoji string) error {
	var out result
	form := url.Values{"channel": {channel}, "timestamp": {ts}, "name": {emoji}}
	return c.call(ctx, http.MethodPost, strings.TrimRight(apiURL, "/"), "/reactions.remove", token, form, &out, &out)
}

// PostEphemeral posts a message only user sees (chat.postEphemeral) and returns its ts.
func (c *Client) PostEphemeral(ctx context.Context, apiURL, token, channel, user, threadTS, text string) (string, error) {
	form := url.Values{"channel": {channel}, "user": {user}, "text": {text}}
	set(form, "thread_ts", threadTS)
	var out struct {
		result
		MessageTS string `json:"message_ts"`
	}
	err := c.call(ctx, http.MethodPost, strings.TrimRight(apiURL, "/"), "/chat.postEphemeral", token, form, &out, &out.result)
	return out.MessageTS, err
}

// UsersList reads a page of workspace members (users.list).
func (c *Client) UsersList(ctx context.Context, apiURL, token, cursor string, limit int) ([]User, string, error) {
	args := url.Values{"limit": {strconv.Itoa(limit)}}
	set(args, "cursor", cursor)
	var out struct {
		result
		Members          []User           `json:"members"`
		ResponseMetadata responseMetadata `json:"response_metadata"`
	}
	err := c.call(ctx, http.MethodGet, strings.TrimRight(apiURL, "/"), "/users.list", token, args, &out, &out.result)
	return out.Members, out.ResponseMetadata.NextCursor, err
}

// ConversationsList reads a page of conversations of the given types (conversations.list).
func (c *Client) ConversationsList(ctx context.Context, apiURL, token, types, cursor string, limit int) ([]Channel, string, error) {
	args := url.Values{"types": {types}, "limit": {strconv.Itoa(limit)}, "exclude_archived": {"true"}}
	set(args, "cursor", cursor)
	var out struct {
		result
		Channels         []Channel        `json:"channels"`
		ResponseMetadata responseMetadata `json:"response_metadata"`
	}
	err := c.call(ctx, http.MethodGet, strings.TrimRight(apiURL, "/"), "/conversations.list", token, args, &out, &out.result)
	return out.Channels, out.ResponseMetadata.NextCursor, err
}

// set adds a non-empty argument.
func set(v url.Values, key, value string) {
	if value != "" {
		v.Set(key, value)
	}
}
