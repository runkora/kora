package integrations_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/github"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/slack"
)

// cloudAccounts is an Accounts whose outside API names the account by an id.
type cloudAccounts struct{}

func (cloudAccounts) OAuth(integrations.Endpoints) integrations.OAuthConfig {
	return integrations.OAuthConfig{}
}
func (cloudAccounts) AccountID(integrations.Spec) string { return "cloud-1" }

// labelValidator is a Validator whose console label is the spec's display name.
type labelValidator struct{}

func (labelValidator) Validate(integrations.Spec) error   { return nil }
func (labelValidator) Account(s integrations.Spec) string { return s.DisplayName }

// The registry's external_account is the AccountIdentifier id when the
// Accounts has one, and the console label otherwise.
func TestLinkAccount(t *testing.T) {
	spec := integrations.Spec{DisplayName: "example-org"}
	withID := integrations.Definition{Validator: labelValidator{}, Accounts: cloudAccounts{}}
	if got := integrations.LinkAccount(withID, spec); got != "cloud-1" {
		t.Errorf("with AccountIdentifier = %q", got)
	}
	d, _ := integrations.ByProvider("github")
	if got := integrations.LinkAccount(d, githubSpec()); got != "example-org" {
		t.Errorf("without AccountIdentifier = %q", got)
	}
}

func githubSpec() integrations.Spec {
	return integrations.Spec{
		Name: "github-example-org", Namespace: "kora-tenant-example",
		GitHub: &integrations.GitHubSpec{
			AppID: "123456", InstallationID: 7890123, Owner: "example-org",
			PrivateKeyRef:    integrations.SecretKeyRef{Name: "gh", Key: "private-key.pem"},
			WebhookSecretRef: integrations.SecretKeyRef{Name: "gh", Key: "webhook-secret"},
			Permissions:      map[string]string{"contents": "write"},
		},
	}
}

func slackSpec() integrations.Spec {
	return integrations.Spec{
		Name: "slack-engineering", Namespace: "kora-tenant-example", DisplayName: "Engineering",
		Slack: &integrations.SlackSpec{TeamID: "T04E8R1LP", SigningSecretRef: integrations.SecretKeyRef{Name: "sl", Key: "signing-secret"}},
	}
}

func definition(t *testing.T, provider string) integrations.Definition {
	t.Helper()
	d, ok := integrations.ByProvider(provider)
	if !ok {
		t.Fatalf("no definition for %q", provider)
	}
	return d
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		spec     func() integrations.Spec
		want     string // substring of the refusal, or "" when accepted
	}{
		{"github accepted", "github", githubSpec, ""},
		{"github without its block", "github", slackSpec, "spec.github is required"},
		{"github app id not numeric", "github", func() integrations.Spec { s := githubSpec(); s.GitHub.AppID = "Iv1.abc"; return s }, "spec.github.appId"},
		{"github owner with a slash", "github", func() integrations.Spec { s := githubSpec(); s.GitHub.Owner = "example-org/repo"; return s }, "spec.github.owner"},
		{"github permission level", "github", func() integrations.Spec { s := githubSpec(); s.GitHub.Permissions["contents"] = "all"; return s }, "spec.github.permissions.contents"},
		{"github email matching", "github", func() integrations.Spec { s := githubSpec(); s.EmailMatching = true; return s }, "emailMatching is not available"},
		{"github http endpoint outside the cluster", "github", func() integrations.Spec { s := githubSpec(); s.Endpoints.API = "http://ghe.example.org"; return s }, "spec.endpoints.api"},
		{"slack accepted", "slack", slackSpec, ""},
		{"slack team id", "slack", func() integrations.Spec { s := slackSpec(); s.Slack.TeamID = "engineering"; return s }, "spec.slack.teamId"},
		{"slack display name", "slack", func() integrations.Spec { s := slackSpec(); s.DisplayName = ""; return s }, "spec.displayName"},
		{"slack email matching without a bot token", "slack", func() integrations.Spec { s := slackSpec(); s.EmailMatching = true; return s }, "spec.slack.botTokenRef"},
		{"slack email matching with a bot token", "slack", func() integrations.Spec {
			s := slackSpec()
			s.EmailMatching, s.Slack.BotTokenRef = true, &integrations.SecretKeyRef{Name: "sl", Key: "bot-token"}
			return s
		}, ""},
		{"slack relative endpoint", "slack", func() integrations.Spec { s := slackSpec(); s.Endpoints.MCP = "/mcp"; return s }, "spec.endpoints.mcp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := definition(t, tt.provider).Validator.Validate(tt.spec())
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("Validate = %v, want accepted", err)
			case tt.want != "" && (!errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("Validate = %v, want ErrInvalid naming %q", err, tt.want)
			}
		})
	}
}

func TestValidateEndpoints(t *testing.T) {
	const ns = "kora-tenant-example"
	accepted := []string{
		"",
		"https://ghe.example.org/api/v3",
		"http://fake.kora-tenant-example.svc:8080",
		"http://fake.kora-tenant-example.svc.cluster.local/mcp",
		"https://fake.kora-tenant-example.svc/mcp",
		"https://GHE.Example.Org:8443/api/v3",
		"https://ghe.example.org./api/v3",
		"http://Fake.kora-tenant-example.svc.:8080",
		"https://xn--bcher-kva.example.org",
	}
	refused := []string{
		"http://ghe.example.org", "ftp://ghe.example.org", "ghe.example.org", "https://user:pw@ghe.example.org",
		// Another namespace's Service, by either scheme.
		"http://kora-identity.kora-system.svc", "https://kora-identity.kora-system.svc.cluster.local",
		"http://a.b.kora-tenant-example.svc", "http://kora-tenant-example.svc",
		"http://fake.kora-tenant-example.svc.evil.example.org",
		// Addresses and names that stay inside the cluster or the host.
		"https://169.254.169.254/latest", "https://10.0.0.1", "https://[::1]:8443",
		"https://metadata.google.internal", "https://kubernetes.default.svc", "https://kubernetes", "https://printer.local",
		// Numeric hosts a resolver reads as an address.
		"https://127.1", "https://example.123",
		// An IPv6 literal.
		"https://[2606:50c0:8000::154]",
		// Userinfo, an empty host, and hosts that are not plain DNS labels.
		"https://a@ghe.example.org", "https://", "https://:8443", "https:///path",
		"https://b\u00fccher.example.org", "https://ghe%2eexample.org", "https://ghe_1.example.org", "https://-ghe.example.org",
		"https://ghe..example.org", "https://.example.org", "https://ghe.example.o",
		"http://fake.kora-tenant-example.svc.cluster.local.evil.org", "http://fake_1.kora-tenant-example.svc",
	}
	for _, u := range accepted {
		if err := integrations.ValidateEndpoints(ns, integrations.Endpoints{OAuthToken: u}); err != nil {
			t.Errorf("%q refused: %v", u, err)
		}
	}
	for _, u := range refused {
		if err := integrations.ValidateEndpoints(ns, integrations.Endpoints{OAuthToken: u}); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("%q = %v, want ErrInvalid", u, err)
		}
	}
	// A query string is refused on a declared MCP endpoint only.
	if err := integrations.ValidateEndpoints(ns, integrations.Endpoints{API: "https://ghe.example.org/api?x=1"}); err != nil {
		t.Errorf("api with a query = %v", err)
	}
	for _, u := range []string{"https://mcp.example.org/mcp?tools=all", "https://mcp.example.org/mcp?"} {
		if err := integrations.ValidateEndpoints(ns, integrations.Endpoints{MCP: u}); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("mcp %q = %v, want ErrInvalid", u, err)
		}
	}
}

func TestGitHubChildren(t *testing.T) {
	d := definition(t, "github")
	spec := githubSpec()
	if d.Events.TriggerProvider() != "github" || d.Events.SigningSecret(spec) != spec.GitHub.WebhookSecretRef {
		t.Errorf("events = %q %+v", d.Events.TriggerProvider(), d.Events.SigningSecret(spec))
	}
	conn := d.Credentials.Connection(spec)
	want := map[string]any{"app_id": "123456", "installation_id": int64(7890123), "owner": "example-org", "permissions": map[string]string{"contents": "write"}}
	if conn.Adapter != "github_app" || conn.BaseHost != "github.com" || conn.Secret != spec.GitHub.PrivateKeyRef || !reflect.DeepEqual(conn.Config, want) {
		t.Errorf("connection = %+v", conn)
	}
	if d.Validator.Account(spec) != "example-org" || d.Tools.DefaultEndpoint(spec) != "https://api.githubcopilot.com/mcp/x/all" || !d.Tools.MintsFromConnection() {
		t.Errorf("account %q, default endpoint %q, mints %v", d.Validator.Account(spec), d.Tools.DefaultEndpoint(spec), d.Tools.MintsFromConnection())
	}
	spec.Endpoints.API = "https://ghe.example.org/api/v3"
	if got := d.Credentials.Connection(spec).Config["api_base_url"]; got != "https://ghe.example.org/api/v3" {
		t.Errorf("api_base_url = %v", got)
	}
	// A token minted at a declared API is not one for GitHub's hosted server.
	if got := d.Tools.DefaultEndpoint(spec); got != "" {
		t.Errorf("default endpoint with a declared API = %q, want none", got)
	}
}

func TestOAuthEndpoints(t *testing.T) {
	sl := definition(t, "slack").Accounts.OAuth(integrations.Endpoints{})
	if sl.AuthorizeURL != "https://slack.com/oauth/v2/authorize" || sl.TokenURL != "https://slack.com/api/oauth.v2.access" || sl.APIURL != "https://slack.com/api" ||
		!reflect.DeepEqual(sl.Scopes, []string{"users:read"}) || sl.ScopeParam != "user_scope" {
		t.Errorf("slack defaults = %+v", sl)
	}
	over := definition(t, "slack").Accounts.OAuth(integrations.Endpoints{
		API: "http://fake.kora-tenant-example.svc/api", OAuthAuthorize: "https://fake.example.org/authorize", OAuthToken: "http://fake.kora-tenant-example.svc/token",
	})
	if over.APIURL != "http://fake.kora-tenant-example.svc/api" || over.AuthorizeURL != "https://fake.example.org/authorize" || over.TokenURL != "http://fake.kora-tenant-example.svc/token" {
		t.Errorf("slack overrides = %+v", over)
	}
}

type fakeAccounts struct{ cfg integrations.OAuthConfig }

func (f fakeAccounts) OAuth(integrations.Endpoints) integrations.OAuthConfig { return f.cfg }

func TestRegisterRefusesReservedExtraParams(t *testing.T) {
	good := integrations.OAuthConfig{ExtraParams: map[string]string{"audience": "api.atlassian.com", "prompt": "consent"}}
	if err := integrations.ValidateOAuth(good); err != nil {
		t.Fatalf("ValidateOAuth(good) = %v", err)
	}
	for _, key := range []string{"state", "client_id", "redirect_uri", "response_type", "scope", "code_challenge", "code_challenge_method", "code_verifier", "team"} {
		cfg := integrations.OAuthConfig{OrganizationParam: "team", ExtraParams: map[string]string{key: "x"}}
		if err := integrations.ValidateOAuth(cfg); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("ValidateOAuth with extra %q = %v, want ErrInvalid", key, err)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Register with extra %q did not panic", key)
				}
			}()
			integrations.Register(integrations.Definition{Provider: "zz-bad", Accounts: fakeAccounts{cfg}})
		}()
	}
	// A custom scope parameter frees "scope" and reserves the custom name.
	if err := integrations.ValidateOAuth(integrations.OAuthConfig{ScopeParam: "user_scope", ExtraParams: map[string]string{"scope": "x"}}); err != nil {
		t.Errorf("scope with custom scope param = %v, want nil", err)
	}
	if err := integrations.ValidateOAuth(integrations.OAuthConfig{ScopeParam: "user_scope", ExtraParams: map[string]string{"user_scope": "x"}}); err == nil {
		t.Error("custom scope param as extra = nil, want error")
	}
}
