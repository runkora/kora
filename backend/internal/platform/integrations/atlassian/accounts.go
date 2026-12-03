package atlassian

import (
	"context"
	"errors"
	"fmt"

	atlassianclient "github.com/runkora/kora/backend/internal/platform/clients/atlassian"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// accountTypeHuman is the accountType of a person's Atlassian account.
const accountTypeHuman = "atlassian"

// AccountReader links an Atlassian account through the tenant's 3LO app, and
// checks the account's access to the site with the integration's key.
type AccountReader struct {
	client *atlassianclient.Client
}

// NewAccountReader returns the Atlassian account linking that calls Atlassian through client.
func NewAccountReader(client *atlassianclient.Client) *AccountReader {
	return &AccountReader{client: client}
}

// Exchange redeems the sign-in code for a user access token.
func (a *AccountReader) Exchange(ctx context.Context, x integrations.CodeExchange) (integrations.OAuthToken, error) {
	tok, err := a.client.ExchangeCode(ctx, x.TokenURL, x.ClientID, x.ClientSecret, x.Code, x.RedirectURI)
	if err != nil {
		return integrations.OAuthToken{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	}
	return integrations.OAuthToken{AccessToken: tok}, nil
}

// Account reads GET /me. The account_id is the accountId Jira payloads carry.
// An account that is not active is refused.
func (a *AccountReader) Account(ctx context.Context, apiURL string, token integrations.OAuthToken) (integrations.ExternalAccount, error) {
	me, err := a.client.CurrentUser(ctx, apiURL, token.AccessToken)
	switch {
	case err != nil:
		return integrations.ExternalAccount{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	case me.AccountID == "":
		return integrations.ExternalAccount{}, fmt.Errorf("%w: atlassian returned no account id", integrations.ErrSignInRefused)
	case me.AccountStatus != "active":
		return integrations.ExternalAccount{}, fmt.Errorf("%w: an inactive atlassian account cannot link", integrations.ErrSignInRefused)
	}
	return integrations.ExternalAccount{ID: me.AccountID, DisplayName: me.Name}, nil
}

// IsMember reports whether the account is an active person with a product
// role on the site whose cloudId is organization.
func (a *AccountReader) IsMember(ctx context.Context, apiURL, key, organization, externalUserID string) (bool, error) {
	user, err := a.client.JiraUser(ctx, apiURL, key, organization, externalUserID)
	switch {
	case errors.Is(err, atlassianclient.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("read jira user: %w", err)
	}
	return user.AccountID == externalUserID && user.Active && user.AccountType == accountTypeHuman && user.ApplicationRoles.Size > 0, nil
}
