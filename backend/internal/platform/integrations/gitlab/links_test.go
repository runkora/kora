package gitlab

import (
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestObjects(t *testing.T) {
	a := &gitlabAdapter{}
	issueNote := `{"object_kind":"note","project":{"path_with_namespace":"example-org/platform"},` +
		`"issue":{"iid":7,"url":"https://gitlab.example.org/example-org/platform/-/work_items/7"}}`
	tests := []struct {
		name, eventType, body string
		want                  []integrations.LinkedSource
	}{
		{"issue", "issue", issuePayload, []integrations.LinkedSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/1", Label: "example-org/platform#1", Provider: Provider}}},
		{"comment on a merge request", "note", mrNotePayload, []integrations.LinkedSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/merge_requests/1", Label: "example-org/platform!1", Provider: Provider}}},
		{"comment on an issue", "note", issueNote, []integrations.LinkedSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/7", Label: "example-org/platform#7", Provider: Provider}}},
		{"confidential issue", "confidential_issue", issuePayload, []integrations.LinkedSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/1", Label: "example-org/platform#1", Provider: Provider}}},
		{"comment on a confidential issue", "confidential_note", issueNote, []integrations.LinkedSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/work_items/7", Label: "example-org/platform#7", Provider: Provider}}},
		{"push", "push", pushPayload, nil},
		{"http url", "issue", strings.Replace(issuePayload, "https://", "http://", 1), nil},
	}
	for _, tt := range tests {
		got := a.Objects(tt.eventType, decode(t, tt.body))
		if len(got) != len(tt.want) {
			t.Errorf("%s: Objects = %+v, want %+v", tt.name, got, tt.want)
			continue
		}
		if len(got) == 1 {
			src := got[0]
			src.Object = nil
			if src != tt.want[0] || got[0].Object == nil {
				t.Errorf("%s: Objects = %+v, want %+v with an object", tt.name, got[0], tt.want[0])
			}
		}
	}
	// A project path that would push the label over the limit is left out of it.
	long := strings.Replace(issuePayload, `"path_with_namespace":"example-org/platform"`, `"path_with_namespace":"`+strings.Repeat("g/", 60)+`p"`, 1)
	if got := a.Objects("issue", decode(t, long)); len(got) != 1 || got[0].Label != "#1" {
		t.Errorf("Objects(long path) = %+v", got)
	}
}

func TestObjectKeys(t *testing.T) {
	a := &gitlabAdapter{}
	mr := a.Objects("note", decode(t, mrNotePayload))[0].Object
	issue := a.Objects("issue", decode(t, issuePayload))[0].Object
	if mr.Key() != "gitlab:gitlab.example.org/example-org/platform!1" || mr.Kind != integrations.ObjectPullRequest || !mr.Linkable {
		t.Errorf("merge request = %+v", mr)
	}
	if issue.Key() != "gitlab:gitlab.example.org/example-org/platform#1" || issue.Kind != integrations.ObjectIssue {
		t.Errorf("issue = %+v", issue)
	}
}

func TestParseProjectURL(t *testing.T) {
	for raw, want := range map[string]Project{
		"https://gitlab.com/Group/Sub/Proj/-/merge_requests/12": {"gitlab.com", "group/sub/proj"},
		"https://gitlab.com/group/proj.git":                     {"gitlab.com", "group/proj"},
		"https://gitlab.com/group/proj":                         {"gitlab.com", "group/proj"},
	} {
		if got, ok := ParseProjectURL(raw); !ok || got != want {
			t.Errorf("ParseProjectURL(%s) = %+v, %v, want %+v", raw, got, ok, want)
		}
	}
	if got, ok := ParseProjectURL("https://gitlab.com/proj"); ok {
		t.Errorf("ParseProjectURL of a bare name = %+v, want none", got)
	}
	p := Project{Host: "gitlab.com", Path: "g/p"}
	if b, ok := p.Branch("refs/heads/main", true); !ok || b.Key() != "gitlab:gitlab.com/g/p@main" || b.Linkable {
		t.Errorf("Branch = %+v, %v", b, ok)
	}
	if _, ok := p.MergeRequest("x"); ok {
		t.Error("MergeRequest(x) ok, want refused")
	}
}

func TestReferenceText(t *testing.T) {
	a := &gitlabAdapter{}
	mr := decode(t, `{"object_attributes":{"source_branch":"KORA-1-x","title":"Fix KORA-1"}}`)
	if got := a.ReferenceText("merge_request", mr); len(got) != 2 || got[0].Value != "KORA-1-x" || got[1].Field != integrations.TextTitle {
		t.Errorf("merge request text = %+v", got)
	}
	if got := a.ReferenceText("push", decode(t, `{"ref":"refs/heads/KORA-2"}`)); len(got) != 1 || got[0].Value != "KORA-2" {
		t.Errorf("push text = %+v", got)
	}
	if got := a.ReferenceText("issue", mr); got != nil {
		t.Errorf("issue text = %+v, want none", got)
	}
}
