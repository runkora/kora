package skills

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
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
	bs, _ := newBundleService(t, runBundles()...)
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
	if !slices.Equal(paths(pdf.Files), []string{skillFileName, "forms.md"}) || pdf.Files[1].SHA != blobSHA("forms") {
		t.Errorf("pdf files = %v, want the manifest of SKILL.md and forms.md", pdf.Files)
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

// A skill that would pass the run cap is too_large; a later skill that fits is still delivered.
func TestResolveRun_RunSkillBytes(t *testing.T) {
	bs, _ := newBundleService(t, Bundle{TenantID: "example", Slug: "a", Name: "A", Skills: []SkillRef{ref("skills/pdf"), ref("skills/docx"), ref("skills/xlsx")}, Source: declarative.SourceAPI})
	uncapped, err := bs.ResolveRun(context.Background(), "example", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	size := func(s RunSkill) int64 { return skillManifest{Files: s.Files}.size() }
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
	if err != nil || got[ref("skills/pdf")].Error != "" || len(got[ref("skills/pdf")].Files) != 2 || crawler.crawls != 2 {
		t.Errorf("resolveRun = %+v, %v after %d crawls, want pdf delivered after one more crawl", got, err, crawler.crawls)
	}

	// Another replica refreshes the head while this one waits. Read its
	// catalog from the cache to deliver the unaffected skill.
	delete(store.manifests, cacheKey(m, "skill", testSHA, "skills/pdf"))
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	store.locks[tenantKey(m.TenantID, "ingest")] = "peer"
	store.lostLock = func() {
		store.expire(m, func(*marketplaceHead) {})
		_ = store.Unlock(t.Context(), m, "peer")
	}
	got, err = svc.resolveRun(context.Background(), "example", []SkillRef{ref("skills/pdf"), ref("skills/docx")}, 0)
	if err != nil || got[ref("skills/docx")].Error != "" {
		t.Errorf("with the lock held = %+v, %v, want docx delivered", got, err)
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
	pdf := got.Skills[0]
	if i := slices.IndexFunc(pdf.Files, func(f manifestFile) bool { return f.Path == "scripts/fill.sh" }); i < 0 || !pdf.Files[i].Executable {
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
		t.Errorf("no tenant = %d, want 400", code)
	}
	if code := f.do(http.MethodPost, "/internal/v1/runs/skills", human, RunSkillsRequest{TenantID: "example"}, nil); code != http.StatusForbidden {
		t.Errorf("a person = %d, want 403", code)
	}
}

// blobsFor is a request for the files of one skill at testSHA.
func blobsFor(path string, shas ...string) BlobsRequest {
	return BlobsRequest{Skills: []BlobSkill{{Marketplace: "team-skills", Commit: testSHA, Path: path, SHAs: shas}}}
}

// A blob is served only when the caller tenant's manifest of that skill at
// that commit lists it. Another tenant's blob, a SHA another skill lists and a
// skill with no manifest are not found, and the files together stay within
// the limit. A blob Redis evicted is read again from GitHub by its SHA.
func TestBlobs(t *testing.T) {
	ctx := context.Background()
	a, b := testMarketplace(t, "tenant-a", "team-skills"), testMarketplace(t, "tenant-b", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), a, b)
	if _, err := listOne(ctx, svc, "tenant-a", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	forms := blobSHA("forms")
	got, err := svc.blobs(ctx, "tenant-a", blobsFor("skills/pdf", forms), 0)
	if err != nil || got[forms] != "forms" {
		t.Fatalf("own blob = %v, %v", got, err)
	}
	// tenant-b serves the same commit with a pdf skill that holds no forms.md.
	pdfMD := manifestFile{SkillFileInfo: SkillFileInfo{Path: skillFileName, Size: 4}, SHA: blobSHA("body")}
	head := marketplaceHead{Source: b.source(), SHA: testSHA, SyncedAt: time.Now(), Limits: testLimits}
	if err := store.SetCommit(ctx, b, head, []SkillSummary{{Path: "skills/pdf"}}, []string{""}, []skillManifest{{Files: []manifestFile{pdfMD}}}); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		tenant string
		req    BlobsRequest
	}{
		"another tenant's blob":  {"tenant-b", blobsFor("skills/pdf", forms)},
		"a SHA the skill lacks":  {"tenant-a", blobsFor("skills/docx", forms)},
		"an unknown commit":      {"tenant-a", BlobsRequest{Skills: []BlobSkill{{Marketplace: "team-skills", Commit: otherSHA, Path: "skills/pdf", SHAs: []string{forms}}}}},
		"an unknown Marketplace": {"tenant-a", BlobsRequest{Skills: []BlobSkill{{Marketplace: "other", Commit: testSHA, Path: "skills/pdf", SHAs: []string{forms}}}}},
	} {
		if _, err := svc.blobs(ctx, tc.tenant, tc.req, 0); !errors.Is(err, ErrFileNotFound) {
			t.Errorf("%s = %v, want ErrFileNotFound", name, err)
		}
	}
	if _, err := svc.blobs(ctx, "tenant-a", blobsFor("skills/pdf", forms), 4); !errors.Is(err, ErrBlobsTooLarge) {
		t.Errorf("past the limit = %v, want ErrBlobsTooLarge", err)
	}
	twice := blobsFor("skills/pdf")
	twice.Skills = append(twice.Skills, twice.Skills[0])
	many := BlobsRequest{}
	for i := range maxBlobSkills + 1 {
		many.Skills = append(many.Skills, BlobSkill{Marketplace: "team-skills", Commit: testSHA, Path: fmt.Sprint(i)})
	}
	for name, tc := range map[string]struct {
		req  BlobsRequest
		want error
	}{"a skill named twice": {twice, ErrInvalidBlobsRequest}, "too many skills": {many, ErrBlobsTooLarge}} {
		if _, err := svc.blobs(ctx, "tenant-a", tc.req, 0); !errors.Is(err, tc.want) {
			t.Errorf("%s = %v, want %v", name, err, tc.want)
		}
	}
	delete(store.blobs, tenantKey("tenant-a", "blob", forms))
	if got, err := svc.blobs(ctx, "tenant-a", blobsFor("skills/pdf", forms), 0); err != nil || got[forms] != "forms" || crawler.fileFetches != 1 {
		t.Errorf("evicted blob = %v, %v after %d reads, want it read again by SHA", got, err, crawler.fileFetches)
	}
}

// bundleBlobs is a request for the files of one skill at testSHA, naming bundles.
func bundleBlobs(bundles []string, path string, shas ...string) BlobsRequest {
	req := blobsFor(path, shas...)
	req.Bundles = bundles
	return req
}

// POST /internal/v1/blobs admits an agent, takes the tenant from its token and
// checks skills:bundle:<slug>:use for each bundle it names. A granted agent
// gets a file of a skill a named bundle holds. A bundle not granted is 403,
// also after its grant is revoked. A skill no named bundle holds, and another
// tenant's agent, get 404. A person or kora-agents gets 403.
func TestBlobRoute(t *testing.T) {
	f := newBundleFixture(t, true, runBundles()...)
	f.eval.denied = map[string]bool{"bundle:a": true}
	agent := token.KoraClaims{TenantID: "example", PrincipalType: token.PrincipalTypeAgent, Claims: map[string]string{"spiffe_path": "/tenant/kora-tenant-example/agent/bot"}}
	forms := blobSHA("forms")
	var got BlobsResponse
	if code := f.do(http.MethodPost, "/run/run-1/internal/v1/blobs", agent, bundleBlobs([]string{"b"}, "skills/pdf", forms), &got); code != http.StatusOK || got.Blobs[forms] != "forms" {
		t.Errorf("granted agent = %d %+v", code, got)
	}
	in := f.eval.inputs[len(f.eval.inputs)-1]
	if in.ResourceType != "skills" || !slices.Equal(in.PathSegments, []string{"bundle", "b"}) || in.Action != "use" || in.RunID != "run-1" {
		t.Errorf("policy input = %+v, want skills:bundle:b:use for run-1", in)
	}
	huge := BlobsRequest{Skills: []BlobSkill{{Marketplace: strings.Repeat("x", maxBlobsBody)}}}
	if code := f.do(http.MethodPost, "/internal/v1/blobs", agent, huge, nil); code < 400 || code >= 500 {
		t.Errorf("a body past maxBlobsBody = %d, want a 4xx", code)
	}
	other := agent
	other.TenantID = "other"
	for name, tc := range map[string]struct {
		claims token.KoraClaims
		req    BlobsRequest
		want   int
	}{
		"a bundle not granted":                {agent, bundleBlobs([]string{"a"}, "skills/docx"), http.StatusForbidden},
		"a granted and a refused bundle":      {agent, bundleBlobs([]string{"b", "a"}, "skills/pdf", forms), http.StatusForbidden},
		"a skill only a refused bundle holds": {agent, bundleBlobs([]string{"b"}, "skills/docx"), http.StatusNotFound},
		"a skill no named bundle holds":       {agent, bundleBlobs(nil, "skills/pdf", forms), http.StatusNotFound},
		"another tenant's agent":              {other, bundleBlobs([]string{"b"}, "skills/pdf", forms), http.StatusNotFound},
		"a person":                            {human, bundleBlobs([]string{"b"}, "skills/pdf", forms), http.StatusForbidden},
		"kora-agents":                         {token.KoraClaims{PrincipalType: token.PrincipalTypeSystem, DisplayName: AgentsComponent}, bundleBlobs([]string{"b"}, "skills/pdf", forms), http.StatusForbidden},
	} {
		if code := f.do(http.MethodPost, "/internal/v1/blobs", tc.claims, tc.req, nil); code != tc.want {
			t.Errorf("%s = %d, want %d", name, code, tc.want)
		}
	}
	// Revoking the grant refuses the next run start.
	f.eval.denied["bundle:b"] = true
	if code := f.do(http.MethodPost, "/run/run-2/internal/v1/blobs", agent, bundleBlobs([]string{"b"}, "skills/pdf"), nil); code != http.StatusForbidden {
		t.Errorf("after revoking = %d, want 403", code)
	}
}

// A run holds one of runResolutions slots until its response is written.
// Runs past the slots wait, and one whose caller gives up leaves without one.
func TestServeRun_Resolutions(t *testing.T) {
	svc, _, _ := newTestService(t, sampleRepo(), testMarketplace(t, "example", "team-skills"))
	bs := NewBundleService(newMemBundles(runBundles()...), svc.registry, svc, RunLimits{Resolutions: 1}, discard())
	writing, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- bs.ServeRun(context.Background(), "example", []string{"a"}, func(RunSkillsResponse) {
			close(writing)
			<-release
		})
	}()
	<-writing

	waiting, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := bs.ServeRun(waiting, "example", []string{"a"}, func(RunSkillsResponse) {}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("second run while the first writes = %v, want it to wait until its deadline", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	var got RunSkillsResponse
	if err := bs.ServeRun(context.Background(), "example", []string{"a"}, func(out RunSkillsResponse) { got = out }); err != nil || len(got.Skills) != 2 {
		t.Errorf("run after the slot is free = %d skills, %v", len(got.Skills), err)
	}
}
