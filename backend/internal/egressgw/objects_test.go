package egressgw

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/runkora/kora/backend/internal/credentials"
	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const zeroID = "0000000000000000000000000000000000000000"

func keys(sources []agentsclient.RunSource) []string {
	var out []string
	for _, s := range sources {
		out = append(out, s.Object.Key)
	}
	return out
}

func TestCreatedBranches(t *testing.T) {
	newID := strings.Repeat("a", 40)
	request := pkt(zeroID+" "+newID+" refs/heads/KORA-12-x\x00report-status side-band-64k\n") +
		pkt(newID+" "+strings.Repeat("b", 40)+" refs/heads/main\n") +
		pkt(zeroID+" "+newID+" refs/heads/refused\n") +
		pkt(zeroID+" "+newID+" refs/tags/v1\n") + "0000PACK..."
	inner := pkt("unpack ok\n") + pkt("ok refs/heads/KORA-12-x\n") + pkt("ok refs/heads/main\n") + pkt("ng refs/heads/refused hook declined\n") + pkt("ok refs/tags/v1\n") + "0000"
	for name, report := range map[string]string{"side-band": pkt("\x01"+inner) + "0000", "plain": inner} {
		got := createdBranches("github", "github.com", "/Acme/API.git", []byte(request), []byte(report))
		if len(got) != 1 || got[0].Object.Key != "github:github.com/acme/api@KORA-12-x" || got[0].URL != "https://github.com/acme/api/tree/KORA-12-x" || !got[0].Object.Linkable {
			t.Errorf("%s: created = %+v", name, got)
		}
	}
	got := createdBranches("gitlab", "gitlab.com", "/group/sub/proj.git", []byte(request), []byte(inner))
	if len(got) != 1 || got[0].Object.Key != "gitlab:gitlab.com/group/sub/proj@KORA-12-x" || got[0].URL != "https://gitlab.com/group/sub/proj/-/tree/KORA-12-x" {
		t.Errorf("gitlab created = %+v", got)
	}
}

func TestObservedPullRequests(t *testing.T) {
	rest := `{"number":12,"html_url":"https://github.com/acme/api/pull/12","head":{"ref":"feat/x","repo":{"html_url":"https://github.com/fork/api","default_branch":"main"}}}`
	got := observedObjects(observeGitHubPull, "github", "api.github.com", "/repos/acme/api/pulls", http.StatusCreated, "", nil, []byte(rest))
	if strings.Join(keys(got), " ") != "github:github.com/acme/api#12 github:github.com/fork/api@feat/x" || !got[1].Object.Linkable {
		t.Errorf("REST = %+v", got)
	}
	if got := observedObjects(observeGitHubPull, "github", "api.github.com", "/repos/acme/api/pulls", http.StatusUnprocessableEntity, "", nil, []byte(rest)); got != nil {
		t.Errorf("a refused create = %+v", got)
	}
	// A pull request outside the repository the path names, or on another host, is not the one created.
	for _, host := range []string{"ghe.example.com"} {
		if got := observedObjects(observeGitHubPull, "github", host, "/api/v3/repos/acme/api/pulls", http.StatusCreated, "", nil, []byte(rest)); got != nil {
			t.Errorf("a pull request on another host = %+v", got)
		}
	}
	if got := observedObjects(observeGitHubPull, "github", "api.github.com", "/repos/acme/other/pulls", http.StatusCreated, "", nil, []byte(rest)); got != nil {
		t.Errorf("a pull request of another repository = %+v", got)
	}
	// A head branch that is, or may be, the default branch never links.
	for _, head := range []string{`{"ref":"main","repo":{"html_url":"https://github.com/acme/api","default_branch":"main"}}`, `{"ref":"feat/x","repo":{"html_url":"https://github.com/acme/api"}}`} {
		body := strings.Replace(rest, `{"ref":"feat/x","repo":{"html_url":"https://github.com/fork/api","default_branch":"main"}}`, head, 1)
		if got := observedObjects(observeGitHubPull, "github", "api.github.com", "/repos/acme/api/pulls", http.StatusCreated, "", nil, []byte(body)); len(got) != 2 || got[1].Object.Linkable {
			t.Errorf("head %s = %+v, want a branch that does not link", head, got)
		}
	}

	ghCreate, err := os.ReadFile("../credentials/adapters/githubapp/testdata/gh/pr-create-3-PullRequestCreate.json")
	if err != nil {
		t.Fatal(err)
	}
	graphql := `{"data":{"createPullRequest":{"pullRequest":{"id":"PR_1","url":"https://github.com/acme/api/pull/13"}}}}`
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(graphql))
	_ = zw.Close()
	if got := keys(observedObjects(observeGitHubGraphQL, "github", "api.github.com", "/graphql", http.StatusOK, "gzip", ghCreate, gz.Bytes())); strings.Join(got, " ") != "github:github.com/acme/api#13" {
		t.Errorf("gh pr create = %v", got)
	}
	gql := func(doc string) []byte {
		b, _ := json.Marshal(map[string]string{"query": doc})
		return b
	}
	for name, doc := range map[string]string{
		"aliased query":        `{ createPullRequest: repository(owner: "acme", name: "api") { pullRequest: pullRequest(number: 5) { url } } }`,
		"aliased mutation":     `mutation { createPullRequest: closePullRequest(input: {}) { pullRequest { url } } }`,
		"aliased pull request": `mutation { createPullRequest(input: {}) { pullRequest: clientMutationId { url } } }`,
		"aliased url":          `mutation { createPullRequest(input: {}) { pullRequest { url: body } } }`,
		"a second root field":  `mutation { createPullRequest(input: {}) { pullRequest { url } } other: closePullRequest(input: {}) { clientMutationId } }`,
		"a fragment":           `mutation { createPullRequest(input: {}) { pullRequest { ...F } } } fragment F on PullRequest { url }`,
		"two operations":       `mutation A { createPullRequest(input: {}) { pullRequest { url } } } mutation B { createPullRequest(input: {}) { pullRequest { url } } }`,
	} {
		if got := observedObjects(observeGitHubGraphQL, "github", "api.github.com", "/graphql", http.StatusOK, "", gql(doc), []byte(graphql)); got != nil {
			t.Errorf("%s = %+v, want nothing", name, got)
		}
	}
	// A body another JSON reader could read as a different query is refused.
	for name, body := range map[string]string{
		"case-variant key": `{"query":"{ createPullRequest: repository(owner: \"a\", name: \"b\") { pullRequest: pullRequest(number: 5) { url } } }","Query":"mutation { createPullRequest(input: {}) { pullRequest { url } } }"}`,
		"duplicate query":  `{"query":"{ viewer { login } }","query":"mutation { createPullRequest(input: {}) { pullRequest { url } } }"}`,
		"extra key":        `{"query":"mutation { createPullRequest(input: {}) { pullRequest { url } } }","extensions":{}}`,
		"other operation":  `{"query":"mutation A { createPullRequest(input: {}) { pullRequest { url } } }","operationName":"B"}`,
		"trailing value":   `{"query":"mutation { createPullRequest(input: {}) { pullRequest { url } } }"} {}`,
	} {
		if got := observedObjects(observeGitHubGraphQL, "github", "api.github.com", "/graphql", http.StatusOK, "", []byte(body), []byte(graphql)); got != nil {
			t.Errorf("%s = %+v, want nothing", name, got)
		}
	}
	named := `{"query":"mutation A { createPullRequest(input: {}) { pullRequest { url } } }","operationName":"A","variables":null}`
	if got := observedObjects(observeGitHubGraphQL, "github", "api.github.com", "/graphql", http.StatusOK, "", []byte(named), []byte(graphql)); len(got) != 1 {
		t.Errorf("a named mutation = %+v, want the pull request", got)
	}
	withErrors := `{"errors":[{"message":"x"}],"data":{"createPullRequest":{"pullRequest":{"url":"https://github.com/acme/api/pull/13"}}}}`
	if got := observedObjects(observeGitHubGraphQL, "github", "api.github.com", "/graphql", http.StatusOK, "", ghCreate, []byte(withErrors)); got != nil {
		t.Errorf("a response with errors = %+v", got)
	}
	if got := observedObjects(observeGitHubGraphQL, "github", "ghe.example.com", "/api/graphql", http.StatusOK, "", ghCreate, []byte(graphql)); got != nil {
		t.Errorf("a pull request on another host = %+v", got)
	}
	if got := observedObjects(observeGitHubGraphQL, "github", "api.github.com", "/graphql", http.StatusOK, "br", ghCreate, []byte(graphql)); got != nil {
		t.Errorf("an unread encoding = %+v", got)
	}

	mr := `{"iid":4,"web_url":"https://gitlab.com/group/proj/-/merge_requests/4","source_branch":"KORA-1","source_project_id":7,"target_project_id":7}`
	got = observedObjects(observeGitLabMergeRequest, "gitlab", "gitlab.com", "/api/v4/projects/7/merge_requests", http.StatusCreated, "", nil, []byte(mr))
	if strings.Join(keys(got), " ") != "gitlab:gitlab.com/group/proj!4 gitlab:gitlab.com/group/proj@KORA-1" || got[0].Label != "group/proj!4" || !got[0].Object.Linkable || got[1].Object.Linkable {
		t.Errorf("merge request = %+v, want the merge request linkable and its branch not", got)
	}
	fork := strings.Replace(mr, `"source_project_id":7`, `"source_project_id":8`, 1)
	if got := observedObjects(observeGitLabMergeRequest, "gitlab", "gitlab.com", "/api/v4/projects/7/merge_requests", http.StatusCreated, "", nil, []byte(fork)); len(got) != 1 {
		t.Errorf("merge request from a fork = %+v, want no branch", got)
	}
	if got := observedObjects(observeGitLabMergeRequest, "gitlab", "gitlab.example.org", "/api/v4/projects/7/merge_requests", http.StatusCreated, "", nil, []byte(mr)); got != nil {
		t.Errorf("a merge request on another host = %+v", got)
	}
}

func TestObservedKindOf(t *testing.T) {
	for _, tc := range []struct {
		method, path, provider string
		want                   observedKind
	}{
		{http.MethodPost, "/acme/api.git/git-receive-pack", "github", observeGitPush},
		{http.MethodPost, "/group/proj.git/git-receive-pack", "gitlab", observeGitPush},
		{http.MethodPost, "/repos/acme/api/pulls", "github", observeGitHubPull},
		{http.MethodPost, "/api/v3/repos/acme/api/pulls", "github", observeGitHubPull},
		{http.MethodPost, "/graphql", "github", observeGitHubGraphQL},
		{http.MethodPost, "/api/v4/projects/7/merge_requests", "gitlab", observeGitLabMergeRequest},
		{http.MethodGet, "/repos/acme/api/pulls", "github", 0},
		{http.MethodPost, "/repos/acme/api/pulls/1/reviews", "github", 0},
		{http.MethodPost, "/acme/api.git/git-receive-pack", "", 0},
	} {
		r := httptest.NewRequest(tc.method, "https://example.com"+tc.path, http.NoBody)
		if got := observedKindOf(r, tc.provider); got != tc.want {
			t.Errorf("%s %s (%s) = %d, want %d", tc.method, tc.path, tc.provider, got, tc.want)
		}
	}
	if p := connectionProvider(&credentials.Connection{Adapter: credentials.AdapterGitHubApp}); p != "github" {
		t.Errorf("github_app provider = %q", p)
	}
	if p := connectionProvider(&credentials.Connection{Adapter: credentials.AdapterAPIKey, Provider: "gitlab"}); p != "gitlab" {
		t.Errorf("projected provider = %q", p)
	}
}

type fakeRunObjects struct {
	mu    sync.Mutex
	calls []agentsclient.RecordRunObjectsRequest
	errs  []error
}

func (f *fakeRunObjects) RecordRunObjects(_ context.Context, bearer, runID string, req agentsclient.RecordRunObjectsRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return err
	}
	return nil
}

func testReporter(dst runObjects) *ObjectReporter {
	o := NewObjectReporter(dst, func(context.Context) (string, error) { return "tok", nil }, logging.NewLoggerWithOutput(io.Discard))
	o.backoff = 0
	return o
}

// The proxy relays the response unchanged. The copy is parsed when the body closes, and the report is queued.
func TestObservationReportsOnClose(t *testing.T) {
	dst := &fakeRunObjects{}
	o := testReporter(dst)
	req := httptest.NewRequest(http.MethodPost, "https://api.github.com/repos/acme/api/pulls", http.NoBody)
	req.URL.Path = "/repos/acme/api/pulls"
	d := Decision{Connection: &credentials.Connection{Adapter: credentials.AdapterGitHubApp}}
	if o.observe(context.Background(), req, d, "api.github.com", "t-1", "") != nil {
		t.Fatal("a call with no run is observed")
	}
	ob := o.observe(context.Background(), req, d, "api.github.com", "t-1", "run-1")
	body := `{"number":1,"html_url":"https://github.com/acme/api/pull/1"}`
	resp := &http.Response{StatusCode: http.StatusCreated, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	ob.watch(resp)
	relayed, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(relayed) != body {
		t.Errorf("relayed %q, want the body unchanged", relayed)
	}
	r := <-o.queue
	if r.runID != "run-1" || r.tenant != "t-1" || len(r.objects) != 1 {
		t.Errorf("report = %+v", r)
	}
	o.send(context.Background(), r)
	if len(dst.calls) != 1 || dst.calls[0].Tenant != "t-1" {
		t.Errorf("calls = %+v", dst.calls)
	}
}

func TestReporterRetriesAndDrops(t *testing.T) {
	dst := &fakeRunObjects{errs: []error{agentsclient.ErrUpstreamUnavailable, errors.New("dial")}}
	o := testReporter(dst)
	o.send(context.Background(), objectReport{runID: "r"})
	if len(dst.calls) != objectReportTries {
		t.Errorf("tries = %d, want %d", len(dst.calls), objectReportTries)
	}
	refused := &fakeRunObjects{errs: []error{agentsclient.ErrRunNotFound}}
	testReporter(refused).send(context.Background(), objectReport{runID: "r"})
	if len(refused.calls) != 1 {
		t.Errorf("a refusal was tried %d times, want once", len(refused.calls))
	}
	for range objectReportQueue + 5 {
		o.enqueue(context.Background(), objectReport{runID: "r"})
	}
	if len(o.queue) != objectReportQueue {
		t.Errorf("queue = %d, want it full and the rest dropped", len(o.queue))
	}
	var none *ObjectReporter
	if none.observe(context.Background(), httptest.NewRequest(http.MethodPost, "/graphql", http.NoBody), Decision{}, "h", "t", "r") != nil {
		t.Error("a nil reporter observes")
	}
}

// A push is parsed from the copy of its request commands and the report.
func TestObservationGitPush(t *testing.T) {
	o := testReporter(&fakeRunObjects{})
	newID := strings.Repeat("c", 40)
	push := pkt(zeroID+" "+newID+" refs/heads/KORA-3\x00report-status\n") + "0000PACK"
	req := httptest.NewRequest(http.MethodPost, "https://github.com/acme/api.git/git-receive-pack", strings.NewReader(push))
	ob := o.observe(context.Background(), req, Decision{Connection: &credentials.Connection{Adapter: credentials.AdapterGitHubApp}}, "github.com", "t-1", "run-1")
	sent, _ := io.ReadAll(ob.teeRequest(req.Body))
	if string(sent) != push {
		t.Fatalf("forwarded %q, want the request unchanged", sent)
	}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(pkt("unpack ok\n") + pkt("ok refs/heads/KORA-3\n") + "0000"))}
	ob.watch(resp)
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if r := <-o.queue; len(r.objects) != 1 || r.objects[0].Object.Key != "github:github.com/acme/api@KORA-3" {
		t.Errorf("report = %+v", r)
	}
}

func TestObservationEdges(t *testing.T) {
	// glab and python-gitlab name a project by its escaped path.
	r := httptest.NewRequest(http.MethodPost, "https://gitlab.com/api/v4/projects/group%2Fsub%2Fproj/merge_requests", http.NoBody)
	if got := observedKindOf(r, "gitlab"); got != observeGitLabMergeRequest {
		t.Errorf("escaped project path kind = %d", got)
	}

	// A push whose pack runs past the copy still reports: its commands came first.
	o := testReporter(&fakeRunObjects{})
	newID := strings.Repeat("d", 40)
	push := pkt(zeroID+" "+newID+" refs/heads/KORA-4\x00report-status\n") + "0000PACK" + strings.Repeat("x", maxObservedRequest)
	req := httptest.NewRequest(http.MethodPost, "https://github.com/acme/api.git/git-receive-pack", strings.NewReader(push))
	gh := Decision{Connection: &credentials.Connection{Adapter: credentials.AdapterGitHubApp}}
	ob := o.observe(context.Background(), req, gh, "github.com", "t-1", "run-1")
	_, _ = io.ReadAll(ob.teeRequest(req.Body))
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(pkt("unpack ok\n") + pkt("ok refs/heads/KORA-4\n") + "0000"))}
	ob.watch(resp)
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if len(o.queue) != 1 {
		t.Fatalf("large push reports = %d, want 1", len(o.queue))
	}
	<-o.queue

	// A GraphQL query's response is not copied at all.
	query := `{"query":"{ viewer { login } }"}`
	req = httptest.NewRequest(http.MethodPost, "https://api.github.com/graphql", strings.NewReader(query))
	ob = o.observe(context.Background(), req, gh, "api.github.com", "t-1", "run-1")
	_, _ = io.ReadAll(ob.teeRequest(req.Body))
	body := io.NopCloser(strings.NewReader(`{"data":{}}`))
	resp = &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body}
	ob.watch(resp)
	if resp.Body != body {
		t.Error("a query's response was wrapped")
	}

	// A source kora-agents would refuse is dropped, and the rest still report.
	long := agentsclient.RunSource{URL: "https://github.com/" + strings.Repeat("a", agentsclient.MaxRunSourceURLBytes), Object: &agentsclient.RunObject{Key: "k"}}
	if acceptedSource(long) {
		t.Error("an over-long URL is accepted")
	}
}
