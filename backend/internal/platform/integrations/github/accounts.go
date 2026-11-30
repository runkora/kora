package github

import (
	"context"
	"fmt"
	"strconv"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// AccountReader links a GitHub account through the GitHub App's web sign-in.
type AccountReader struct {
	client *ghclient.Client
}

// NewAccountReader returns the GitHub account linking that calls GitHub through client.
func NewAccountReader(client *ghclient.Client) *AccountReader {
	return &AccountReader{client: client}
}

// Exchange redeems the sign-in code for a user access token.
func (a *AccountReader) Exchange(ctx context.Context, x integrations.CodeExchange) (integrations.OAuthToken, error) {
	tok, err := a.client.ExchangeOAuthCode(ctx, x.TokenURL, x.ClientID, x.ClientSecret, x.Code, x.RedirectURI)
	if err != nil {
		return integrations.OAuthToken{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	}
	return integrations.OAuthToken{AccessToken: tok}, nil
}

// Account reads GET /user. The id is the numeric user id, which a webhook's
// sender carries and a rename does not change.
func (a *AccountReader) Account(ctx context.Context, apiURL string, token integrations.OAuthToken) (integrations.ExternalAccount, error) {
	user, err := a.client.GetAuthenticatedUser(ctx, apiURL, token.AccessToken)
	if err != nil {
		return integrations.ExternalAccount{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	}
	if user.ID == 0 {
		return integrations.ExternalAccount{}, fmt.Errorf("%w: github returned no user id", integrations.ErrSignInRefused)
	}
	return integrations.ExternalAccount{ID: strconv.FormatInt(user.ID, 10), DisplayName: user.Login}, nil
}
