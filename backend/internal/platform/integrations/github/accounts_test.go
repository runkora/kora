package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestAccountReader_SignIn(t *testing.T) {
	answers := map[string]string{
		"/login/oauth/access_token": `{"access_token":"ghu_1"}`,
		"/user":                     `{"id":583231,"login":"dana-lee"}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answers[r.URL.Path]))
	}))
	defer server.Close()
	var reader integrations.AccountReader = NewAccountReader(ghclient.NewClient("", logging.NewLogger()))
	ctx := context.Background()
	exchange := integrations.CodeExchange{TokenURL: server.URL + "/login/oauth/access_token", Code: "c"}

	tok, err := reader.Exchange(ctx, exchange)
	if err != nil || tok.AccessToken != "ghu_1" {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	// The id is the numeric user id, which a rename does not change.
	account, err := reader.Account(ctx, server.URL, tok)
	if err != nil || account != (integrations.ExternalAccount{ID: "583231", DisplayName: "dana-lee"}) {
		t.Errorf("Account = %+v, %v", account, err)
	}

	answers["/login/oauth/access_token"] = `{"error":"bad_verification_code"}`
	if _, err := reader.Exchange(ctx, exchange); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("a refused code = %v, want ErrSignInRefused", err)
	}
	answers["/user"] = `{}`
	if _, err := reader.Account(ctx, server.URL, tok); !errors.Is(err, integrations.ErrSignInRefused) {
		t.Errorf("an account with no id = %v, want ErrSignInRefused", err)
	}
	// GitHub reports no verified email for a sender.
	if _, ok := reader.(integrations.EmailMatcher); ok {
		t.Error("the GitHub reader matches by email")
	}
}
