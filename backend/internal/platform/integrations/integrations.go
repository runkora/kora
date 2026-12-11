// Package integrations holds the contract an integration implements. Each
// integration is one package under it that registers a Definition.
//
// See docs/adr/2026-12-01-integrations-contract-and-projection.md.
package integrations

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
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
	Feedback    Feedback
	// Referencer finds references to the integration's objects in text, such
	// as a Jira key in a branch name (docs/adr/2026-12-07-run-linking.md).
	Referencer Referencer
}

// Spec is the part of an Integration resource a Definition reads.
type Spec struct {
	Name        string
	Namespace   string
	DisplayName string
	GitHub      *GitHubSpec
	Slack       *SlackSpec
	Plane       *PlaneSpec
	GitLab      *GitLabSpec
	Atlassian   *AtlassianSpec
	// EmailMatching is accountLinking.emailMatching.
	EmailMatching bool
	Endpoints     Endpoints
	// PlatformMCP is the endpoint of the MCP server kora runs for the
	// provider, from the operator's config, or "" when the install runs none.
	PlatformMCP string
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

// PlaneSpec is the plane block of an Integration.
type PlaneSpec struct {
	WorkspaceSlug    string
	APITokenRef      SecretKeyRef
	WebhookSecretRef SecretKeyRef
}

// GitLabSpec is the gitlab block of an Integration.
type GitLabSpec struct {
	// Group is the group's full path, such as example-org/platform.
	Group            string
	TokenRef         SecretKeyRef
	WebhookSecretRef SecretKeyRef
	// MCPToolsets replaces the default MCP toolsets when set.
	MCPToolsets []string
}

// AtlassianSpec is the atlassian block of an Integration.
type AtlassianSpec struct {
	// Site is the site's host, such as example-org.atlassian.net.
	Site             string
	CloudID          string
	APIKeyRef        SecretKeyRef
	WebhookSecretRef SecretKeyRef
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

// Header is one request header whose value is not secret.
type Header struct {
	Name  string
	Value string
}

// OAuthConfig is an integration's sign-in client endpoints after the declared
// overrides are applied.
type OAuthConfig struct {
	AuthorizeURL string
	TokenURL     string
	// APIURL is the base URL kora reads a person's account from.
	APIURL string
	Scopes []string
	// ScopeParam is the authorize query parameter that carries Scopes, or
	// "" for scope.
	ScopeParam string
	// OrganizationParam is the authorize query parameter that names the outside
	// account to sign in to, or "" when the outside system has none.
	OrganizationParam string
	// ExtraParams are fixed authorize query parameters the provider requires,
	// such as audience or prompt. A key that the sign-in itself sets (client_id,
	// redirect_uri, state, response_type, the scope parameter and the PKCE
	// parameters) is refused when the definition registers.
	ExtraParams map[string]string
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
	// Adapter verifies and reads the provider's deliveries.
	Adapter() EventAdapter
}

// SourceConfigurer is implemented by an Events whose adapter reads settings
// from the projected TriggerSource's config.
type SourceConfigurer interface {
	// SourceConfig returns the projected TriggerSource's config.
	SourceConfig(spec Spec) map[string]any
}

// Credentials is the connection an integration projects.
type Credentials interface {
	// Connection returns the adapter type, the adapter config and the
	// Secret key the projected Connection carries. A zero Adapter means the
	// spec projects no Connection.
	Connection(spec Spec) ConnectionSpec
}

// Tools is the MCP server an integration projects.
type Tools interface {
	// DefaultEndpoint is the outside system's hosted MCP server, or ""
	// when the declared resource must give one. A query string in it is a
	// constant of the definition and never holds a spec value.
	DefaultEndpoint(spec Spec) string
	// MintsFromConnection reports whether the tool gateway sends a
	// credential minted from the integration's connection.
	MintsFromConnection() bool
	// DefaultCredential is the Secret key the tool gateway sends as
	// Authorization: Bearer to the default endpoint, or nil.
	DefaultCredential(spec Spec) *SecretKeyRef
	// StaticHeaders are the headers with no secret value the tool gateway
	// sends on every call to the projected MCP server, or nil.
	StaticHeaders(spec Spec) []Header
	// Server returns the display name and description of the projected MCP
	// server. spec.DisplayName holds the declared label or the default
	// account label, and an implementation may build on either.
	Server(spec Spec) (displayName, description string)
}

// Accounts is the account linking an integration supports.
type Accounts interface {
	// OAuth returns the sign-in endpoints and scopes after the declared
	// overrides are applied.
	OAuth(endpoints Endpoints) OAuthConfig
}

// AccountIdentifier is implemented by an Accounts whose outside API names the
// account by an id other than its console label, such as Atlassian's cloudId.
type AccountIdentifier interface {
	// AccountID is the registry's external_account: the account identity
	// passes to the reader, sends as the OAuth OrganizationParam and compares
	// with a signed-in account's Organization.
	AccountID(spec Spec) string
}

// LinkAccount is the registry's external_account for an integration:
// AccountIdentifier's id, else the console label.
func LinkAccount(d Definition, spec Spec) string {
	if ai, ok := d.Accounts.(AccountIdentifier); ok {
		return ai.AccountID(spec)
	}
	return d.Validator.Account(spec)
}

var definitions []Definition

// Register adds a Definition. Integration packages call it from init.
// It panics when the definition's OAuth config sets an extra authorize
// parameter the sign-in sets itself, so a bad definition fails at start-up
// and in CI.
func Register(d Definition) {
	if d.Accounts != nil {
		if err := ValidateOAuth(d.Accounts.OAuth(Endpoints{})); err != nil {
			panic(fmt.Sprintf("integrations: provider %q: %v", d.Provider, err))
		}
	}
	definitions = append(definitions, d)
	slices.SortFunc(definitions, func(a, b Definition) int { return strings.Compare(a.Provider, b.Provider) })
}

// reservedAuthorizeParams are the authorize query parameters the sign-in sets
// itself. A provider's extra parameters never replace them.
var reservedAuthorizeParams = []string{
	"client_id", "redirect_uri", "state", "response_type",
	"code_challenge", "code_challenge_method", "code_verifier",
}

// ValidateOAuth refuses an extra authorize parameter that the sign-in sets
// itself: a reserved key, the scope parameter or the organization parameter.
func ValidateOAuth(cfg OAuthConfig) error {
	scopeParam := cfg.ScopeParam
	if scopeParam == "" {
		scopeParam = "scope"
	}
	for key := range cfg.ExtraParams {
		if slices.Contains(reservedAuthorizeParams, key) || key == scopeParam || (cfg.OrganizationParam != "" && key == cfg.OrganizationParam) {
			return fmt.Errorf("%w: extra parameter %q is set by the sign-in", ErrInvalid, key)
		}
	}
	return nil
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

// ValidateEndpoints checks each declared override. An endpoint is an https
// URL to a public host name, or a URL to a Service in the integration's own
// namespace. A tenant must not point kora's calls at another namespace.
func ValidateEndpoints(namespace string, e Endpoints) error {
	for _, f := range []struct{ field, value string }{
		{"api", e.API}, {"oauthAuthorize", e.OAuthAuthorize}, {"oauthToken", e.OAuthToken}, {"mcp", e.MCP},
	} {
		if f.value == "" {
			continue
		}
		u, err := url.Parse(f.value)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("%w: spec.endpoints.%s must be an absolute http or https URL", ErrInvalid, f.field)
		}
		// Only a definition's default MCP endpoint carries a query string.
		if f.field == "mcp" && (u.RawQuery != "" || u.ForceQuery) {
			return fmt.Errorf("%w: spec.endpoints.mcp must have no query string", ErrInvalid)
		}
		host := u.Hostname()
		if InNamespaceService(host, namespace) || (u.Scheme == "https" && publicHostName(host)) {
			continue
		}
		return fmt.Errorf("%w: spec.endpoints.%s must be an https URL to a public host name, or a Service in namespace %s", ErrInvalid, f.field, namespace)
	}
	return nil
}

// InNamespaceService reports whether host is <service>.<namespace>.svc or
// <service>.<namespace>.svc.cluster.local.
func InNamespaceService(host, namespace string) bool {
	host = strings.TrimSuffix(normalizeHost(host), ".cluster.local")
	service, ok := strings.CutSuffix(host, "."+namespace+".svc")
	return ok && namespace != "" && dnsLabel.MatchString(service)
}

var (
	dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// alphabeticTLD rules out every numeric host form a resolver reads as an address.
	alphabeticTLD = regexp.MustCompile(`^[a-z]{2,}$`)
)

// normalizeHost lowercases a host and drops one trailing dot.
func normalizeHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// publicHostName accepts a dotted DNS name with an alphabetic last label that
// is not under a cluster-internal suffix. It is the admission layer only: the
// caller of an endpoint checks the address the name resolves to.
func publicHostName(host string) bool {
	labels := strings.Split(normalizeHost(host), ".")
	if len(labels) < 2 || !alphabeticTLD.MatchString(labels[len(labels)-1]) {
		return false
	}
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return !slices.Contains([]string{"localhost", "svc", "local", "internal"}, labels[len(labels)-1])
}
