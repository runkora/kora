package gitlab

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func gitlabSpec() integrations.Spec {
	return integrations.Spec{
		Name: "gitlab-example-org", Namespace: "kora-tenant-example", DisplayName: "example-org/platform",
		GitLab: &integrations.GitLabSpec{
			Group:            "example-org/platform",
			TokenRef:         integrations.SecretKeyRef{Name: "gitlab", Key: "token"},
			WebhookSecretRef: integrations.SecretKeyRef{Name: "gitlab", Key: "webhook-secret"},
		},
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(*integrations.Spec)
		want   string // substring of the refusal, or "" when accepted
	}{
		{"accepted", func(*integrations.Spec) {}, ""},
		{"top-level group", func(s *integrations.Spec) { s.GitLab.Group = "example-org" }, ""},
		{"token mode", func(s *integrations.Spec) { s.GitLab.WebhookVerification = VerificationToken }, ""},
		{"toolsets", func(s *integrations.Spec) { s.GitLab.MCPToolsets = []string{"core", "wikis"} }, ""},
		{"self-managed origin", func(s *integrations.Spec) { s.Endpoints.API = "https://gitlab.example.org" }, ""},
		{"no gitlab block", func(s *integrations.Spec) { s.GitLab = nil }, "spec.gitlab is required"},
		{"numeric id", func(s *integrations.Spec) { s.GitLab.Group = "example-org/" }, "full path"},
		{"group with a space", func(s *integrations.Spec) { s.GitLab.Group = "example org" }, "full path"},
		{"group over 255 characters", func(s *integrations.Spec) { s.GitLab.Group = strings.Repeat("a", 256) }, "full path"},
		{"no token key", func(s *integrations.Spec) { s.GitLab.TokenRef.Key = "" }, "tokenRef"},
		{"no webhook secret name", func(s *integrations.Spec) { s.GitLab.WebhookSecretRef.Name = "" }, "webhookSecretRef"},
		{"unknown verification", func(s *integrations.Spec) { s.GitLab.WebhookVerification = "hmac" }, "webhookVerification"},
		{"toolset with a comma", func(s *integrations.Spec) { s.GitLab.MCPToolsets = []string{"core,ci"} }, "mcpToolsets"},
		{"email matching", func(s *integrations.Spec) { s.EmailMatching = true }, "emailMatching is not available"},
		{"api endpoint with a path", func(s *integrations.Spec) { s.Endpoints.API = "https://gitlab.example.org/api/v4" }, "GitLab origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := gitlabSpec()
			tt.change(&spec)
			err := definition{}.Validate(spec)
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("Validate = %v, want accepted", err)
			case tt.want != "" && (!errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("Validate = %v, want ErrInvalid naming %q", err, tt.want)
			}
		})
	}
}

// Every endpoint sits on GitLab.com or on the declared origin.
func TestEndpoints(t *testing.T) {
	d := definition{}
	for _, tt := range []struct {
		api, host, mcp, authorize string
	}{
		{"", "gitlab.com", "https://gitlab.com/api/v4/mcp", "https://gitlab.com/oauth/authorize"},
		{"https://gitlab.example.org/", "gitlab.example.org", "https://gitlab.example.org/api/v4/mcp", "https://gitlab.example.org/oauth/authorize"},
	} {
		spec := gitlabSpec()
		spec.Endpoints.API = tt.api
		conn := d.Connection(spec)
		if conn.BaseHost != tt.host || conn.Adapter != "apikey" || conn.Secret != spec.GitLab.TokenRef ||
			!reflect.DeepEqual(conn.Config, map[string]any{"gitBasicUser": "git"}) {
			t.Errorf("api %q: Connection = %+v", tt.api, conn)
		}
		if got := d.DefaultEndpoint(spec); got != tt.mcp {
			t.Errorf("api %q: DefaultEndpoint = %q, want %q", tt.api, got, tt.mcp)
		}
		oauth := d.OAuth(spec.Endpoints)
		if oauth.AuthorizeURL != tt.authorize || !reflect.DeepEqual(oauth.Scopes, []string{"read_user"}) {
			t.Errorf("api %q: OAuth = %+v", tt.api, oauth)
		}
	}
	// A declared sign-in endpoint replaces the default.
	if got := d.OAuth(integrations.Endpoints{OAuthToken: "https://sso.example.org/token"}).TokenURL; got != "https://sso.example.org/token" {
		t.Errorf("TokenURL = %q", got)
	}
}

func TestToolsAndSource(t *testing.T) {
	d := definition{}
	spec := gitlabSpec()
	want := []integrations.Header{{Name: "X-Gitlab-Enabled-Mcp-Server-Toolsets", Value: "core,merge_requests,work_items,repository,ci"}}
	if got := d.StaticHeaders(spec); !reflect.DeepEqual(got, want) {
		t.Errorf("StaticHeaders = %+v", got)
	}
	spec.GitLab.MCPToolsets = []string{"core", "wikis"}
	if got := d.StaticHeaders(spec); got[0].Value != "core,wikis" {
		t.Errorf("StaticHeaders with toolsets = %+v", got)
	}
	if got := d.DefaultCredential(spec); got == nil || *got != spec.GitLab.TokenRef {
		t.Errorf("DefaultCredential = %v", got)
	}
	if got := d.SourceConfig(spec); !reflect.DeepEqual(got, map[string]any{"group": "example-org/platform", "verification": "signing"}) {
		t.Errorf("SourceConfig = %v", got)
	}
}
