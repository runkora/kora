// Package atlassian is the Atlassian Cloud integration: Jira admin webhook
// events and their adapter, an apikey connection to api.atlassian.com, the
// Rovo MCP server and account linking through the tenant's 3LO app.
//
// See docs/adr/2026-12-03-atlassian-integration.md.
package atlassian

import (
	"fmt"
	"regexp"

	"github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Provider is the value of Integration.spec.provider.
const Provider = "atlassian"

const (
	apiHost = "api.atlassian.com"
	apiURL  = "https://" + apiHost
	// mcpEndpoint lists every tool flat. The plain endpoint lists meta tools
	// that run any other tool, which a per-tool grant cannot narrow.
	mcpEndpoint  = "https://mcp.atlassian.com/v2/mcp?tools=all"
	authorizeURL = "https://auth.atlassian.com/authorize"
	tokenURL     = "https://auth.atlassian.com/oauth/token"
	maxSite      = 253
)

var (
	sitePattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	cloudIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func init() {
	d := definition{}
	integrations.Register(integrations.Definition{
		Provider: Provider, Validator: d, Events: d, Credentials: d, Tools: d, Accounts: d, Referencer: d,
	})
}

type definition struct{}

func (definition) Validate(spec integrations.Spec) error {
	a := spec.Atlassian
	switch {
	case a == nil:
		return fmt.Errorf("%w: spec.atlassian is required", integrations.ErrInvalid)
	case spec.EmailMatching:
		return fmt.Errorf("%w: spec.accountLinking.emailMatching is not available for Atlassian", integrations.ErrInvalid)
	case len(a.Site) > maxSite || !sitePattern.MatchString(a.Site):
		return fmt.Errorf("%w: spec.atlassian.site must be the site's host, such as example-org.atlassian.net", integrations.ErrInvalid)
	case !cloudIDPattern.MatchString(a.CloudID):
		return fmt.Errorf("%w: spec.atlassian.cloudId must be the site's cloud id, a lower-case UUID", integrations.ErrInvalid)
	case a.APIKeyRef.Name == "" || a.APIKeyRef.Key == "":
		return fmt.Errorf("%w: spec.atlassian.apiKeyRef needs a name and a key", integrations.ErrInvalid)
	case a.WebhookSecretRef.Name == "" || a.WebhookSecretRef.Key == "":
		return fmt.Errorf("%w: spec.atlassian.webhookSecretRef needs a name and a key", integrations.ErrInvalid)
	case spec.Endpoints.API != "" || spec.Endpoints.OAuthAuthorize != "" || spec.Endpoints.OAuthToken != "":
		return fmt.Errorf("%w: an Atlassian Cloud integration takes only spec.endpoints.mcp", integrations.ErrInvalid)
	}
	return integrations.ValidateEndpoints(spec.Namespace, spec.Endpoints)
}

// Account is the site's host.
func (definition) Account(spec integrations.Spec) string {
	if spec.Atlassian == nil {
		return ""
	}
	return spec.Atlassian.Site
}

// AccountID is the site's cloudId, which Atlassian's API paths carry.
func (definition) AccountID(spec integrations.Spec) string {
	if spec.Atlassian == nil {
		return ""
	}
	return spec.Atlassian.CloudID
}

func (definition) TriggerProvider() string { return Provider }

func (definition) Adapter() integrations.EventAdapter { return &atlassianAdapter{} }

func (definition) SigningSecret(spec integrations.Spec) integrations.SecretKeyRef {
	return spec.Atlassian.WebhookSecretRef
}

// SourceConfig gives the adapter the site deliveries must come from.
func (definition) SourceConfig(spec integrations.Spec) map[string]any {
	return map[string]any{siteKey: spec.Atlassian.Site, cloudIDKey: spec.Atlassian.CloudID}
}

// Connection sends the service account key as a bearer to api.atlassian.com.
func (definition) Connection(spec integrations.Spec) integrations.ConnectionSpec {
	return integrations.ConnectionSpec{Adapter: connections.AdapterAPIKey, BaseHost: apiHost, Secret: spec.Atlassian.APIKeyRef}
}

// DefaultEndpoint is the Rovo MCP server with its flat tool list.
func (definition) DefaultEndpoint(integrations.Spec) string { return mcpEndpoint }

func (definition) MintsFromConnection() bool { return false }

// DefaultCredential is the service account key, sent as Authorization: Bearer.
func (definition) DefaultCredential(spec integrations.Spec) *integrations.SecretKeyRef {
	if spec.Atlassian == nil {
		return nil
	}
	return &spec.Atlassian.APIKeyRef
}

func (definition) StaticHeaders(integrations.Spec) []integrations.Header { return nil }

// Server names the projected MCP server after the site.
func (definition) Server(spec integrations.Spec) (string, string) {
	return "Atlassian " + spec.DisplayName, "Jira and Confluence on " + spec.DisplayName + "."
}

// OAuth is the sign-in of the tenant's 3LO app. read:me lets the user token
// read GET /me.
func (definition) OAuth(integrations.Endpoints) integrations.OAuthConfig {
	return integrations.OAuthConfig{
		AuthorizeURL: authorizeURL,
		TokenURL:     tokenURL,
		APIURL:       apiURL,
		Scopes:       []string{"read:me"},
		ExtraParams:  map[string]string{"audience": apiHost, "prompt": "consent"},
	}
}
