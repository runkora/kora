package gitlab

import (
	"strings"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
)

func TestSourceLinks(t *testing.T) {
	a := &gitlabAdapter{}
	issueNote := `{"object_kind":"note","project":{"path_with_namespace":"example-org/platform"},` +
		`"issue":{"iid":7,"url":"https://gitlab.example.org/example-org/platform/-/work_items/7"}}`
	tests := []struct {
		name, eventType, body string
		want                  []agentsclient.RunSource
	}{
		{"issue", "issue", issuePayload, []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/1", Label: "example-org/platform#1", Provider: Provider}}},
		{"comment on a merge request", "note", mrNotePayload, []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/merge_requests/1", Label: "example-org/platform!1", Provider: Provider}}},
		{"comment on an issue", "note", issueNote, []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/7", Label: "example-org/platform#7", Provider: Provider}}},
		{"confidential issue", "confidential_issue", issuePayload, []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/1", Label: "example-org/platform#1", Provider: Provider}}},
		{"comment on a confidential issue", "confidential_note", issueNote, []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/7", Label: "example-org/platform#7", Provider: Provider}}},
		{"push", "push", pushPayload, nil},
		{"http url", "issue", strings.Replace(issuePayload, "https://", "http://", 1), nil},
	}
	for _, tt := range tests {
		got := a.SourceLinks(tt.eventType, decode(t, tt.body))
		if len(got) != len(tt.want) || (len(got) == 1 && got[0] != tt.want[0]) {
			t.Errorf("%s: SourceLinks = %+v, want %+v", tt.name, got, tt.want)
		}
	}
	// A project path that would push the label over the limit is left out of it.
	long := strings.Replace(issuePayload, `"path_with_namespace":"example-org/platform"`, `"path_with_namespace":"`+strings.Repeat("g/", 60)+`p"`, 1)
	if got := a.SourceLinks("issue", decode(t, long)); len(got) != 1 || got[0].Label != "#1" {
		t.Errorf("SourceLinks(long path) = %+v", got)
	}
}
