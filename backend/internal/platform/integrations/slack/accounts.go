package slack

import (
	"context"
	"errors"
	"fmt"
	"strings"

	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// AccountReader links a Slack account through Slack's OAuth v2 flow and
// matches a sender by the email Slack has confirmed.
type AccountReader struct {
	client *slackclient.Client
}

// NewAccountReader returns the Slack account linking that calls Slack through client.
func NewAccountReader(client *slackclient.Client) *AccountReader {
	return &AccountReader{client: client}
}

// Exchange redeems the sign-in code at oauth.v2.access. The person is
// authed_user.id and the workspace team.id.
func (a *AccountReader) Exchange(ctx context.Context, x integrations.CodeExchange) (integrations.OAuthToken, error) {
	grant, err := a.client.OAuthV2Access(ctx, x.TokenURL, x.ClientID, x.ClientSecret, x.Code, x.RedirectURI)
	if err != nil {
		return integrations.OAuthToken{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	}
	if grant.AccessToken == "" || grant.UserID == "" || grant.TeamID == "" {
		return integrations.OAuthToken{}, fmt.Errorf("%w: slack returned no user token, user id or team id", integrations.ErrSignInRefused)
	}
	return integrations.OAuthToken{AccessToken: grant.AccessToken, UserID: grant.UserID, Organization: grant.TeamID}, nil
}

// Account reads the person's name with users.info and the user token. The id
// is the Slack user id an event carries, in upper case.
func (a *AccountReader) Account(ctx context.Context, apiURL string, token integrations.OAuthToken) (integrations.ExternalAccount, error) {
	user, err := a.client.UsersInfo(ctx, apiURL, token.AccessToken, token.UserID)
	if err != nil {
		return integrations.ExternalAccount{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	}
	return integrations.ExternalAccount{ID: strings.ToUpper(token.UserID), DisplayName: nameOf(user), Organization: token.Organization}, nil
}

// VerifiedEmail reads users.info with the bot token, which needs the scopes
// users:read and users:read.email.
func (a *AccountReader) VerifiedEmail(ctx context.Context, apiURL, botToken, organization, externalUserID string) (email, displayName string, ok bool, err error) {
	user, err := a.client.UsersInfo(ctx, apiURL, botToken, externalUserID)
	if errors.Is(err, slackclient.ErrUserNotFound) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("read slack user: %w", err)
	}
	if user.IsBot || user.Deleted || !user.IsEmailConfirmed || user.Profile.Email == "" || user.TeamID != organization {
		return "", nameOf(user), false, nil
	}
	return user.Profile.Email, nameOf(user), true, nil
}

// DisplayName reads users.info with the bot token, which needs the scope users:read.
func (a *AccountReader) DisplayName(ctx context.Context, apiURL, botToken, _, externalUserID string) (string, error) {
	user, err := a.client.UsersInfo(ctx, apiURL, botToken, externalUserID)
	if errors.Is(err, slackclient.ErrUserNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read slack user: %w", err)
	}
	return nameOf(user), nil
}

// nameOf is the name Slack shows for a member: the display name, else the real name, else the handle.
func nameOf(user slackclient.User) string {
	for _, name := range []string{user.Profile.DisplayName, user.RealName, user.Name} {
		if name != "" {
			return name
		}
	}
	return ""
}
