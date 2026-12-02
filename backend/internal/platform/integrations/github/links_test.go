package github

import (
	"reflect"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
)

func TestGitHubSourceLinks(t *testing.T) {
	a := &githubAdapter{}
	t.Run("pull request event", func(t *testing.T) {
		doc := decodeBody([]byte(`{"pull_request":{"html_url":"https://github.com/o/r/pull/12","number":12,"head":{"ref":"feat/x y"}},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		want := []agentsclient.RunSource{
			{Kind: "trigger", URL: "https://github.com/o/r/pull/12", Label: "PR #12", Provider: "github"},
			{Kind: "repository", URL: "https://github.com/o/r", Label: "o/r", Provider: "github"},
			{Kind: "branch", URL: "https://github.com/o/r/tree/feat/x%20y", Label: "branch feat/x y", Provider: "github"},
		}
		if got := a.SourceLinks("pull_request", doc); !reflect.DeepEqual(got, want) {
			t.Errorf("links = %+v, want %+v", got, want)
		}
	})
	t.Run("comment on a pull request", func(t *testing.T) {
		doc := decodeBody([]byte(`{"comment":{"html_url":"https://github.com/o/r/pull/12#c1"},"pull_request":{"html_url":"https://github.com/o/r/pull/12","number":12,"head":{"ref":"main"}},"repository":{"html_url":"https://github.com/o/r","full_name":"o/r"}}`))
		got := a.SourceLinks("pull_request_review_comment", doc)
		if len(got) < 2 || got[0].URL != "https://github.com/o/r/pull/12#c1" || got[0].Kind != "trigger" {
			t.Fatalf("links = %+v, want the comment first", got)
		}
		if want := (agentsclient.RunSource{Kind: "pull_request", URL: "https://github.com/o/r/pull/12", Label: "PR #12", Provider: "github"}); got[1] != want {
			t.Errorf("second link = %+v, want %+v", got[1], want)
		}
	})
	t.Run("issue event", func(t *testing.T) {
		doc := decodeBody([]byte(`{"issue":{"html_url":"https://github.com/o/r/issues/3"}}`))
		want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://github.com/o/r/issues/3", Label: "GitHub issue", Provider: "github"}}
		if got := a.SourceLinks("issues", doc); !reflect.DeepEqual(got, want) {
			t.Errorf("links = %+v, want %+v", got, want)
		}
	})
}
