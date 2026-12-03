package atlassian

import (
	"errors"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func spec() integrations.Spec {
	return integrations.Spec{
		Name: "atlassian-example-org", Namespace: "kora-tenant-example", DisplayName: site,
		Atlassian: &integrations.AtlassianSpec{
			Site: site, CloudID: cloudID,
			APIKeyRef:        integrations.SecretKeyRef{Name: "atlassian-example-org", Key: "api-key"},
			WebhookSecretRef: integrations.SecretKeyRef{Name: "atlassian-example-org", Key: "webhook-secret"},
		},
	}
}

func TestValidate(t *testing.T) {
	d := definition{}
	if err := d.Validate(spec()); err != nil {
		t.Fatalf("Validate = %v", err)
	}
	bad := map[string]func(*integrations.Spec){
		"no block":           func(s *integrations.Spec) { s.Atlassian = nil },
		"email matching":     func(s *integrations.Spec) { s.EmailMatching = true },
		"site with a scheme": func(s *integrations.Spec) { s.Atlassian.Site = "https://" + site },
		"upper-case site":    func(s *integrations.Spec) { s.Atlassian.Site = "Example.atlassian.net" },
		"single-label site":  func(s *integrations.Spec) { s.Atlassian.Site = "example" },
		"upper-case cloudId": func(s *integrations.Spec) { s.Atlassian.CloudID = "0B6C1A52-7F0E-4C0B-9A55-0C0A4F1F2A11" },
		"no api key":         func(s *integrations.Spec) { s.Atlassian.APIKeyRef.Key = "" },
		"no webhook secret":  func(s *integrations.Spec) { s.Atlassian.WebhookSecretRef.Name = "" },
		"api override":       func(s *integrations.Spec) { s.Endpoints.API = "https://jira.example.org" },
		"oauth override":     func(s *integrations.Spec) { s.Endpoints.OAuthToken = "https://auth.example.org/token" },
		"mcp with a query":   func(s *integrations.Spec) { s.Endpoints.MCP = "https://mcp.example.org/mcp?tools=all" },
	}
	for name, mutate := range bad {
		s := spec()
		a := *s.Atlassian
		s.Atlassian = &a
		mutate(&s)
		if err := d.Validate(s); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("%s: Validate = %v, want ErrInvalid", name, err)
		}
	}
	s := spec()
	s.Endpoints.MCP = "https://mcp.example.org/mcp"
	if err := d.Validate(s); err != nil {
		t.Errorf("mcp override: Validate = %v", err)
	}
}

func TestChildren(t *testing.T) {
	d, ok := integrations.ByProvider(Provider)
	if !ok {
		t.Fatal("atlassian is not registered")
	}
	s := spec()
	conn := d.Credentials.Connection(s)
	if conn.Adapter != "apikey" || conn.BaseHost != "api.atlassian.com" || conn.Secret != s.Atlassian.APIKeyRef || conn.Config != nil {
		t.Errorf("connection = %+v", conn)
	}
	if got := d.Tools.DefaultEndpoint(s); got != "https://mcp.atlassian.com/v2/mcp?tools=all" {
		t.Errorf("default endpoint = %q", got)
	}
	if cred := d.Tools.DefaultCredential(s); cred == nil || *cred != s.Atlassian.APIKeyRef || d.Tools.MintsFromConnection() {
		t.Errorf("credential = %+v", cred)
	}
	if name, _ := d.Tools.Server(s); name != "Atlassian "+site {
		t.Errorf("server = %q", name)
	}
	if d.Validator.Account(s) != site || integrations.LinkAccount(d, s) != cloudID {
		t.Errorf("account %q, link account %q", d.Validator.Account(s), integrations.LinkAccount(d, s))
	}
	if cfg := d.Events.(integrations.SourceConfigurer).SourceConfig(s); cfg["site"] != site || cfg["cloudId"] != cloudID {
		t.Errorf("source config = %v", cfg)
	}
	oauth := d.Accounts.OAuth(s.Endpoints)
	if oauth.AuthorizeURL != "https://auth.atlassian.com/authorize" || oauth.APIURL != "https://api.atlassian.com" ||
		oauth.ExtraParams["audience"] != "api.atlassian.com" || oauth.ExtraParams["prompt"] != "consent" || len(oauth.Scopes) != 1 || oauth.Scopes[0] != "read:me" {
		t.Errorf("oauth = %+v", oauth)
	}
}
