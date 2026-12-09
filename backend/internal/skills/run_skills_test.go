package skills

import (
	"context"
	"net/http"
	"slices"
	"testing"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/token"
)

func runBundles() []Bundle {
	return []Bundle{
		{TenantID: "example", Slug: "a", Name: "A", Skills: []SkillRef{ref("skills/pdf"), ref("skills/docx")}, Source: declarative.SourceAPI},
		{TenantID: "example", Slug: "b", Name: "B", Skills: []SkillRef{ref("skills/pdf"), ref("skills/gone"), {Marketplace: "removed", Path: "skills/x"}}, Source: declarative.SourceAPI},
	}
}

// Each skill appears once with every bundle that holds it. A missing bundle, a
// removed Marketplace and an unserved skill are left out.
func TestResolveRun(t *testing.T) {
	bs, _, _ := newBundleService(t, runBundles()...)
	got, err := bs.ResolveRun(context.Background(), "example", []string{"b", "missing", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 2 {
		t.Fatalf("skills = %+v, want pdf and docx", got.Skills)
	}
	pdf := got.Skills[0]
	if pdf.Path != "skills/pdf" || !slices.Equal(pdf.Bundles, []string{"b", "a"}) || pdf.Commit != testSHA || pdf.Name != "pdf" || pdf.Error != "" {
		t.Errorf("pdf = %+v", pdf)
	}
	if pdf.Files["SKILL.md"] == "" || pdf.Files["forms.md"] != "forms" {
		t.Errorf("pdf files = %v, want SKILL.md and forms.md", pdf.Files)
	}
	if len(got.Bundles) != 2 || got.Bundles[0].Slug != "b" || !slices.Equal(got.Bundles[0].Skills, []SkillRef{ref("skills/pdf")}) || got.Bundles[1].Slug != "a" {
		t.Errorf("bundles = %+v", got.Bundles)
	}
}

// A Marketplace that cannot be read marks its skills unavailable; the run still resolves.
func TestResolveRun_UnavailableMarketplace(t *testing.T) {
	g := sampleRepo()
	g.refErr = ghclient.ErrUnavailable
	svc, _, _ := newTestService(t, g, testMarketplace(t, "example", "team-skills"))
	bs := NewBundleService(newMemBundles(runBundles()...), svc.registry, svc, discard())
	got, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 2 || got.Skills[0].Error != SkillUnavailable || got.Skills[0].Files != nil {
		t.Errorf("skills = %+v, want both marked unavailable", got.Skills)
	}
}

func TestInternalRunSkills(t *testing.T) {
	f := newBundleFixture(t, true, runBundles()...)
	agents := token.KoraClaims{PrincipalType: token.PrincipalTypeSystem, DisplayName: AgentsComponent}
	var got RunSkillsResponse
	if code := f.do(http.MethodPost, "/internal/v1/runs/skills", agents, RunSkillsRequest{TenantID: "example", Bundles: []string{"a"}}, &got); code != http.StatusOK || len(got.Skills) != 2 {
		t.Errorf("kora-agents = %d %+v", code, got)
	}
	if code := f.do(http.MethodPost, "/internal/v1/runs/skills", agents, RunSkillsRequest{Bundles: []string{"a"}}, nil); code != http.StatusBadRequest {
		t.Errorf("no tenant = %d", code)
	}
	if code := f.do(http.MethodPost, "/internal/v1/runs/skills", human, RunSkillsRequest{TenantID: "example"}, nil); code != http.StatusForbidden {
		t.Errorf("a person = %d, want 403", code)
	}
}
