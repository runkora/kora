package agents

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/token"
)

var (
	srcSlack = RunSource{Kind: RunSourceTrigger, URL: "https://app.slack.com/client/T1/C1/thread/C1-1.2", Label: "Slack thread", Provider: RunSourceProviderSlack}
	srcPR    = RunSource{Kind: RunSourcePullRequest, URL: "https://github.com/o/r/pull/12", Label: "PR #12", Provider: RunSourceProviderGitHub}
	srcRepo  = RunSource{Kind: RunSourceRepository, URL: "https://github.com/o/r", Label: "o/r"}
)

func serviceCtx() context.Context {
	return withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger-source:s1")
}

func TestAuthorizeRunSources(t *testing.T) {
	tooMany := make([]RunSource, agentsclient.MaxRunSourcesPerRequest+1)
	for i := range tooMany {
		tooMany[i] = RunSource{Kind: RunSourceTrigger, URL: "https://x.example/" + string(rune('a'+i)), Label: "x"}
	}
	human := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeHuman, "user-1")
	tests := []struct {
		name    string
		ctx     context.Context
		in      []RunSource
		wantErr error
		wantLen int
	}{
		{"empty is allowed for anyone", human, nil, nil, 0},
		{"human refused", human, []RunSource{srcPR}, ErrRunSourcesRefused, 0},
		{"no claims refused", context.Background(), []RunSource{srcPR}, ErrRunSourcesRefused, 0},
		{"service accepted", serviceCtx(), []RunSource{srcSlack, srcPR}, nil, 2},
		{"duplicates collapse", serviceCtx(), []RunSource{srcPR, srcPR}, nil, 1},
		{"http refused", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: "http://x.example/a", Label: "x"}}, ErrRunSourcesInvalid, 0},
		{"javascript refused", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: "javascript:alert(1)", Label: "x"}}, ErrRunSourcesInvalid, 0},
		{"relative refused", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: "/a", Label: "x"}}, ErrRunSourcesInvalid, 0},
		{"unknown kind refused", serviceCtx(), []RunSource{{Kind: "other", URL: srcPR.URL, Label: "x"}}, ErrRunSourcesInvalid, 0},
		{"empty label refused", serviceCtx(), []RunSource{{Kind: RunSourcePullRequest, URL: srcPR.URL, Label: " "}}, ErrRunSourcesInvalid, 0},
		{"long label refused", serviceCtx(), []RunSource{{Kind: RunSourcePullRequest, URL: srcPR.URL, Label: strings.Repeat("a", agentsclient.MaxRunSourceLabelRunes+1)}}, ErrRunSourcesInvalid, 0},
		{"known provider accepted", serviceCtx(), []RunSource{{Kind: RunSourcePullRequest, URL: srcPR.URL, Label: "PR #12", Provider: RunSourceProviderGitHub}}, nil, 1},
		{"gitlab provider accepted", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: srcPR.URL, Label: "example-org/platform!1", Provider: RunSourceProviderGitLab}}, nil, 1},
		{"atlassian provider accepted", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: srcPR.URL, Label: "KORA-12", Provider: RunSourceProviderAtlassian}}, nil, 1},
		{"unknown provider refused", serviceCtx(), []RunSource{{Kind: RunSourcePullRequest, URL: srcPR.URL, Label: "PR #12", Provider: "bitbucket"}}, ErrRunSourcesInvalid, 0},
		{"too many refused", serviceCtx(), tooMany, ErrRunSourcesInvalid, 0},
		{"new kinds accepted", serviceCtx(), []RunSource{{Kind: RunSourceIssue, URL: srcPR.URL, Label: "KORA-12"}, {Kind: RunSourceThread, URL: srcSlack.URL, Label: "t"}}, nil, 2},
		{"object accepted", serviceCtx(), []RunSource{withObject(srcPR, "github:github.com/o/r#12", true)}, nil, 1},
		{"origin refused", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: srcPR.URL, Label: "x", Origin: RunSourceInherited}}, ErrRunSourcesInvalid, 0},
		{"from_run refused", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: srcPR.URL, Label: "x", FromRun: "run-1"}}, ErrRunSourcesInvalid, 0},
		{"object without a path refused", serviceCtx(), []RunSource{withObject(srcPR, "github:github.com", true)}, ErrRunSourcesInvalid, 0},
		{"object of an unknown provider refused", serviceCtx(), []RunSource{withObject(srcPR, "bitbucket:b.org/o/r#1", true)}, ErrRunSourcesInvalid, 0},
		{"object of kind trigger refused", serviceCtx(), []RunSource{{Kind: RunSourceTrigger, URL: srcPR.URL, Label: "x", Object: &RunObject{Key: "github:github.com/o/r#1", Kind: RunSourceTrigger}}}, ErrRunSourcesInvalid, 0},
		{"same object collapses", serviceCtx(), []RunSource{withObject(srcPR, "github:github.com/o/r#12", true), withObject(srcSlack, "github:github.com/o/r#12", true)}, nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := authorizeRunSources(tt.ctx, tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if len(got) != tt.wantLen {
				t.Errorf("len = %d, want %d", len(got), tt.wantLen)
			}
		})
	}
}

func TestStartRun_Sources(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

	run, err := f.run.StartRun(withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1"),
		StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1", Sources: []RunSource{srcSlack, srcPR}})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	stored, _ := repo.GetRun(context.Background(), run.ID)
	if len(stored.Sources) != 2 || stored.Sources[0] != srcSlack {
		t.Errorf("stored sources = %+v", stored.Sources)
	}

	human := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeHuman, "user-1")
	if _, err := f.run.StartRun(human, StartRunRequest{AgentTypeID: at.ID, Sources: []RunSource{srcPR}}); !errors.Is(err, ErrRunSourcesRefused) {
		t.Errorf("human start with sources: err = %v, want ErrRunSourcesRefused", err)
	}
	bad := []RunSource{{Kind: RunSourcePullRequest, URL: "http://github.com/o/r/pull/1", Label: "PR"}}
	if _, err := f.run.StartRun(serviceCtx(), StartRunRequest{AgentTypeID: at.ID, Sources: bad}); !errors.Is(err, ErrRunSourcesInvalid) {
		t.Errorf("non-https start: err = %v, want ErrRunSourcesInvalid", err)
	}
}

func TestSendMessage_Sources(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: "t-1", Slug: "bot", MaxConcurrentRuns: 5})
	seedRun(t, repo, Run{ID: "run-1", TenantID: "t-1", AgentTypeID: at.ID, State: RunStateIdle, Sources: []RunSource{srcSlack}})

	svc := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger-source:s1")
	if err := f.run.SendMessage(svc, "run-1", SendMessageRequest{Content: "more", Sources: []RunSource{srcSlack, srcPR, srcRepo}}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	got, _ := repo.GetRun(context.Background(), "run-1")
	if len(got.Sources) != 3 || got.Sources[1] != srcPR || got.Sources[2] != srcRepo {
		t.Errorf("sources after join = %+v, want slack, pr, repo without a duplicate", got.Sources)
	}

	human := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeHuman, "user-1")
	if err := f.run.SendMessage(human, "run-1", SendMessageRequest{Content: "x", Sources: []RunSource{srcPR}}); !errors.Is(err, ErrRunSourcesRefused) {
		t.Errorf("human join with sources: err = %v, want ErrRunSourcesRefused", err)
	}
	bad := []RunSource{{Kind: RunSourcePullRequest, URL: "http://x.example/1", Label: "PR"}}
	if err := f.run.SendMessage(svc, "run-1", SendMessageRequest{Content: "x", Sources: bad}); !errors.Is(err, ErrRunSourcesInvalid) {
		t.Errorf("non-https join: err = %v, want ErrRunSourcesInvalid", err)
	}
}

// withObject is s about the object key, of the source's kind or pull_request for a trigger.
func withObject(s RunSource, key string, linkable bool) RunSource {
	kind := s.Kind
	if kind == RunSourceTrigger {
		kind = RunSourcePullRequest
	}
	s.Object = &RunObject{Key: key, Kind: kind, Linkable: linkable}
	return s
}

func TestMergeRunSources_Origins(t *testing.T) {
	pr := withObject(srcPR, "github:github.com/o/r#12", true)
	inherited := pr
	inherited.Origin, inherited.FromRun, inherited.Label = RunSourceInherited, "run-a", "old label"
	observed := pr
	observed.Origin = RunSourceObserved

	got := mergeRunSources([]RunSource{srcSlack, inherited}, []RunSource{observed})
	if len(got) != 2 || got[1].Origin != RunSourceObserved || got[1].FromRun != "" {
		t.Errorf("observed over inherited = %+v, want it replaced in place", got)
	}
	got = mergeRunSources(got, []RunSource{pr})
	if got[1].Origin != "" || got[1].Label != "PR #12" {
		t.Errorf("direct over observed = %+v, want the direct source", got[1])
	}
	got = mergeRunSources(got, []RunSource{inherited})
	if got[1].Origin != "" {
		t.Errorf("inherited over direct = %+v, want the direct source kept", got[1])
	}
}

func TestMergeRunSources_Cap(t *testing.T) {
	many := func(n int, origin RunSourceOrigin, prefix string) []RunSource {
		out := make([]RunSource, n)
		for i := range out {
			out[i] = RunSource{Kind: RunSourceLink, URL: fmt.Sprintf("https://x.example/%s/%d", prefix, i), Label: "x", Origin: origin}
		}
		return out
	}
	got := mergeRunSources(many(35, "", "own"), many(20, RunSourceInherited, "inh"))
	if len(got) != maxInheritedFill {
		t.Fatalf("inherited fill = %d, want %d", len(got), maxInheritedFill)
	}
	got = mergeRunSources(got, many(20, "", "late"))
	if len(got) != maxRunSourcesPerRun {
		t.Errorf("own sources past the fill = %d, want %d", len(got), maxRunSourcesPerRun)
	}
	// A stored list is kept whole even past the fill.
	stored := many(45, RunSourceInherited, "a")
	if got := mergeRunSources(stored, nil); len(got) != 45 {
		t.Errorf("stored list = %d, want 45", len(got))
	}
}

func TestStartRun_LinkRun(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")
	seedRun(t, repo, Run{ID: "emitter", TenantID: "t1", AgentTypeID: at.ID, AgentSlug: "reviewer", State: RunStateCompleted})
	seedRun(t, repo, Run{ID: "elsewhere", TenantID: "t2", AgentTypeID: at.ID, State: RunStateCompleted})
	trig := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1")
	cause := "7b1f6d2e-3c4a-4b5d-8e9f-0a1b2c3d4e5f"

	run, err := f.run.StartRun(trig, StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1", CausedBy: cause, ChainDepth: 1, LinkRunID: "emitter"})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if stored := repo.runs[run.ID]; stored.LinkRunID != "emitter" {
		t.Errorf("link run = %q, want the emitter", stored.LinkRunID)
	}
	run, err = f.run.StartRun(trig, StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1", CausedBy: cause, ChainDepth: 1, LinkRunID: "elsewhere"})
	if err != nil {
		t.Fatalf("StartRun across tenants: %v", err)
	}
	if stored := repo.runs[run.ID]; stored.LinkRunID != "" {
		t.Errorf("link run in another tenant = %q, want it left out", stored.LinkRunID)
	}
	// An acting run links only when it is the acting agent's run.
	for agent, want := range map[string]string{"reviewer": "emitter", "forger": ""} {
		run, err = f.run.StartRun(trig, StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1", CausedBy: cause, ChainDepth: 1, LinkRunID: "emitter", LinkRunAgent: agent})
		if err != nil {
			t.Fatalf("StartRun for agent %s: %v", agent, err)
		}
		if got := repo.runs[run.ID].LinkRunID; got != want {
			t.Errorf("acting run of agent %s: link run = %q, want %q", agent, got, want)
		}
	}
	if _, err := f.run.StartRun(trig, StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1", LinkRunID: "emitter"}); !errors.Is(err, ErrInvalidChain) {
		t.Errorf("link run without caused_by: err = %v, want ErrInvalidChain", err)
	}
}

func TestSendMessage_LinkRun(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: "t-1", Slug: "bot", MaxConcurrentRuns: 5})
	seedRun(t, repo, Run{ID: "run-1", TenantID: "t-1", AgentTypeID: at.ID, State: RunStateIdle, PodName: "pod-0"})
	seedRun(t, repo, Run{ID: "emitter", TenantID: "t-1", AgentTypeID: at.ID, AgentSlug: "bot", State: RunStateCompleted})
	trig := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger:trig-1")
	cause := "7b1f6d2e-3c4a-4b5d-8e9f-0a1b2c3d4e5f"
	for linkRun, want := range map[string]string{"emitter": "emitter", "run-1": ""} {
		req := SendMessageRequest{Content: "event", TriggerID: "trig-1", CausedBy: cause, ChainDepth: 1, LinkRunID: linkRun}
		if err := f.run.SendMessage(trig, "run-1", req); err != nil {
			t.Fatalf("SendMessage linking %s: %v", linkRun, err)
		}
		if got := repo.messages[len(repo.messages)-1].LinkRunID; got != want {
			t.Errorf("link run %s = %q, want %q", linkRun, got, want)
		}
	}
	human := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeHuman, "user-1")
	if err := f.run.SendMessage(human, "run-1", SendMessageRequest{Content: "x", LinkRunID: "emitter"}); !errors.Is(err, ErrInvalidChain) {
		t.Errorf("person's link run: err = %v, want ErrInvalidChain", err)
	}
}

func TestAuthorizeRunReferences(t *testing.T) {
	ok := RunReference{Provider: RunSourceProviderAtlassian, Ref: "KORA-12", Field: "branch"}
	tooMany := make([]RunReference, agentsclient.MaxRunReferencesPerRequest+1)
	for i := range tooMany {
		tooMany[i] = ok
	}
	human := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeHuman, "user-1")
	for name, tt := range map[string]struct {
		ctx  context.Context
		refs []RunReference
		want error
	}{
		"none":             {human, nil, nil},
		"service":          {serviceCtx(), []RunReference{ok}, nil},
		"person refused":   {human, []RunReference{ok}, ErrRunSourcesRefused},
		"too many":         {serviceCtx(), tooMany, ErrRunSourcesInvalid},
		"no provider":      {serviceCtx(), []RunReference{{Ref: "KORA-1", Field: "title"}}, ErrRunSourcesInvalid},
		"unknown provider": {serviceCtx(), []RunReference{{Provider: "jira", Ref: "KORA-1", Field: "title"}}, ErrRunSourcesInvalid},
		"empty ref":        {serviceCtx(), []RunReference{{Provider: RunSourceProviderPlane, Ref: " ", Field: "title"}}, ErrRunSourcesInvalid},
		"unknown field":    {serviceCtx(), []RunReference{{Provider: RunSourceProviderPlane, Ref: "A-1", Field: "body"}}, ErrRunSourcesInvalid},
	} {
		if err := authorizeRunReferences(tt.ctx, tt.refs); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tt.want)
		}
	}
}
