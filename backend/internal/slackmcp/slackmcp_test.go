package slackmcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// slackCall is one request the fake Slack received.
type slackCall struct {
	method string
	token  string
	args   url.Values
}

// fakeSlack answers each Web API method with a fixed body and records the calls.
type fakeSlack struct {
	mu      sync.Mutex
	answers map[string]string
	calls   []slackCall
	// limited answers every call with 429 and this Retry-After, when set.
	limited string
}

func (f *fakeSlack) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	method := r.URL.Path[len("/api/"):]
	f.calls = append(f.calls, slackCall{method: method, token: r.Header.Get("Authorization"), args: r.Form})
	if f.limited != "" {
		w.Header().Set("Retry-After", f.limited)
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	body, ok := f.answers[method]
	if !ok {
		body = `{"ok":false,"error":"unknown_method"}`
	}
	_, _ = io.WriteString(w, body)
}

func (f *fakeSlack) last() slackCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

// bearer adds a fixed Authorization header, as the tool gateway does.
type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b != "" {
		r.Header.Set("Authorization", "Bearer "+string(b))
	}
	return http.DefaultTransport.RoundTrip(r)
}

// newServer runs the Slack MCP server against a fake Slack whose clock is fixed.
func newServer(t *testing.T, answers map[string]string, now time.Time) (endpoint string, slack *fakeSlack) {
	t.Helper()
	slack = &fakeSlack{answers: answers}
	api := httptest.NewServer(slack)
	t.Cleanup(api.Close)
	client := slackclient.NewClientWith(httpclient.New("test", logging.NewLoggerWithOutput(io.Discard), 5*time.Second))
	srv := sdk.NewServer(&sdk.Implementation{Name: "slack", Version: "test"}, nil)
	registerTools(srv, tools{client: client, apiURL: api.URL + "/api", now: func() time.Time { return now }})
	ts := httptest.NewServer(NewController(srv, logging.NewLoggerWithOutput(io.Discard)).Handler())
	t.Cleanup(ts.Close)
	return ts.URL + route, slack
}

// call opens a session that sends token and calls one tool.
func call(t *testing.T, endpoint, token, tool string, args map[string]any) (*sdk.CallToolResult, error) {
	t.Helper()
	ctx := context.Background()
	transport := &sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer(token)}}
	session, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Close() }()
	return session.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
}

// structured decodes a result's structured content into out.
func structured(t *testing.T, res *sdk.CallToolResult, out any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
}

// One server serves a bot token and a user token on consecutive calls, and
// Slack receives the token of each call.
func TestEachCallUsesItsOwnToken(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{"reactions.add": `{"ok":true}`}, time.Now())
	args := map[string]any{"channel_id": "C0123456789", "timestamp": "1700000000.000100", "emoji": ":eyes:"}
	for _, token := range []string{"xoxb-workspace-one", "xoxp-person-two", "xoxb-workspace-one"} {
		res, err := call(t, endpoint, token, toolReact, args)
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", token, err, res)
		}
		if got := slack.last(); got.token != "Bearer "+token || got.args.Get("name") != "eyes" {
			t.Errorf("Slack got %q with name %q, want %q with eyes", got.token, got.args.Get("name"), "Bearer "+token)
		}
	}
}

// A request with no Slack token is refused before any tool runs.
func TestARequestWithoutASlackTokenIsRefused(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{"reactions.add": `{"ok":true}`}, time.Now())
	for _, token := range []string{"", "eyJhbGciOiJSUzI1NiJ9.platform.token"} {
		if _, err := call(t, endpoint, token, toolReact, map[string]any{"channel_id": "C0123456789", "timestamp": "1.2", "emoji": "x"}); err == nil {
			t.Errorf("token %q: the call was accepted", token)
		}
		resp, err := http.Post(endpoint, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("no token: status %d, want 401", resp.StatusCode)
		}
	}
	if len(slack.calls) != 0 {
		t.Errorf("Slack got %d calls, want none", len(slack.calls))
	}
}

// Markdown text goes as markdown_text, plain text as text, and with blocks the
// text is the fallback.
func TestAddMessageSendsTheContentType(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{"chat.postMessage": `{"ok":true,"channel":"C0123456789","ts":"1700000000.000200"}`}, time.Now())
	blocks := `[{"type":"section","text":{"type":"mrkdwn","text":"*hi*"}}]`
	for _, tt := range []struct {
		name string
		args map[string]any
		want url.Values
	}{
		{"markdown by default", map[string]any{"text": "**hi**"}, url.Values{"markdown_text": {"**hi**"}}},
		{"plain", map[string]any{"text": "hi", "content_type": "text/plain"}, url.Values{"text": {"hi"}}},
		{"blocks", map[string]any{"text": "hi", "blocks": blocks}, url.Values{"text": {"hi"}, "blocks": {blocks}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.args["channel_id"], tt.args["thread_ts"] = "C0123456789", "1700000000.000100"
			res, err := call(t, endpoint, "xoxb-1", toolAddMessage, tt.args)
			if err != nil {
				t.Fatal(err)
			}
			var out postedOut
			structured(t, res, &out)
			if out != (postedOut{ChannelID: "C0123456789", TS: "1700000000.000200", ThreadTS: "1700000000.000100"}) {
				t.Errorf("result = %+v", out)
			}
			got := slack.last().args
			for _, key := range []string{"text", "markdown_text", "blocks"} {
				if got.Get(key) != tt.want.Get(key) {
					t.Errorf("%s = %q, want %q", key, got.Get(key), tt.want.Get(key))
				}
			}
			if got.Get("thread_ts") != "1700000000.000100" {
				t.Errorf("thread_ts = %q", got.Get("thread_ts"))
			}
		})
	}
}

// A channel name is refused without a call to Slack. The agent is pointed at channels_list.
func TestChannelNamesAreRefused(t *testing.T) {
	endpoint, slack := newServer(t, nil, time.Now())
	res, err := call(t, endpoint, "xoxb-1", toolReplies, map[string]any{"channel_id": "#general", "thread_ts": "1.2"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || len(slack.calls) != 0 {
		t.Errorf("IsError = %v, Slack calls = %d, want a tool error and no call", res.IsError, len(slack.calls))
	}
}

// A time range reads messages since that long ago, and join and leave
// messages are left out unless asked for.
func TestHistoryLimitAndActivity(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	endpoint, slack := newServer(t, map[string]string{"conversations.history": `{"ok":true,"messages":[
		{"ts":"2.0","user":"U1","text":"hello","reactions":[{"name":"eyes","count":2}]},
		{"ts":"1.0","user":"U2","subtype":"channel_join","text":"joined"},
		{"ts":"0.5","bot_id":"B1","bot_profile":{"name":"deploy-bot"},"text":"deployed"}],
		"response_metadata":{"next_cursor":"next-1"}}`}, now)

	res, err := call(t, endpoint, "xoxb-1", toolHistory, map[string]any{"channel_id": "C0123456789", "limit": "1w"})
	if err != nil {
		t.Fatal(err)
	}
	var out messagesOut
	structured(t, res, &out)
	if got := slack.last().args.Get("oldest"); got != strconv.FormatInt(now.AddDate(0, 0, -7).Unix(), 10) {
		t.Errorf("oldest = %s, want a week before now", got)
	}
	if len(out.Messages) != 2 || out.Messages[0].Reactions[0] != (reaction{Name: "eyes", Count: 2}) ||
		out.Messages[1].BotName != "deploy-bot" || out.NextCursor != "next-1" {
		t.Errorf("messages = %+v", out)
	}

	res, err = call(t, endpoint, "xoxb-1", toolHistory, map[string]any{"channel_id": "C0123456789", "limit": "50", "include_activity_messages": true})
	if err != nil {
		t.Fatal(err)
	}
	structured(t, res, &out)
	if got := slack.last().args; got.Get("limit") != "50" || got.Has("oldest") || len(out.Messages) != 3 {
		t.Errorf("limit %q oldest %q, %d messages, want 50, none and 3", got.Get("limit"), got.Get("oldest"), len(out.Messages))
	}
}

// A rate limited call is a tool error the agent reads, with Slack's Retry-After.
func TestRateLimitIsAToolError(t *testing.T) {
	endpoint, slack := newServer(t, nil, time.Now())
	slack.mu.Lock()
	slack.limited = "30"
	slack.mu.Unlock()
	res, err := call(t, endpoint, "xoxb-1", toolReact, map[string]any{"channel_id": "C0123456789", "timestamp": "1.2", "emoji": "eyes"})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := res.Content[0].(*sdk.TextContent)
	if !res.IsError || text == nil || text.Text != "Slack rate limited this call. Retry after 30 seconds." {
		t.Errorf("result = %+v", res.Content)
	}
}

// A thread is read from its start whatever its age, unless a limit sets a time range.
func TestRepliesReadTheWholeThread(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{"conversations.replies": `{"ok":true,"messages":[{"ts":"1.0","text":"old parent"}]}`}, time.Now())
	if _, err := call(t, endpoint, "xoxb-1", toolReplies, map[string]any{"channel_id": "C0123456789", "thread_ts": "1.0"}); err != nil {
		t.Fatal(err)
	}
	if got := slack.last().args; got.Get("ts") != "1.0" || got.Has("oldest") || got.Get("limit") != "100" {
		t.Errorf("replies args = %v, want ts 1.0, limit 100 and no oldest", got)
	}
}

// A user id is read with users.info. Any other query filters users.list and
// leaves out deactivated members.
func TestUsersSearch(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{
		"users.info": `{"ok":true,"user":{"id":"U0ABC","name":"dana","real_name":"Dana Lee"}}`,
		"users.list": `{"ok":true,"members":[
			{"id":"U1","name":"dana","real_name":"Dana Lee","profile":{"email":"dana.lee@example.org"}},
			{"id":"U2","name":"kim","real_name":"Kim Wells","profile":{"display_name":"kimw"}},
			{"id":"U3","name":"dana.old","deleted":true}]}`,
	}, time.Now())

	res, err := call(t, endpoint, "xoxb-1", toolUsers, map[string]any{"query": "U0ABC"})
	if err != nil {
		t.Fatal(err)
	}
	var out usersOut
	structured(t, res, &out)
	if slack.last().method != "users.info" || len(out.Users) != 1 || out.Users[0].RealName != "Dana Lee" {
		t.Errorf("by id: %s, %+v", slack.last().method, out)
	}

	res, err = call(t, endpoint, "xoxb-1", toolUsers, map[string]any{"query": "DANA"})
	if err != nil {
		t.Fatal(err)
	}
	structured(t, res, &out)
	if slack.last().method != "users.list" || len(out.Users) != 1 || out.Users[0].UserID != "U1" || out.Users[0].Email != "dana.lee@example.org" || out.Truncated {
		t.Errorf("by name: %s, %+v", slack.last().method, out)
	}
}

// A search that stops at its page limit with members left says so.
func TestUsersSearchReportsThePageLimit(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{
		"users.list": `{"ok":true,"members":[{"id":"U2","name":"kim"}],"response_metadata":{"next_cursor":"more"}}`,
	}, time.Now())
	res, err := call(t, endpoint, "xoxb-1", toolUsers, map[string]any{"query": "dana"})
	if err != nil {
		t.Fatal(err)
	}
	var out usersOut
	structured(t, res, &out)
	if len(slack.calls) != maxUserPages || len(out.Users) != 0 || !out.Truncated {
		t.Errorf("calls %d, %+v, want %d calls and truncated", len(slack.calls), out, maxUserPages)
	}
}

// channels_list refuses an unknown channel type and keeps the channels whose
// name contains query.
func TestChannelsList(t *testing.T) {
	endpoint, slack := newServer(t, map[string]string{"conversations.list": `{"ok":true,"channels":[
		{"id":"C1","name":"eng-alerts","num_members":12,"topic":{"value":"pages"}},
		{"id":"C2","name":"random"}]}`}, time.Now())

	res, err := call(t, endpoint, "xoxb-1", toolChannels, map[string]any{"channel_types": "public_channel,archived"})
	if err != nil || !res.IsError || len(slack.calls) != 0 {
		t.Errorf("unknown type: err %v, IsError %v, Slack calls %d", err, res != nil && res.IsError, len(slack.calls))
	}

	res, err = call(t, endpoint, "xoxb-1", toolChannels, map[string]any{"channel_types": "public_channel, private_channel", "query": "#ENG"})
	if err != nil {
		t.Fatal(err)
	}
	var out channelsOut
	structured(t, res, &out)
	if got := slack.last().args.Get("types"); got != "public_channel,private_channel" {
		t.Errorf("types = %q", got)
	}
	if len(out.Channels) != 1 || out.Channels[0] != (channel{ChannelID: "C1", Name: "eng-alerts", Topic: "pages", MemberCount: 12}) {
		t.Errorf("channels = %+v", out.Channels)
	}
}
