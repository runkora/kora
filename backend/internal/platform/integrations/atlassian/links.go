package atlassian

import (
	"net/url"
	"regexp"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// issueKeyPattern is a Jira issue key, such as KORA-12.
var issueKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[1-9][0-9]*$`)

// issueKeyReference is a Jira key in text: uppercase, as Jira itself matches it.
var issueKeyReference = integrations.ReferencePattern(`[A-Z][A-Z0-9_]+-[1-9][0-9]*`)

// References finds Jira keys in text, such as KORA-12 in feat/KORA-12-retry.
func (definition) References(text string) []string {
	return integrations.MatchReferences(issueKeyReference, text)
}

// Issue is the Jira issue key on site. id is the issue's numeric id, or "".
func Issue(site, key, id string) (integrations.Object, bool) {
	if site == "" || !issueKeyPattern.MatchString(key) {
		return integrations.Object{}, false
	}
	return integrations.Object{
		Provider: Provider, Instance: integrations.ObjectHost(site), Kind: integrations.ObjectIssue,
		Path: key, Ref: key, ExternalID: id, Linkable: true,
	}, true
}

// Objects links the issue an issue or comment event is about on the site's
// browse page, labeled with its key.
func (a *atlassianAdapter) Objects(_ string, doc any) []integrations.LinkedSource {
	key := integrations.ResolvePath(doc, "issue.key")
	obj, ok := Issue(a.site, key, integrations.ResolvePath(doc, "issue.id"))
	if !ok {
		return nil
	}
	link := (&url.URL{Scheme: "https", Host: a.site, Path: "/browse/" + key}).String()
	return []integrations.LinkedSource{{Kind: "trigger", URL: link, Label: key, Provider: Provider, Object: &obj}}
}
