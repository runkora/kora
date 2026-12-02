package gitlab

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	gitlabclient "github.com/runkora/kora/backend/internal/platform/clients/gitlab"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// stateActive is the state of a GitLab user who is not blocked or deactivated.
const stateActive = "active"

// AccountReader links a GitLab account through a GitLab OAuth application,
// and checks group membership with the integration's token.
type AccountReader struct {
	client *gitlabclient.Client
}

// NewAccountReader returns the GitLab account linking that calls GitLab through client.
func NewAccountReader(client *gitlabclient.Client) *AccountReader {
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

// Account reads GET /api/v4/user. The numeric id is the user id a webhook
// payload carries. A bot and a blocked or deactivated account are refused.
func (a *AccountReader) Account(ctx context.Context, apiURL string, token integrations.OAuthToken) (integrations.ExternalAccount, error) {
	user, err := a.client.CurrentUser(ctx, apiURL, token.AccessToken)
	switch {
	case err != nil:
		return integrations.ExternalAccount{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	case user.ID <= 0:
		return integrations.ExternalAccount{}, fmt.Errorf("%w: gitlab returned no user id", integrations.ErrSignInRefused)
	case user.Bot || user.State != stateActive:
		return integrations.ExternalAccount{}, fmt.Errorf("%w: a bot or an inactive gitlab account cannot link", integrations.ErrSignInRefused)
	}
	return integrations.ExternalAccount{ID: strconv.FormatInt(user.ID, 10), DisplayName: user.Username}, nil
}

// IsMember reports whether the user is an active member of the group,
// directly or through a parent group. GitLab's member read carries no bot
// flag, so Account refuses a bot at sign-in.
func (a *AccountReader) IsMember(ctx context.Context, apiURL, token, group, externalUserID string) (bool, error) {
	id, err := strconv.ParseInt(externalUserID, 10, 64)
	if err != nil || id <= 0 {
		return false, nil
	}
	member, err := a.client.GroupMember(ctx, apiURL, token, group, id)
	switch {
	case errors.Is(err, gitlabclient.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("read gitlab group member: %w", err)
	}
	return member.State == stateActive && (member.MembershipState == "" || member.MembershipState == stateActive), nil
}
