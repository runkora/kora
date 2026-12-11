package agents

import (
	"reflect"
	"testing"
)

func TestInheritedSources(t *testing.T) {
	jira := RunSource{Kind: RunSourceTrigger, URL: "https://acme.atlassian.net/browse/KORA-12", Label: "KORA-12",
		Object: &RunObject{Key: "atlassian:acme.atlassian.net/KORA-12", Kind: RunSourceIssue, Linkable: true}}
	generic := RunSource{Kind: RunSourceTrigger, URL: "https://tracker.example/1", Label: "Ticket"}
	copied := RunSource{Kind: RunSourceRepository, URL: "https://github.com/o/r", Label: "o/r", Origin: RunSourceInherited, FromRun: "run-c"}
	members := []linkMember{
		{id: "run-a", sources: []RunSource{jira, generic}},
		{id: "run-b", sources: []RunSource{srcPR, copied}},
	}
	got := inheritedSources("run-b", members)
	wantJira, wantGeneric := jira, generic
	wantJira.Kind, wantJira.Origin, wantJira.FromRun = RunSourceIssue, RunSourceInherited, "run-a"
	wantGeneric.Kind, wantGeneric.Origin, wantGeneric.FromRun = RunSourceLink, RunSourceInherited, "run-a"
	if want := []RunSource{wantJira, wantGeneric}; !reflect.DeepEqual(got, want) {
		t.Errorf("inherited = %+v, want %+v", got, want)
	}
	if got := inheritedSources("run-a", members); len(got) != 1 || got[0].URL != srcPR.URL || got[0].FromRun != "run-b" {
		t.Errorf("inherited by run-a = %+v, want only run-b's own source", got)
	}
}

func TestRunLinkPublishes(t *testing.T) {
	for _, tt := range []struct {
		link runLink
		want bool
	}{
		{runLink{}, false},
		{runLink{objects: []RunSource{srcPR}}, false},
		{runLink{chainID: "c"}, false},
		{runLink{chainID: "c", joined: true}, true},
		{runLink{chainID: "c", merged: []string{"d"}}, true},
		{runLink{chainID: "c", objects: []RunSource{srcPR}}, true},
	} {
		if got := tt.link.publishes(); got != tt.want {
			t.Errorf("%+v publishes = %v, want %v", tt.link, got, tt.want)
		}
	}
}

func TestLinkOrigin(t *testing.T) {
	observed := srcPR
	observed.Origin = RunSourceObserved
	for _, tt := range []struct {
		own  []RunSource
		want RunSourceOrigin
		ok   bool
	}{
		{nil, "", false},
		{[]RunSource{srcPR, srcRepo}, RunSourceDirect, true},
		{[]RunSource{observed}, RunSourceObserved, true},
		{[]RunSource{srcPR, observed}, "", false},
	} {
		if got, ok := linkOrigin(tt.own); got != tt.want || ok != tt.ok {
			t.Errorf("linkOrigin(%+v) = %q, %v, want %q, %v", tt.own, got, ok, tt.want, tt.ok)
		}
	}
}
