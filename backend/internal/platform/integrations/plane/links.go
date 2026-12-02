package plane

import (
	"errors"
	"net/url"
	"strings"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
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

// SourceLinks links the work item a work item or comment event is about. A
// payload carries the project id and the sequence number but not the
// project's identifier, so the label is "Plane work item <number>" and the URL
// is the one Plane's web app serves from ids.
func (a *planeAdapter) SourceLinks(eventType string, doc any) []agentsclient.RunSource {
	project := integrations.ResolvePath(doc, "data.project_id")
	item := integrations.ResolvePath(doc, "data.id")
	if a.workspaceURL == "" || !strings.HasPrefix(eventType, "workitem.") || project == "" || item == "" {
		return nil
	}
	label := "Plane work item"
	if seq := integrations.ResolvePath(doc, "data.sequence_id"); seq != "" {
		label += " " + seq
	}
	return []agentsclient.RunSource{{
		Kind:     "trigger",
		URL:      a.workspaceURL + "/projects/" + url.PathEscape(project) + "/issues/" + url.PathEscape(item) + "/",
		Label:    label,
		Provider: Provider,
	}}
}
