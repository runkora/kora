// Package githubapp implements the credential adapter for GitHub App
// installation tokens. The agent acts as the installed GitHub App (bot
// authority); the egress gateway calls Mint to obtain a short-lived,
// repository- and permission-scoped installation token, formatted as the git
// smart-HTTP Basic credential. The long-lived App private key never leaves this
// process.
//
// Classify maps a request to category actions (categoryPermissions) plus the
// repository qualifier when the path names one. REST endpoints classify by
// GitHub's published permission data (routes_gen.go), and the token carries
// exactly the permissions the endpoint needs. A GraphQL request needs any
// category at its operation's level on its target repository (graphql.go). See
// docs/adr/2026-11-15-github-connector-route-coverage.md and
// docs/adr/2026-07-22-connection-scope-qualifiers.md.
//
// Each connection-type lives in its own subpackage so adding a new external
// service (AWS STS, OAuth2 client-credentials, API-key SaaS) is a new directory
// behind the same credentials.Adapter interface, never a change to
// the parent package. See docs/adr/2026-06-06-jit-credential-brokering-egress-gateway.md.
package githubapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/runkora/kora/backend/internal/credentials"
	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	platformconns "github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// appJWTTTL is the lifetime of the App JWT used to mint installation tokens.
// GitHub caps this at 10 minutes.
const appJWTTTL = 10 * time.Minute

// appJWTSkew backdates the App JWT's issued-at to tolerate clock skew between
// kora and GitHub.
const appJWTSkew = 60 * time.Second

// cacheSafetyMargin is how long before true expiry a cached installation token
// is treated as stale, so a caller never receives an about-to-expire credential.
const cacheSafetyMargin = time.Minute

// cacheEvictThreshold is the entry count at which store() sweeps out expired
// entries, bounding growth from keys that are minted once and never requested
// again (cached() only evicts on a same-key re-read). A var so tests can lower it.
var cacheEvictThreshold = 256

// config is the adapter-specific configuration stored on a GitHub connection's
// Config field.
type config struct {
	AppID          string `json:"app_id"`
	InstallationID int64  `json:"installation_id"`
	// Owner is the account (org or user) the App installation is bound to.
	// When declared, Classify verifies request paths against it and
	// denies foreign-owner paths outright; when empty (legacy connections),
	// no repository qualifier is ever extracted, so only unqualified grants
	// match, which is the pre-qualifier behavior.
	Owner string `json:"owner,omitempty"`
	// Permissions is the optional permission ceiling. When set, derived
	// per-category permission sets are intersected with it.
	Permissions map[string]string `json:"permissions,omitempty"`
	// APIBaseURL is the GitHub API root of an Integration that declares
	// spec.endpoints.api. Empty means the adapter's default API.
	APIBaseURL string `json:"api_base_url,omitempty"`
}

// API is the subset of the GitHub client this adapter depends on, declared as
// an interface so the mint logic is unit-testable without a live API.
type API interface {
	CreateInstallationToken(ctx context.Context, appJWT string, installationID int64, body ghclient.InstallationTokenRequest) (ghclient.InstallationToken, error)
	ListInstallationRepositories(ctx context.Context, installationToken string) ([]string, error)
	GetInstallationPermissions(ctx context.Context, appJWT string, installationID int64) (map[string]string, error)
	NodeRepositories(ctx context.Context, installationToken string, ids []string) (map[string]ghclient.Node, bool, error)
	Repositories(ctx context.Context, installationToken string, ids []string) (map[string]ghclient.Repository, error)
}

// instPermsCacheTTL is how long the installation's permission set is cached
// before re-fetching from GitHub. The set changes only when an admin modifies
// the App installation; a short TTL avoids thundering-herd on first use while
// keeping the adapter responsive to permission changes within minutes.
const instPermsCacheTTL = 5 * time.Minute

// cachedInstPerms holds a fetched installation permission set and its expiry.
type cachedInstPerms struct {
	perms     map[string]string
	expiresAt time.Time
}

// Adapter mints short-lived GitHub App installation tokens. Tokens are scoped to
// the classified category's permissions and the request's repository, and cached
// until shortly before expiry. Adapter implements credentials.Adapter.
type Adapter struct {
	api     API
	secrets credentials.SecretResolver
	logger  logging.Logger
	now     func() time.Time

	// newAPI builds the client for a connection's api_base_url, held to the
	// addresses an Integration in namespace may call. Nil refuses such a
	// connection.
	newAPI func(baseURL, namespace string, pins map[string]string) API

	mu    sync.Mutex
	cache map[string]credentials.Credential
	// instPermsCache is keyed by API base URL and installation id.
	instPermsCache map[string]cachedInstPerms
}

// New constructs an Adapter backed by the given GitHub client and secret
// resolver.
func New(api API, secrets credentials.SecretResolver, logger logging.Logger) *Adapter {
	return &Adapter{
		api:            api,
		secrets:        secrets,
		logger:         logger,
		now:            time.Now,
		cache:          make(map[string]credentials.Credential),
		instPermsCache: make(map[string]cachedInstPerms)}
}

// WithAPIForBaseURL sets how the adapter builds the client for a connection
// that declares api_base_url.
func (a *Adapter) WithAPIForBaseURL(newAPI func(baseURL, namespace string, pins map[string]string) API) *Adapter {
	a.newAPI = newAPI
	return a
}

// apiFor returns the client for a connection's API base URL. The declared
// endpoint client keeps no connection, so one is built for each Connector.
func (a *Adapter) apiFor(conn credentials.Connection, baseURL string) API {
	if baseURL == "" {
		return a.api
	}
	return a.newAPI(baseURL, conn.Namespace, conn.EndpointPins)
}

// Type reports the adapter type served.
func (a *Adapter) Type() credentials.AdapterType { return credentials.AdapterGitHubApp }

// Action constants returned by Classify, from the shared adapter metadata table.
// TestCategories_MatchVocabulary checks the classifier and the vocabulary agree.
// They combine with the connection name (and optional repository qualifier) to
// form "connection:<name>:<category>[:<repo>]:<verb>".
const (
	ActionMetadataRead  = platformconns.ActionGitHubMetadataRead
	ActionContentsRead  = platformconns.ActionGitHubContentsRead
	ActionContentsWrite = platformconns.ActionGitHubContentsWrite
)

// Actions enumerates every action Classify can return. The shared
// metadata table is the one source of truth for the vocabulary, and it is the
// same table kora-agents reads to derive auto-egress.
func (a *Adapter) Actions() []credentials.ActionDeclaration {
	return credentials.DeclaredActions(platformconns.AdapterGitHubApp)
}

// Open binds the adapter to one connection, decoding and validating its
// configuration once so neither Classify nor Mint revisits it.
func (a *Adapter) Open(conn credentials.Connection) (credentials.Connector, error) {
	var cfg config
	if err := credentials.DecodeConfig(conn, &cfg); err != nil {
		return nil, fmt.Errorf("github_app config: %w", err)
	}
	if cfg.AppID == "" || cfg.InstallationID == 0 {
		return nil, fmt.Errorf("%w: github_app requires app_id and installation_id", credentials.ErrInvalidConfig)
	}
	// Only an Integration validates the URL. A hand-written connection could
	// point the gateway at any address.
	if cfg.APIBaseURL != "" && (conn.Integration == "" || a.newAPI == nil) {
		return nil, fmt.Errorf("%w: github_app api_base_url is set only by an Integration", credentials.ErrInvalidConfig)
	}
	return &connector{adapter: a, conn: conn, cfg: cfg, api: a.apiFor(conn, cfg.APIBaseURL)}, nil
}

// connector is the adapter bound to one connection. It holds the decoded
// config, so the request path never sees the connection's raw JSON.
type connector struct {
	adapter *Adapter
	conn    credentials.Connection
	cfg     config
	// api is the GitHub client for the connection's API base URL.
	api API
}

// Classify maps a GitHub-bound request to the action and repository that
// authorize it, across the surfaces sharing the host family: git smart-HTTP,
// the REST and GraphQL API, and the content hosts. Any other request returns
// ErrUnsupportedAction.
//
// A repo-addressed path naming an owner other than the connection's is denied
// outright. GitHub serves foreign public repositories to any token, so
// qualifying by bare name without checking the owner would let a name
// collision widen a repository-scoped grant. Content-host paths are the
// exception: their shapes are not always owner-addressed, so one that does not
// match classifies unqualified instead.
func (c *connector) Classify(req *http.Request) (credentials.Classification, error) {
	return c.ClassifyResolved(req, nil)
}

// ClassifyResolved is Classify with the node and repository ids the request
// names resolved to "owner/name" by NodeRepositories and Repositories. An id
// absent from repos is unresolved. See
// docs/adr/2026-11-15-github-connector-route-coverage.md.
func (c *connector) ClassifyResolved(req *http.Request, repos map[string]string) (credentials.Classification, error) {
	if req == nil || req.URL == nil {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}

	owner := normalizeName(c.cfg.Owner)

	if cls, ok, err := classifyGit(req, owner); ok || err != nil {
		return cls, err
	}

	host := requestHost(req)
	path := req.URL.Path
	// Route templates match escaped segments, so an encoded slash in a branch
	// name stays inside its segment.
	escaped := req.URL.EscapedPath()

	// The API surface: api.github.com serves paths at the root; a GitHub
	// Enterprise appliance serves the same API under /api/v3 and GraphQL at
	// /api/graphql on the shared host.
	switch {
	case host == "api.github.com":
		return classifyAPI(req, escaped, owner, repos)
	case path == "/api/v3" || strings.HasPrefix(path, "/api/v3/"):
		return classifyAPI(req, strings.TrimPrefix(escaped, "/api/v3"), owner, repos)
	case path == "/api/graphql":
		return classifyAPI(req, "/graphql", owner, repos)
	case strings.HasPrefix(path, "/api/uploads/"):
		// GitHub Enterprise serves the uploads host's API under /api/uploads.
		return classifyReleaseUpload(req.Method, strings.TrimPrefix(escaped, "/api/uploads"), owner)
	}

	switch host {
	case resultsReceiverHost:
		return classifyResultsReceiver(req.Method, path)
	case uploadsHost:
		return classifyReleaseUpload(req.Method, escaped, owner)
	case releaseAssetsHost:
		return classifyReleaseAsset(req.Method, path, owner, repos)
	}
	if host == "codeload.github.com" || strings.HasSuffix(host, ".githubusercontent.com") {
		return classifyContentHost(req.Method, path, owner)
	}

	// Anything not recognized above is denied: no grant was reviewed for it.
	return credentials.Classification{}, credentials.ErrUnsupportedAction
}

// Owner returns the account the connection's installation is bound to, normalized.
// The broker matches it against RequestOwner to choose among same-host connections.
func (c *connector) Owner() string { return normalizeName(c.cfg.Owner) }

// Request subjects reported in RequestOwners, used in the unresolved denial.
const (
	subjectPath    = "request path"
	subjectGraphQL = "GraphQL document"
	subjectSearch  = "search query"
)

// RequestOwners returns the accounts and ids a request names: the path owner,
// else the owners and node ids of a GraphQL document, else the owners of a
// search query, else the repository id of a /repositories/{id} path or release
// asset. See docs/adr/2026-10-15-same-host-connection-selection.md.
func (c *connector) RequestOwners(req *http.Request) credentials.RequestOwners {
	if req == nil || req.URL == nil {
		return credentials.RequestOwners{Subject: subjectPath}
	}
	host := requestHost(req)
	segs := pathSegments(req.URL.Path)
	switch {
	case host == "api.github.com" || host == uploadsHost:
		return apiOwners(req, segs)
	case len(segs) > 0 && segs[0] == "api":
		// GitHub Enterprise serves REST under /api/v3, uploads under
		// /api/uploads and GraphQL at /api/graphql.
		if len(segs) > 1 && (segs[1] == "v3" || segs[1] == "uploads") {
			return apiOwners(req, segs[2:])
		}
		if len(segs) == 2 && segs[1] == "graphql" {
			return graphqlOwners(req)
		}
		return credentials.RequestOwners{Subject: subjectPath}
	case strings.HasSuffix(host, ".githubusercontent.com") && host != "raw.githubusercontent.com":
		return contentHostOwners(host, segs)
	case len(segs) >= 2:
		return pathOwner(segs[0])
	default:
		return credentials.RequestOwners{Subject: subjectPath}
	}
}

// apiOwners reads the owner of a REST path, or the owners named by a GraphQL
// document or search query.
func apiOwners(req *http.Request, segs []string) credentials.RequestOwners {
	switch {
	case len(segs) == 1 && segs[0] == "graphql":
		return graphqlOwners(req)
	case len(segs) > 0 && segs[0] == "search":
		return credentials.RequestOwners{Owners: searchOwners(req.URL.Query().Get("q")), Subject: subjectSearch}
	case isRepositoryIDPath(segs):
		return credentials.RequestOwners{RepoIDs: []string{segs[1]}, Subject: subjectPath}
	case len(segs) >= 2 && (segs[0] == "repos" || segs[0] == "orgs" || segs[0] == "users"):
		return pathOwner(segs[1])
	default:
		return credentials.RequestOwners{Subject: subjectPath}
	}
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// isRepositoryIDPath reports whether segs address /repositories/{id}/...
func isRepositoryIDPath(segs []string) bool {
	return len(segs) >= 2 && segs[0] == "repositories" && isDigits(segs[1])
}

func pathOwner(owner string) credentials.RequestOwners {
	return credentials.RequestOwners{Owners: []string{normalizeName(owner)}, Subject: subjectPath}
}

// searchOwners returns the owners of the repo:, org: and user: qualifiers in a
// search query. A qualifier negated with a leading - or NOT addresses no owner.
func searchOwners(q string) []string {
	var owners []string
	negated := false
	for term := range strings.FieldsSeq(q) {
		if negated || term == "NOT" {
			negated = term == "NOT"
			continue
		}
		key, value, ok := strings.Cut(strings.Trim(term, "()"), ":")
		value = strings.Trim(value, `"`)
		if !ok || value == "" {
			continue
		}
		switch strings.ToLower(key) {
		case "repo":
			if owner, _, ok := strings.Cut(value, "/"); ok && owner != "" {
				owners = append(owners, normalizeName(owner))
			}
		case "org", "user":
			owners = append(owners, normalizeName(value))
		}
	}
	return owners
}

// classifyGit classifies the git surfaces: smart HTTP, then LFS. ok=false
// means the request is neither.
func classifyGit(req *http.Request, owner string) (credentials.Classification, bool, error) {
	if cls, ok, err := classifyGitSmartHTTP(req, owner); ok || err != nil {
		return cls, ok, err
	}
	return classifyGitLFS(req, owner)
}

// classifyGitSmartHTTP recognizes the two well-known git smart-HTTP shapes:
//
//	GET  /{owner}/{repo}(.git)/info/refs?service=git-upload-pack    → contents:read
//	GET  /{owner}/{repo}(.git)/info/refs?service=git-receive-pack   → contents:write
//	POST /{owner}/{repo}(.git)/git-upload-pack                      → contents:read
//	POST /{owner}/{repo}(.git)/git-receive-pack                     → contents:write
//
// Returns (cls, true, nil) on a match, denying with ErrUnsupportedAction when
// the connection's declared owner does not match the path's owner segment.
// ok=false means the path is not a git smart-HTTP shape, so fall through.
func classifyGitSmartHTTP(req *http.Request, owner string) (credentials.Classification, bool, error) {
	path := req.URL.Path

	var action string
	switch {
	case strings.HasSuffix(path, "/info/refs"):
		switch req.URL.Query().Get("service") {
		case "git-upload-pack":
			action = ActionContentsRead
		case "git-receive-pack":
			action = ActionContentsWrite
		default:
			return credentials.Classification{}, false, nil
		}
	case strings.HasSuffix(path, "/git-upload-pack"):
		action = ActionContentsRead
	case strings.HasSuffix(path, "/git-receive-pack"):
		action = ActionContentsWrite
	default:
		return credentials.Classification{}, false, nil
	}

	qualifier := ""
	if segs := pathSegments(path); len(segs) >= 3 && owner != "" {
		if normalizeName(segs[0]) != owner {
			return credentials.Classification{}, true, credentials.ErrUnsupportedAction
		}
		qualifier = normalizeName(strings.TrimSuffix(segs[1], ".git"))
	}
	cls := credentials.Classification{Action: action, Qualifier: qualifier}
	if action == ActionContentsWrite {
		cls.Optional = []string{actionWorkflowsWrite}
	}
	return cls, true, nil
}

// Verb classes and category names, shared by the classifier and the minting
// permission table.
const (
	verbRead  = "read"
	verbWrite = "write"

	catMetadata    = "metadata"
	catContents    = "contents"
	catWorkflows   = "workflows"
	catIssues      = "issues"
	catPulls       = "pulls"
	catCI          = "ci"
	catDeployments = "deployments"
	catSecurity    = "security"
	catSecrets     = "secrets"
	catAdmin       = "admin"
	catMembers     = "members"      // organization-wide, never qualified
	catOrgProjects = "org_projects" // organization-wide, never qualified
)

// classifyAPI maps a REST/GraphQL API path (host prefix already stripped,
// still escaped) to category actions plus repository qualifier. A REST
// endpoint outside GitHub's permission data, or needing a permission no
// category holds, is refused. repos holds the resolved ids.
func classifyAPI(req *http.Request, path, owner string, repos map[string]string) (credentials.Classification, error) {
	segs := resolveRepositoryPath(pathSegments(path), repos)
	method := strings.ToUpper(req.Method)
	if method == http.MethodHead {
		method = http.MethodGet
	}
	switch {
	case len(segs) == 1 && segs[0] == "graphql":
		return classifyGraphQL(req, owner, repos)
	case len(segs) > 0 && segs[0] == "search":
		if cls, ok := classifySearch(req, segs, owner); ok && method == http.MethodGet {
			return cls, nil
		}
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	case isRepositoryIDPath(segs):
		// A repository id that did not resolve names no repository to classify by.
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	return classifyREST(method, segs, owner)
}

// resolveRepositoryPath rewrites a /repositories/{id} path whose id resolved to
// the /repos path it names, so it classifies with that path's owner check.
func resolveRepositoryPath(segs []string, repos map[string]string) []string {
	if !isRepositoryIDPath(segs) {
		return segs
	}
	repoOwner, name, ok := strings.Cut(repos[segs[1]], "/")
	if !ok {
		return segs
	}
	return append([]string{"repos", repoOwner, name}, segs[2:]...)
}

// classifyREST classifies a REST endpoint by its route in GitHub's data. A
// repository path is qualified by its repository once the owner matches.
func classifyREST(method string, segs []string, owner string) (credentials.Classification, error) {
	if hasDotSegment(segs) {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	route := matchRoute(method, segs)
	if route == nil {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	cls, ok := routeClassification(route)
	if !ok {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	if offersWorkflows(route) {
		cls.Optional = []string{actionWorkflowsWrite}
	}
	if owner != "" && len(segs) >= 3 && segs[0] == "repos" {
		if pathName(segs[1]) != owner {
			return credentials.Classification{}, credentials.ErrUnsupportedAction
		}
		cls.Qualifier = pathName(segs[2])
	}
	return cls, nil
}

// actionWorkflowsWrite is optional on a contents write, so the write can also
// change workflow files when the agent holds it. See ADR 2026-11-15 item 7.
const actionWorkflowsWrite = catWorkflows + ":" + verbWrite

// offersWorkflows reports whether GitHub's data lists a permission set for the
// route that adds workflows:write, as it does for contents, ref and release writes.
func offersWorkflows(r *restRoute) bool {
	return slices.ContainsFunc(r.Sets, func(s permissionSet) bool { return s["workflows"] == verbWrite })
}

// hasDotSegment reports whether a path segment, escaped or not, is "." or "..",
// which could resolve upstream to another route or repository.
func hasDotSegment(segs []string) bool {
	for _, s := range segs {
		if name, err := url.PathUnescape(s); err != nil || name == "." || name == ".." {
			return true
		}
	}
	return false
}

// pathName is an escaped owner or repository segment, unescaped and normalized.
func pathName(seg string) string {
	if s, err := url.PathUnescape(seg); err == nil {
		seg = s
	}
	return normalizeName(seg)
}

// classifySearch maps /search/{kind} to the category that owns the searched
// data. The repository qualifier is set when the query's repo: terms all name
// one repository of the connection's owner. Any other query classifies
// unqualified, so only an unqualified grant satisfies it. ok=false means the
// kind is not recognized.
func classifySearch(req *http.Request, segs []string, owner string) (credentials.Classification, bool) {
	if len(segs) != 2 {
		return credentials.Classification{}, false
	}
	cls := credentials.Classification{}
	switch segs[1] {
	case "issues":
		// Issue search also returns pull requests.
		cls.Action = catIssues + ":" + verbRead
		cls.Alternates = []string{catPulls + ":" + verbRead}
	case "labels":
		cls.Action = catIssues + ":" + verbRead
	case "code", "commits":
		cls.Action = ActionContentsRead
	case "repositories", "topics", "users":
		cls.Action = ActionMetadataRead
	default:
		return credentials.Classification{}, false
	}
	if owner != "" {
		cls.Qualifier = searchRepoQualifier(req.URL.Query().Get("q"), owner)
	}
	return cls, true
}

// searchRepoQualifier returns the repository name when every repo:owner/name
// term in q names the same repository of owner, and "" otherwise. Any term
// that could widen the query past that repository fails closed: NOT, OR, an
// org: or user: term, and a repo: term that is negated, grouped or quoted.
func searchRepoQualifier(q, owner string) string {
	name := ""
	for term := range strings.FieldsSeq(q) {
		lower := strings.ToLower(term)
		bare := strings.TrimPrefix(strings.Trim(lower, `()"`), "-")
		switch {
		case lower == "not" || lower == "or",
			strings.HasPrefix(bare, "org:"), strings.HasPrefix(bare, "user:"):
			return ""
		case !strings.Contains(bare, "repo:"):
			continue
		}
		ref, ok := strings.CutPrefix(lower, "repo:")
		if !ok || strings.ContainsAny(ref, `()"`) {
			return ""
		}
		o, r, ok := strings.Cut(ref, "/")
		if !ok || o != owner || r == "" || (name != "" && r != name) {
			return ""
		}
		name = r
	}
	return name
}

// resultsReceiverHost serves Actions job logs over Twirp RPC.
const resultsReceiverHost = "results-receiver.actions.githubusercontent.com"

// classifyResultsReceiver maps the Actions results receiver to ci:read, minting
// the actions permission alone.
// GET and HEAD are reads. A POST is a read only when it is a Twirp call to a
// Get or List method. Everything else is denied. The repository is in the RPC
// body, so the action is unqualified and needs an unqualified grant.
func classifyResultsReceiver(method, path string) (credentials.Classification, error) {
	read := false
	if verb, err := verbClass(method); err == nil && verb == verbRead {
		read = true
	} else if strings.EqualFold(method, http.MethodPost) {
		segs := pathSegments(path)
		if len(segs) >= 3 && segs[0] == "twirp" {
			rpc := segs[len(segs)-1]
			read = strings.HasPrefix(rpc, "Get") || strings.HasPrefix(rpc, "List")
		}
	}
	if !read {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	action := catCI + ":" + verbRead
	return credentials.Classification{Action: action, Permissions: map[string]map[string]string{action: {"actions": verbRead}}}, nil
}

// classifyContentHost handles the read-only download family
// (codeload.github.com, *.githubusercontent.com). Only reads are legitimate
// there; the repository qualifier is extracted when the path is owner-addressed
// (/{owner}/{repo}/…) and the owner matches. Opaque shapes (LFS object URLs)
// classify unqualified rather than denying, satisfiable only by an unqualified
// contents grant, per the qualifier pattern's fail-closed rule.
func classifyContentHost(method, path, owner string) (credentials.Classification, error) {
	verb, err := verbClass(method)
	if err != nil || verb != verbRead {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	qualifier := ""
	if segs := pathSegments(path); owner != "" && len(segs) >= 2 && normalizeName(segs[0]) == owner {
		qualifier = normalizeName(segs[1])
	}
	return credentials.Classification{Action: ActionContentsRead, Qualifier: qualifier}, nil
}

// releaseAssetsHost serves the signed download of a release asset, addressed
// by repository id.
const releaseAssetsHost = "release-assets.githubusercontent.com"

// contentHostOwners reads a content host path, which names no owner. A
// release asset names the repository id it belongs to.
func contentHostOwners(host string, segs []string) credentials.RequestOwners {
	if id := releaseAssetRepoID(segs); host == releaseAssetsHost && id != "" {
		return credentials.RequestOwners{RepoIDs: []string{id}, Subject: subjectPath}
	}
	return credentials.RequestOwners{Subject: subjectPath}
}

// releaseAssetRepoID returns the repository id of a release asset download path
// (/github-production-release-asset/{repo_id}/...), or "".
func releaseAssetRepoID(segs []string) string {
	if len(segs) >= 3 && segs[0] == "github-production-release-asset" && isDigits(segs[1]) {
		return segs[1]
	}
	return ""
}

// classifyReleaseAsset reads contents, qualified by the repository its id
// resolves to when that is the owner's. Otherwise it stays unqualified, as on
// the other content hosts.
func classifyReleaseAsset(method, path, owner string, repos map[string]string) (credentials.Classification, error) {
	cls, err := classifyContentHost(method, "/", owner)
	if err != nil {
		return cls, err
	}
	repoOwner, name, ok := strings.Cut(repos[releaseAssetRepoID(pathSegments(path))], "/")
	if ok && owner != "" && repoOwner == owner {
		cls.Qualifier = name
	}
	return cls, nil
}

// classifyGitLFS maps the git LFS API under /{owner}/{repo}(.git)/info/lfs/. A
// batch request reads or writes contents by its operation; listing locks reads
// contents and every other lock call writes them. ok=false means the path is
// not an LFS path.
func classifyGitLFS(req *http.Request, owner string) (credentials.Classification, bool, error) {
	segs := pathSegments(req.URL.Path)
	if requestHost(req) == "api.github.com" || len(segs) < 5 || segs[2] != "info" || segs[3] != "lfs" {
		return credentials.Classification{}, false, nil
	}
	action := ActionContentsWrite
	switch {
	case segs[4] == "objects" && len(segs) == 6 && segs[5] == "batch":
		op, err := lfsBatchOperation(req)
		if err != nil {
			return credentials.Classification{}, true, err
		}
		if op == "download" {
			action = ActionContentsRead
		}
	case segs[4] == "locks":
		if req.Method == http.MethodGet && len(segs) == 5 {
			action = ActionContentsRead
		}
	default:
		return credentials.Classification{}, true, credentials.ErrUnsupportedAction
	}
	qualifier, ok := lfsQualifier(segs, owner)
	if !ok {
		return credentials.Classification{}, true, credentials.ErrUnsupportedAction
	}
	return credentials.Classification{Action: action, Qualifier: qualifier}, true, nil
}

// lfsQualifier is the repository an LFS path names. ok is false for a foreign
// owner or a dot segment.
func lfsQualifier(segs []string, owner string) (string, bool) {
	if hasDotSegment(segs) {
		return "", false
	}
	if owner == "" {
		return "", true
	}
	if normalizeName(segs[0]) != owner {
		return "", false
	}
	return normalizeName(strings.TrimSuffix(segs[1], ".git")), true
}

// lfsBatchOperation reads the batch request's operation, matching the key
// exactly as the LFS server does. The body is restored for forwarding.
func lfsBatchOperation(req *http.Request) (string, error) {
	buf, reason := bufferGraphQLBody(req)
	if reason != "" {
		return "", credentials.ErrUnsupportedAction
	}
	var body map[string]json.RawMessage
	var op string
	if json.Unmarshal(buf, &body) != nil || json.Unmarshal(body["operation"], &op) != nil {
		return "", credentials.ErrUnsupportedAction
	}
	if op != "download" && op != "upload" {
		return "", credentials.ErrUnsupportedAction
	}
	return op, nil
}

// uploadsHost serves release asset uploads.
const uploadsHost = "uploads.github.com"

// classifyReleaseUpload maps POST /repos/{owner}/{repo}/releases/{id}/assets on
// the uploads host to contents:write on the repository. Nothing else is served.
func classifyReleaseUpload(method, path, owner string) (credentials.Classification, error) {
	segs := pathSegments(path)
	if method != http.MethodPost || len(segs) != 6 || segs[0] != "repos" || segs[3] != "releases" || segs[5] != "assets" || hasDotSegment(segs) {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	cls := credentials.Classification{Action: ActionContentsWrite}
	if owner != "" {
		if pathName(segs[1]) != owner {
			return credentials.Classification{}, credentials.ErrUnsupportedAction
		}
		cls.Qualifier = pathName(segs[2])
	}
	return cls, nil
}

// verbClass maps an HTTP method to the read/write verb class.
func verbClass(method string) (string, error) {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return verbRead, nil
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return verbWrite, nil
	default:
		return "", credentials.ErrUnsupportedAction
	}
}

// requestHost returns the request's destination host, without any port.
func requestHost(req *http.Request) string {
	h := req.Host
	if h == "" {
		h = req.URL.Host
	}
	h = strings.ToLower(strings.TrimSpace(h))
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i+1:], "]") {
		h = h[:i]
	}
	// The registry matches a fully-qualified "github.com." to the same connections.
	return strings.TrimSuffix(h, ".")
}

// pathSegments splits a URL path into non-empty segments.
func pathSegments(path string) []string {
	var out []string
	for s := range strings.SplitSeq(path, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// normalizeName lowercases and trims a GitHub owner or repository name (GitHub
// treats both case-insensitively).
func normalizeName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// permissionLevels ranks GitHub App permission levels for ceiling intersection.
var permissionLevels = map[string]int{verbRead: 1, verbWrite: 2, "admin": 3}

// mintPermissions is the permission set for one authorized action: exactly
// the permissions the classification named for it when it named any, else
// everything the action's category covers that the installation holds, since
// GitHub refuses a token asking for more. Either is capped by the ceiling.
func mintPermissions(action string, exact map[string]map[string]string, ceiling, installationPerms map[string]string) map[string]string {
	perms, ok := exact[action]
	if !ok {
		derived := permissionsFor(action, ceiling)
		if installationPerms != nil {
			applyCeiling(derived, installationPerms)
		}
		return derived
	}
	derived := maps.Clone(perms)
	derived[catMetadata] = verbRead
	applyCeiling(derived, ceiling)
	return derived
}

// writeOnlyPermissions are GitHub App permissions granted only at write. A
// read-level token leaves them out, since GitHub refuses a token asking for
// them at read.
var writeOnlyPermissions = map[string]bool{"workflows": true}

// permissionsFor derives the installation-token permission set for the
// classified action's category, intersected with the connection's declared
// ceiling. An action outside the categories mints metadata alone.
func permissionsFor(action string, ceiling map[string]string) map[string]string {
	category, verb := splitAction(action)
	derived := map[string]string{catMetadata: verbRead}
	for _, key := range categoryPermissions[category] {
		if verb != verbRead || !writeOnlyPermissions[key] {
			derived[key] = verb
		}
	}
	applyCeiling(derived, ceiling)
	return derived
}

// applyCeiling intersects the derived permission set with the connection's
// declared ceiling in place: permissions absent from the ceiling are dropped
// (except the implicitly-granted metadata read), and any level above the
// ceiling is lowered to it. A nil/empty ceiling means "no ceiling declared" and
// leaves the set unchanged.
func applyCeiling(derived, ceiling map[string]string) {
	if len(ceiling) == 0 {
		return
	}
	for key, level := range derived {
		ceilLevel, ok := ceiling[key]
		switch {
		case !ok && key == catMetadata:
			// GitHub grants metadata read on every installation token
			// implicitly; keep it even when the ceiling omits it.
		case !ok:
			delete(derived, key)
		case permissionLevels[ceilLevel] < permissionLevels[level]:
			derived[key] = ceilLevel
		}
	}
}

// needsInstallationPerms reports whether any action mints its category's
// permissions rather than exact ones, which are then capped by the
// installation's actual grants. Metadata is on every installation.
func needsInstallationPerms(actions []string, exact map[string]map[string]string) bool {
	for _, a := range actions {
		_, isExact := exact[a]
		if category, _ := splitAction(a); !isExact && category != catMetadata {
			return true
		}
	}
	return false
}

// splitAction splits an action fragment at its last colon into category and
// verb. A fragment with no colon yields (fragment, "read") defensively.
func splitAction(action string) (category, verb string) {
	if i := strings.LastIndex(action, ":"); i > 0 {
		return action[:i], action[i+1:]
	}
	return action, verbRead
}

// reposFor derives the mint-time repository narrowing from the request's
// classified repository. An unqualified call narrows to nothing, so the token
// covers the installation: which repositories an agent may reach is expressed
// by its grant, and the installation is the outer ceiling on all of them.
func reposFor(qualifier string) []string {
	if qualifier == "" {
		return nil
	}
	return []string{qualifier}
}

// installationPermissions returns the App installation's permission set,
// fetching from GitHub if the cached entry has expired. Results are cached for
// instPermsCacheTTL to bound API calls across concurrent mints.
// Double-check locking: the cache is read under the lock; on miss, the API call
// runs unlocked, then re-checks under the lock before writing, so concurrent
// callers that both see a stale entry each make the API call but the last writer
// wins with a consistent result.
func (c *connector) installationPermissions(ctx context.Context, appJWT string) (map[string]string, error) {
	a, installationID := c.adapter, c.cfg.InstallationID
	// Two GitHub instances can issue the same installation id.
	key := fmt.Sprintf("%s|%d", c.cfg.APIBaseURL, installationID)
	a.mu.Lock()
	if cached, ok := a.instPermsCache[key]; ok && a.now().Before(cached.expiresAt) {
		perms := maps.Clone(cached.perms)
		a.mu.Unlock()
		return perms, nil
	}
	a.mu.Unlock()

	perms, err := c.api.GetInstallationPermissions(ctx, appJWT, installationID)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	// Double-check: another goroutine may have populated the cache while we
	// were fetching. Prefer its entry if it arrived first and is still valid.
	if cached, ok := a.instPermsCache[key]; ok && a.now().Before(cached.expiresAt) {
		perms = maps.Clone(cached.perms)
		a.mu.Unlock()
		return perms, nil
	}
	a.instPermsCache[key] = cachedInstPerms{
		perms:     maps.Clone(perms),
		expiresAt: a.now().Add(instPermsCacheTTL),
	}
	a.mu.Unlock()

	return perms, nil
}

// errNoLookupPermissions is returned when the installation grants none of the
// lookup permissions.
var errNoLookupPermissions = errors.New("installation grants no permission a node lookup can use")

// lookupPermissions maps a held category to the read permissions a node id
// lookup token may carry for it. A parent grant, which names no category (""),
// reads every one.
var lookupPermissions = map[string][]string{
	catMetadata: {"metadata"},
	catContents: {"contents"},
	catIssues:   {"issues"},
	catPulls:    {"pull_requests"},
	catCI:       {"checks", "actions"},
	"":          {"metadata", "contents", "issues", "pull_requests", "discussions", "checks", "actions"},
}

// NodeRepositories resolves node ids with a read-only installation token
// limited to categories, the ones the caller holds, and to the repositories in
// repos when it is not nil. An object in a repository
// resolves to its "owner/name", and any other object to its type, such as
// "User", which never contains a slash. Ids the token cannot see are absent.
// complete is false when GitHub answered with errors, so absent ids may not be
// unseen. See docs/adr/2026-10-15-same-host-connection-selection.md.
func (c *connector) NodeRepositories(ctx context.Context, ids, categories, repos []string) (map[string]string, bool, error) {
	token, err := c.lookupToken(ctx, categories, repos)
	if err != nil {
		return nil, false, err
	}
	nodes, complete, err := c.api.NodeRepositories(ctx, token, ids)
	if err != nil {
		return nil, false, fmt.Errorf("node repository lookup: %w", err)
	}
	out := make(map[string]string, len(nodes))
	for id, n := range nodes {
		out[id] = n.Type
		if n.Repository.Name != "" {
			out[id] = n.Repository.Owner + "/" + n.Repository.Name
		}
	}
	return out, complete, nil
}

// Repositories resolves numeric repository ids to "owner/name" with the same
// read-only token as NodeRepositories. Ids the token cannot see are absent,
// and any other failure is an error, so the result is always complete.
func (c *connector) Repositories(ctx context.Context, ids, categories, repos []string) (map[string]string, bool, error) {
	token, err := c.lookupToken(ctx, categories, repos)
	if err != nil {
		return nil, false, err
	}
	found, err := c.api.Repositories(ctx, token, ids)
	if err != nil {
		return nil, false, fmt.Errorf("repository lookup: %w", err)
	}
	out := make(map[string]string, len(found))
	for id, r := range found {
		out[id] = r.Owner + "/" + r.Name
	}
	return out, true, nil
}

// lookupToken returns a read-only installation token limited to categories, and
// to the named repositories when repos is not nil.
func (c *connector) lookupToken(ctx context.Context, categories, repos []string) (string, error) {
	a, conn, cfg := c.adapter, c.conn, c.cfg
	pem, err := a.secrets.Resolve(ctx, conn.SecretRef)
	if err != nil {
		return "", fmt.Errorf("resolve github app secret: %w", err)
	}
	appJWT, err := signAppJWT(cfg.AppID, pem, a.now())
	if err != nil {
		return "", fmt.Errorf("sign github app jwt: %w", err)
	}
	installationPerms, err := c.installationPermissions(ctx, appJWT)
	if err != nil {
		return "", fmt.Errorf("fetch installation permissions: %w", err)
	}
	perms := map[string]string{}
	for _, category := range append([]string{"metadata"}, categories...) {
		for _, key := range lookupPermissions[category] {
			if permissionLevels[installationPerms[key]] >= permissionLevels[verbRead] {
				perms[key] = verbRead
			}
		}
	}
	// An empty set would mint a token with every installation permission.
	if len(perms) == 0 {
		return "", errNoLookupPermissions
	}

	// Prefixed so Mint never returns a lookup token, which carries no injected header.
	cacheKey := "lookup|" + c.cacheKey(repos, perms)
	token := ""
	if cred, ok := a.cached(cacheKey); ok {
		token = cred.Token
	} else {
		tok, mintErr := c.api.CreateInstallationToken(ctx, appJWT, cfg.InstallationID, ghclient.InstallationTokenRequest{Repositories: repos, Permissions: perms})
		if mintErr != nil {
			return "", fmt.Errorf("mint lookup token: %w", mintErr)
		}
		a.store(cacheKey, credentials.Credential{Token: tok.Token, ExpiresAt: tok.ExpiresAt})
		token = tok.Token
	}
	return token, nil
}

// Mint returns a cached or freshly minted installation token, formatted as the
// git smart-HTTP Basic credential and narrowed to the authorized actions'
// permissions and the request's repository.
func (c *connector) Mint(ctx context.Context, id credentials.CallerIdentity) (credentials.Credential, error) {
	a, conn, cfg := c.adapter, c.conn, c.cfg

	repos := reposFor(id.Qualifier)

	// An action minting its whole category, with no declared ceiling, is capped
	// by the installation's actual grants: GitHub rejects the entire mint with
	// 422 when it asks for a permission the installation lacks. The grants are
	// cached (instPermsCacheTTL); the App JWT is only signed when that is cold.
	actions := append([]string{id.Action}, id.AlsoAuthorized...)
	var installationPerms map[string]string
	if needsInstallationPerms(actions, id.Permissions) && len(cfg.Permissions) == 0 {
		pem, err := a.secrets.Resolve(ctx, conn.SecretRef)
		if err != nil {
			return credentials.Credential{}, fmt.Errorf("resolve github app secret: %w", err)
		}
		appJWT, err := signAppJWT(cfg.AppID, pem, a.now())
		if err != nil {
			return credentials.Credential{}, fmt.Errorf("sign github app jwt: %w", err)
		}
		installationPerms, err = c.installationPermissions(ctx, appJWT)
		if err != nil {
			return credentials.Credential{}, fmt.Errorf("fetch installation permissions: %w", err)
		}
	}

	perms := mintPermissions(id.Action, id.Permissions, cfg.Permissions, installationPerms)
	// Alternates the grant also holds widen the token, each at no more than its
	// own derived level, so the credential never exceeds what was authorized.
	for _, alt := range id.AlsoAuthorized {
		for key, level := range mintPermissions(alt, id.Permissions, cfg.Permissions, installationPerms) {
			if permissionLevels[level] > permissionLevels[perms[key]] {
				perms[key] = level
			}
		}
	}

	cacheKey := c.cacheKey(repos, perms)
	if cred, ok := a.cached(cacheKey); ok {
		return cred, nil
	}

	pem, err := a.secrets.Resolve(ctx, conn.SecretRef)
	if err != nil {
		return credentials.Credential{}, fmt.Errorf("resolve github app secret: %w", err)
	}
	appJWT, err := signAppJWT(cfg.AppID, pem, a.now())
	if err != nil {
		return credentials.Credential{}, fmt.Errorf("sign github app jwt: %w", err)
	}

	tok, err := c.api.CreateInstallationToken(ctx, appJWT, cfg.InstallationID, ghclient.InstallationTokenRequest{
		Repositories: repos,
		Permissions:  perms,
	})
	if err != nil {
		// A 422 permissions rejection is the App installation's own ceiling.
		// kora authorized the action, but the App is not granted this
		// permission level. Translate to the adapter-agnostic sentinel so the
		// broker returns a forbidden, not a 500.
		if errors.Is(err, ghclient.ErrInstallationPermissions) {
			return credentials.Credential{}, fmt.Errorf("%w: %s on %q: %w",
				credentials.ErrCredentialScopeRejected, id.Action, id.Qualifier, err)
		}
		return credentials.Credential{}, fmt.Errorf("create installation token: %w", err)
	}

	cred := credentials.Credential{
		Token:     tok.Token,
		Header:    "Authorization",
		Value:     basicAuth("x-access-token", tok.Token),
		ExpiresAt: tok.ExpiresAt,
	}
	a.store(cacheKey, cred)

	a.logger.Info(ctx, "minted github installation token",
		logging.Field{Key: "connection", Value: conn.Name},
		logging.Field{Key: "tenant_id", Value: id.TenantID},
		logging.Field{Key: "run_id", Value: id.RunID},
		logging.Field{Key: "action", Value: id.Action},
		logging.Field{Key: "also_authorized", Value: strings.Join(id.AlsoAuthorized, ",")},
		logging.Field{Key: "repository", Value: id.Qualifier},
		logging.Field{Key: "expires_at", Value: tok.ExpiresAt.UTC().Format(time.RFC3339)},
	)
	return cred, nil
}

// ListQualifierValues enumerates the installation's repository names for the
// connector attachment picker (the egress gateway's optional
// QualifierEnumerator capability). It resolves a metadata-scoped installation
// token, reusing the cache, and lists the installation's repositories.
func (c *connector) ListQualifierValues(ctx context.Context) ([]string, error) {
	cred, err := c.Mint(ctx, credentials.CallerIdentity{
		TenantID: c.conn.TenantID,
		Action:   ActionMetadataRead,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve metadata token for repository listing: %w", err)
	}
	repos, err := c.api.ListInstallationRepositories(ctx, cred.Token)
	if err != nil {
		return nil, fmt.Errorf("list installation repositories: %w", err)
	}
	return repos, nil
}

// MintStandalone returns an installation token across the installation's
// repositories. With no requested permissions it carries the declared
// ceiling, or the installation's own permissions when none is declared: the
// tool-gateway sends it to the integration's MCP server. kora-triggers asks
// for the few permissions its feedback writes need.
func (c *connector) MintStandalone(ctx context.Context, requested map[string]string) (credentials.Credential, error) {
	a, conn, cfg := c.adapter, c.conn, c.cfg
	// A request with no permissions gets every permission of the installation.
	perms := cfg.Permissions
	if len(requested) > 0 {
		if err := withinCeiling(requested, cfg.Permissions); err != nil {
			return credentials.Credential{}, err
		}
		perms = requested
	}

	// Prefixed so the egress path never returns this token for a narrower request.
	cacheKey := "standalone|" + c.cacheKey(nil, perms)
	if cred, ok := a.cached(cacheKey); ok {
		return cred, nil
	}
	pem, err := a.secrets.Resolve(ctx, conn.SecretRef)
	if err != nil {
		return credentials.Credential{}, fmt.Errorf("resolve github app secret: %w", err)
	}
	appJWT, err := signAppJWT(cfg.AppID, pem, a.now())
	if err != nil {
		return credentials.Credential{}, fmt.Errorf("sign github app jwt: %w", err)
	}
	tok, err := c.api.CreateInstallationToken(ctx, appJWT, cfg.InstallationID, ghclient.InstallationTokenRequest{Permissions: perms})
	if err != nil {
		if errors.Is(err, ghclient.ErrInstallationPermissions) {
			return credentials.Credential{}, fmt.Errorf("%w: the connection's permissions: %w", credentials.ErrCredentialScopeRejected, err)
		}
		return credentials.Credential{}, fmt.Errorf("create installation token: %w", err)
	}
	cred := credentials.Credential{Token: tok.Token, ExpiresAt: tok.ExpiresAt}
	a.store(cacheKey, cred)

	a.logger.Info(ctx, "minted github installation token for the connection",
		logging.Field{Key: "connection", Value: conn.Name},
		logging.Field{Key: "tenant_id", Value: conn.TenantID},
		logging.Field{Key: "expires_at", Value: tok.ExpiresAt.UTC().Format(time.RFC3339)},
	)
	return cred, nil
}

func (a *Adapter) cached(key string) (credentials.Credential, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cred, ok := a.cache[key]
	if !ok {
		return credentials.Credential{}, false
	}
	if a.now().After(cred.ExpiresAt.Add(-cacheSafetyMargin)) {
		delete(a.cache, key)
		return credentials.Credential{}, false
	}
	return cred, true
}

func (a *Adapter) store(key string, cred credentials.Credential) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Bound growth: once the cache crosses the threshold, sweep out every entry
	// already past its safety margin before inserting. Live entries are bounded by
	// real usage (connections × repositories × categories); this stops dead keys
	// lingering.
	if len(a.cache) >= cacheEvictThreshold {
		now := a.now()
		for k, c := range a.cache {
			if now.After(c.ExpiresAt.Add(-cacheSafetyMargin)) {
				delete(a.cache, k)
			}
		}
	}
	a.cache[key] = cred
}

// cacheKey scopes a cached token to the connection and the exact derived
// repository/permission set minted, so a narrower request never reuses a
// broader token. Repository names are quoted, so a comma in a grant's qualifier
// cannot collide with a list of two.
//
// The App, the installation and the API base URL are in the key. The
// connection's ID survives an edit, and a token minted before the edit must
// not be injected after it.
func (c *connector) cacheKey(repos []string, perms map[string]string) string {
	rs := slices.Sorted(slices.Values(repos))
	ps := make([]string, 0, len(perms))
	for k, v := range perms {
		ps = append(ps, k+"="+v)
	}
	slices.Sort(ps)
	return fmt.Sprintf("%s|%q|%d|%q|%q|%s", c.conn.ID, c.cfg.AppID, c.cfg.InstallationID, c.cfg.APIBaseURL, rs, strings.Join(ps, ","))
}

// signAppJWT signs a GitHub App authentication JWT (RS256) with the App's
// private key, used to mint installation tokens.
func signAppJWT(appID string, privateKeyPEM []byte, now time.Time) (string, error) {
	key, err := jwt.ParseRSAPrivateKeyFromPEM(privateKeyPEM)
	if err != nil {
		return "", fmt.Errorf("parse rsa private key: %w", err)
	}
	claims := jwt.RegisteredClaims{
		Issuer:    appID,
		IssuedAt:  jwt.NewNumericDate(now.Add(-appJWTSkew)),
		ExpiresAt: jwt.NewNumericDate(now.Add(appJWTTTL)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
	if err != nil {
		return "", fmt.Errorf("sign github app jwt: %w", err)
	}
	return signed, nil
}

// basicAuth returns an HTTP Basic credential value for user:pass. git smart-HTTP
// authenticates a GitHub App installation token as user "x-access-token".
func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// withinCeiling refuses a requested permission that a declared ceiling omits
// or holds at a lower level. With no ceiling, GitHub refuses what the
// installation lacks.
func withinCeiling(requested, ceiling map[string]string) error {
	if len(ceiling) == 0 {
		return nil
	}
	for key, level := range requested {
		ceilLevel, ok := ceiling[key]
		if !ok || permissionLevels[ceilLevel] < permissionLevels[level] {
			return fmt.Errorf("%w: %s:%s", credentials.ErrPermissionAboveCeiling, key, level)
		}
	}
	return nil
}
