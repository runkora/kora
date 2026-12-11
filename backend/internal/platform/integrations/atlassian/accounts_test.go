package atlassian

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	atlassianclient "github.com/runkora/kora/backend/internal/platform/clients/atlassian"
	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const cloudID = "0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11"

// stub answers each escaped path with its body, 404 for any other, and records each request.
func stub(t *testing.T, answers map[string]string) (*AccountReader, string, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		seen = append(seen, r)
		body, ok := answers[r.URL.EscapedPath()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return NewAccountReader(atlassianclient.NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))), server.URL, &seen
}

func TestAccountReader_SignIn(t *testing.T) {
	reader, url, seen := stub(t, map[string]string{
		"/oauth/token": `{"access_token":"user-token","token_type":"Bearer"}`,
		"/me":          `{"account_id":"712020:aa","name":"Dana Lee","account_status":"active"}`,
	})
	ctx := context.Background()
	tok, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/oauth/token", ClientID: "c", ClientSecret: "s", Code: "code-1", RedirectURI: "https://console.example/cb"})
	if err != nil || tok.AccessToken != "user-token" {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	account, err := reader.Account(ctx, url, tok)
	if err != nil || account != (integrations.ExternalAccount{ID: "712020:aa", DisplayName: "Dana Lee"}) {
		t.Errorf("Account = %+v, %v", account, err)
	}
	if got := (*seen)[1].Header.Get("Authorization"); got != "Bearer user-token" {
		t.Errorf("me authorization = %q", got)
	}
}

func TestAccountReader_AccountRefused(t *testing.T) {
	for name, me := range map[string]string{
		"inactive":      `{"account_id":"712020:aa","account_status":"inactive"}`,
		"no account id": `{"account_id":"","account_status":"active"}`,
	} {
		reader, url, _ := stub(t, map[string]string{"/me": me})
		if _, err := reader.Account(context.Background(), url, integrations.OAuthToken{AccessToken: "t"}); !errors.Is(err, integrations.ErrSignInRefused) {
			t.Errorf("%s: Account = %v, want ErrSignInRefused", name, err)
		}
	}
}

func TestAccountReader_IsMember(t *testing.T) {
	path := "/ex/jira/" + cloudID + "/rest/api/3/user"
	tests := []struct {
		name, body string
		want       bool
	}{
		{"person with a product role", `{"accountId":"712020:aa","accountType":"atlassian","active":true,"applicationRoles":{"size":1}}`, true},
		{"person without product access", `{"accountId":"712020:aa","accountType":"atlassian","active":true,"applicationRoles":{"size":0}}`, false},
		{"deactivated person", `{"accountId":"712020:aa","accountType":"atlassian","active":false,"applicationRoles":{"size":1}}`, false},
		{"app account", `{"accountId":"712020:aa","accountType":"app","active":true,"applicationRoles":{"size":1}}`, false},
		{"customer account", `{"accountId":"712020:aa","accountType":"customer","active":true,"applicationRoles":{"size":1}}`, false},
		{"another account", `{"accountId":"712020:bb","accountType":"atlassian","active":true,"applicationRoles":{"size":1}}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reader, url, seen := stub(t, map[string]string{path: tc.body})
			got, err := reader.IsMember(context.Background(), url, "sa-key", cloudID, "712020:aa")
			if err != nil || got != tc.want {
				t.Errorf("IsMember = %v, %v, want %v", got, err, tc.want)
			}
			req := (*seen)[0]
			if req.URL.Query().Get("accountId") != "712020:aa" || req.URL.Query().Get("expand") != "applicationRoles" || req.Header.Get("Authorization") != "Bearer sa-key" {
				t.Errorf("request = %s %v", req.URL, req.Header)
			}
		})
	}
	reader, url, _ := stub(t, nil)
	if got, err := reader.IsMember(context.Background(), url, "sa-key", cloudID, "712020:aa"); got || err != nil {
		t.Errorf("unknown account IsMember = %v, %v", got, err)
	}
	// A failed read other than a 404 refuses the sign-in.
	reader, url, _ = stub(t, map[string]string{"/ex/jira/" + cloudID + "/rest/api/3/user": `not json`})
	if got, err := reader.IsMember(context.Background(), url, "sa-key", cloudID, "712020:aa"); got || err == nil {
		t.Errorf("failed read IsMember = %v, %v, want an error", got, err)
	}
}
