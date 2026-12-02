package plane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	planeclient "github.com/runkora/kora/backend/internal/platform/clients/plane"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// members has the shape of GET /api/v1/workspaces/{slug}/members/.
const members = `[{"id":"AAAA0000-0000-4000-8000-000000000001","display_name":"dana","first_name":"Dana","last_name":"Lee","email":"dana@example.org","role":20,"is_active":true,"is_bot":false},` +
	`{"id":"bbbb0000-0000-4000-8000-000000000002","display_name":"","first_name":"Sam","last_name":"Ortiz","role":15},` +
	`{"id":"dddd0000-0000-4000-8000-000000000004","display_name":"left","is_active":false,"is_bot":false},` +
	`{"id":"eeee0000-0000-4000-8000-000000000005","display_name":"kora-bot","is_active":true,"is_bot":true}]`

// stub answers each path with its body, 404 for any other, and records each request.
func stub(t *testing.T, answers map[string]string) (*AccountReader, string, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		seen = append(seen, r)
		body, ok := answers[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return NewAccountReader(planeclient.NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))), server.URL, &seen
}

func TestAccountReader_SignIn(t *testing.T) {
	answers := map[string]string{
		"/auth/o/token/":    `{"access_token":"pln_user","refresh_token":"r","expires_in":86400,"token_type":"Bearer"}`,
		"/api/v1/users/me/": `{"id":"AAAA0000-0000-4000-8000-000000000001","display_name":"dana","email":"dana@example.org"}`,
	}
	reader, url, seen := stub(t, answers)
	ctx := context.Background()
	tok, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/auth/o/token/", ClientID: "c", ClientSecret: "s", Code: "code-1", RedirectURI: "https://console.example/cb"})
	if err != nil || tok != (integrations.OAuthToken{AccessToken: "pln_user"}) {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	exchange := (*seen)[0]
	if exchange.Method != http.MethodPost || exchange.PostForm.Get("grant_type") != "authorization_code" || exchange.PostForm.Get("code") != "code-1" ||
		exchange.PostForm.Get("client_secret") != "s" || exchange.PostForm.Get("redirect_uri") != "https://console.example/cb" {
		t.Errorf("exchange = %s %v", exchange.Method, exchange.PostForm)
	}
	// The id is stored in lower case, as a sender's id is compared.
	account, err := reader.Account(ctx, url, tok)
	if err != nil || account != (integrations.ExternalAccount{ID: "aaaa0000-0000-4000-8000-000000000001", DisplayName: "dana"}) {
		t.Errorf("Account = %+v, %v", account, err)
	}
	if got := (*seen)[1].Header.Get("Authorization"); got != "Bearer pln_user" {
		t.Errorf("users/me read with %q, want the user token", got)
	}

	answers["/api/v1/users/me/"] = `{"display_name":"dana"}`
	if _, err := reader.Account(ctx, url, tok); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("an account with no id = %v, want ErrSignInRefused", err)
	}
	delete(answers, "/auth/o/token/")
	if _, err := reader.Exchange(ctx, integrations.CodeExchange{TokenURL: url + "/auth/o/token/", Code: "c"}); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("a refused code = %v, want ErrSignInRefused", err)
	}
}

func TestAccountReader_Members(t *testing.T) {
	reader, url, seen := stub(t, map[string]string{"/api/v1/workspaces/kora/members/": members})
	ctx := context.Background()
	tests := []struct {
		name       string
		user       string
		wantMember bool
		wantName   string
	}{
		{"a member with a display name", "aaaa0000-0000-4000-8000-000000000001", true, "dana"},
		{"a member with a full name only", "BBBB0000-0000-4000-8000-000000000002", true, "Sam Ortiz"},
		{"someone outside the workspace", "cccc0000-0000-4000-8000-000000000003", false, ""},
		// A deactivated member and a bot keep their names and cannot be linked.
		{"a deactivated member", "dddd0000-0000-4000-8000-000000000004", false, "left"},
		{"a bot", "eeee0000-0000-4000-8000-000000000005", false, "kora-bot"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			member, err := reader.IsMember(ctx, url, "plane_api_token", "kora", tt.user)
			if err != nil || member != tt.wantMember {
				t.Errorf("IsMember = %v, %v, want %v", member, err, tt.wantMember)
			}
			name, err := reader.DisplayName(ctx, url, "plane_api_token", "kora", tt.user)
			if err != nil || name != tt.wantName {
				t.Errorf("DisplayName = %q, %v, want %q", name, err, tt.wantName)
			}
		})
	}
	if got := (*seen)[0].Header.Get("X-API-Key"); got != "plane_api_token" {
		t.Errorf("members read with X-API-Key %q, want the workspace token", got)
	}
	// A workspace the token cannot read is an error, never a non-member.
	if _, err := reader.IsMember(ctx, url, "plane_api_token", "other", "x"); !errors.Is(err, planeclient.ErrNotFound) {
		t.Errorf("IsMember in another workspace = %v, want ErrNotFound", err)
	}
}

var (
	_ integrations.AccountReader = (*AccountReader)(nil)
	_ integrations.NameReader    = (*AccountReader)(nil)
	_ integrations.MemberChecker = (*AccountReader)(nil)
)
