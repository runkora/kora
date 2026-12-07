package integrations

import (
	"regexp"
	"slices"
	"strings"
)

// ObjectKind is the kind of an outside object. Each value is also a run source kind.
type ObjectKind string

// The object kinds. A GitLab merge request is a pull request, and a Plane work item is an issue.
const (
	ObjectPullRequest ObjectKind = "pull_request"
	ObjectIssue       ObjectKind = "issue"
	ObjectBranch      ObjectKind = "branch"
	ObjectRepository  ObjectKind = "repository"
	ObjectThread      ObjectKind = "thread"
	ObjectLink        ObjectKind = "link"
)

// Object is an outside object that runs can share, such as a pull request or a
// Jira issue. Each provider package owns the constructors that build its keys.
//
// See docs/adr/2026-12-07-run-linking.md.
type Object struct {
	// Provider is the integration provider, such as github or atlassian.
	Provider string
	// Instance is the provider's web host or workspace id, such as github.com.
	Instance string
	Kind     ObjectKind
	// Path is the provider-scoped id under the instance, such as acme/api#12.
	Path string
	// Ref is the short reference a person writes in text, such as KORA-12, or "".
	Ref string
	// ExternalID is a stable provider id when the payload has one. It is never part of the key.
	ExternalID string
	// Linkable is false for an object that never joins runs, such as a repository.
	Linkable bool
}

// Key is the tenant-wide key of the object: <provider>:<instance>/<path>.
func (o Object) Key() string { return o.Provider + ":" + o.Instance + "/" + o.Path }

// LinkedSource is one run source a delivery names, with the object it is about.
type LinkedSource struct {
	// Kind is the run source kind: trigger for the thing that fired, else the object's kind.
	Kind     string
	URL      string
	Label    string
	Provider string
	// Object is nil for a link to no shared object, such as a generic webhook link.
	Object *Object
}

// ObjectLinker is implemented by event adapters that can name the objects a
// delivery is about. doc is the decoded payload or the chat document.
type ObjectLinker interface {
	// Objects returns the delivery's sources, or nil when it names none.
	Objects(eventType string, doc any) []LinkedSource
}

// TextField is one text field of a delivery that may cite another object.
type TextField struct {
	// Field is branch or title.
	Field string
	Value string
}

// ReferenceText is implemented by event adapters whose deliveries carry
// branch names or titles that can cite another provider's objects.
type ReferenceText interface {
	ReferenceText(eventType string, doc any) []TextField
}

// Referencer is implemented by an integration whose objects people cite in
// text by a short reference, such as a Jira key.
type Referencer interface {
	// References returns the distinct refs text cites, in order.
	References(text string) []string
}

// Text fields a delivery offers for reference matching.
const (
	TextBranch = "branch"
	TextTitle  = "title"
)

// ReferencePattern matches key, a pattern such as [A-Z][A-Z0-9_]+-[1-9][0-9]*,
// where no letter or digit adjoins it. An underscore, a slash or a dash may.
func ReferencePattern(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9])(` + key + `)(?:[^A-Za-z0-9]|$)`)
}

// MatchReferences returns the distinct keys a ReferencePattern finds in text, in order.
func MatchReferences(pattern *regexp.Regexp, text string) []string {
	var out []string
	// A match takes the character after the key, so a key right after another starts the next search there.
	for len(text) > 0 {
		loc := pattern.FindStringSubmatchIndex(text)
		if loc == nil {
			break
		}
		if m := text[loc[2]:loc[3]]; !slices.Contains(out, m) {
			out = append(out, m)
		}
		text = text[loc[3]:]
	}
	return out
}

// ObjectHost lowercases a host and drops a trailing dot and a default https port.
func ObjectHost(host string) string {
	return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(host), ":443"), ".")
}
