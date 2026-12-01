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

// stub serves one body per Web API method.
func stub(t *testing.T, answers map[string]string) (*AccountReader, string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answers[r.URL.Path]))
	}))
	t.Cleanup(server.Close)
	return NewAccountReader(slackclient.NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))), server.URL
}

func TestAccountReader_SignIn(t *testing.T) {
	answers := map[string]string{
		"/openid.connect.token":    `{"ok":true,"access_token":"xoxp-1"}`,
		"/openid.connect.userInfo": `{"ok":true,"https://slack.com/user_id":"u04abc","https://slack.com/team_id":"T1","name":"Dana Lee"}`,
	}
	reader, url := stub(t, answers)
	ctx := context.Background()

	tok, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/openid.connect.token", Code: "c"})
	if err != nil || tok.AccessToken != "xoxp-1" {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	// The id is stored in upper case, as events carry it.
	account, err := reader.Account(ctx, url, tok)
	if err != nil || account != (integrations.ExternalAccount{ID: "U04ABC", DisplayName: "Dana Lee", Organization: "T1"}) {
		t.Errorf("Account = %+v, %v", account, err)
	}

	answers["/openid.connect.token"] = `{"ok":false,"error":"invalid_code"}`
	if _, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/openid.connect.token", Code: "c"}); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("a refused code = %v, want ErrSignInRefused", err)
	}
	answers["/openid.connect.userInfo"] = `{"ok":true}`
	if _, err := reader.Account(ctx, url, tok); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("an account with no id = %v, want ErrSignInRefused", err)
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
		{"no display name", user(`"team_id":"T1","is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), true, "Dana Lee"},
		{"an unconfirmed email", user(`"team_id":"T1","is_email_confirmed":false,"profile":{"email":"dana@example.org"}`), false, ""},
		{"a bot", user(`"team_id":"T1","is_bot":true,"is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), false, ""},
		{"a deactivated account", user(`"team_id":"T1","deleted":true,"is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), false, ""},
		{"another workspace", user(`"team_id":"T2","is_email_confirmed":true,"profile":{"email":"dana@example.org"}`), false, ""},
		{"no email", user(`"team_id":"T1","is_email_confirmed":true,"profile":{}`), false, ""},
		{"an unknown user", `{"ok":false,"error":"user_not_found"}`, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader, url := stub(t, map[string]string{"/users.info": tt.answer})
			email, name, ok, err := reader.VerifiedEmail(context.Background(), url, "xoxb-1", "T1", "U1")
			if err != nil || ok != tt.wantOK || name != tt.wantName || (ok && email != "dana@example.org") || (!ok && email != "") {
				t.Errorf("VerifiedEmail = %q, %q, %v, %v", email, name, ok, err)
			}
		})
	}
	// A call Slack refuses is an error, not an unmatched sender.
	reader, url := stub(t, map[string]string{"/users.info": `{"ok":false,"error":"missing_scope"}`})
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
			reader, url := stub(t, map[string]string{"/users.info": tt.answer})
			if got, err := reader.DisplayName(context.Background(), url, "xoxb-1", "U1"); err != nil || got != tt.want {
				t.Errorf("DisplayName = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
	reader, url := stub(t, map[string]string{"/users.info": `{"ok":false,"error":"missing_scope"}`})
	if _, err := reader.DisplayName(context.Background(), url, "xoxb-1", "U1"); err == nil {
		t.Error("a refused call returned no error")
	}
}

// The matcher is found through the reader, as identity finds it.
var _ integrations.EmailMatcher = (*AccountReader)(nil)
var _ integrations.NameReader = (*AccountReader)(nil)
var _ integrations.AccountReader = (*AccountReader)(nil)
