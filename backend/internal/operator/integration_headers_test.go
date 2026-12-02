package operator

import (
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// fakeTools is a Tools whose credential header and static headers are set per case.
type fakeTools struct {
	cred    *integrations.CredentialHeader
	headers []integrations.Header
}

func (fakeTools) DefaultEndpoint(integrations.Spec) string { return "https://mcp.fake.example/mcp" }
func (fakeTools) MintsFromConnection() bool                { return false }
func (f fakeTools) DefaultCredential(integrations.Spec) *integrations.CredentialHeader {
	return f.cred
}
func (f fakeTools) StaticHeaders(integrations.Spec) []integrations.Header { return f.headers }
func (fakeTools) Server(integrations.Spec) (string, string)               { return "Fake", "Fake tools." }

func fakeChildren(t *testing.T, tools fakeTools, mutate func(*Integration)) MCPServerSpec {
	t.Helper()
	integ := slackIntegration()
	if mutate != nil {
		mutate(integ)
	}
	def := integrations.Definition{Provider: "fake", Tools: tools}
	out := integ.children(def, integ.contractSpec())
	if out.mcpServer == nil {
		t.Fatal("no MCPServer projected")
	}
	return *out.mcpServer
}

func TestIntegrationProjectsCredentialHeader(t *testing.T) {
	secret := integrations.SecretKeyRef{Name: "fake", Key: "token"}
	for _, tc := range []struct {
		name       string
		cred       integrations.CredentialHeader
		wantName   string
		wantPrefix string
	}{
		{"defaults", integrations.CredentialHeader{Secret: secret}, "Authorization", "Bearer "},
		{"custom prefix", integrations.CredentialHeader{Prefix: "Sentry-Bearer ", Secret: secret}, "Authorization", "Sentry-Bearer "},
		{"custom name without prefix", integrations.CredentialHeader{Name: "x-api-key", Secret: secret}, "x-api-key", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeChildren(t, fakeTools{cred: &tc.cred}, nil)
			if srv.Auth == nil || len(srv.Auth.Headers) != 1 {
				t.Fatalf("auth = %+v", srv.Auth)
			}
			h := srv.Auth.Headers[0]
			if h.Name != tc.wantName || h.Prefix != tc.wantPrefix || h.SecretRef.Name != "fake" || h.SecretRef.Key != "token" {
				t.Errorf("header = %+v", h)
			}
		})
	}
}

func TestIntegrationProjectsStaticHeaders(t *testing.T) {
	secret := integrations.SecretKeyRef{Name: "fake", Key: "token"}
	tools := fakeTools{
		cred:    &integrations.CredentialHeader{Secret: secret},
		headers: []integrations.Header{{Name: "x-workspace-slug", Value: "acme"}},
	}
	want := []MCPServerHeader{{Name: "x-workspace-slug", Value: "acme"}}
	same := func(got []MCPServerHeader, want []MCPServerHeader) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	if srv := fakeChildren(t, tools, nil); !same(srv.Headers, want) {
		t.Errorf("headers = %+v, want %+v", srv.Headers, want)
	}

	// A declared tools.auth.headers replaces only the credential header.
	srv := fakeChildren(t, tools, func(i *Integration) {
		i.Spec.Tools = &IntegrationTools{Auth: &MCPServerAuth{Headers: []MCPServerAuthHeader{{
			Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "mine", Key: "k"},
		}}}}
	})
	if !same(srv.Headers, want) || srv.Auth.Headers[0].SecretRef.Name != "mine" {
		t.Errorf("with a declared override: headers %+v, auth %+v", srv.Headers, srv.Auth)
	}

	// A static header that clashes with a declared auth header is dropped.
	srv = fakeChildren(t, tools, func(i *Integration) {
		i.Spec.Tools = &IntegrationTools{Auth: &MCPServerAuth{Headers: []MCPServerAuthHeader{{
			Name: "X-Workspace-Slug", SecretRef: MCPServerSecretRef{Name: "mine", Key: "k"},
		}}}}
	})
	if len(srv.Headers) != 0 {
		t.Errorf("clashing header projected: %+v", srv.Headers)
	}
	if err := validateMCPServerSpec(srv, "fake", systemNamespace); err != nil {
		t.Errorf("projected spec is invalid: %v", err)
	}

	// A custom endpoint gets no static headers, like the default credential.
	srv = fakeChildren(t, tools, func(i *Integration) { i.Spec.Endpoints.MCP = "https://other.example/mcp" })
	if len(srv.Headers) != 0 {
		t.Errorf("headers with a custom endpoint = %+v", srv.Headers)
	}
}
