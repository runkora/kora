// Package slack is the Slack integration: mention and direct message events,
// their adapter, account linking, tools through kora's Slack MCP server, a
// connection for the bot token when the integration declares one, and the
// feedback on a message that starts runs.
package slack

import (
	"cmp"
	"fmt"
	"regexp"

	"github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Provider is the value of Integration.spec.provider.
const Provider = "slack"

const (
	defaultAPI       = "https://slack.com/api"
	defaultAuthorize = "https://slack.com/oauth/v2/authorize"
	defaultToken     = "https://slack.com/api/oauth.v2.access"
)

var teamIDPattern = regexp.MustCompile(`^T[A-Z0-9]+$`)

func init() {
	d := definition{}
	integrations.Register(integrations.Definition{
		Provider: Provider, Validator: d, Events: d, Credentials: d, Tools: d, Accounts: d, Feedback: d,
	})
}

type definition struct{}

// Connection holds the bot token for kora's own components to mint. It serves
// no host: another workspace's connection never conflicts with it, and agent
// calls to slack.com never reach it. An integration with no bot token projects none.
func (definition) Connection(spec integrations.Spec) integrations.ConnectionSpec {
	if spec.Slack == nil || spec.Slack.BotTokenRef == nil {
		return integrations.ConnectionSpec{}
	}
	return integrations.ConnectionSpec{Adapter: connections.AdapterSlackBot, Secret: *spec.Slack.BotTokenRef}
}

func (definition) Validate(spec integrations.Spec) error {
	sl := spec.Slack
	switch {
	case sl == nil:
		return fmt.Errorf("%w: spec.slack is required", integrations.ErrInvalid)
	case !teamIDPattern.MatchString(sl.TeamID):
		return fmt.Errorf("%w: spec.slack.teamId must be the workspace id, such as T04E8R1LP", integrations.ErrInvalid)
	case spec.DisplayName == "":
		return fmt.Errorf("%w: spec.displayName must name the Slack workspace", integrations.ErrInvalid)
	case spec.EmailMatching && sl.BotTokenRef == nil:
		return fmt.Errorf("%w: spec.accountLinking.emailMatching needs spec.slack.botTokenRef", integrations.ErrInvalid)
	}
	return integrations.ValidateEndpoints(spec.Namespace, spec.Endpoints)
}

func (definition) Account(spec integrations.Spec) string {
	if spec.Slack == nil {
		return ""
	}
	return spec.Slack.TeamID
}

func (definition) TriggerProvider() string { return Provider }

func (definition) Adapter() integrations.EventAdapter { return &slackAdapter{} }

func (definition) SigningSecret(spec integrations.Spec) integrations.SecretKeyRef {
	return spec.Slack.SigningSecretRef
}

// DefaultEndpoint is kora's Slack MCP server. It needs the bot token, and it
// calls only slack.com, so an integration with its own API endpoint has none.
func (definition) DefaultEndpoint(spec integrations.Spec) string {
	if spec.Slack == nil || spec.Slack.BotTokenRef == nil || spec.Endpoints.API != "" {
		return ""
	}
	return spec.PlatformMCP
}

func (definition) MintsFromConnection() bool { return false }

// DefaultCredential is the bot token, sent to kora's Slack MCP server on each call.
func (definition) DefaultCredential(spec integrations.Spec) *integrations.SecretKeyRef {
	if spec.Slack == nil {
		return nil
	}
	return spec.Slack.BotTokenRef
}

func (definition) StaticHeaders(integrations.Spec) []integrations.Header { return nil }

// Server names the projected MCP server after the workspace's display name, which Validate requires.
func (definition) Server(spec integrations.Spec) (string, string) {
	workspace := spec.DisplayName
	return "Slack " + workspace, "Slack channels, threads and messages in the " + workspace + " workspace."
}

func (definition) OAuth(e integrations.Endpoints) integrations.OAuthConfig {
	return integrations.OAuthConfig{
		AuthorizeURL: cmp.Or(e.OAuthAuthorize, defaultAuthorize),
		TokenURL:     cmp.Or(e.OAuthToken, defaultToken),
		APIURL:       cmp.Or(e.API, defaultAPI),
		// users:read lets the user token read the person's name with users.info.
		Scopes:     []string{"users:read"},
		ScopeParam: "user_scope",
		// team limits the sign-in to the integration's workspace.
		OrganizationParam: "team",
	}
}
