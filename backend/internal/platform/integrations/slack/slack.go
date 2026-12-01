// Package slack is the Slack integration: mention and direct message events,
// their adapter and account linking. It ships no MCP endpoint and no connection.
package slack

import (
	"cmp"
	"fmt"
	"regexp"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Provider is the value of Integration.spec.provider.
const Provider = "slack"

const (
	defaultAPI       = "https://slack.com/api"
	defaultAuthorize = "https://slack.com/openid/connect/authorize"
	defaultToken     = "https://slack.com/api/openid.connect.token"
)

var teamIDPattern = regexp.MustCompile(`^T[A-Z0-9]+$`)

func init() {
	d := definition{}
	integrations.Register(integrations.Definition{
		Provider: Provider, Validator: d, Events: d, Tools: d, Accounts: d,
	})
}

type definition struct{}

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

// DefaultEndpoint is empty: Slack tools come from the endpoint the resource declares.
func (definition) DefaultEndpoint(integrations.Spec) string { return "" }

func (definition) MintsFromConnection() bool { return false }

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
		Scopes:       []string{"openid", "profile"},
		// team limits the sign-in to the integration's workspace.
		OrganizationParam: "team",
	}
}
