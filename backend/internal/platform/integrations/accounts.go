package integrations

import (
	"context"
	"errors"
)

// ErrSignInRefused is returned by an AccountReader when the outside system
// refuses the code exchange or the account read.
var ErrSignInRefused = errors.New("the outside system refused the sign-in")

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
	// VerifiedEmail returns the sender's confirmed email and display name.
	// ok is false for a bot, a deactivated account, an account outside the
	// organization and an unconfirmed email.
	VerifiedEmail(ctx context.Context, apiURL, botToken, organization, externalUserID string) (email, displayName string, ok bool, err error)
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
