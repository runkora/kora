package slack

import (
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// The projected server is named after the workspace label the operator resolved.
func TestServer(t *testing.T) {
	name, description := definition{}.Server(integrations.Spec{DisplayName: "T0123ABCD", Slack: &integrations.SlackSpec{TeamID: "T0123ABCD"}})
	if name != "Slack T0123ABCD" || description != "Slack channels, threads and messages in the T0123ABCD workspace." {
		t.Errorf("server = %q, %q", name, description)
	}
}
