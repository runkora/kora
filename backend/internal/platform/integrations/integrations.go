// Package integrations holds the contract an integration implements. Each
// integration is one package under it that registers a Definition.
//
// See docs/adr/2026-12-01-integrations-contract-and-projection.md.
package integrations

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// ErrInvalid marks a spec an integration cannot run with.
var ErrInvalid = errors.New("invalid integration")

// Definition is one integration kora ships. A nil capability means the
// integration does not provide that part.
type Definition struct {
	// Provider is the value of Integration.spec.provider.
	Provider    string
	Validator   Validator
	Events      Events
	Credentials Credentials
	Tools       Tools
	Accounts    Accounts
}

// Spec is the part of an Integration resource a Definition reads.
type Spec struct {
	Name        string
	DisplayName string
	GitHub      *GitHubSpec
	Slack       *SlackSpec
	// EmailMatching is accountLinking.emailMatching.
	EmailMatching bool
	Endpoints     Endpoints
}

// GitHubSpec is the github block of an Integration.
type GitHubSpec struct {
	AppID            string
	InstallationID   int64
	Owner            string
	PrivateKeyRef    SecretKeyRef
	WebhookSecretRef SecretKeyRef
	Permissions      map[string]string
}

// SlackSpec is the slack block of an Integration.
type SlackSpec struct {
	TeamID           string
	SigningSecretRef SecretKeyRef
	// BotTokenRef is nil when the resource declares no bot token.
	BotTokenRef *SecretKeyRef
}

// SecretKeyRef names one key of a Secret in the integration's namespace.
type SecretKeyRef struct {
	Name string
	Key  string
}

// Endpoints are the declared overrides. An empty field means the default.
type Endpoints struct {
	API            string
	OAuthAuthorize string
	OAuthToken     string
	MCP            string
}

// ConnectionSpec is what the projected Connection carries.
type ConnectionSpec struct {
	Adapter  string
	BaseHost string
	// Config is the adapter config, encoded as JSON by the operator.
	Config map[string]any
	Secret SecretKeyRef
}

// OAuthConfig is an integration's sign-in client endpoints after the declared
// overrides are applied.
type OAuthConfig struct {
	AuthorizeURL string
	TokenURL     string
	// APIURL is the base URL kora reads a person's account from.
	APIURL string
	Scopes []string
}

// Validator is set on every Definition.
type Validator interface {
	// Validate refuses a spec the integration cannot run with. The error
	// text is shown to the admin.
	Validate(spec Spec) error
	// Account is the outside account's label for the console.
	Account(spec Spec) string
}

// Events is the trigger source an integration projects.
type Events interface {
	// TriggerProvider is the provider the webhook adapter is registered under.
	TriggerProvider() string
	// SigningSecret is the Secret key that verifies deliveries.
	SigningSecret(spec Spec) SecretKeyRef
}

// Credentials is the connection an integration projects.
type Credentials interface {
	// Connection returns the adapter type, the adapter config and the
	// Secret key the projected Connection carries.
	Connection(spec Spec) ConnectionSpec
}

// Tools is the MCP server an integration projects.
type Tools interface {
	// DefaultEndpoint is the outside system's hosted MCP server, or ""
	// when the declared resource must give one.
	DefaultEndpoint(spec Spec) string
	// MintsFromConnection reports whether the tool gateway sends a
	// credential minted from the integration's connection.
	MintsFromConnection() bool
}

// Accounts is the account linking an integration supports.
type Accounts interface {
	// OAuth returns the sign-in endpoints and scopes after the declared
	// overrides are applied.
	OAuth(endpoints Endpoints) OAuthConfig
}

var definitions []Definition

// Register adds a Definition. Integration packages call it from init.
func Register(d Definition) {
	definitions = append(definitions, d)
	slices.SortFunc(definitions, func(a, b Definition) int { return strings.Compare(a.Provider, b.Provider) })
}

// All returns every registered Definition, sorted by provider.
func All() []Definition { return slices.Clone(definitions) }

// ByProvider returns the Definition registered for provider.
func ByProvider(provider string) (Definition, bool) {
	for _, d := range definitions {
		if d.Provider == provider {
			return d, true
		}
	}
	return Definition{}, false
}

// ValidateEndpoints checks each declared override: an absolute https URL, or
// an http URL whose host is a cluster-local service name.
func ValidateEndpoints(e Endpoints) error {
	for _, f := range []struct{ field, value string }{
		{"api", e.API}, {"oauthAuthorize", e.OAuthAuthorize}, {"oauthToken", e.OAuthToken}, {"mcp", e.MCP},
	} {
		if f.value == "" {
			continue
		}
		u, err := url.Parse(f.value)
		if err != nil || u.Host == "" || u.User != nil {
			return fmt.Errorf("%w: spec.endpoints.%s must be an absolute URL", ErrInvalid, f.field)
		}
		if u.Scheme == "https" || (u.Scheme == "http" && clusterLocal(u.Hostname())) {
			continue
		}
		return fmt.Errorf("%w: spec.endpoints.%s must use https, or http to a cluster-local service", ErrInvalid, f.field)
	}
	return nil
}

// clusterLocal reports whether host is a Kubernetes service name.
func clusterLocal(host string) bool {
	return strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".svc.cluster.local")
}
