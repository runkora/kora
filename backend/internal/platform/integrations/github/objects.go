package github

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Repo is a GitHub repository by web host, owner and name, lowercased.
type Repo struct {
	Host  string
	Owner string
	Name  string
}

// number is a pull request or issue number.
var number = regexp.MustCompile(`^[1-9][0-9]*$`)

// ParseRepoURL reads the repository from a web URL, an https clone URL or an API URL,
// such as https://github.com/acme/api, https://github.com/acme/api.git or
// https://api.github.com/repos/acme/api. Further path segments are ignored.
func ParseRepoURL(raw string) (Repo, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return Repo{}, false
	}
	host := integrations.ObjectHost(u.Host)
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case host == "api.github.com" && len(segs) >= 3 && segs[0] == "repos":
		host, segs = "github.com", segs[1:]
	case len(segs) >= 5 && segs[0] == "api" && segs[1] == "v3" && segs[2] == "repos":
		segs = segs[3:]
	}
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return Repo{}, false
	}
	return Repo{Host: host, Owner: strings.ToLower(segs[0]), Name: strings.ToLower(strings.TrimSuffix(segs[1], ".git"))}, true
}

func (r Repo) path() string { return r.Owner + "/" + r.Name }

// Repository is the repository itself. It never joins runs.
func (r Repo) Repository() integrations.Object {
	return integrations.Object{Provider: Provider, Instance: r.Host, Kind: integrations.ObjectRepository, Path: r.path()}
}

// PullRequest is pull request n. GitHub numbers pull requests and issues in one
// space, so a pull request and its issue view share a key.
func (r Repo) PullRequest(n string) (integrations.Object, bool) {
	return r.numbered(integrations.ObjectPullRequest, n)
}

// Issue is issue n.
func (r Repo) Issue(n string) (integrations.Object, bool) {
	return r.numbered(integrations.ObjectIssue, n)
}

func (r Repo) numbered(kind integrations.ObjectKind, n string) (integrations.Object, bool) {
	if !number.MatchString(n) {
		return integrations.Object{}, false
	}
	return integrations.Object{Provider: Provider, Instance: r.Host, Kind: kind, Path: r.path() + "#" + n, Linkable: true}, true
}

// Branch is a branch of the repository. ref may carry refs/heads/. A default
// branch must not join runs, and the caller states whether ref is one.
func (r Repo) Branch(ref string, defaultBranch bool) (integrations.Object, bool) {
	ref = strings.TrimPrefix(ref, "refs/heads/")
	if ref == "" {
		return integrations.Object{}, false
	}
	return integrations.Object{Provider: Provider, Instance: r.Host, Kind: integrations.ObjectBranch, Path: r.path() + "@" + ref, Linkable: !defaultBranch}, true
}
