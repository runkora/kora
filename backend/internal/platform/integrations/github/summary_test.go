package github

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
)

// Trimmed GitHub webhook payloads. Field names and shapes follow the real deliveries.
const (
	ghRepo   = `"repository":{"full_name":"example-org/stats-lib","html_url":"https://github.com/example-org/stats-lib"}`
	ghSender = `"sender":{"login":"octo-reviewer","id":583231,"type":"User","html_url":"https://github.com/octo-reviewer"}`
	ghPR     = `"pull_request":{"number":6,"title":"Mean: handle empty input","html_url":"https://github.com/example-org/stats-lib/pull/6","state":"open","draft":false,"merged":false,"additions":17,"deletions":3,"head":{"ref":"fix/mean-empty"},"base":{"ref":"main"}}`
)

func ghDoc(t *testing.T, parts ...string) any {
	t.Helper()
	doc := decodeBody([]byte("{" + strings.Join(parts, ",") + "}"))
	if doc == nil {
		t.Fatalf("fixture does not decode: %v", parts)
	}
	return doc
}

func prPreview(status *agentsclient.RunEventStatus) *agentsclient.RunEventPreview {
	return &agentsclient.RunEventPreview{
		Title:   "Mean: handle empty input",
		Facts:   []string{"example-org/stats-lib #6", "fix/mean-empty → main"},
		Added:   new(17),
		Removed: new(3),
		Status:  status,
	}
}

var (
	reviewer = agentsclient.RunEventActor{Name: "octo-reviewer", Kind: "person", URL: "https://github.com/octo-reviewer", ExternalID: "583231"}
	open     = &agentsclient.RunEventStatus{Label: "Open", Tone: "ok"}
	pr6      = agentsclient.RunEventObject{Label: "PR #6", URL: "https://github.com/example-org/stats-lib/pull/6"}
)

func TestGitHubEventSummary(t *testing.T) {
	a := &githubAdapter{}
	tests := []struct {
		name, eventType string
		doc             any
		want            *agentsclient.RunEventSummary
	}{
		{
			name: "pull request opened", eventType: "pull_request",
			doc:  ghDoc(t, `"action":"opened"`, ghPR, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{Actor: reviewer, Verb: "opened", Object: pr6, Preview: prPreview(open)},
		},
		{
			name: "review requested", eventType: "pull_request",
			doc:  ghDoc(t, `"action":"review_requested"`, ghPR, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{Actor: reviewer, Verb: "requested a review on", Object: pr6, Preview: prPreview(open)},
		},
		{
			name: "pull request merged", eventType: "pull_request",
			doc: ghDoc(t, `"action":"closed"`, strings.Replace(strings.Replace(ghPR, `"merged":false`, `"merged":true`, 1), `"state":"open"`, `"state":"closed"`, 1), ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{Actor: reviewer, Verb: "merged", Object: pr6,
				Preview: prPreview(&agentsclient.RunEventStatus{Label: "Merged", Tone: "ok"})},
		},
		{
			name: "pull request closed unmerged", eventType: "pull_request",
			doc: ghDoc(t, `"action":"closed"`, strings.Replace(ghPR, `"state":"open"`, `"state":"closed"`, 1), ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{Actor: reviewer, Verb: "closed", Object: pr6,
				Preview: prPreview(&agentsclient.RunEventStatus{Label: "Closed"})},
		},
		{
			name: "a bot opens a pull request", eventType: "pull_request",
			doc: ghDoc(t, `"action":"opened"`, ghPR, ghRepo, `"sender":{"login":"helper-bot[bot]","type":"Bot","html_url":"https://github.com/apps/helper-bot"}`),
			want: &agentsclient.RunEventSummary{Actor: agentsclient.RunEventActor{Name: "helper-bot[bot]", Kind: "bot", URL: "https://github.com/apps/helper-bot"},
				Verb: "opened", Object: pr6, Preview: prPreview(open)},
		},
		{
			name: "issue opened", eventType: "issues",
			doc: ghDoc(t, `"action":"opened"`, `"issue":{"number":7,"title":"Mean panics on an empty slice","body":"Calling stats.Mean(nil) panics.","html_url":"https://github.com/example-org/stats-lib/issues/7","state":"open","labels":[{"name":"bug"},{"name":"good first issue"}]}`, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: reviewer, Verb: "opened",
				Object: agentsclient.RunEventObject{Label: "issue #7", URL: "https://github.com/example-org/stats-lib/issues/7"},
				Quote:  "Calling stats.Mean(nil) panics.",
				Preview: &agentsclient.RunEventPreview{Title: "Mean panics on an empty slice",
					Facts: []string{"example-org/stats-lib #7", "bug, good first issue"}, Status: open},
			},
		},
		{
			name: "comment on a pull request", eventType: "issue_comment",
			doc: ghDoc(t, `"action":"created"`, `"issue":{"number":6,"title":"Mean: handle empty input","state":"open","pull_request":{"url":"https://api.github.com/repos/example-org/stats-lib/pulls/6"},"labels":[{"name":"bug"}]}`,
				`"comment":{"body":"@verify-agent should Mean return 0?","html_url":"https://github.com/example-org/stats-lib/pull/6#issuecomment-1"}`, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: reviewer, Verb: "commented on",
				Object:  agentsclient.RunEventObject{Label: "PR #6", URL: "https://github.com/example-org/stats-lib/pull/6#issuecomment-1"},
				Quote:   "@verify-agent should Mean return 0?",
				Preview: &agentsclient.RunEventPreview{Title: "Mean: handle empty input", Facts: []string{"example-org/stats-lib #6"}, Status: open},
			},
		},
		{
			name: "comment on an issue", eventType: "issue_comment",
			doc: ghDoc(t, `"action":"created"`, `"issue":{"number":7,"title":"Mean panics","state":"closed","labels":[{},{"name":""}]}`,
				`"comment":{"body":"still broken","html_url":"https://github.com/example-org/stats-lib/issues/7#issuecomment-2"}`, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: reviewer, Verb: "commented on",
				Object: agentsclient.RunEventObject{Label: "issue #7", URL: "https://github.com/example-org/stats-lib/issues/7#issuecomment-2"},
				Quote:  "still broken",
				Preview: &agentsclient.RunEventPreview{Title: "Mean panics", Facts: []string{"example-org/stats-lib #7"},
					Status: &agentsclient.RunEventStatus{Label: "Closed"}},
			},
		},
		{
			name: "an edited comment is not summarized", eventType: "issue_comment",
			doc: ghDoc(t, `"action":"edited"`, `"issue":{"number":7}`, `"comment":{"body":"x"}`, ghRepo, ghSender),
		},
		{
			name: "review requesting changes", eventType: "pull_request_review",
			doc: ghDoc(t, `"action":"submitted"`, `"review":{"state":"changes_requested","body":"Add a test for a single-element input.","html_url":"https://github.com/example-org/stats-lib/pull/6#pullrequestreview-9"}`,
				`"pull_request":{"number":6,"title":"Mean: handle empty input","state":"open","head":{"ref":"fix/mean-empty"},"base":{"ref":"main"}}`, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: reviewer, Verb: "requested changes on",
				Object: agentsclient.RunEventObject{Label: "PR #6", URL: "https://github.com/example-org/stats-lib/pull/6#pullrequestreview-9"},
				Quote:  "Add a test for a single-element input.",
				Preview: &agentsclient.RunEventPreview{Title: "Mean: handle empty input", Facts: []string{"example-org/stats-lib #6", "fix/mean-empty → main"},
					Status: &agentsclient.RunEventStatus{Label: "Changes requested", Tone: "bad"}},
			},
		},
		{
			name: "review comment on a line", eventType: "pull_request_review_comment",
			doc: ghDoc(t, `"action":"created"`, `"comment":{"path":"stats/mean.go","line":12,"body":"does this handle a nil slice?","html_url":"https://github.com/example-org/stats-lib/pull/6#discussion_r1"}`, ghPR, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: reviewer, Verb: "commented on stats/mean.go:12 in",
				Object:  agentsclient.RunEventObject{Label: "PR #6", URL: "https://github.com/example-org/stats-lib/pull/6#discussion_r1"},
				Quote:   "does this handle a nil slice?",
				Preview: prPreview(open),
			},
		},
		{
			name: "workflow run failed on a pull request", eventType: "workflow_run",
			doc: ghDoc(t, `"action":"completed"`, `"workflow_run":{"name":"test","run_number":42,"conclusion":"failure","head_branch":"fix/mean-empty","pull_requests":[{"number":6}]}`, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: agentsclient.RunEventActor{Name: "GitHub Actions", Kind: "bot"}, Verb: "failed test on", Object: pr6,
				Preview: &agentsclient.RunEventPreview{Title: "test · run 42", Facts: []string{"example-org/stats-lib", "fix/mean-empty"},
					Status: &agentsclient.RunEventStatus{Label: "Failed", Tone: "bad"}},
			},
		},
		{
			name: "workflow run passed on a branch", eventType: "workflow_run",
			doc: ghDoc(t, `"action":"completed"`, `"workflow_run":{"name":"build","run_number":7,"conclusion":"success","head_branch":"main","pull_requests":[]}`, ghRepo, ghSender),
			want: &agentsclient.RunEventSummary{
				Actor: agentsclient.RunEventActor{Name: "GitHub Actions", Kind: "bot"}, Verb: "passed build on",
				Object: agentsclient.RunEventObject{Label: "main", URL: "https://github.com/example-org/stats-lib/tree/main"},
				Preview: &agentsclient.RunEventPreview{Title: "build · run 7", Facts: []string{"example-org/stats-lib", "main"},
					Status: &agentsclient.RunEventStatus{Label: "Passed", Tone: "ok"}},
			},
		},
		{name: "an unknown event type", eventType: "star", doc: ghDoc(t, `"action":"created"`, ghRepo, ghSender)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := a.EventSummary(tt.eventType, tt.doc)
			if !reflect.DeepEqual(got, tt.want) {
				g, _ := json.Marshal(got)
				w, _ := json.Marshal(tt.want)
				t.Errorf("summary =\n %s\nwant\n %s", g, w)
			}
		})
	}
}

// Only good and bad news is coloured. A closed or draft pull request, an
// approval and a cancelled workflow are neutral.
func TestEventSummaryTones(t *testing.T) {
	a := &githubAdapter{}
	tests := []struct {
		name, eventType string
		doc             any
		want            *agentsclient.RunEventStatus
	}{
		{"draft pull request", "pull_request", ghDoc(t, `"action":"opened"`, strings.Replace(ghPR, `"draft":false`, `"draft":true`, 1), ghRepo, ghSender), &agentsclient.RunEventStatus{Label: "Draft"}},
		{"approved review", "pull_request_review", ghDoc(t, `"action":"submitted"`, `"review":{"state":"approved","html_url":"https://github.com/example-org/stats-lib/pull/6#r1"}`, ghPR, ghRepo, ghSender), &agentsclient.RunEventStatus{Label: "Approved"}},
		{"cancelled workflow", "workflow_run", ghDoc(t, `"action":"completed"`, `"workflow_run":{"name":"test","run_number":3,"conclusion":"cancelled","head_branch":"main","pull_requests":[]}`, ghRepo, ghSender), &agentsclient.RunEventStatus{Label: "Cancelled"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := a.EventSummary(tt.eventType, tt.doc)
			if got == nil || got.Preview == nil || !reflect.DeepEqual(got.Preview.Status, tt.want) {
				t.Errorf("status = %+v, want %+v", got, tt.want)
			}
		})
	}
}
