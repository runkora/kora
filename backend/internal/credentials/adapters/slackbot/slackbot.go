// Package slackbot implements the credential adapter for a Slack
// integration's connection. It returns the integration's bot token to kora's
// own components through the egress gateway's mint endpoint, and refuses every
// agent request: an agent reaches Slack only through the Slack MCP server. See
// docs/adr/2026-12-05-integration-feedback.md, section 7.
package slackbot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/runkora/kora/backend/internal/credentials"
	platformconns "github.com/runkora/kora/backend/internal/platform/connections"
)

// ErrEmptySecret is returned when the mounted bot token is blank.
var ErrEmptySecret = errors.New("slack bot token is empty")

// errNoAgentMint is returned by Mint, which the broker never reaches because
// Classify refuses every request.
var errNoAgentMint = errors.New("a slack_bot connection serves no agent request")

// Adapter reads the bot token mounted for a slack_bot connection.
type Adapter struct {
	secrets credentials.SecretResolver
}

// New constructs an Adapter backed by the given secret resolver.
func New(secrets credentials.SecretResolver) *Adapter {
	return &Adapter{secrets: secrets}
}

// Type reports the adapter type served.
func (a *Adapter) Type() credentials.AdapterType { return credentials.AdapterSlackBot }

// Actions is empty: the connection has no grantable action.
func (a *Adapter) Actions() []credentials.ActionDeclaration {
	return credentials.DeclaredActions(platformconns.AdapterSlackBot)
}

// Open binds the adapter to one connection. The connection takes no config.
func (a *Adapter) Open(conn credentials.Connection) (credentials.Connector, error) {
	return &connector{secrets: a.secrets, secretRef: conn.SecretRef}, nil
}

type connector struct {
	secrets   credentials.SecretResolver
	secretRef string
}

// Classify refuses every agent request.
func (c *connector) Classify(*http.Request) (credentials.Classification, error) {
	return credentials.Classification{}, credentials.ErrUnsupportedAction
}

// Mint refuses: no agent request is ever classified for this connection.
func (c *connector) Mint(context.Context, credentials.CallerIdentity) (credentials.Credential, error) {
	return credentials.Credential{}, errNoAgentMint
}

// MintStandalone returns the bot token with no expiry. A bot token cannot be
// narrowed, so requested permissions are ignored and the bot's own Slack
// scopes bound what it can do. The token is never logged.
func (c *connector) MintStandalone(ctx context.Context, _ map[string]string) (credentials.Credential, error) {
	tok, err := c.secrets.Resolve(ctx, c.secretRef)
	if err != nil {
		return credentials.Credential{}, fmt.Errorf("resolve slack bot token: %w", err)
	}
	token := strings.TrimSpace(string(tok))
	if token == "" {
		return credentials.Credential{}, ErrEmptySecret
	}
	return credentials.Credential{Token: token}, nil
}
