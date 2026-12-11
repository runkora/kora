package agents

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
)

// fakeSkillResolver answers every resolution with res and err.
type fakeSkillResolver struct {
	res     skillsclient.RunSkills
	err     error
	bundles []string
	agent   string
}

func (f *fakeSkillResolver) ResolveRunSkills(_ context.Context, _, agent string, bundles []string) (skillsclient.RunSkills, error) {
	f.bundles, f.agent = bundles, agent
	return f.res, f.err
}

const (
	shaBody = "1111111111111111111111111111111111111111"
	shaRun  = "2222222222222222222222222222222222222222"
)

func manifest(files ...skillsclient.SkillFile) []skillsclient.SkillFile { return files }

func resolvedSkills() skillsclient.RunSkills {
	return skillsclient.RunSkills{
		Bundles: []skillsclient.RunBundle{{Slug: "review", Name: "Review", Skills: []skillsclient.SkillRef{{Marketplace: "m", Path: "skills/pdf"}}}},
		Skills: []skillsclient.RunSkill{
			{Marketplace: "m", Path: "skills/pdf", Name: "pdf", Commit: "c1", Bundles: []string{"review"}, Files: manifest(
				skillsclient.SkillFile{Path: "SKILL.md", Size: 4, SHA: shaBody},
				skillsclient.SkillFile{Path: "run.sh", Size: 4, SHA: shaRun, Executable: true})},
			{Marketplace: "down", Path: "skills/x", Bundles: []string{"review"}, Error: "marketplace_unavailable"},
		},
	}
}

// A run starts with its agent's delivered skills. The session gets their
// manifests, the run keeps the record without them but with each manifest's
// digest, and the agent config digest names each commit.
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
	if len(got) != 1 || got[0].Name != "pdf" || got[0].Commit != "c1" || got[0].Path != "skills/pdf" || len(got[0].Files) != 2 || !got[0].Files[1].Executable || sm.sessions[0].SkillsUnavailable {
		t.Errorf("session skills = %+v, want only the delivered pdf's manifest", got)
	}
	if !slices.Equal(resolver.bundles, []string{"review"}) || resolver.agent != repo.agentTypes["at-1"].Slug {
		t.Errorf("resolved bundles = %v for agent %q, want the agent's slug", resolver.bundles, resolver.agent)
	}
	stored := repo.runs[run.ID]
	var record skillsclient.RunSkills
	if err := json.Unmarshal(stored.Skills, &record); err != nil || strings.Contains(string(stored.Skills), shaBody) ||
		record.Skills[0].Digest != manifestDigest(got[0].Files) || record.Skills[1].Error != "marketplace_unavailable" {
		t.Errorf("run skills = %s, want the record without manifests, with the digest and the undelivered skill", stored.Skills)
	}
	at := *repo.agentTypes["at-1"]
	without := agentConfigDigest(at, f.run.briefAccess(context.Background(), at, run.ID), runGuardrails(f.run.cfg.SandboxGuardrails, at.Guardrails),
		f.run.cfg.SandboxMount, f.run.cfg.Brand.ProductName(), nil)
	if stored.AgentConfig == nil || *stored.AgentConfig == without {
		t.Errorf("digest %v ignores the delivered skills", stored.AgentConfig)
	}
}

// A failed resolution asks session-manager to start the run with the agent's
// last skills, and records each bundle, skills_unavailable, and the skills
// the run started with as stale.
func TestStartClaimed_StaleSkillsWhenUnavailable(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	repo.agentTypes["at-1"].Bundles = []string{"review"}
	f.run.SetSkillResolver(&fakeSkillResolver{err: errors.New("down")})
	sm.staleSkills = []sessionmanager.SessionSkill{{Name: "pdf", Marketplace: "m", Path: "skills/pdf", Commit: "c0",
		Files: []sessionmanager.SkillFile{{Path: "SKILL.md", Size: 4, SHA: shaBody}}}}
	run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1", InitialMessage: "go"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, claimedAt := claimRun(repo, run.ID)
	f.run.startClaimed(context.Background(), claimed, claimedAt)
	if len(sm.sessions) != 1 || !sm.sessions[0].SkillsUnavailable || len(sm.sessions[0].Skills) != 0 {
		t.Fatalf("session = %+v, want no skills and SkillsUnavailable", sm.sessions)
	}
	var record skillsclient.RunSkills
	if err := json.Unmarshal(repo.runs[run.ID].Skills, &record); err != nil || record.Error != "skills_unavailable" || len(record.Skills) != 1 ||
		!record.Skills[0].Stale || record.Skills[0].Commit != "c0" || record.Skills[0].Digest == "" {
		t.Errorf("record = %s, %v, want the stale skill with its commit and digest", repo.runs[run.ID].Skills, err)
	}
}

// A failed resolution marks the run unavailable and records each bundle; an
// agent with no bundles records nothing.
func TestResolveRunSkills_FailureStartsWithout(t *testing.T) {
	f, _, _, _ := schedulerService(t)
	f.run.SetSkillResolver(&fakeSkillResolver{err: errors.New("down")})
	got := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t", Bundles: []string{"b"}}, "run-1")
	if len(got.deliver) != 0 || !got.unavailable || !slices.Equal(got.keys, []string{"skills_unavailable"}) {
		t.Errorf("resolution after a failure = %+v", got)
	}
	var failed skillsclient.RunSkills
	if err := json.Unmarshal(got.record(nil), &failed); err != nil || failed.Error != "skills_unavailable" || len(failed.Bundles) != 1 || failed.Bundles[0].Slug != "b" {
		t.Errorf("record after a failure = %s, %v", got.record(nil), err)
	}
	ok := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t"}, "run-1")
	if rec := ok.record(nil); rec != nil {
		t.Errorf("an agent with no bundles recorded %s", rec)
	}
}

// A skill session-manager would not write, or a second skill of one name, is
// left out of the delivery and the digest keys, and recorded with why.
func TestResolveRunSkills_LeavesOutUnwritable(t *testing.T) {
	f, _, _, _ := schedulerService(t)
	file := func(path string) []skillsclient.SkillFile {
		return manifest(skillsclient.SkillFile{Path: path, SHA: shaBody})
	}
	res := skillsclient.RunSkills{
		Bundles: []skillsclient.RunBundle{{Slug: "b", Skills: []skillsclient.SkillRef{{Marketplace: "a", Path: "pdf"}, {Marketplace: "b", Path: "pdf"}, {Marketplace: "a", Path: "bad"}, {Marketplace: "a", Path: "file"}, {Marketplace: "a", Path: "sha"}}}},
		Skills: []skillsclient.RunSkill{
			{Marketplace: "a", Path: "pdf", Name: "pdf", Commit: "c", Files: file("SKILL.md")},
			{Marketplace: "b", Path: "pdf", Name: "pdf", Commit: "c", Files: file("SKILL.md")},
			{Marketplace: "a", Path: "bad", Name: "../x", Commit: "c", Files: file("SKILL.md")},
			{Marketplace: "a", Path: "file", Name: "file", Commit: "c", Files: file("../x")},
			{Marketplace: "a", Path: "sha", Name: "sha", Commit: "c", Files: manifest(skillsclient.SkillFile{Path: "SKILL.md", SHA: "../../etc"})},
		},
	}
	f.run.SetSkillResolver(&fakeSkillResolver{res: res})
	got := f.run.resolveRunSkills(context.Background(), AgentType{TenantID: "t", Bundles: []string{"b"}}, "run-1")
	if len(got.deliver) != 1 || got.deliver[0].Marketplace != "a" || !slices.Equal(got.keys, []string{"a:pdf@c"}) {
		t.Errorf("deliver = %+v, keys %v, want only the first pdf", got.deliver, got.keys)
	}
	var record skillsclient.RunSkills
	if err := json.Unmarshal(got.record(nil), &record); err != nil || len(record.Bundles[0].Skills) != 5 {
		t.Fatalf("record = %+v, %v, want every skill", record, err)
	}
	var reasons []string
	for _, s := range record.Skills {
		reasons = append(reasons, s.Error)
	}
	if want := []string{"", "duplicate_name", "invalid_name", "invalid_path", "invalid_path"}; !slices.Equal(reasons, want) {
		t.Errorf("reasons = %v, want %v", reasons, want)
	}
}
