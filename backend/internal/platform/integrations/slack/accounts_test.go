package slack

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// stub serves one body per Web API method and records each request.
func stub(t *testing.T, answers map[string]string) (*AccountReader, string, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r)
		_, _ = w.Write([]byte(answers[r.URL.Path]))
	}))
	t.Cleanup(server.Close)
	return NewAccountReader(slackclient.NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))), server.URL, &seen
}

// The person comes from authed_user and the workspace from team. The
// top-level access_token is a bot token and is never used to read the person.
func TestAccountReader_SignIn(t *testing.T) {
	answers := map[string]string{
		"/oauth.v2.access": `{"ok":true,"access_token":"xoxb-bot","bot_user_id":"UBOT","team":{"id":"T1","name":"Example"},
			"authed_user":{"id":"u04abc","scope":"users:read","access_token":"xoxp-user","token_type":"user"}}`,
		"/users.info": `{"ok":true,"user":{"id":"U04ABC","team_id":"T1","name":"dana","real_name":"Dana Lee","profile":{"display_name":""}}}`,
	}
	reader, url, seen := stub(t, answers)
	ctx := context.Background()

	tok, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/oauth.v2.access", Code: "c"})
	if err != nil || tok != (integrations.OAuthToken{AccessToken: "xoxp-user", UserID: "u04abc", Organization: "T1"}) {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	// The id is stored in upper case, as events carry it.
	account, err := reader.Account(ctx, url, tok)
	if err != nil || account != (integrations.ExternalAccount{ID: "U04ABC", DisplayName: "Dana Lee", Organization: "T1"}) {
		t.Errorf("Account = %+v, %v", account, err)
	}
	info := (*seen)[len(*seen)-1]
	if info.URL.Query().Get("user") != "u04abc" || info.Header.Get("Authorization") != "Bearer xoxp-user" {
		t.Errorf("users.info read %q with %q, want the authed user with the user token", info.URL.Query().Get("user"), info.Header.Get("Authorization"))
	}

	// A response that grants only a bot token names no person.
	answers["/oauth.v2.access"] = `{"ok":true,"access_token":"xoxb-bot","team":{"id":"T1"}}`
	if _, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/oauth.v2.access", Code: "c"}); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("a grant with no authed user = %v, want ErrSignInRefused", err)
	}
	answers["/oauth.v2.access"] = `{"ok":false,"error":"invalid_code"}`
	if _, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/oauth.v2.access", Code: "c"}); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("a refused code = %v, want ErrSignInRefused", err)
	}
	answers["/users.info"] = `{"ok":false,"error":"missing_scope"}`
	if _, err := reader.Account(ctx, url, tok); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("a refused users.info = %v, want ErrSignInRefused", err)
	}
}

func TestAccountReader_VerifiedEmail(t *testing.T) {
	user := func(fields string) string {
		return `{"ok":true,"user":{"id":"U1","name":"dana","real_name":"Dana Lee",` + fields + `}}`
	}
	tests := []struct {
		name     string
		answer   string
		wantOK   bool
		wantName string
	}{
		{"a confirmed member", user(`"team_id":"T1","is_email_confirmed":true,"profile":{"email":"dana@example.org","display_name":"dana-l"}`), true, "dana-l"},
		{"an unconfirmed email", user(`"team_id":"T1","is_email_confirmed":false,"profile":{"email":"dana@example.org"}`), false, "Dana Lee"},
		{"a bot", user(`"team_id":"T1","is_bot":true,"is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), false, "Dana Lee"},
		{"a deactivated account", user(`"team_id":"T1","deleted":true,"is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), false, "Dana Lee"},
		{"another workspace", user(`"team_id":"T2","is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), false, "Dana Lee"},
		{"no email", user(`"team_id":"T1","is_email_confirmed":true,"profile":{}`), false, "Dana Lee"},
		{"an unknown user", `{"ok":false,"error":"user_not_found"}`, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader, url, _ := stub(t, map[string]string{"/users.info": tt.answer})
			email, name, ok, err := reader.VerifiedEmail(context.Background(), url, "xoxb-1", "T1", "U1")
			if err != nil || ok != tt.wantOK || name != tt.wantName || (ok && email != "dana@example.org") || (!ok && email != "") {
				t.Errorf("VerifiedEmail = %q, %q, %v, %v", email, name, ok, err)
			}
		})
	}
	// A call Slack refuses is an error, not an unmatched sender.
	reader, url, _ := stub(t, map[string]string{"/users.info": `{"ok":false,"error":"missing_scope"}`})
	if _, _, ok, err := reader.VerifiedEmail(context.Background(), url, "xoxb-1", "T1", "U1"); err == nil || ok {
		t.Errorf("a refused call = %v, %v, want an error", ok, err)
	}
}

func TestAccountReader_DisplayName(t *testing.T) {
	user := func(fields string) string {
		return `{"ok":true,"user":{"id":"U1","name":"dana"` + fields + `}}`
	}
	tests := []struct {
		name   string
		answer string
		want   string
	}{
		{"a display name", user(`,"real_name":"Dana Lee","profile":{"display_name":"dana-l"}`), "dana-l"},
		{"a real name only", user(`,"real_name":"Dana Lee"`), "Dana Lee"},
		{"a handle only", user(``), "dana"},
		{"an unknown user", `{"ok":false,"error":"user_not_found"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader, url, _ := stub(t, map[string]string{"/users.info": tt.answer})
			if got, err := reader.DisplayName(context.Background(), url, "xoxb-1", "T1", "U1"); err != nil || got != tt.want {
				t.Errorf("DisplayName = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
	reader, url, _ := stub(t, map[string]string{"/users.info": `{"ok":false,"error":"missing_scope"}`})
	if _, err := reader.DisplayName(context.Background(), url, "xoxb-1", "T1", "U1"); err == nil {
		t.Error("a refused call returned no error")
	}
}

// The matcher is found through the reader, as identity finds it.
var _ integrations.EmailMatcher = (*AccountReader)(nil)
var _ integrations.NameReader = (*AccountReader)(nil)
var _ integrations.AccountReader = (*AccountReader)(nil)
