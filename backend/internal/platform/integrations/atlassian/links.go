package atlassian

import (
	"net/url"
	"regexp"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// issueKeyPattern is a Jira issue key, such as KORA-12.
var issueKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[1-9][0-9]*$`)

// SourceLinks links the issue an issue or comment event is about on the
// site's browse page, labeled with its key.
func (a *atlassianAdapter) SourceLinks(_ string, doc any) []agentsclient.RunSource {
	key := integrations.ResolvePath(doc, "issue.key")
	if a.site == "" || !issueKeyPattern.MatchString(key) {
		return nil
	}
	link := (&url.URL{Scheme: "https", Host: a.site, Path: "/browse/" + key}).String()
	return []agentsclient.RunSource{{Kind: "trigger", URL: link, Label: key, Provider: Provider}}
}
