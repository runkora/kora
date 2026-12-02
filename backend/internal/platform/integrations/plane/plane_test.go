package plane

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func planeSpec() integrations.Spec {
	return integrations.Spec{
		Name: "plane-kora", Namespace: "kora-tenant-example",
		Plane: &integrations.PlaneSpec{
			WorkspaceSlug:    "kora",
			APITokenRef:      integrations.SecretKeyRef{Name: "plane", Key: "api-token"},
			WebhookSecretRef: integrations.SecretKeyRef{Name: "plane", Key: "webhook-secret"},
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
		{"self-hosted origin", func(s *integrations.Spec) { s.Endpoints.API = "https://plane.example.org" }, ""},
		{"self-hosted origin with a slash", func(s *integrations.Spec) { s.Endpoints.API = "https://plane.example.org/" }, ""},
		{"no plane block", func(s *integrations.Spec) { s.Plane = nil }, "spec.plane is required"},
		{"slug with upper case", func(s *integrations.Spec) { s.Plane.WorkspaceSlug = "Kora" }, "workspaceSlug"},
		{"slug with a slash", func(s *integrations.Spec) { s.Plane.WorkspaceSlug = "kora/x" }, "workspaceSlug"},
		{"empty slug", func(s *integrations.Spec) { s.Plane.WorkspaceSlug = "" }, "workspaceSlug"},
		{"slug of 49 characters", func(s *integrations.Spec) { s.Plane.WorkspaceSlug = strings.Repeat("a", 49) }, "workspaceSlug"},
		{"no api token key", func(s *integrations.Spec) { s.Plane.APITokenRef.Key = "" }, "apiTokenRef"},
		{"no webhook secret name", func(s *integrations.Spec) { s.Plane.WebhookSecretRef.Name = "" }, "webhookSecretRef"},
		{"email matching", func(s *integrations.Spec) { s.EmailMatching = true }, "emailMatching is not available"},
		{"api endpoint over http", func(s *integrations.Spec) { s.Endpoints.API = "http://plane.example.org" }, "spec.endpoints.api"},
		{"api endpoint with a path", func(s *integrations.Spec) { s.Endpoints.API = "https://plane.example.org/api/v1" }, "Plane origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := planeSpec()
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

func TestChildren(t *testing.T) {
	d, ok := integrations.ByProvider(Provider)
	if !ok || d.Events == nil || d.Credentials == nil || d.Tools == nil || d.Accounts == nil {
		t.Fatalf("definition = %+v, %v", d, ok)
	}
	tests := []struct {
		name               string
		api                string
		wantHost, wantMCP  string
		wantAuthorize      string
		wantToken, wantAPI string
	}{
		{"cloud", "", "api.plane.so", "https://mcp.plane.so/http/api-key/mcp",
			"https://api.plane.so/auth/o/authorize-app/", "https://api.plane.so/auth/o/token/", "https://api.plane.so"},
		{"self-hosted commercial", "https://plane.example.org/", "plane.example.org", "https://plane.example.org/mcp/http/api-key/mcp",
			"https://plane.example.org/auth/o/authorize-app/", "https://plane.example.org/auth/o/token/", "https://plane.example.org"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := planeSpec()
			spec.Endpoints.API = tt.api
			spec.DisplayName = d.Validator.Account(spec)
			if spec.DisplayName != "kora" || d.Events.TriggerProvider() != "plane" || d.Events.SigningSecret(spec) != spec.Plane.WebhookSecretRef {
				t.Errorf("account %q, events %q %+v", spec.DisplayName, d.Events.TriggerProvider(), d.Events.SigningSecret(spec))
			}
			conn := d.Credentials.Connection(spec)
			wantConfig := map[string]any{"headers": []map[string]any{{"name": "X-API-Key"}}}
			if conn.Adapter != "apikey" || conn.BaseHost != tt.wantHost || conn.Secret != spec.Plane.APITokenRef || !reflect.DeepEqual(conn.Config, wantConfig) {
				t.Errorf("connection = %+v", conn)
			}
			if got := d.Tools.DefaultEndpoint(spec); got != tt.wantMCP || d.Tools.MintsFromConnection() {
				t.Errorf("default endpoint = %q, mints %v", got, d.Tools.MintsFromConnection())
			}
			if c := d.Tools.DefaultCredential(spec); c == nil || *c != (integrations.MCPCredential{Secret: spec.Plane.APITokenRef}) {
				t.Errorf("default credential = %+v, want the API token as the default bearer", c)
			}
			if got := d.Tools.StaticHeaders(spec); !reflect.DeepEqual(got, []integrations.Header{{Name: "x-workspace-slug", Value: "kora"}}) {
				t.Errorf("static headers = %+v", got)
			}
			if name, _ := d.Tools.Server(spec); name != "Plane kora" {
				t.Errorf("server name = %q", name)
			}
			oauth := d.Accounts.OAuth(spec.Endpoints)
			if oauth.AuthorizeURL != tt.wantAuthorize || oauth.TokenURL != tt.wantToken || oauth.APIURL != tt.wantAPI ||
				!reflect.DeepEqual(oauth.Scopes, []string{"profile:read"}) || oauth.ScopeParam != "" || oauth.OrganizationParam != "" {
				t.Errorf("oauth = %+v", oauth)
			}
		})
	}
	// A declared sign-in endpoint replaces the default.
	over := d.Accounts.OAuth(integrations.Endpoints{OAuthToken: "https://sso.example.org/token"})
	if over.TokenURL != "https://sso.example.org/token" || over.AuthorizeURL != "https://api.plane.so/auth/o/authorize-app/" {
		t.Errorf("oauth with an override = %+v", over)
	}
}
