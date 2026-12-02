package plane

import (
	"context"
	"fmt"
	"strings"

	planeclient "github.com/runkora/kora/backend/internal/platform/clients/plane"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// AccountReader links a Plane account through a Plane OAuth app, and reads
// workspace members with the integration's workspace API token.
type AccountReader struct {
	client *planeclient.Client
}

// NewAccountReader returns the Plane account linking that calls Plane through client.
func NewAccountReader(client *planeclient.Client) *AccountReader {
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

// Account reads GET /api/v1/users/me/. The id is the user id a webhook
// payload carries. The response names no workspace: identity checks
// membership with IsMember.
func (a *AccountReader) Account(ctx context.Context, apiURL string, token integrations.OAuthToken) (integrations.ExternalAccount, error) {
	user, err := a.client.CurrentUser(ctx, apiURL, token.AccessToken)
	if err != nil {
		return integrations.ExternalAccount{}, fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	}
	if user.ID == "" {
		return integrations.ExternalAccount{}, fmt.Errorf("%w: plane returned no user id", integrations.ErrSignInRefused)
	}
	return integrations.ExternalAccount{ID: strings.ToLower(user.ID), DisplayName: nameOf(user)}, nil
}

// IsMember reports whether the user is an active, human member of the workspace.
func (a *AccountReader) IsMember(ctx context.Context, apiURL, apiToken, workspace, externalUserID string) (bool, error) {
	m, ok, err := a.member(ctx, apiURL, apiToken, workspace, externalUserID)
	return ok && !m.IsBot && (m.IsActive == nil || *m.IsActive), err
}

// DisplayName reads the member's name from the workspace members.
func (a *AccountReader) DisplayName(ctx context.Context, apiURL, apiToken, workspace, externalUserID string) (string, error) {
	user, _, err := a.member(ctx, apiURL, apiToken, workspace, externalUserID)
	return nameOf(user), err
}

// ObjectKey reads the identifier of the project object names.
func (a *AccountReader) ObjectKey(ctx context.Context, apiURL, apiToken, workspace, object string) (string, error) {
	identifier, err := a.client.ProjectIdentifier(ctx, apiURL, apiToken, workspace, object)
	if err != nil {
		return "", fmt.Errorf("read plane project: %w", err)
	}
	return identifier, nil
}

// member finds one user among the workspace members. Plane has no read of a
// single member by user id.
func (a *AccountReader) member(ctx context.Context, apiURL, apiToken, workspace, externalUserID string) (planeclient.User, bool, error) {
	members, err := a.client.WorkspaceMembers(ctx, apiURL, apiToken, workspace)
	if err != nil {
		return planeclient.User{}, false, fmt.Errorf("read plane workspace members: %w", err)
	}
	for _, m := range members {
		if strings.EqualFold(m.ID, externalUserID) {
			return m, true, nil
		}
	}
	return planeclient.User{}, false, nil
}

// nameOf is the member's display name, else their full name.
func nameOf(u planeclient.User) string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}
