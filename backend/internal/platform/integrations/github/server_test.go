package github

import (
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// The projected server is named after the owner, whatever display name the Integration declares.
func TestServer(t *testing.T) {
	name, description := definition{}.Server(integrations.Spec{DisplayName: "Platform", GitHub: &integrations.GitHubSpec{Owner: "example-org"}})
	if name != "GitHub example-org" || description != "GitHub repositories, issues, pull requests and Actions in the example-org organization." {
		t.Errorf("server = %q, %q", name, description)
	}
}
