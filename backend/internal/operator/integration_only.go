package operator

import (
	"fmt"

	platformconns "github.com/runkora/kora/backend/internal/platform/connections"
	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Trigger sources of a provider an Integration provides, and GitHub App and
// Slack bot connections, exist only as the children of an Integration. The admission
// policy in the chart refuses a new one. The checks here cover a resource
// that existed before the policy.
// See docs/adr/2026-12-01-integrations-contract-and-projection.md, section 10.

// standaloneSource reports whether ts has a provider an Integration provides
// and no Integration controls it.
func standaloneSource(ts *dv1.TriggerSource) bool {
	if integrationOwner(ts) != nil {
		return false
	}
	for _, d := range integrations.All() {
		if d.Events != nil && d.Events.TriggerProvider() == ts.Spec.Provider {
			return true
		}
	}
	return false
}

// standaloneSourceMessage tells the admin what to declare in place of ts.
func standaloneSourceMessage(ts *dv1.TriggerSource) string {
	return fmt.Sprintf("A %s TriggerSource is part of an Integration. Declare an Integration with spec.provider %s.", ts.Spec.Provider, ts.Spec.Provider)
}

// standaloneConnection reports whether c is a GitHub App or Slack bot
// connection that no Integration controls.
func standaloneConnection(c *Connection) bool {
	integrationOnly := c.Spec.Adapter == platformconns.AdapterGitHubApp || c.Spec.Adapter == platformconns.AdapterSlackBot
	return integrationOnly && integrationOwner(c) == nil
}
