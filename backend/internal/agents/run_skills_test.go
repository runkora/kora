package agents

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
)

// fakeSkillResolver answers every resolution with res and err.
type fakeSkillResolver struct {
	res     skillsclient.RunSkills
	err     error
	bundles []string
}

func (f *fakeSkillResolver) ResolveRunSkills(_ context.Context, _ string, bundles []string) (skillsclient.RunSkills, error) {
	f.bundles = bundles
	return f.res, f.err
}

func resolvedSkills() skillsclient.RunSkills {
	return skillsclient.RunSkills{
		Bundles: []skillsclient.RunBundle{{Slug: "review", Name: "Review", Skills: []skillsclient.SkillRef{{Marketplace: "m", Path: "skills/pdf"}}}},
		Skills: []skillsclient.RunSkill{
			{Marketplace: "m", Path: "skills/pdf", Name: "pdf", Commit: "c1", Bundles: []string{"review"}, Files: map[string]string{"SKILL.md": "body"}},
			{Marketplace: "down", Path: "skills/x", Bundles: []string{"review"}, Error: "marketplace_unavailable"},
		},
	}
}

// A run starts with its agent's delivered skills. The session gets their
// files, the run keeps the record without them, and the digest names each commit.
func TestStartClaimed_DeliversSkills(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	repo.agentTypes["at-1"].Bundles = []string{"review"}
	resolver := &fakeSkillResolver{res: resolvedSkills()}
	f.run.SetSkillResolver(resolver)
	run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1", InitialMessage: "go"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, claimedAt := claimRun(repo, run.ID)
	f.run.startClaimed(context.Background(), claimed, claimedAt)

	if len(sm.sessions) != 1 {
		t.Fatalf("sessions = %d", len(sm.sessions))
	}
	got := sm.sessions[0].Skills
	if len(got) != 1 || got[0].Name != "pdf" || got[0].Files["SKILL.md"] != "body" {
		t.Errorf("session skills = %+v, want only the delivered pdf", got)
	}
	if !slices.Equal(resolver.bundles, []string{"review"}) {
		t.Errorf("resolved bundles = %v", resolver.bundles)
	}
	stored := repo.runs[run.ID]
	if strings.Contains(string(stored.Skills), "body") || !strings.Contains(string(stored.Skills), "marketplace_unavailable") {
		t.Errorf("run skills = %s, want the record without files and with the undelivered skill", stored.Skills)
	}
	at := *repo.agentTypes["at-1"]
	without := agentConfigDigest(at, f.run.briefAccess(context.Background(), at, run.ID), runGuardrails(f.run.cfg.SandboxGuardrails, at.Guardrails),
		f.run.cfg.SandboxMount, f.run.cfg.Brand.ProductName(), nil)
	if stored.AgentConfig == nil || *stored.AgentConfig == without {
		t.Errorf("digest %v ignores the delivered skills", stored.AgentConfig)
	}
}

// A failed resolution starts the run with no skills and no record.
func TestResolveRunSkills_FailureStartsWithout(t *testing.T) {
	f, _, _, _ := schedulerService(t)
	f.run.SetSkillResolver(&fakeSkillResolver{err: errors.New("down")})
	got := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t", Bundles: []string{"b"}}, "run-1")
	if got.deliver != nil || got.record != nil || len(got.keys) != 0 {
		t.Errorf("resolution after a failure = %+v", got)
	}
	ok := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t"}, "run-1")
	if ok.record != nil {
		t.Errorf("an agent with no bundles recorded %s", ok.record)
	}
	var record skillsclient.RunSkills
	f.run.SetSkillResolver(&fakeSkillResolver{res: resolvedSkills()})
	if err := json.Unmarshal(f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t", Bundles: []string{"review"}}, "run-1").record, &record); err != nil || len(record.Bundles) != 1 {
		t.Errorf("record = %+v, %v", record, err)
	}
}
