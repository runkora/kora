// Package gitlab is the GitLab integration: group webhook events and their
// adapter, an apikey connection for the REST API and git, GitLab's MCP server
// and account linking through a GitLab OAuth application.
//
// See docs/adr/2026-12-03-gitlab-integration.md.
package gitlab

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Provider is the value of Integration.spec.provider.
const Provider = "gitlab"

const (
	defaultAPI    = "https://gitlab.com"
	mcpPath       = "/api/v4/mcp"
	authorizePath = "/oauth/authorize"
	tokenPath     = "/oauth/token"
	// toolsetsHeader selects the toolsets GitLab's MCP server lists.
	toolsetsHeader = "X-Gitlab-Enabled-Mcp-Server-Toolsets"
	// gitBasicUser is the HTTP Basic user git requests carry. GitLab accepts
	// any user name with a personal access token as the password.
	gitBasicUser = "git"
	maxGroupPath = 255
)

// Verification modes of spec.gitlab.webhookVerification.
const (
	verificationSigning = "signing"
	verificationToken   = "token"
)

// defaultToolsets leaves out duo_agent_platform, whose tools start GitLab Duo
// sessions, the opt-in orbit toolset and the Ultimate-only toolsets.
var defaultToolsets = []string{"core", "merge_requests", "work_items", "repository", "ci"}

var (
	groupPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$`)
	toolsetPattern = regexp.MustCompile(`^[a-z_]+$`)
)

func init() {
	d := definition{}
	integrations.Register(integrations.Definition{
		Provider: Provider, Validator: d, Events: d, Credentials: d, Tools: d, Accounts: d,
	})
}

type definition struct{}

func (definition) Validate(spec integrations.Spec) error {
	if spec.GitLab == nil {
		return fmt.Errorf("%w: spec.gitlab is required", integrations.ErrInvalid)
	}
	if spec.EmailMatching {
		return fmt.Errorf("%w: spec.accountLinking.emailMatching is not available for GitLab", integrations.ErrInvalid)
	}
	if err := validateBlock(spec.GitLab); err != nil {
		return err
	}
	if err := integrations.ValidateEndpoints(spec.Namespace, spec.Endpoints); err != nil {
		return err
	}
	if u, _ := url.Parse(spec.Endpoints.API); spec.Endpoints.API != "" && (u.Path != "" && u.Path != "/" || u.RawQuery != "") {
		return fmt.Errorf("%w: spec.endpoints.api must be the GitLab origin, such as https://gitlab.example.org", integrations.ErrInvalid)
	}
	return nil
}

// validateBlock checks the gitlab block's group, Secret references, mode and toolsets.
func validateBlock(g *integrations.GitLabSpec) error {
	switch {
	case len(g.Group) > maxGroupPath || !groupPattern.MatchString(g.Group):
		return fmt.Errorf("%w: spec.gitlab.group must be the group's full path, such as example-org/platform", integrations.ErrInvalid)
	case g.TokenRef.Name == "" || g.TokenRef.Key == "":
		return fmt.Errorf("%w: spec.gitlab.tokenRef needs a name and a key", integrations.ErrInvalid)
	case g.WebhookSecretRef.Name == "" || g.WebhookSecretRef.Key == "":
		return fmt.Errorf("%w: spec.gitlab.webhookSecretRef needs a name and a key", integrations.ErrInvalid)
	case g.WebhookVerification != "" && g.WebhookVerification != verificationSigning && g.WebhookVerification != verificationToken:
		return fmt.Errorf("%w: spec.gitlab.webhookVerification must be signing or token", integrations.ErrInvalid)
	}
	for _, ts := range g.MCPToolsets {
		if !toolsetPattern.MatchString(ts) {
			return fmt.Errorf("%w: spec.gitlab.mcpToolsets holds %q, and a toolset name is lower-case letters and underscores", integrations.ErrInvalid, ts)
		}
	}
	return nil
}

func (definition) Account(spec integrations.Spec) string {
	if spec.GitLab == nil {
		return ""
	}
	return spec.GitLab.Group
}

func (definition) TriggerProvider() string { return Provider }

func (definition) Adapter() integrations.EventAdapter { return &gitlabAdapter{} }

func (definition) SigningSecret(spec integrations.Spec) integrations.SecretKeyRef {
	return spec.GitLab.WebhookSecretRef
}

// SourceConfig gives the adapter the group deliveries must come from and the
// verification mode.
func (definition) SourceConfig(spec integrations.Spec) map[string]any {
	return map[string]any{
		groupKey:        spec.GitLab.Group,
		verificationKey: cmp.Or(spec.GitLab.WebhookVerification, verificationSigning),
	}
}

// Connection sends the token as a bearer to the REST API and as the HTTP
// Basic password on git requests, to the GitLab host.
func (definition) Connection(spec integrations.Spec) integrations.ConnectionSpec {
	u, _ := url.Parse(apiOrigin(spec.Endpoints.API))
	return integrations.ConnectionSpec{
		Adapter:  connections.AdapterAPIKey,
		BaseHost: u.Hostname(),
		Config:   map[string]any{"gitBasicUser": gitBasicUser},
		Secret:   spec.GitLab.TokenRef,
	}
}

// DefaultEndpoint is the MCP server GitLab serves on the API origin.
func (definition) DefaultEndpoint(spec integrations.Spec) string {
	return apiOrigin(spec.Endpoints.API) + mcpPath
}

func (definition) MintsFromConnection() bool { return false }

// DefaultCredential is the group service account's token, sent as Authorization: Bearer.
func (definition) DefaultCredential(spec integrations.Spec) *integrations.SecretKeyRef {
	if spec.GitLab == nil {
		return nil
	}
	return &spec.GitLab.TokenRef
}

// StaticHeaders selects the declared MCP toolsets, or the default ones.
func (definition) StaticHeaders(spec integrations.Spec) []integrations.Header {
	if spec.GitLab == nil {
		return nil
	}
	toolsets := spec.GitLab.MCPToolsets
	if len(toolsets) == 0 {
		toolsets = defaultToolsets
	}
	return []integrations.Header{{Name: toolsetsHeader, Value: strings.Join(toolsets, ",")}}
}

// Server names the projected MCP server after the group.
func (definition) Server(spec integrations.Spec) (string, string) {
	group := spec.DisplayName
	return "GitLab " + group, "GitLab projects, merge requests, issues and pipelines in the " + group + " group."
}

// OAuth is the sign-in of a GitLab OAuth application. read_user lets the user
// token read GET /api/v4/user.
func (definition) OAuth(e integrations.Endpoints) integrations.OAuthConfig {
	origin := apiOrigin(e.API)
	return integrations.OAuthConfig{
		AuthorizeURL: cmp.Or(e.OAuthAuthorize, origin+authorizePath),
		TokenURL:     cmp.Or(e.OAuthToken, origin+tokenPath),
		APIURL:       origin,
		Scopes:       []string{"read_user"},
	}
}

// apiOrigin is the scheme and host of the declared API endpoint, or
// GitLab.com. Validate refuses a declared endpoint with a path.
func apiOrigin(api string) string {
	u, err := url.Parse(api)
	if api == "" || err != nil {
		return defaultAPI
	}
	return u.Scheme + "://" + u.Host
}
