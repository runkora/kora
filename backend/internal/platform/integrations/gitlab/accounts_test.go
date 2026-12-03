package gitlab

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gitlabclient "github.com/runkora/kora/backend/internal/platform/clients/gitlab"
	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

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
	return NewAccountReader(gitlabclient.NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))), server.URL, &seen
}

func TestAccountReader_SignIn(t *testing.T) {
	reader, url, seen := stub(t, map[string]string{
		"/oauth/token": `{"access_token":"user-token","token_type":"Bearer"}`,
		"/api/v4/user": `{"id":42,"username":"dana","state":"active","bot":false}`,
	})
	ctx := context.Background()
	tok, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/oauth/token", ClientID: "c", ClientSecret: "s", Code: "code-1", RedirectURI: "https://console.example/cb"})
	if err != nil || tok.AccessToken != "user-token" {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	if ex := (*seen)[0]; ex.PostForm.Get("grant_type") != "authorization_code" || ex.PostForm.Get("code") != "code-1" || ex.PostForm.Get("client_secret") != "s" {
		t.Errorf("exchange form = %v", ex.PostForm)
	}
	account, err := reader.Account(ctx, url, tok)
	if err != nil || account != (integrations.ExternalAccount{ID: "42", DisplayName: "dana"}) {
		t.Errorf("Account = %+v, %v", account, err)
	}
	if got := (*seen)[1].Header.Get("Authorization"); got != "Bearer user-token" {
		t.Errorf("user read Authorization = %q", got)
	}
}

func TestAccountReader_RefusesBotsAndBlockedUsers(t *testing.T) {
	for _, user := range []string{
		`{"id":42,"username":"svc","state":"active","bot":true}`,
		`{"id":42,"username":"dana","state":"blocked","bot":false}`,
		`{"username":"dana","state":"active"}`,
	} {
		reader, url, _ := stub(t, map[string]string{"/api/v4/user": user})
		if _, err := reader.Account(context.Background(), url, integrations.OAuthToken{AccessToken: "t"}); !errors.Is(err, integrations.ErrSignInRefused) {
			t.Errorf("Account(%s) = %v, want ErrSignInRefused", user, err)
		}
	}
}

func TestAccountReader_IsMember(t *testing.T) {
	reader, url, seen := stub(t, map[string]string{
		"/api/v4/groups/example-org%2Fplatform/members/all/42": `{"id":42,"username":"dana","state":"active"}`,
		"/api/v4/groups/example-org%2Fplatform/members/all/43": `{"id":43,"username":"left","state":"blocked"}`,
		"/api/v4/groups/example-org%2Fplatform/members/all/45": `{"id":45,"username":"waiting","state":"active","membership_state":"awaiting"}`,
	})
	ctx := context.Background()
	for id, want := range map[string]bool{"42": true, "43": false, "44": false, "45": false, "not-a-number": false} {
		got, err := reader.IsMember(ctx, url, "group-token", "example-org/platform", id)
		if err != nil || got != want {
			t.Errorf("IsMember(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
	if got := (*seen)[0].Header.Get("Authorization"); got != "Bearer group-token" {
		t.Errorf("member read Authorization = %q", got)
	}
}

// A failed member read refuses the sign-in.
func TestAccountReader_IsMemberFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	t.Cleanup(server.Close)
	reader := NewAccountReader(gitlabclient.NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second)))
	if _, err := reader.IsMember(context.Background(), server.URL, "t", "example-org", "42"); err == nil {
		t.Error("IsMember on a 403 returned no error")
	}
}
