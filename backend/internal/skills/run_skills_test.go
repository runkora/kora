package skills

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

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
	bs := NewBundleService(newMemBundles(runBundles()...), svc.registry, svc, RunLimits{}, discard())
	got, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 2 || got.Skills[0].Error != skillMarketplaceUnavailable || got.Skills[0].Files != nil {
		t.Errorf("skills = %+v, want both marked unavailable", got.Skills)
	}
}

// A skill whose own files cannot be read, while its Marketplace index can, is skill_unavailable.
func TestResolveRun_UnavailableSkill(t *testing.T) {
	g := sampleRepo()
	svc, _, _ := newTestService(t, g, testMarketplace(t, "example", "team-skills"))
	bs := NewBundleService(newMemBundles(runBundles()...), svc.registry, svc, RunLimits{}, discard())
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 25); err != nil {
		t.Fatal(err)
	}
	g.fetchErr = ghclient.ErrUnavailable
	got, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 2 || got.Skills[0].Error != skillUnavailable || got.Skills[0].Name != "pdf" {
		t.Errorf("skills = %+v, want each skill_unavailable", got.Skills)
	}
}

// A skill that would pass the run cap is too_large; a later skill that fits is still delivered.
func TestResolveRun_RunSkillBytes(t *testing.T) {
	bs, _, _ := newBundleService(t, Bundle{TenantID: "example", Slug: "a", Name: "A", Skills: []SkillRef{ref("skills/pdf"), ref("skills/docx"), ref("skills/xlsx")}, Source: declarative.SourceAPI})
	uncapped, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	size := func(s RunSkill) int64 {
		var n int64
		for _, body := range s.Files {
			n += int64(len(body))
		}
		return n
	}
	pdf, docx, xlsx := size(uncapped.Skills[0]), size(uncapped.Skills[1]), size(uncapped.Skills[2])
	if docx <= xlsx {
		t.Fatalf("fixture: docx (%d) must be larger than xlsx (%d)", docx, xlsx)
	}
	bs.runs.SkillBytes = pdf + xlsx
	got, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	var errs []string
	for _, s := range got.Skills {
		errs = append(errs, s.Error)
	}
	if !slices.Equal(errs, []string{"", skillTooLarge, ""}) || got.Skills[1].Files != nil || len(got.Bundles[0].Skills) != 3 {
		t.Errorf("skills = %+v, want docx too_large", got.Skills)
	}
}

// A manifest evicted before its commit's summaries is read again with one
// crawl, and the run starts with the skill.
func TestResolveRun_EvictedManifestCrawlsAgain(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), m)
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	delete(store.manifests, cacheKey(m, "skill", testSHA, "skills/pdf"))
	got, err := svc.resolveRun(context.Background(), "example", []SkillRef{ref("skills/pdf"), ref("skills/docx")}, 0)
	if err != nil || got[ref("skills/pdf")].Error != "" || got[ref("skills/pdf")].Files["forms.md"] != "forms" || crawler.crawls != 2 {
		t.Errorf("resolveRun = %+v, %v after %d crawls, want pdf delivered after one more crawl", got, err, crawler.crawls)
	}
}

// A file with mode 100755 in the tree is listed as executable.
func TestResolveRun_Executable(t *testing.T) {
	g := sampleRepo()
	g.files["skills/pdf/scripts/fill.sh"] = "#!/bin/sh\n"
	script := blob("skills/pdf/scripts/fill.sh", "#!/bin/sh\n")
	script.Mode = ghclient.ExecutableMode
	g.tree = append(g.tree, script)
	svc, _, _ := newTestService(t, g, testMarketplace(t, "example", "team-skills"))
	bs := NewBundleService(newMemBundles(runBundles()...), svc.registry, svc, RunLimits{}, discard())
	got, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if pdf := got.Skills[0]; pdf.Files["scripts/fill.sh"] == "" || !slices.Equal(pdf.Executable, []string{"scripts/fill.sh"}) {
		t.Errorf("pdf = %+v, want scripts/fill.sh executable", pdf)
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

// blockingCatalog holds every run resolution until release is closed.
type blockingCatalog struct {
	recordingFiller
	started chan struct{}
	release chan struct{}
}

func (*blockingCatalog) describe(context.Context, string, []SkillRef) (map[SkillRef]BundleSkill, []failedMarketplace, error) {
	return nil, nil, nil
}

func (b *blockingCatalog) resolveRun(context.Context, string, []SkillRef, int64) (map[SkillRef]RunSkill, error) {
	b.started <- struct{}{}
	<-b.release
	return map[SkillRef]RunSkill{}, nil
}

// Resolutions past runResolutions wait for a slot, and one whose caller gives
// up leaves without taking it.
func TestResolveRun_Resolutions(t *testing.T) {
	catalog := &blockingCatalog{started: make(chan struct{}, 2), release: make(chan struct{})}
	bs := NewBundleService(newMemBundles(runBundles()...), fakeRegistry{}, catalog, RunLimits{Resolutions: 1}, discard())
	first := make(chan error, 1)
	go func() {
		_, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
		first <- err
	}()
	<-catalog.started

	waiting, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := bs.ResolveRun(waiting, "example", []string{"a"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("second resolution while the slot is held = %v, want it to wait until its deadline", err)
	}
	close(catalog.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if _, err := bs.ResolveRun(context.Background(), "example", []string{"a"}); err != nil {
		t.Errorf("resolution after the slot is free = %v", err)
	}
}
