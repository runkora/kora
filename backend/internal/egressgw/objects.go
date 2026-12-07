package egressgw

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/runkora/kora/backend/internal/credentials"
	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/integrations/github"
	"github.com/runkora/kora/backend/internal/platform/integrations/gitlab"
)

// The objects a run creates through the gateway: a branch a git push creates,
// a GitHub pull request and a GitLab merge request (docs/adr/2026-12-07-run-linking.md, T5).
// The gateway reads them from copies of the request and response and never alters either.

// Bounds on the copies an observation reads. A larger body is not observed.
const (
	maxObservedRequest  = 64 << 10
	maxObservedResponse = 1 << 20
)

// observedKind is what an observed request creates.
type observedKind int

const (
	observeGitPush observedKind = iota + 1
	observeGitHubPull
	observeGitHubGraphQL
	observeGitLabMergeRequest
)

var (
	githubPullsPath  = regexp.MustCompile(`^(/api/v3)?/repos/[^/]+/[^/]+/pulls$`)
	gitlabMRsPath    = regexp.MustCompile(`^/api/v4/projects/[^/]+/merge_requests$`)
	githubGraphQLURL = regexp.MustCompile(`^(/api)?/graphql$`)
)

// connectionProvider is the integration provider of the connection a request went through, "" for none.
func connectionProvider(c *credentials.Connection) string {
	if c == nil {
		return ""
	}
	if c.Provider != "" {
		return c.Provider
	}
	if c.Adapter == credentials.AdapterGitHubApp {
		return github.Provider
	}
	return ""
}

// observedKindOf reports what a request through a connection of provider creates, 0 for nothing observed.
func observedKindOf(r *http.Request, provider string) observedKind {
	if r.Method != http.MethodPost {
		return 0
	}
	// A GitLab project path is escaped in the URL, such as group%2Fproj.
	path := r.URL.EscapedPath()
	switch {
	case strings.HasSuffix(path, "/git-receive-pack") && (provider == github.Provider || provider == gitlab.Provider):
		return observeGitPush
	case provider == github.Provider && githubPullsPath.MatchString(path):
		return observeGitHubPull
	case provider == github.Provider && githubGraphQLURL.MatchString(path):
		return observeGitHubGraphQL
	case provider == gitlab.Provider && gitlabMRsPath.MatchString(path):
		return observeGitLabMergeRequest
	}
	return 0
}

// observedObjects parses what an observed request created from its request
// and response copies. host and path are the request's. body is the response
// body as the upstream sent it, before any decoding.
func observedObjects(kind observedKind, provider, host, path string, status int, encoding string, request, body []byte) []agentsclient.RunSource {
	body, ok := decodedBody(encoding, body)
	if !ok {
		return nil
	}
	switch kind {
	case observeGitPush:
		if status != http.StatusOK {
			return nil
		}
		return createdBranches(provider, host, strings.TrimSuffix(path, "/git-receive-pack"), request, body)
	case observeGitHubPull:
		if status != http.StatusCreated {
			return nil
		}
		return githubPullRequest(host, path, body)
	case observeGitHubGraphQL:
		if status != http.StatusOK || !createsPullRequest(request) {
			return nil
		}
		return githubGraphQLPullRequest(host, body)
	case observeGitLabMergeRequest:
		if status != http.StatusCreated {
			return nil
		}
		return gitlabMergeRequest(host, body)
	}
	return nil
}

// decodedBody undoes a gzip content encoding, within maxObservedResponse. Any other encoding is not read.
func decodedBody(encoding string, body []byte) ([]byte, bool) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "identity":
		return body, true
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, false
		}
		out, err := io.ReadAll(io.LimitReader(zr, maxObservedResponse+1))
		if err != nil || len(out) > maxObservedResponse {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

// createdBranches are the branches a receive-pack request created and the
// upstream accepted: a command whose old object id is all zeros, reported ok.
// An updated branch is not recorded. The gateway does not know the default
// branch, and a push to it must never link runs.
func createdBranches(provider, host, repoPath string, request, report []byte) []agentsclient.RunSource {
	accepted := acceptedRefs(report)
	var out []agentsclient.RunSource
	for _, line := range pktLines(request) {
		fields := strings.Fields(strings.SplitN(string(line), "\x00", 2)[0])
		if len(fields) != 3 || strings.Trim(fields[0], "0") != "" || !isObjectID(fields[0]) {
			continue
		}
		ref, ok := strings.CutPrefix(fields[2], "refs/heads/")
		if !ok || !accepted[fields[2]] {
			continue
		}
		if src, ok := branchSource(provider, "https://"+host+repoPath, ref, true); ok {
			out = append(out, src)
		}
	}
	return out
}

func isObjectID(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && (len(s) == 40 || len(s) == 64)
}

// acceptedRefs are the refs a receive-pack report marks ok. A report may be
// wrapped in side-band packets, and band 1 then carries it.
func acceptedRefs(report []byte) map[string]bool {
	var inner []byte
	lines := pktLines(report)
	for _, l := range lines {
		if len(l) > 0 && l[0] == 1 {
			inner = append(inner, l[1:]...)
		}
	}
	if inner != nil {
		lines = pktLines(inner)
	}
	out := map[string]bool{}
	for _, l := range lines {
		if ref, ok := strings.CutPrefix(strings.TrimRight(string(l), "\n"), "ok "); ok {
			out[ref] = true
		}
	}
	return out
}

// pktLines splits git pkt-lines up to the first flush packet or the end of data.
func pktLines(data []byte) [][]byte {
	lines, _ := pktLinesFlushed(data)
	return lines
}

// pktLinesFlushed is pktLines, and whether a flush packet ended the lines.
func pktLinesFlushed(data []byte) ([][]byte, bool) {
	var out [][]byte
	for len(data) >= 4 {
		n, err := strconv.ParseUint(string(data[:4]), 16, 16)
		if err == nil && n == 0 {
			return out, true
		}
		if err != nil || int(n) > len(data) || n < 4 {
			break
		}
		out = append(out, data[4:n])
		data = data[n:]
	}
	return out, false
}

// pushCommandsRead reports whether a receive-pack request copy holds every
// command: the flush packet that ends them came within the copy.
func pushCommandsRead(request []byte) bool {
	_, flushed := pktLinesFlushed(request)
	return flushed
}

// acceptedSource reports whether kora-agents accepts a source's sizes. The
// gateway drops one it would refuse, so the rest of a report still records.
func acceptedSource(s agentsclient.RunSource) bool {
	o := s.Object
	return len(s.URL) <= agentsclient.MaxRunSourceURLBytes && o != nil && len(o.Key) <= agentsclient.MaxRunObjectKeyBytes &&
		utf8.RuneCountInString(o.Ref) <= agentsclient.MaxRunObjectRefRunes
}

// branchSource is a branch of the repository at repoURL, an https clone or web
// URL. linkable is false for a branch that may be the repository's default branch.
func branchSource(provider, repoURL, ref string, linkable bool) (agentsclient.RunSource, bool) {
	var obj integrations.Object
	var web string
	switch provider {
	case github.Provider:
		repo, ok := github.ParseRepoURL(repoURL)
		if !ok {
			return agentsclient.RunSource{}, false
		}
		if obj, ok = repo.Branch(ref, !linkable); !ok {
			return agentsclient.RunSource{}, false
		}
		web = "https://" + repo.Host + "/" + repo.Owner + "/" + repo.Name + "/tree/" + escapeRef(ref)
	case gitlab.Provider:
		project, ok := gitlab.ParseProjectURL(repoURL)
		if !ok {
			return agentsclient.RunSource{}, false
		}
		if obj, ok = project.Branch(ref, !linkable); !ok {
			return agentsclient.RunSource{}, false
		}
		web = "https://" + project.Host + "/" + project.Path + "/-/tree/" + escapeRef(ref)
	default:
		return agentsclient.RunSource{}, false
	}
	return runSource("branch", web, "branch "+ref, provider, obj), true
}

func escapeRef(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// githubPullRequest reads a pull request from the 201 body of POST
// /repos/{owner}/{repo}/pulls to host. The pull request must be in the
// repository the path names. Its head branch links only when the response
// shows it is not the head repository's default branch.
func githubPullRequest(host, path string, body []byte) []agentsclient.RunSource {
	var pr struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
		Head    struct {
			Ref  string `json:"ref"`
			Repo *struct {
				HTMLURL       string `json:"html_url"`
				DefaultBranch string `json:"default_branch"`
			} `json:"repo"`
		} `json:"head"`
	}
	if json.Unmarshal(body, &pr) != nil {
		return nil
	}
	target, ok := github.ParseRepoURL("https://" + host + path)
	if !ok {
		return nil
	}
	out := pullRequestSource(host, pr.HTMLURL)
	if out == nil || out[0].Object.Key != mustPullRequestKey(target, strconv.Itoa(pr.Number)) {
		return nil
	}
	if r := pr.Head.Repo; r != nil && pr.Head.Ref != "" {
		linkable := r.DefaultBranch != "" && pr.Head.Ref != r.DefaultBranch
		if src, ok := branchSource(github.Provider, r.HTMLURL, pr.Head.Ref, linkable); ok {
			out = append(out, src)
		}
	}
	return out
}

// mustPullRequestKey is the key of pull request n in repo, "" when n is not a number.
func mustPullRequestKey(repo github.Repo, n string) string {
	obj, ok := repo.PullRequest(n)
	if !ok {
		return ""
	}
	return obj.Key()
}

// webHost is the web host of a GitHub API host: api.github.com serves github.com.
func webHost(host string) string {
	host = integrations.ObjectHost(host)
	if host == "api.github.com" {
		return "github.com"
	}
	return host
}

// createsPullRequest reports whether a GraphQL request is one mutation whose
// only root field is an unaliased createPullRequest that selects an unaliased
// pullRequest.url. The agent writes the document. An alias or another field
// could make a query's response read like a created pull request.
func createsPullRequest(request []byte) bool {
	query, operation, ok := graphqlEnvelope(request)
	if !ok {
		return false
	}
	doc, err := parser.ParseQueryWithTokenLimit(&ast.Source{Input: query}, graphqlTokenLimit)
	if err != nil || len(doc.Operations) != 1 || len(doc.Fragments) != 0 || doc.Operations[0].Operation != ast.Mutation ||
		(operation != "" && operation != doc.Operations[0].Name) {
		return false
	}
	pr, ok := soleField(doc.Operations[0].SelectionSet, "createPullRequest")
	if !ok {
		return false
	}
	pull, ok := selectedField(pr.SelectionSet, "pullRequest")
	if !ok {
		return false
	}
	_, ok = selectedField(pull.SelectionSet, "url")
	return ok
}

// graphqlEnvelope reads a GraphQL request body strictly: one object whose keys
// are exactly query, variables and operationName, each at most once. encoding/json
// matches keys without case and keeps the last duplicate. Another reader of the
// same body could then run a different query than the one checked.
func graphqlEnvelope(body []byte) (query, operation string, ok bool) {
	fields, ok := graphqlFields(body)
	if !ok || json.Unmarshal(fields["query"], &query) != nil || query == "" {
		return "", "", false
	}
	if raw, set := fields["operationName"]; set && string(raw) != "null" && json.Unmarshal(raw, &operation) != nil {
		return "", "", false
	}
	return query, operation, true
}

// graphqlFields reads the one object a body holds, refusing a duplicate or unknown key and trailing data.
func graphqlFields(body []byte) (map[string]json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		key, isKey := tok.(string)
		_, seen := fields[key]
		if err != nil || !isKey || seen || (key != "query" && key != "variables" && key != "operationName") {
			return nil, false
		}
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return nil, false
		}
		fields[key] = raw
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	_, err := dec.Token()
	return fields, errors.Is(err, io.EOF)
}

// graphqlTokenLimit bounds the parser's work on a document the agent wrote.
const graphqlTokenLimit = 20000

// soleField is the only selection of set when it is the unaliased field name.
func soleField(set ast.SelectionSet, name string) (*ast.Field, bool) {
	if len(set) != 1 {
		return nil, false
	}
	return selectedField(set, name)
}

// selectedField is the unaliased field name in set. A field whose response key
// is name but whose field is another fails.
func selectedField(set ast.SelectionSet, name string) (*ast.Field, bool) {
	var found *ast.Field
	for _, sel := range set {
		f, ok := sel.(*ast.Field)
		if !ok {
			return nil, false
		}
		key := f.Alias
		if key == "" {
			key = f.Name
		}
		if key != name {
			continue
		}
		if f.Name != name || found != nil {
			return nil, false
		}
		found = f
	}
	return found, found != nil
}

// githubGraphQLPullRequest reads a pull request from a createPullRequest
// mutation's response to host. A response with errors records nothing.
func githubGraphQLPullRequest(host string, body []byte) []agentsclient.RunSource {
	var resp struct {
		Errors json.RawMessage `json:"errors"`
		Data   struct {
			CreatePullRequest struct {
				PullRequest struct {
					URL string `json:"url"`
				} `json:"pullRequest"`
			} `json:"createPullRequest"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &resp) != nil || (len(resp.Errors) > 0 && string(resp.Errors) != "null") {
		return nil
	}
	return pullRequestSource(host, resp.Data.CreatePullRequest.PullRequest.URL)
}

// pullRequestSource is the pull request at a web URL such as
// https://github.com/acme/api/pull/12, on the web host of the API host the request went to.
func pullRequestSource(host, webURL string) []agentsclient.RunSource {
	repo, ok := github.ParseRepoURL(webURL)
	if !ok || repo.Host != webHost(host) {
		return nil
	}
	u, err := url.Parse(webURL)
	if err != nil || u.Scheme != "https" {
		return nil
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 4 || segs[len(segs)-2] != "pull" {
		return nil
	}
	n := segs[len(segs)-1]
	obj, ok := repo.PullRequest(n)
	if !ok {
		return nil
	}
	return []agentsclient.RunSource{runSource("pull_request", webURL, "PR #"+n, github.Provider, obj)}
}

// gitlabMergeRequest reads a merge request from the 201 body of POST
// /api/v4/projects/{id}/merge_requests to host. Its source branch is recorded
// when it is in the same project. The response does not show the project's
// default branch, so the branch never links.
func gitlabMergeRequest(host string, body []byte) []agentsclient.RunSource {
	var mr struct {
		IID             int    `json:"iid"`
		WebURL          string `json:"web_url"`
		SourceBranch    string `json:"source_branch"`
		SourceProjectID int    `json:"source_project_id"`
		TargetProjectID int    `json:"target_project_id"`
	}
	if json.Unmarshal(body, &mr) != nil {
		return nil
	}
	u, err := url.Parse(mr.WebURL)
	project, ok := gitlab.ParseProjectURL(mr.WebURL)
	if err != nil || !ok || u.Scheme != "https" || project.Host != integrations.ObjectHost(host) {
		return nil
	}
	n := strconv.Itoa(mr.IID)
	obj, ok := project.MergeRequest(n)
	if !ok {
		return nil
	}
	out := []agentsclient.RunSource{runSource("pull_request", mr.WebURL, project.Path+"!"+n, gitlab.Provider, obj)}
	if mr.SourceBranch != "" && mr.SourceProjectID == mr.TargetProjectID {
		if src, ok := branchSource(gitlab.Provider, mr.WebURL, mr.SourceBranch, false); ok {
			out = append(out, src)
		}
	}
	return out
}

// runSource is a source the gateway observed, clamped to the limits kora-agents accepts.
func runSource(kind, link, label, provider string, obj integrations.Object) agentsclient.RunSource {
	if r := []rune(label); len(r) > agentsclient.MaxRunSourceLabelRunes {
		label = string(r[:agentsclient.MaxRunSourceLabelRunes])
	}
	return agentsclient.RunSource{
		Kind: kind, URL: link, Label: label, Provider: provider,
		Object: &agentsclient.RunObject{Key: obj.Key(), Kind: string(obj.Kind), Ref: obj.Ref, Linkable: obj.Linkable, ExternalID: obj.ExternalID},
	}
}
