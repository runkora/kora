// Package plane is the Plane integration: workspace webhook events and their
// adapter, an API key connection, Plane's MCP server and account linking
// through a Plane OAuth app.
//
// See docs/adr/2026-12-02-plane-integration.md.
package plane

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"

	"github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Provider is the value of Integration.spec.provider.
const Provider = "plane"

const (
	defaultAPI = "https://api.plane.so"
	// defaultWeb is Plane Cloud's web app. A self-hosted Plane serves its web
	// app and its API on one origin.
	defaultWeb = "https://app.plane.so"
	defaultMCP = "https://mcp.plane.so/http/api-key/mcp"
	// selfHostedMCPPath is where a self-hosted Commercial Edition serves the MCP server.
	selfHostedMCPPath = "/mcp/http/api-key/mcp"
	authorizePath     = "/auth/o/authorize-app/"
	tokenPath         = "/auth/o/token/"
	// workspaceHeader names the workspace on every call to Plane's MCP server.
	workspaceHeader = "x-workspace-slug"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func init() {
	d := definition{}
	integrations.Register(integrations.Definition{
		Provider: Provider, Validator: d, Events: d, Credentials: d, Tools: d, Accounts: d,
	})
}

type definition struct{}

func (definition) Validate(spec integrations.Spec) error {
	p := spec.Plane
	switch {
	case p == nil:
		return fmt.Errorf("%w: spec.plane is required", integrations.ErrInvalid)
	case !slugPattern.MatchString(p.WorkspaceSlug):
		return fmt.Errorf("%w: spec.plane.workspaceSlug must be the workspace slug from the Plane URL, such as my-team", integrations.ErrInvalid)
	case p.APITokenRef.Name == "" || p.APITokenRef.Key == "":
		return fmt.Errorf("%w: spec.plane.apiTokenRef needs a name and a key", integrations.ErrInvalid)
	case p.WebhookSecretRef.Name == "" || p.WebhookSecretRef.Key == "":
		return fmt.Errorf("%w: spec.plane.webhookSecretRef needs a name and a key", integrations.ErrInvalid)
	case spec.EmailMatching:
		return fmt.Errorf("%w: spec.accountLinking.emailMatching is not available for Plane", integrations.ErrInvalid)
	}
	if err := integrations.ValidateEndpoints(spec.Namespace, spec.Endpoints); err != nil {
		return err
	}
	if u, _ := url.Parse(spec.Endpoints.API); spec.Endpoints.API != "" && (u.Path != "" && u.Path != "/" || u.RawQuery != "") {
		return fmt.Errorf("%w: spec.endpoints.api must be the Plane origin, such as https://plane.example.org", integrations.ErrInvalid)
	}
	return nil
}

func (definition) Account(spec integrations.Spec) string {
	if spec.Plane == nil {
		return ""
	}
	return spec.Plane.WorkspaceSlug
}

func (definition) TriggerProvider() string { return Provider }

func (definition) Adapter() integrations.EventAdapter { return &planeAdapter{} }

func (definition) SigningSecret(spec integrations.Spec) integrations.SecretKeyRef {
	return spec.Plane.WebhookSecretRef
}

// SourceConfig gives the adapter the workspace's web URL to link work items
// to. A payload names the workspace by id only.
func (definition) SourceConfig(spec integrations.Spec) map[string]any {
	web := defaultWeb
	if spec.Endpoints.API != "" {
		web = apiOrigin(spec.Endpoints.API)
	}
	return map[string]any{workspaceURLKey: web + "/" + spec.Plane.WorkspaceSlug}
}

// Connection sends the workspace API token as X-API-Key to the Plane API host.
func (definition) Connection(spec integrations.Spec) integrations.ConnectionSpec {
	u, _ := url.Parse(apiOrigin(spec.Endpoints.API))
	return integrations.ConnectionSpec{
		Adapter:  connections.AdapterAPIKey,
		BaseHost: u.Hostname(),
		Config:   map[string]any{"headers": []map[string]any{{"name": "X-API-Key"}}},
		Secret:   spec.Plane.APITokenRef,
	}
}

// DefaultEndpoint is Plane Cloud's hosted MCP server, or the one a
// self-hosted Commercial Edition serves under /mcp on its own origin.
func (definition) DefaultEndpoint(spec integrations.Spec) string {
	if spec.Endpoints.API == "" {
		return defaultMCP
	}
	return apiOrigin(spec.Endpoints.API) + selfHostedMCPPath
}

func (definition) MintsFromConnection() bool { return false }

// DefaultCredential is the workspace API token, sent as Authorization: Bearer.
func (definition) DefaultCredential(spec integrations.Spec) *integrations.MCPCredential {
	if spec.Plane == nil {
		return nil
	}
	return &integrations.MCPCredential{Secret: spec.Plane.APITokenRef}
}

// StaticHeaders names the workspace, which Plane's MCP server requires on every call.
func (definition) StaticHeaders(spec integrations.Spec) []integrations.Header {
	if spec.Plane == nil {
		return nil
	}
	return []integrations.Header{{Name: workspaceHeader, Value: spec.Plane.WorkspaceSlug}}
}

// Server names the projected MCP server after the workspace's display name.
func (definition) Server(spec integrations.Spec) (string, string) {
	workspace := spec.DisplayName
	return "Plane " + workspace, "Plane work items, comments, cycles, modules and pages in the " + workspace + " workspace."
}

// OAuth is the sign-in of a Plane OAuth app. profile:read lets the user token
// read GET /api/v1/users/me/.
func (definition) OAuth(e integrations.Endpoints) integrations.OAuthConfig {
	origin := apiOrigin(e.API)
	return integrations.OAuthConfig{
		AuthorizeURL: cmp.Or(e.OAuthAuthorize, origin+authorizePath),
		TokenURL:     cmp.Or(e.OAuthToken, origin+tokenPath),
		APIURL:       origin,
		Scopes:       []string{"profile:read"},
	}
}

// apiOrigin is the scheme and host of the declared API endpoint, or Plane
// Cloud's API host. Validate refuses a declared endpoint with a path.
func apiOrigin(api string) string {
	u, err := url.Parse(api)
	if api == "" || err != nil {
		return defaultAPI
	}
	return u.Scheme + "://" + u.Host
}
