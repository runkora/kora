package integrations

import (
	"context"
	"errors"
)

// ErrSignInRefused is returned by an AccountReader when the outside system
// refuses the code exchange or the account read.
var ErrSignInRefused = errors.New("the provider refused the sign-in")

// AccountReader completes the sign-in that Accounts describes. An integration
// package builds one around its typed client, and identity is its only caller.
type AccountReader interface {
	// Exchange trades the sign-in code for a token at the outside system.
	Exchange(ctx context.Context, exchange CodeExchange) (OAuthToken, error)
	// Account reads the signed-in account with the token response of the
	// code exchange.
	Account(ctx context.Context, apiURL string, token OAuthToken) (ExternalAccount, error)
}

// EmailMatcher is implemented by an AccountReader whose outside system reports
// a verified email for a sender.
type EmailMatcher interface {
	// VerifiedEmail returns the sender's display name and confirmed email.
	// ok is false, with no email, for a bot, a deactivated account, an account
	// outside the organization and an unconfirmed email.
	VerifiedEmail(ctx context.Context, apiURL, botToken, organization, externalUserID string) (email, displayName string, ok bool, err error)
}

// NameReader is implemented by an AccountReader whose events name a sender by
// id only, so the console can show a name for a sender no one has linked.
type NameReader interface {
	// DisplayName returns the sender's name, "" for an account the outside
	// system does not know. organization is the outside account the
	// integration connects.
	DisplayName(ctx context.Context, apiURL, botToken, organization, externalUserID string) (string, error)
}

// ObjectKeyReader is implemented by an AccountReader whose events name an
// outside object by id where its run source label shows a key.
type ObjectKeyReader interface {
	// ObjectKey returns the key of an object in organization, such as the
	// identifier of a project, read with the integration's bot token.
	ObjectKey(ctx context.Context, apiURL, botToken, organization, object string) (string, error)
}

// MemberChecker is implemented by an AccountReader whose sign-in does not
// report the outside account the person signed in to. Identity stores a link
// only for a member of the integration's outside account.
type MemberChecker interface {
	// IsMember reports whether the account belongs to organization, read
	// with the integration's bot token.
	IsMember(ctx context.Context, apiURL, botToken, organization, externalUserID string) (bool, error)
}

// CodeExchange is one sign-in code and the client that redeems it.
type CodeExchange struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	Code         string
	RedirectURI  string
}

// OAuthToken is the token response of a code exchange. It is never stored.
type OAuthToken struct {
	AccessToken string
	// UserID and Organization are the account the token response names,
	// when the outside system reports it there.
	UserID       string
	Organization string
}

// ExternalAccount is a person's account in the outside system.
type ExternalAccount struct {
	// ID is the stable user id. DisplayName is what the console shows.
	ID          string
	DisplayName string
	// Organization is the outside account the user signed in to, when the
	// outside system reports one.
	Organization string
}
