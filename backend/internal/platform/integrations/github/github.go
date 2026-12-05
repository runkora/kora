// Package github is the GitHub integration: webhook events and their adapter,
// a GitHub App connection, an MCP server and account linking.
package github

import (
	"cmp"
	"fmt"
	"regexp"

	"github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Provider is the value of Integration.spec.provider.
const Provider = "github"

// FeedbackPermissions are the GitHub App permissions run feedback writes with:
// check runs, and reactions on issues and pull requests. The egress gateway
// lets kora-triggers mint these and no others.
var FeedbackPermissions = map[string]string{"checks": "write", "issues": "write", "pull_requests": "write"}

const (
	defaultAPI       = "https://api.github.com"
	defaultAuthorize = "https://github.com/login/oauth/authorize"
	defaultToken     = "https://github.com/login/oauth/access_token"
	// Every toolset. Per-tool grants decide what an agent may call.
	defaultMCP = "https://api.githubcopilot.com/mcp/x/all"
)

var (
	appIDPattern = regexp.MustCompile(`^[0-9]+$`)
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$`)
)

func init() {
	d := definition{}
	integrations.Register(integrations.Definition{
		Provider: Provider, Validator: d, Events: d, Credentials: d, Tools: d, Accounts: d, Feedback: d,
	})
}

type definition struct{}

func (definition) Validate(spec integrations.Spec) error {
	gh := spec.GitHub
	switch {
	case gh == nil:
		return fmt.Errorf("%w: spec.github is required", integrations.ErrInvalid)
	case !appIDPattern.MatchString(gh.AppID):
		return fmt.Errorf("%w: spec.github.appId must be the numeric App ID", integrations.ErrInvalid)
	case gh.InstallationID <= 0:
		return fmt.Errorf("%w: spec.github.installationId must be a positive number", integrations.ErrInvalid)
	case !ownerPattern.MatchString(gh.Owner):
		return fmt.Errorf("%w: spec.github.owner must be a GitHub organization or user name", integrations.ErrInvalid)
	case spec.EmailMatching:
		return fmt.Errorf("%w: spec.accountLinking.emailMatching is not available for GitHub", integrations.ErrInvalid)
	}
	for name, level := range gh.Permissions {
		if level != "read" && level != "write" && level != "admin" {
			return fmt.Errorf("%w: spec.github.permissions.%s must be read, write or admin", integrations.ErrInvalid, name)
		}
	}
	return integrations.ValidateEndpoints(spec.Namespace, spec.Endpoints)
}

func (definition) Account(spec integrations.Spec) string {
	if spec.GitHub == nil {
		return ""
	}
	return spec.GitHub.Owner
}

func (definition) TriggerProvider() string { return Provider }

func (definition) Adapter() integrations.EventAdapter { return &githubAdapter{} }

func (definition) SigningSecret(spec integrations.Spec) integrations.SecretKeyRef {
	return spec.GitHub.WebhookSecretRef
}

// Connection is the github_app connection a standalone resource declares
// today. api_base_url is set only for a declared override.
func (definition) Connection(spec integrations.Spec) integrations.ConnectionSpec {
	gh := spec.GitHub
	config := map[string]any{
		"app_id":          gh.AppID,
		"installation_id": gh.InstallationID,
		"owner":           gh.Owner,
	}
	if len(gh.Permissions) > 0 {
		config["permissions"] = gh.Permissions
	}
	if spec.Endpoints.API != "" {
		config["api_base_url"] = spec.Endpoints.API
	}
	return integrations.ConnectionSpec{
		Adapter:  connections.AdapterGitHubApp,
		BaseHost: "github.com",
		Config:   config,
		Secret:   gh.PrivateKeyRef,
	}
}

// DefaultEndpoint is GitHub's hosted MCP server. It takes an installation
// token minted from the integration's connection. An integration with its own
// API endpoint has no default: its token is not one for GitHub's hosted server.
func (definition) DefaultEndpoint(spec integrations.Spec) string {
	if spec.Endpoints.API != "" {
		return ""
	}
	return defaultMCP
}

func (definition) MintsFromConnection() bool { return true }

// DefaultCredential is nil: the tool gateway mints the credential from the connection.
func (definition) DefaultCredential(integrations.Spec) *integrations.SecretKeyRef { return nil }

func (definition) StaticHeaders(integrations.Spec) []integrations.Header { return nil }

// Server names the projected MCP server after the GitHub owner the App is installed on.
func (definition) Server(spec integrations.Spec) (string, string) {
	owner := spec.GitHub.Owner
	return "GitHub " + owner, "GitHub repositories, issues, pull requests and Actions for " + owner + "."
}

func (definition) OAuth(e integrations.Endpoints) integrations.OAuthConfig {
	return integrations.OAuthConfig{
		AuthorizeURL: cmp.Or(e.OAuthAuthorize, defaultAuthorize),
		TokenURL:     cmp.Or(e.OAuthToken, defaultToken),
		APIURL:       cmp.Or(e.API, defaultAPI),
	}
}
