package plane

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// workspaceURLKey is the source config key that holds the workspace's web URL.
const workspaceURLKey = "workspace_url"

// ErrInvalidConfig is returned for a source config without a workspace URL.
var ErrInvalidConfig = errors.New("a plane source config needs workspace_url, an absolute http or https URL")

// ValidateConfig accepts the config the Plane definition projects.
func (a *planeAdapter) ValidateConfig(config map[string]any) error {
	_, err := workspaceURL(config)
	return err
}

// ForSource returns the adapter for a source whose config names its workspace.
func (a *planeAdapter) ForSource(config map[string]any) (integrations.EventAdapter, error) {
	u, err := workspaceURL(config)
	if err != nil {
		return nil, err
	}
	return &planeAdapter{workspaceURL: u}, nil
}

func workspaceURL(config map[string]any) (string, error) {
	raw, _ := config[workspaceURLKey].(string)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", ErrInvalidConfig
	}
	return strings.TrimRight(raw, "/"), nil
}

// workItemReference is a Plane work item key in text: a project identifier of
// up to 12 uppercase letters and digits, and the item's number.
var workItemReference = regexp.MustCompile(`\b[A-Z][A-Z0-9]{0,11}-[1-9][0-9]*\b`)

// References finds Plane work item keys in text, such as FAC-161 in fac/FAC-161-retry.
func (definition) References(text string) []string {
	return integrations.MatchReferences(workItemReference, text)
}

// WorkItem is a Plane work item by its id in the workspace at workspaceURL.
// ref is its <identifier>-<number>, such as FAC-161, or "" when unknown.
func WorkItem(workspaceURL, id, ref string) (integrations.Object, bool) {
	u, err := url.Parse(workspaceURL)
	if err != nil || u.Host == "" || id == "" {
		return integrations.Object{}, false
	}
	slug := strings.Trim(u.Path, "/")
	if slug == "" {
		return integrations.Object{}, false
	}
	return integrations.Object{
		Provider: Provider, Instance: integrations.ObjectHost(u.Host), Kind: integrations.ObjectIssue,
		Path: slug + "/" + id, Ref: ref, Linkable: true,
	}, true
}

// Objects links the work item a work item or comment event is about, with
// the label "Plane work item <number>".
func (a *planeAdapter) Objects(eventType string, doc any) []integrations.LinkedSource {
	return a.KeyedObjects(eventType, doc, "")
}

// LinkKeyObject is the project whose identifier the link label takes. A
// payload carries the project id and the sequence number but not the
// project's identifier.
func (a *planeAdapter) LinkKeyObject(eventType string, doc any) string {
	if a.workspaceURL == "" || !strings.HasPrefix(eventType, "workitem.") || integrations.ResolvePath(doc, "data.id") == "" ||
		integrations.ResolvePath(doc, "data.sequence_id") == "" {
		return ""
	}
	return integrations.ResolvePath(doc, "data.project_id")
}

// KeyedObjects links the work item, labeled <identifier>-<number> such as
// FAC-161 when the project's identifier is known. The URL is the one Plane's
// web app serves from ids.
func (a *planeAdapter) KeyedObjects(eventType string, doc any, identifier string) []integrations.LinkedSource {
	project := integrations.ResolvePath(doc, "data.project_id")
	item := integrations.ResolvePath(doc, "data.id")
	if a.workspaceURL == "" || !strings.HasPrefix(eventType, "workitem.") || project == "" || item == "" {
		return nil
	}
	seq := integrations.ResolvePath(doc, "data.sequence_id")
	label, ref := "Plane work item", ""
	switch {
	case identifier != "" && seq != "":
		label = identifier + "-" + seq
		ref = label
	case seq != "":
		label += " " + seq
	}
	src := integrations.LinkedSource{
		Kind:     "trigger",
		URL:      a.workspaceURL + "/projects/" + url.PathEscape(project) + "/issues/" + url.PathEscape(item) + "/",
		Label:    label,
		Provider: Provider,
	}
	if obj, ok := WorkItem(a.workspaceURL, item, ref); ok {
		src.Object = &obj
	}
	return []integrations.LinkedSource{src}
}
