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

// The sign-in endpoints sit on the API origin, Plane Cloud's or the declared one.
func TestOAuth(t *testing.T) {
	d, ok := integrations.ByProvider(Provider)
	if !ok || d.Accounts == nil {
		t.Fatalf("definition = %+v, %v", d, ok)
	}
	tests := []struct {
		name                          string
		endpoints                     integrations.Endpoints
		wantAuthorize, wantToken, api string
	}{
		{"cloud", integrations.Endpoints{}, "https://api.plane.so/auth/o/authorize-app/", "https://api.plane.so/auth/o/token/", "https://api.plane.so"},
		{"self-hosted", integrations.Endpoints{API: "https://plane.example.org/"},
			"https://plane.example.org/auth/o/authorize-app/", "https://plane.example.org/auth/o/token/", "https://plane.example.org"},
		{"declared token endpoint", integrations.Endpoints{OAuthToken: "https://sso.example.org/token"},
			"https://api.plane.so/auth/o/authorize-app/", "https://sso.example.org/token", "https://api.plane.so"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oauth := d.Accounts.OAuth(tt.endpoints)
			if oauth.AuthorizeURL != tt.wantAuthorize || oauth.TokenURL != tt.wantToken || oauth.APIURL != tt.api ||
				!reflect.DeepEqual(oauth.Scopes, []string{"profile:read"}) || oauth.ScopeParam != "" || oauth.OrganizationParam != "" {
				t.Errorf("oauth = %+v", oauth)
			}
		})
	}
}
