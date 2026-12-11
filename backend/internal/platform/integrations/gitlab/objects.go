package gitlab

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Project is a GitLab project by web host and full path, lowercased.
type Project struct {
	Host string
	Path string
}

// iidPattern is a merge request or issue iid.
var iidPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

// ParseProjectURL reads the project from a web URL or a clone URL, such as
// https://gitlab.com/group/proj/-/merge_requests/12 or https://gitlab.com/group/proj.git.
func ParseProjectURL(raw string) (Project, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return Project{}, false
	}
	path, _, _ := strings.Cut(strings.Trim(u.Path, "/"), "/-/")
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	if !strings.Contains(path, "/") {
		return Project{}, false
	}
	return Project{Host: integrations.ObjectHost(u.Host), Path: strings.ToLower(path)}, true
}

// MergeRequest is merge request iid. Merge requests and issues are numbered apart.
func (p Project) MergeRequest(iid string) (integrations.Object, bool) {
	return p.numbered(integrations.ObjectPullRequest, "!", iid)
}

// Issue is issue iid.
func (p Project) Issue(iid string) (integrations.Object, bool) {
	return p.numbered(integrations.ObjectIssue, "#", iid)
}

func (p Project) numbered(kind integrations.ObjectKind, sep, iid string) (integrations.Object, bool) {
	if !iidPattern.MatchString(iid) {
		return integrations.Object{}, false
	}
	return integrations.Object{Provider: Provider, Instance: p.Host, Kind: kind, Path: p.Path + sep + iid, Linkable: true}, true
}

// Branch is a branch of the project. ref may carry refs/heads/. A default
// branch must not join runs, and the caller states whether ref is one.
func (p Project) Branch(ref string, defaultBranch bool) (integrations.Object, bool) {
	ref = strings.TrimPrefix(ref, "refs/heads/")
	if ref == "" {
		return integrations.Object{}, false
	}
	return integrations.Object{Provider: Provider, Instance: p.Host, Kind: integrations.ObjectBranch, Path: p.Path + "@" + ref, Linkable: !defaultBranch}, true
}
