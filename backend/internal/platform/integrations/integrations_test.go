package integrations_test

import (
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/github"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/slack"
)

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
		Name: "slack-engineering", Namespace: "kora-tenant-example",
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

func TestRegisteredDefinitions(t *testing.T) {
	all := integrations.All()
	if len(all) != 2 || all[0].Provider != "github" || all[1].Provider != "slack" {
		t.Fatalf("All() = %+v, want github then slack", all)
	}
	if _, ok := integrations.ByProvider("gitlab"); ok {
		t.Error("ByProvider(gitlab) found a definition")
	}
	gh, sl := all[0], all[1]
	if gh.Events == nil || gh.Credentials == nil || gh.Tools == nil || gh.Accounts == nil {
		t.Errorf("github capabilities = %+v", gh)
	}
	if sl.Events == nil || sl.Credentials != nil || sl.Tools == nil || sl.Accounts == nil {
		t.Errorf("slack capabilities = %+v, want no Credentials", sl)
	}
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
		"https://169.254.169.254/latest", "https://10.0.0.1", "https://[::1]:8443", "https://localhost",
		"https://metadata.google.internal", "https://kubernetes.default.svc", "https://kubernetes", "https://printer.local",
		// A trailing dot and mixed case do not pass the deny list.
		"https://localhost.", "https://LOCALHOST", "https://kubernetes.default.svc.", "https://Kubernetes.Default.SVC",
		"https://kora-identity.kora-system.svc.cluster.local.", "https://Metadata.Google.Internal.",
		// Numeric hosts a resolver reads as an address.
		"https://127.1", "https://2130706433", "https://0x7f.0.0.1", "https://017700000001", "https://0x7f000001",
		"https://example.123", "https://10.0.0.1.", "https://1.1",
		// IPv6 literals, with and without a zone.
		"https://[fe80::1%25eth0]", "https://[::ffff:10.0.0.1]", "https://[2606:50c0:8000::154]",
		// Userinfo, an empty host, and hosts that are not plain DNS labels.
		"https://ghe.example.org@10.0.0.1", "https://a@ghe.example.org", "https://", "https://:8443", "https:///path",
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
}

func TestPublicAddress(t *testing.T) {
	for addr, want := range map[string]bool{
		"140.82.112.3": true, "2606:50c0:8000::154": true,
		"127.0.0.1": false, "10.43.0.1": false, "172.16.0.9": false, "192.168.1.1": false, "169.254.169.254": false,
		"0.0.0.0": false, "::1": false, "fe80::1": false, "fd00::1": false, "::ffff:10.0.0.1": false, "224.0.0.1": false,
	} {
		if got := integrations.PublicAddress(netip.MustParseAddr(addr)); got != want {
			t.Errorf("PublicAddress(%s) = %v, want %v", addr, got, want)
		}
	}
	if integrations.PublicAddress(netip.Addr{}) {
		t.Error("the zero address is public")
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
	spec.Endpoints.API = "https://ghe.example.org/api/v3"
	if got := d.Credentials.Connection(spec).Config["api_base_url"]; got != "https://ghe.example.org/api/v3" {
		t.Errorf("api_base_url = %v", got)
	}
	if d.Validator.Account(spec) != "example-org" || d.Tools.DefaultEndpoint(spec) != "" || d.Tools.MintsFromConnection() {
		t.Errorf("account %q, default endpoint %q, mints %v", d.Validator.Account(spec), d.Tools.DefaultEndpoint(spec), d.Tools.MintsFromConnection())
	}
}

func TestOAuthEndpoints(t *testing.T) {
	gh := definition(t, "github").Accounts.OAuth(integrations.Endpoints{})
	if gh.AuthorizeURL != "https://github.com/login/oauth/authorize" || gh.TokenURL != "https://github.com/login/oauth/access_token" || gh.APIURL != "https://api.github.com" || len(gh.Scopes) != 0 {
		t.Errorf("github defaults = %+v", gh)
	}
	sl := definition(t, "slack").Accounts.OAuth(integrations.Endpoints{})
	if sl.AuthorizeURL != "https://slack.com/openid/connect/authorize" || sl.TokenURL != "https://slack.com/api/openid.connect.token" || sl.APIURL != "https://slack.com/api" ||
		!reflect.DeepEqual(sl.Scopes, []string{"openid", "profile"}) {
		t.Errorf("slack defaults = %+v", sl)
	}
	over := definition(t, "slack").Accounts.OAuth(integrations.Endpoints{
		API: "http://fake.kora-tenant-example.svc/api", OAuthAuthorize: "https://fake.example.org/authorize", OAuthToken: "http://fake.kora-tenant-example.svc/token",
	})
	if over.APIURL != "http://fake.kora-tenant-example.svc/api" || over.AuthorizeURL != "https://fake.example.org/authorize" || over.TokenURL != "http://fake.kora-tenant-example.svc/token" {
		t.Errorf("slack overrides = %+v", over)
	}
}
