package slackmcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
)

// The tool names and input fields are those of the third-party Slack MCP
// server agents used before, so grants and prompts keep working.
const (
	toolAddMessage = "conversations_add_message"
	toolReplies    = "conversations_replies"
	toolHistory    = "conversations_history"
	toolReact      = "reactions_add"
	toolUsers      = "users_search"
	toolChannels   = "channels_list"
)

const (
	// maxMessages bounds one page of history or replies.
	maxMessages = 200
	// timeRangePage is the page size when limit is a time range, and of a
	// thread read with no limit.
	timeRangePage = 100
	// usersPage and maxUserPages bound one users_search over users.list.
	usersPage    = 200
	maxUserPages = 10
)

var (
	// ErrInvalidInput is returned for a tool input Slack would refuse.
	ErrInvalidInput = errors.New("invalid input")

	channelIDPattern = regexp.MustCompile(`^[CDG][A-Z0-9]{2,}$`)
	userIDPattern    = regexp.MustCompile(`^[UW][A-Z0-9]{2,}$`)
	timeRangePattern = regexp.MustCompile(`^([1-9][0-9]{0,2})([dw])$`)
	channelTypes     = []string{"public_channel", "private_channel", "im", "mpim"}
	// activitySubtypes are the join and leave messages left out by default.
	activitySubtypes = []string{"channel_join", "channel_leave", "group_join", "group_leave"}
)

// tools calls the Slack Web API with the token of each request.
type tools struct {
	client *slackclient.Client
	apiURL string
	// now is the clock time ranges are measured from.
	now func() time.Time
}

func registerTools(srv *sdk.Server, t tools) {
	if t.now == nil {
		t.now = time.Now
	}
	readOnly := &sdk.ToolAnnotations{ReadOnlyHint: true}
	writes := &sdk.ToolAnnotations{DestructiveHint: new(true)}
	sdk.AddTool(srv, &sdk.Tool{Name: toolAddMessage, Annotations: writes, Description: "Post a message to a channel, or a reply in a thread when thread_ts is set. " +
		"Markdown text is the default. With blocks, text is the notification fallback."}, t.addMessage)
	sdk.AddTool(srv, &sdk.Tool{Name: toolReplies, Annotations: readOnly, Description: "Read the messages of a thread by channel_id and thread_ts. " +
		"Pass next_cursor as cursor for the next page."}, t.replies)
	sdk.AddTool(srv, &sdk.Tool{Name: toolHistory, Annotations: readOnly, Description: "Read the messages of a channel or direct message by channel_id. " +
		"Pass next_cursor as cursor for the next page."}, t.history)
	sdk.AddTool(srv, &sdk.Tool{Name: toolReact, Annotations: writes, Description: "Add an emoji reaction to a message."}, t.react)
	sdk.AddTool(srv, &sdk.Tool{Name: toolUsers, Annotations: readOnly, Description: "Find workspace members by a user id, or by a part of their name, display name or email."}, t.users)
	sdk.AddTool(srv, &sdk.Tool{Name: toolChannels, Annotations: readOnly, Description: "List channels of the given types. " +
		"query keeps channels whose name contains it. Pass next_cursor as cursor for the next page."}, t.channels)
}

// token is the Slack token of the request. The controller refuses a request without one.
func token(ctx context.Context) string { return mcpkit.CallerToken(ctx) }

func checkChannel(id string) error {
	if !channelIDPattern.MatchString(id) {
		return fmt.Errorf("%w: channel_id %q is not a channel id such as C0123456789. Use %s to find it", ErrInvalidInput, id, toolChannels)
	}
	return nil
}

// ── conversations_add_message ──────────────────────────────────────────────

type addMessageIn struct {
	ChannelID   string `json:"channel_id" jsonschema:"the channel id, such as C0123456789"`
	ThreadTS    string `json:"thread_ts,omitempty" jsonschema:"the ts of a message in the thread to reply in. Leave empty to post to the channel"`
	Text        string `json:"text,omitempty" jsonschema:"the message in content_type format, or the notification fallback when blocks is set"`
	ContentType string `json:"content_type,omitempty" jsonschema:"text/markdown (the default) or text/plain. Ignored when blocks is set"`
	Blocks      string `json:"blocks,omitempty" jsonschema:"a Slack Block Kit JSON array"`
}

type postedOut struct {
	ChannelID string `json:"channel_id"`
	TS        string `json:"ts"`
	ThreadTS  string `json:"thread_ts,omitempty"`
}

func (t tools) addMessage(ctx context.Context, _ *sdk.CallToolRequest, in addMessageIn) (*sdk.CallToolResult, postedOut, error) {
	if err := checkChannel(in.ChannelID); err != nil {
		return nil, postedOut{}, err
	}
	post := slackclient.Post{Channel: in.ChannelID, ThreadTS: in.ThreadTS}
	switch {
	case in.Blocks != "":
		post.Text, post.Blocks = in.Text, in.Blocks
	case in.Text == "":
		return nil, postedOut{}, fmt.Errorf("%w: text or blocks is required", ErrInvalidInput)
	case in.ContentType == "" || in.ContentType == "text/markdown":
		post.MarkdownText = in.Text
	case in.ContentType == "text/plain":
		post.Text = in.Text
	default:
		return nil, postedOut{}, fmt.Errorf("%w: content_type is text/markdown or text/plain", ErrInvalidInput)
	}
	channel, ts, err := t.client.PostMessage(ctx, t.apiURL, token(ctx), post)
	if err != nil {
		return nil, postedOut{}, err
	}
	return nil, postedOut{ChannelID: channel, TS: ts, ThreadTS: in.ThreadTS}, nil
}

// ── conversations_history and conversations_replies ────────────────────────

type historyIn struct {
	ChannelID               string `json:"channel_id" jsonschema:"the channel id, such as C0123456789"`
	IncludeActivityMessages bool   `json:"include_activity_messages,omitempty" jsonschema:"include join and leave messages"`
	Cursor                  string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page. Pass the same limit with it"`
	Limit                   string `json:"limit,omitempty" jsonschema:"a number of messages, such as 50, or a time range, such as 1d, 1w or 30d. Defaults to 1d"`
}

type repliesIn struct {
	ChannelID               string `json:"channel_id" jsonschema:"the channel id, such as C0123456789"`
	ThreadTS                string `json:"thread_ts" jsonschema:"the ts of the thread's parent message or of a reply in it"`
	IncludeActivityMessages bool   `json:"include_activity_messages,omitempty" jsonschema:"include join and leave messages"`
	Cursor                  string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page. Pass the same limit with it"`
	Limit                   string `json:"limit,omitempty" jsonschema:"a number of messages, such as 50, or a time range, such as 1d, 1w or 30d. Defaults to 100 messages from the start of the thread"`
}

type message struct {
	TS         string     `json:"ts"`
	ThreadTS   string     `json:"thread_ts,omitempty"`
	UserID     string     `json:"user_id,omitempty"`
	BotName    string     `json:"bot_name,omitempty"`
	Text       string     `json:"text"`
	Subtype    string     `json:"subtype,omitempty"`
	ReplyCount int        `json:"reply_count,omitempty"`
	Reactions  []reaction `json:"reactions,omitempty"`
	FileCount  int        `json:"file_count,omitempty"`
}

type reaction struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type messagesOut struct {
	ChannelID  string    `json:"channel_id"`
	Messages   []message `json:"messages"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func (t tools) history(ctx context.Context, _ *sdk.CallToolRequest, in historyIn) (*sdk.CallToolResult, messagesOut, error) {
	return t.messages(ctx, t.client.ConversationsHistory, in.ChannelID, "", in.Cursor, cmp.Or(in.Limit, "1d"), in.IncludeActivityMessages)
}

func (t tools) replies(ctx context.Context, _ *sdk.CallToolRequest, in repliesIn) (*sdk.CallToolResult, messagesOut, error) {
	if in.ThreadTS == "" {
		return nil, messagesOut{}, fmt.Errorf("%w: thread_ts is required", ErrInvalidInput)
	}
	// A thread is read from its start whatever its age.
	return t.messages(ctx, t.client.ConversationsReplies, in.ChannelID, in.ThreadTS, in.Cursor, cmp.Or(in.Limit, strconv.Itoa(timeRangePage)), in.IncludeActivityMessages)
}

type readMessages func(ctx context.Context, apiURL, token string, q slackclient.MessagesQuery) ([]slackclient.Message, string, error)

func (t tools) messages(ctx context.Context, read readMessages, channel, ts, cursor, limit string, activity bool) (*sdk.CallToolResult, messagesOut, error) {
	if err := checkChannel(channel); err != nil {
		return nil, messagesOut{}, err
	}
	q := slackclient.MessagesQuery{Channel: channel, TS: ts, Cursor: cursor}
	if err := t.applyLimit(&q, limit); err != nil {
		return nil, messagesOut{}, err
	}
	page, next, err := read(ctx, t.apiURL, token(ctx), q)
	if err != nil {
		return nil, messagesOut{}, err
	}
	out := messagesOut{ChannelID: channel, Messages: []message{}, NextCursor: next}
	for _, m := range page {
		if !activity && slices.Contains(activitySubtypes, m.Subtype) {
			continue
		}
		out.Messages = append(out.Messages, toMessage(m))
	}
	return nil, out, nil
}

// applyLimit reads limit as a message count or a time range. A time range
// reads messages since that long ago. Pass the same limit with a cursor to
// keep a time range on the next page.
func (t tools) applyLimit(q *slackclient.MessagesQuery, limit string) error {
	if n, err := strconv.Atoi(limit); err == nil && n > 0 {
		q.Limit = min(n, maxMessages)
		return nil
	}
	m := timeRangePattern.FindStringSubmatch(limit)
	if m == nil {
		return fmt.Errorf("%w: limit is a number of messages or a time range such as 1d or 1w", ErrInvalidInput)
	}
	n, _ := strconv.Atoi(m[1])
	days := n
	if m[2] == "w" {
		days = n * 7
	}
	q.Limit = timeRangePage
	q.Oldest = strconv.FormatInt(t.now().AddDate(0, 0, -days).Unix(), 10)
	return nil
}

func toMessage(m slackclient.Message) message {
	out := message{
		TS: m.TS, ThreadTS: m.ThreadTS, UserID: m.User, Text: m.Text, Subtype: m.Subtype,
		ReplyCount: m.ReplyCount, FileCount: len(m.Files),
	}
	if m.BotID != "" {
		out.BotName = cmp.Or(m.BotProfile.Name, m.Username)
	}
	for _, r := range m.Reactions {
		out.Reactions = append(out.Reactions, reaction{Name: r.Name, Count: r.Count})
	}
	return out
}

// ── reactions_add ──────────────────────────────────────────────────────────

type reactIn struct {
	ChannelID string `json:"channel_id" jsonschema:"the channel id, such as C0123456789"`
	Timestamp string `json:"timestamp" jsonschema:"the ts of the message, such as 1234567890.123456"`
	Emoji     string `json:"emoji" jsonschema:"the emoji name without colons, such as thumbsup"`
}

type reactOut struct {
	ChannelID string `json:"channel_id"`
	Timestamp string `json:"timestamp"`
	Emoji     string `json:"emoji"`
}

func (t tools) react(ctx context.Context, _ *sdk.CallToolRequest, in reactIn) (*sdk.CallToolResult, reactOut, error) {
	if err := checkChannel(in.ChannelID); err != nil {
		return nil, reactOut{}, err
	}
	emoji := strings.Trim(in.Emoji, ":")
	if in.Timestamp == "" || emoji == "" {
		return nil, reactOut{}, fmt.Errorf("%w: timestamp and emoji are required", ErrInvalidInput)
	}
	if err := t.client.ReactionsAdd(ctx, t.apiURL, token(ctx), in.ChannelID, in.Timestamp, emoji); err != nil {
		return nil, reactOut{}, err
	}
	return nil, reactOut{ChannelID: in.ChannelID, Timestamp: in.Timestamp, Emoji: emoji}, nil
}

// ── users_search ───────────────────────────────────────────────────────────

type usersIn struct {
	Query string `json:"query" jsonschema:"a user id such as U0123456789, or a part of a name, display name or email"`
	Limit int    `json:"limit,omitempty" jsonschema:"the most users to return, 1 to 100. Defaults to 10"`
}

type user struct {
	UserID      string `json:"user_id"`
	UserName    string `json:"user_name"`
	RealName    string `json:"real_name,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Email       string `json:"email,omitempty"`
	Title       string `json:"title,omitempty"`
}

type usersOut struct {
	Users []user `json:"users"`
	// Truncated is set when the search read its last page with members left unread.
	Truncated bool `json:"truncated,omitempty" jsonschema:"true when the search stopped before reading every member, so a match may be missing"`
}

func (t tools) users(ctx context.Context, _ *sdk.CallToolRequest, in usersIn) (*sdk.CallToolResult, usersOut, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return nil, usersOut{}, fmt.Errorf("%w: query is required", ErrInvalidInput)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, 100)
	if userIDPattern.MatchString(query) {
		u, err := t.client.UsersInfo(ctx, t.apiURL, token(ctx), query)
		if errors.Is(err, slackclient.ErrUserNotFound) {
			return nil, usersOut{Users: []user{}}, nil
		}
		if err != nil {
			return nil, usersOut{}, err
		}
		return nil, usersOut{Users: []user{toUser(u)}}, nil
	}
	out := usersOut{Users: []user{}}
	needle := strings.ToLower(query)
	cursor := ""
	for range maxUserPages {
		members, next, err := t.client.UsersList(ctx, t.apiURL, token(ctx), cursor, usersPage)
		if err != nil {
			return nil, usersOut{}, err
		}
		for _, m := range members {
			if !m.Deleted && matches(m, needle) {
				out.Users = append(out.Users, toUser(m))
				if len(out.Users) == limit {
					return nil, out, nil
				}
			}
		}
		if next == "" {
			return nil, out, nil
		}
		cursor = next
	}
	out.Truncated = true
	return nil, out, nil
}

func matches(u slackclient.User, needle string) bool {
	for _, field := range []string{u.Name, u.RealName, u.Profile.DisplayName, u.Profile.Email} {
		if strings.Contains(strings.ToLower(field), needle) {
			return true
		}
	}
	return false
}

func toUser(u slackclient.User) user {
	return user{
		UserID: u.ID, UserName: u.Name, RealName: u.RealName, DisplayName: u.Profile.DisplayName,
		Email: u.Profile.Email, Title: u.Profile.Title,
	}
}

// ── channels_list ──────────────────────────────────────────────────────────

type channelsIn struct {
	ChannelTypes string `json:"channel_types" jsonschema:"comma-separated types: public_channel, private_channel, im, mpim"`
	Limit        int    `json:"limit,omitempty" jsonschema:"the most channels to read, 1 to 999. Defaults to 100"`
	Cursor       string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	Query        string `json:"query,omitempty" jsonschema:"keep channels whose name contains this, case-insensitive"`
}

type channel struct {
	ChannelID   string `json:"channel_id"`
	Name        string `json:"name,omitempty"`
	UserID      string `json:"user_id,omitempty"`
	Topic       string `json:"topic,omitempty"`
	Purpose     string `json:"purpose,omitempty"`
	MemberCount int    `json:"member_count,omitempty"`
}

type channelsOut struct {
	Channels   []channel `json:"channels"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func (t tools) channels(ctx context.Context, _ *sdk.CallToolRequest, in channelsIn) (*sdk.CallToolResult, channelsOut, error) {
	types := strings.Split(strings.ReplaceAll(in.ChannelTypes, " ", ""), ",")
	for _, typ := range types {
		if !slices.Contains(channelTypes, typ) {
			return nil, channelsOut{}, fmt.Errorf("%w: channel_types takes %s", ErrInvalidInput, strings.Join(channelTypes, ", "))
		}
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 999)
	page, next, err := t.client.ConversationsList(ctx, t.apiURL, token(ctx), strings.Join(types, ","), in.Cursor, limit)
	if err != nil {
		return nil, channelsOut{}, err
	}
	out := channelsOut{Channels: []channel{}, NextCursor: next}
	needle := strings.ToLower(strings.TrimPrefix(in.Query, "#"))
	for _, c := range page {
		if needle != "" && !strings.Contains(strings.ToLower(c.Name), needle) {
			continue
		}
		out.Channels = append(out.Channels, channel{
			ChannelID: c.ID, Name: c.Name, UserID: c.User, Topic: c.Topic.Value, Purpose: c.Purpose.Value, MemberCount: c.NumMembers,
		})
	}
	return nil, out, nil
}
