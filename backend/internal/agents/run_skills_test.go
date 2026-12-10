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
			{Marketplace: "m", Path: "skills/pdf", Name: "pdf", Commit: "c1", Bundles: []string{"review"}, Files: map[string]string{"SKILL.md": "body", "run.sh": "true"}, Executable: []string{"run.sh"}},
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
	if len(got) != 1 || got[0].Name != "pdf" || got[0].Files["SKILL.md"] != "body" || !slices.Equal(got[0].Executable, []string{"run.sh"}) {
		t.Errorf("session skills = %+v, want only the delivered pdf", got)
	}
	if !slices.Equal(resolver.bundles, []string{"review"}) {
		t.Errorf("resolved bundles = %v", resolver.bundles)
	}
	stored := repo.runs[run.ID]
	if strings.Contains(string(stored.Skills), "body") || strings.Contains(string(stored.Skills), "run.sh") || !strings.Contains(string(stored.Skills), "marketplace_unavailable") {
		t.Errorf("run skills = %s, want the record without files and with the undelivered skill", stored.Skills)
	}
	at := *repo.agentTypes["at-1"]
	without := agentConfigDigest(at, f.run.briefAccess(context.Background(), at, run.ID), runGuardrails(f.run.cfg.SandboxGuardrails, at.Guardrails),
		f.run.cfg.SandboxMount, f.run.cfg.Brand.ProductName(), nil)
	if stored.AgentConfig == nil || *stored.AgentConfig == without {
		t.Errorf("digest %v ignores the delivered skills", stored.AgentConfig)
	}
}

// A failed resolution starts the run with no skills, and records each bundle and skills_unavailable.
func TestResolveRunSkills_FailureStartsWithout(t *testing.T) {
	f, _, _, _ := schedulerService(t)
	f.run.SetSkillResolver(&fakeSkillResolver{err: errors.New("down")})
	got := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t", Bundles: []string{"b"}}, "run-1")
	if len(got.deliver) != 0 || !slices.Equal(got.keys, []string{"skills_unavailable"}) {
		t.Errorf("resolution after a failure = %+v", got)
	}
	var failed skillsclient.RunSkills
	if err := json.Unmarshal(got.record, &failed); err != nil || failed.Error != "skills_unavailable" || len(failed.Bundles) != 1 || failed.Bundles[0].Slug != "b" {
		t.Errorf("record after a failure = %s, %v", got.record, err)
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

// A skill session-manager would not write, or a second skill of one name, is
// left out of the delivery and the digest keys, and recorded with why.
func TestResolveRunSkills_LeavesOutUnwritable(t *testing.T) {
	f, _, _, _ := schedulerService(t)
	res := skillsclient.RunSkills{
		Bundles: []skillsclient.RunBundle{{Slug: "b", Skills: []skillsclient.SkillRef{{Marketplace: "a", Path: "pdf"}, {Marketplace: "b", Path: "pdf"}, {Marketplace: "a", Path: "bad"}, {Marketplace: "a", Path: "file"}}}},
		Skills: []skillsclient.RunSkill{
			{Marketplace: "a", Path: "pdf", Name: "pdf", Commit: "c", Files: map[string]string{"SKILL.md": "a"}},
			{Marketplace: "b", Path: "pdf", Name: "pdf", Commit: "c", Files: map[string]string{"SKILL.md": "b"}},
			{Marketplace: "a", Path: "bad", Name: "../x", Commit: "c", Files: map[string]string{"SKILL.md": "x"}},
			{Marketplace: "a", Path: "file", Name: "file", Commit: "c", Files: map[string]string{"../x": "x"}},
		},
	}
	f.run.SetSkillResolver(&fakeSkillResolver{res: res})
	got := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t", Bundles: []string{"b"}}, "run-1")
	if len(got.deliver) != 1 || got.deliver[0].Files["SKILL.md"] != "a" || !slices.Equal(got.keys, []string{"a:pdf@c"}) {
		t.Errorf("deliver = %+v, keys %v, want only the first pdf", got.deliver, got.keys)
	}
	var record skillsclient.RunSkills
	if err := json.Unmarshal(got.record, &record); err != nil || len(record.Bundles[0].Skills) != 4 {
		t.Fatalf("record = %+v, %v, want every skill", record, err)
	}
	var reasons []string
	for _, s := range record.Skills {
		reasons = append(reasons, s.Error)
	}
	if want := []string{"", "duplicate_name", "invalid_name", "invalid_path"}; !slices.Equal(reasons, want) {
		t.Errorf("reasons = %v, want %v", reasons, want)
	}
}
