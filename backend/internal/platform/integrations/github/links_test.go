package github

import (
	"reflect"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestGitHubObjects(t *testing.T) {
	a := &githubAdapter{}
	repo := Repo{Host: "github.com", Owner: "o", Name: "r"}
	pr, _ := repo.PullRequest("12")
	issue, _ := repo.Issue("3")
	repository := repo.Repository()
	t.Run("pull request event", func(t *testing.T) {
		doc := decodeBody([]byte(`{"pull_request":{"html_url":"https://github.com/o/r/pull/12","number":12,"head":{"ref":"feat/x y","repo":{"html_url":"https://github.com/O/R","default_branch":"main"}}},"repository":{"html_url":"https://github.com/O/R","full_name":"o/r"}}`))
		branch, _ := repo.Branch("feat/x y", false)
		want := []integrations.LinkedSource{
			{Kind: "trigger", URL: "https://github.com/o/r/pull/12", Label: "PR #12", Provider: "github", Object: &pr},
			{Kind: "repository", URL: "https://github.com/O/R", Label: "o/r", Provider: "github", Object: &repository},
			{Kind: "branch", URL: "https://github.com/O/R/tree/feat/x%20y", Label: "branch feat/x y", Provider: "github", Object: &branch},
		}
		if got := a.Objects("pull_request", doc); !reflect.DeepEqual(got, want) {
			t.Errorf("objects = %+v, want %+v", got, want)
		}
		if pr.Key() != "github:github.com/o/r#12" || branch.Key() != "github:github.com/o/r@feat/x y" || repository.Linkable {
			t.Errorf("keys = %s, %s, repository linkable %v", pr.Key(), branch.Key(), repository.Linkable)
		}
	})
	t.Run("pull request from a fork", func(t *testing.T) {
		doc := decodeBody([]byte(`{"pull_request":{"html_url":"https://github.com/o/r/pull/12","number":12,"head":{"ref":"main","repo":{"html_url":"https://github.com/fork/r","default_branch":"main"}}},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		got := a.Objects("pull_request", doc)
		b := got[len(got)-1]
		if b.URL != "https://github.com/fork/r/tree/main" || b.Object.Key() != "github:github.com/fork/r@main" || b.Object.Linkable {
			t.Errorf("branch = %+v %+v, want the fork's default branch, not linkable", b, b.Object)
		}
	})
	t.Run("pull request from a deleted fork", func(t *testing.T) {
		doc := decodeBody([]byte(`{"pull_request":{"html_url":"https://github.com/o/r/pull/12","number":12,"head":{"ref":"main","repo":null}},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		got := a.Objects("pull_request", doc)
		if b := got[len(got)-1]; b.Kind != "branch" || b.URL != "https://github.com/o/r/tree/main" || b.Object != nil {
			t.Errorf("branch = %+v, want the base repository link with no object", b)
		}
	})
	t.Run("comment on a pull request", func(t *testing.T) {
		doc := decodeBody([]byte(`{"comment":{"html_url":"https://github.com/o/r/pull/12#c1"},"pull_request":{"html_url":"https://github.com/o/r/pull/12","number":12,"head":{"ref":"main"}},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		got := a.Objects("pull_request_review_comment", doc)
		if len(got) < 2 || got[0].URL != "https://github.com/o/r/pull/12#c1" || got[0].Kind != "trigger" || got[0].Object != nil {
			t.Fatalf("objects = %+v, want the comment first with no object", got)
		}
		if want := (integrations.LinkedSource{Kind: "pull_request", URL: "https://github.com/o/r/pull/12", Label: "PR #12", Provider: "github", Object: &pr}); !reflect.DeepEqual(got[1], want) {
			t.Errorf("second source = %+v, want %+v", got[1], want)
		}
	})
	t.Run("issue comment on a pull request", func(t *testing.T) {
		doc := decodeBody([]byte(`{"comment":{"html_url":"https://github.com/o/r/pull/12#c1"},"issue":{"number":12,"html_url":"https://github.com/o/r/pull/12","pull_request":{"html_url":"https://github.com/o/r/pull/12"}},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		if got := a.Objects("issue_comment", doc); got[0].Object == nil || *got[0].Object != pr {
			t.Errorf("comment object = %+v, want the pull request", got[0].Object)
		}
	})
	t.Run("issue event", func(t *testing.T) {
		doc := decodeBody([]byte(`{"issue":{"number":3,"html_url":"https://github.com/o/r/issues/3"},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		got := a.Objects("issues", doc)
		want := integrations.LinkedSource{Kind: "trigger", URL: "https://github.com/o/r/issues/3", Label: "GitHub issue", Provider: "github", Object: &issue}
		if len(got) != 2 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("objects = %+v, want %+v first", got, want)
		}
	})
	t.Run("issue event without a repository", func(t *testing.T) {
		doc := decodeBody([]byte(`{"issue":{"html_url":"https://github.com/o/r/issues/3"}}`))
		want := []integrations.LinkedSource{{Kind: "trigger", URL: "https://github.com/o/r/issues/3", Label: "GitHub issue", Provider: "github"}}
		if got := a.Objects("issues", doc); !reflect.DeepEqual(got, want) {
			t.Errorf("objects = %+v, want %+v", got, want)
		}
	})
}

func TestParseRepoURL(t *testing.T) {
	for raw, want := range map[string]Repo{
		"https://github.com/Acme/API":                         {"github.com", "acme", "api"},
		"https://github.com/acme/api.git":                     {"github.com", "acme", "api"},
		"https://github.com/acme/api/pull/12":                 {"github.com", "acme", "api"},
		"https://api.github.com/repos/acme/api/pulls":         {"github.com", "acme", "api"},
		"https://ghe.example.com/api/v3/repos/acme/api/pulls": {"ghe.example.com", "acme", "api"},
		"https://GHE.example.com:443/acme/api":                {"ghe.example.com", "acme", "api"},
	} {
		if got, ok := ParseRepoURL(raw); !ok || got != want {
			t.Errorf("ParseRepoURL(%s) = %+v, %v, want %+v", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "https://github.com/acme", "not a url", "/acme/api"} {
		if got, ok := ParseRepoURL(raw); ok {
			t.Errorf("ParseRepoURL(%q) = %+v, want none", raw, got)
		}
	}
	repo := Repo{Host: "github.com", Owner: "o", Name: "r"}
	if _, ok := repo.PullRequest("0"); ok {
		t.Error("PullRequest(0) ok, want refused")
	}
	if b, ok := repo.Branch("refs/heads/feat/x", false); !ok || b.Key() != "github:github.com/o/r@feat/x" || !b.Linkable {
		t.Errorf("Branch = %+v, %v", b, ok)
	}
	if _, ok := repo.Branch("refs/heads/", false); ok {
		t.Error("empty branch ok, want refused")
	}
}

func TestReferenceText(t *testing.T) {
	a := &githubAdapter{}
	pr := decodeBody([]byte(`{"pull_request":{"head":{"ref":"feat/KORA-1"},"title":"Retry"}}`))
	want := []integrations.TextField{{Field: "branch", Value: "feat/KORA-1"}, {Field: "title", Value: "Retry"}}
	if got := a.ReferenceText("pull_request", pr); !reflect.DeepEqual(got, want) {
		t.Errorf("pull request text = %+v, want %+v", got, want)
	}
	push := decodeBody([]byte(`{"ref":"refs/heads/KORA-2-x"}`))
	if got := a.ReferenceText("push", push); len(got) != 1 || got[0].Value != "KORA-2-x" {
		t.Errorf("push text = %+v", got)
	}
	if got := a.ReferenceText("push", decodeBody([]byte(`{"ref":"refs/tags/v1"}`))); got != nil {
		t.Errorf("tag push text = %+v, want none", got)
	}
	for event, body := range map[string]string{
		"issue_comment": `{"issue":{"title":"KORA-3 retry","pull_request":{"html_url":"https://github.com/o/r/pull/3"}}}`,
		"create":        `{"ref":"KORA-3-x","ref_type":"branch"}`,
		"check_suite":   `{"check_suite":{"head_branch":"KORA-3-x"}}`,
		"check_run":     `{"check_run":{"check_suite":{"head_branch":"KORA-3-x"}}}`,
	} {
		if got := a.ReferenceText(event, decodeBody([]byte(body))); len(got) != 1 {
			t.Errorf("%s text = %+v, want one field", event, got)
		}
	}
	if got := a.ReferenceText("issue_comment", decodeBody([]byte(`{"issue":{"title":"KORA-3"}}`))); got != nil {
		t.Errorf("issue title = %+v, want none: an issue's title is not a pull request's", got)
	}
}
