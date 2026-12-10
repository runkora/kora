package skills

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

const otherSHA = "0000000000000000000000000000000000000000"

type countingCrawler struct {
	inner       skillCrawler
	mu          sync.Mutex
	crawls      int
	resolves    int
	fileFetches int
}

func (c *countingCrawler) Reusable(head marketplaceHead) bool { return c.inner.Reusable(head) }

func (c *countingCrawler) ResolveCommit(ctx context.Context, m *Marketplace, etag string) (string, string, error) {
	c.mu.Lock()
	c.resolves++
	c.mu.Unlock()
	return c.inner.ResolveCommit(ctx, m, etag)
}

func (c *countingCrawler) Crawl(ctx context.Context, m *Marketplace, sha, treeETag string) (skillList, error) {
	c.mu.Lock()
	c.crawls++
	c.mu.Unlock()
	return c.inner.Crawl(ctx, m, sha, treeETag)
}

func (c *countingCrawler) FetchFile(ctx context.Context, m *Marketplace, sha, path string, size int64) (string, error) {
	c.mu.Lock()
	c.fileFetches++
	c.mu.Unlock()
	return c.inner.FetchFile(ctx, m, sha, path, size)
}

func newTestService(t *testing.T, g *fakeGitHub, ms ...*Marketplace) (*Service, *countingCrawler, *memStore) {
	return newServiceFor(g, time.Hour, ms...)
}

func newServiceFor(g *fakeGitHub, freshFor time.Duration, ms ...*Marketplace) (*Service, *countingCrawler, *memStore) {
	reg := fakeRegistry{}
	for _, m := range ms {
		reg[m.TenantID] = append(reg[m.TenantID], m)
	}
	crawler := &countingCrawler{inner: NewCrawler(g, testLimits, discard())}
	store := newMemStore()
	svc := NewService(reg, store, crawler, fakeBundles{}, freshFor, discard())
	// A check behind a request runs before the request returns, so each test sees its effect.
	svc.background = inPlace
	return svc, crawler, store
}

func sampleRepo() *fakeGitHub {
	return repo(map[string]string{
		"skills/pdf/SKILL.md":       skillMD("pdf", "Read and write PDF files.", "Use pypdf for forms."),
		"skills/pdf/forms.md":       "forms",
		"skills/docx/SKILL.md":      skillMD("docx", "Word documents.", ""),
		"skills/xlsx/SKILL.md":      skillMD("xlsx", "Spreadsheets.", ""),
		"skills/brand/SKILL.md":     skillMD("Brand", "House style.", ""),
		"skills/release/SKILL.md":   skillMD("release", "Cut a release.", "Mentions PDF exports."),
		"skills/slack-gif/SKILL.md": skillMD("slack-gif", "GIFs.", ""),
	})
}

// listOne lists one Marketplace's skills.
func listOne(ctx context.Context, svc *Service, tenant, slug, search string, offset, limit int) (SkillPage, error) {
	page, _, err := svc.ListSkills(ctx, tenant, SkillQuery{Marketplace: slug, Search: search, Offset: offset, Limit: limit})
	return page, err
}

func pagePaths(p SkillPage) []string {
	var out []string
	for _, s := range p.Skills {
		out = append(out, s.Path)
	}
	return out
}

func TestListSkills_SearchAndPaging(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, _ := newTestService(t, sampleRepo(), m)
	ctx := context.Background()

	for _, tc := range []struct {
		name          string
		search        string
		offset, limit int
		want          []string
		total         int
	}{
		{"A to Z ignoring case", "", 0, 25, []string{"skills/brand", "skills/docx", "skills/pdf", "skills/release", "skills/slack-gif", "skills/xlsx"}, 6},
		{"page two", "", 2, 2, []string{"skills/pdf", "skills/release"}, 6},
		{"offset past the end", "", 10, 2, nil, 6},
		{"search matches name, description or body", "pdf", 0, 25, []string{"skills/pdf", "skills/release"}, 2},
		{"search ignores case", "HOUSE", 0, 25, []string{"skills/brand"}, 1},
		{"short search filters nothing", "pd", 0, 25, []string{"skills/brand", "skills/docx", "skills/pdf", "skills/release", "skills/slack-gif", "skills/xlsx"}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := listOne(ctx, svc, "example", "team-skills", tc.search, tc.offset, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(pagePaths(page), tc.want) || page.Total != tc.total || page.Offset != tc.offset || page.Limit != tc.limit {
				t.Errorf("page = %v total %d offset %d limit %d, want %v total %d", pagePaths(page), page.Total, page.Offset, page.Limit, tc.want, tc.total)
			}
			for _, skill := range page.Skills {
				if skill.Marketplace != "team-skills" {
					t.Errorf("skill marketplace = %q", skill.Marketplace)
				}
			}
		})
	}
	if crawler.crawls != 1 {
		t.Errorf("crawls = %d, want 1: later requests read the cache", crawler.crawls)
	}
}

// Each replica reads a commit's summaries and bodies into memory once, for
// every later list and search.
func TestListSkills_ReadsTheCatalogOnce(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 25); err != nil {
		t.Fatal(err)
	}
	// Another replica has not decoded the crawl yet.
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	for range 2 {
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 25); err != nil {
			t.Fatal(err)
		}
	}
	if page, err := listOne(ctx, svc, "example", "team-skills", "pypdf", 0, 25); err != nil || page.Total != 1 {
		t.Errorf("body search = %d, %v, want 1 skill", page.Total, err)
	}
	if store.indexReads != 1 {
		t.Errorf("catalog reads %d, want 1", store.indexReads)
	}
}

// One tenant's slug does not resolve for another, and cache keys carry the
// tenant ID.
func TestListSkills_TenantIsolation(t *testing.T) {
	a := testMarketplace(t, "tenant-a", "skills")
	b := testMarketplace(t, "tenant-b", "skills")
	svc, crawler, store := newTestService(t, sampleRepo(), a, b)
	ctx := context.Background()

	if _, err := listOne(ctx, svc, "tenant-c", "skills", "", 0, 25); !errors.Is(err, ErrMarketplaceNotFound) {
		t.Errorf("other tenant = %v, want ErrMarketplaceNotFound", err)
	}
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		if _, err := listOne(ctx, svc, tenant, "skills", "", 0, 25); err != nil {
			t.Fatal(err)
		}
	}
	if crawler.crawls != 2 {
		t.Errorf("crawls = %d, want one per tenant", crawler.crawls)
	}
	if _, ok := store.heads["skills:tenant-a:skills:head"]; !ok {
		t.Errorf("keys = %v, want tenant-scoped keys", store.heads)
	}
}

// A failed crawl is cached and returned without calling GitHub again.
func TestListSkills_FailureIsCached(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*fakeGitHub, *Marketplace)
		target   error
		resolves int
	}{
		{"missing repository", func(g *fakeGitHub, _ *Marketplace) { g.refErr = ghclient.ErrNotFound }, ErrRepositoryNotFound, 1},
		{"GitHub outage", func(g *fakeGitHub, _ *Marketplace) { g.refErr = ghclient.ErrUnavailable }, ErrGitHubFailure, 1},
		{"key rejected by GitHub", func(_ *fakeGitHub, m *Marketplace) { m.tokens.client = &fakeMinter{err: ghclient.ErrUnexpectedStatus} }, ErrCredentialUnavailable, 1},
		{"no key", func(_ *fakeGitHub, m *Marketplace) { m.tokens = nil }, ErrCredentialUnavailable, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := sampleRepo()
			m := testMarketplace(t, "example", "team-skills")
			tc.setup(g, m)
			svc, crawler, _ := newTestService(t, g, m)
			for range 2 {
				if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 25); !errors.Is(err, tc.target) {
					t.Fatalf("ListSkills = %v, want %v", err, tc.target)
				}
			}
			if crawler.resolves != tc.resolves {
				t.Errorf("resolves = %d, want %d", crawler.resolves, tc.resolves)
			}
		})
	}
}

// An edited Marketplace does not serve the crawl of its old repository.
func TestListSkills_EditedMarketplaceCrawlsAgain(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, _ := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 25); err != nil {
		t.Fatal(err)
	}
	m.Ref = "release"
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 25); err != nil {
		t.Fatal(err)
	}
	if crawler.crawls != 2 {
		t.Errorf("crawls = %d, want 2 after the ref changed", crawler.crawls)
	}
}

// The skill page reads the manifest the crawl wrote, and each file is read
// from GitHub once into its blob.
func TestGetSkill(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	g.files["skills/pdf/blank.json"] = "\x00\x01"
	g.tree = append(g.tree, blob("skills/pdf/blank.json", "\x00\x01"))
	svc, crawler, store := newTestService(t, g, m)
	ctx := context.Background()

	skill, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if skill.Content != skillMD("pdf", "Read and write PDF files.", "Use pypdf for forms.") || skill.Repository != "example-org/skills" || skill.Commit != testSHA ||
		!slices.Equal(skill.Files, []SkillFileInfo{{Path: "blank.json", Size: 2}, {Path: "forms.md", Size: 5}}) {
		t.Errorf("skill = %+v", skill)
	}
	if crawler.fileFetches != 0 {
		t.Errorf("file fetches = %d, want the crawl's manifest alone", crawler.fileFetches)
	}

	indexReads := store.indexReads
	for range 2 {
		file, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md")
		if err != nil || file != (SkillFileContent{Path: "forms.md", Content: "forms"}) {
			t.Errorf("GetSkillFile = %+v, %v", file, err)
		}
	}
	if crawler.crawls != 1 || crawler.fileFetches != 1 || store.indexReads != indexReads {
		t.Errorf("crawls %d, file fetches %d, summaries reads +%d, want one crawl, one fetch and no summaries read",
			crawler.crawls, crawler.fileFetches, store.indexReads-indexReads)
	}
	if store.blobs[cacheKey(m, "blob", blobSHA("forms"))] != "forms" {
		t.Error("the file was not cached under its blob")
	}

	for _, tc := range []struct {
		path, file string
		want       error
	}{
		{"skills/missing", "", ErrSkillNotFound},
		{"skills/pdf", "SKILL.md", ErrFileNotFound},
		{"skills/pdf", "other.md", ErrFileNotFound},
		{"skills/pdf", "blank.json", ErrFileNotFound},
	} {
		var err error
		if tc.file == "" {
			_, err = svc.GetSkill(ctx, "example", "team-skills", tc.path)
		} else {
			_, err = svc.GetSkillFile(ctx, "example", "team-skills", tc.path, tc.file)
		}
		if !errors.Is(err, tc.want) {
			t.Errorf("%s %s = %v, want %v", tc.path, tc.file, err, tc.want)
		}
	}
	if skill, _ := svc.GetSkill(ctx, "example", "team-skills", "skills/docx"); skill.Files == nil {
		t.Error("a skill with no files returns null files, want []")
	}
}

// A listed file that turns out not to be text is read from GitHub once and
// then known to be absent, for file views and run starts alike.
func TestReadFiles_NonTextFileIsReadOnce(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	g.files["skills/pdf/blank.json"] = "\x00\x01"
	g.tree = append(g.tree, blob("skills/pdf/blank.json", "\x00\x01"))
	svc, crawler, _ := newTestService(t, g, m)
	ctx := context.Background()
	for range 2 {
		if _, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "blank.json"); !errors.Is(err, ErrFileNotFound) {
			t.Errorf("GetSkillFile = %v, want ErrFileNotFound", err)
		}
		got, err := svc.resolveRun(ctx, "example", []SkillRef{ref("skills/pdf")}, 0)
		if _, ok := got[ref("skills/pdf")].Files["blank.json"]; err != nil || ok || got[ref("skills/pdf")].Error != "" {
			t.Errorf("resolveRun = %+v, %v, want the skill delivered without the file", got, err)
		}
	}
	if crawler.fileFetches != 2 {
		t.Errorf("file fetches = %d, want blank.json and forms.md once each", crawler.fileFetches)
	}
}

// Once the commit's budget is spent, a file view reads only that file each
// time and caches nothing.
func TestGetSkillFile_OverBudgetIsNotCached(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, crawler, store := newTestService(t, g, m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.full = true

	fetches := len(g.fetchedPaths())
	for range 2 {
		file, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md")
		if err != nil || file.Content != "forms" {
			t.Errorf("GetSkillFile = %+v, %v", file, err)
		}
	}
	if got := g.fetchedPaths()[fetches:]; !slices.Equal(got, []string{"skills/pdf/forms.md", "skills/pdf/forms.md"}) {
		t.Errorf("GetSkillFile fetched %v, want the file alone on each view", got)
	}
	if crawler.fileFetches != 2 || len(store.blobs) != 0 {
		t.Errorf("file fetches %d, cached %d, want two and none", crawler.fileFetches, len(store.blobs))
	}
}

// A manifest evicted before its commit's summaries is read again with a crawl.
func TestGetSkill_EvictedManifestCrawlsAgain(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf"); err != nil {
		t.Fatal(err)
	}
	delete(store.manifests, cacheKey(m, "skill", testSHA, "skills/pdf"))
	skill, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf")
	if err != nil || skill.Content == "" || crawler.crawls != 2 {
		t.Errorf("GetSkill = %q, %v after %d crawls, want the commit crawled again", skill.Content, err, crawler.crawls)
	}
}

// A file read that fails on GitHub maps to the API's GitHub failure and is
// not cached.
func TestGetSkillFile_FillFailure(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, _, store := newTestService(t, g, m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	g.fetchErr = ghclient.ErrUnavailable
	if _, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md"); !errors.Is(err, ErrGitHubFailure) {
		t.Errorf("GetSkillFile during an outage = %v, want ErrGitHubFailure", err)
	}
	if len(store.blobs) != 0 {
		t.Error("a failed file read was cached")
	}
}

// blockingFetcher holds every file read until release is closed.
type blockingFetcher struct {
	skillCrawler
	release chan struct{}
	mu      sync.Mutex
	fetches int
}

func (b *blockingFetcher) FetchFile(ctx context.Context, m *Marketplace, sha, path string, size int64) (string, error) {
	b.mu.Lock()
	b.fetches++
	b.mu.Unlock()
	<-b.release
	return b.skillCrawler.FetchFile(ctx, m, sha, path, size)
}

// Concurrent reads of one cold file share one fill, and a caller that gives
// up does not stop it.
func TestGetSkillFile_SharedDetachedFill(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	crawler := &blockingFetcher{skillCrawler: NewCrawler(sampleRepo(), testLimits, discard()), release: make(chan struct{})}
	store := newMemStore()
	svc := NewService(fakeRegistry{"example": {m}}, store, crawler, fakeBundles{}, time.Hour, discard())
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 3)
	go func() {
		_, err := svc.GetSkillFile(cancelled, "example", "team-skills", "skills/pdf", "forms.md")
		errs <- err
	}()
	for range 2 {
		go func() {
			_, err := svc.GetSkillFile(context.Background(), "example", "team-skills", "skills/pdf", "forms.md")
			errs <- err
		}()
	}
	cancel()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller = %v, want context.Canceled", err)
	}
	close(crawler.release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if crawler.fetches != 1 {
		t.Errorf("file fetches = %d, want 1", crawler.fetches)
	}
	if _, found, _ := store.GetBlobs(context.Background(), m, []manifestFile{{SHA: blobSHA("forms")}}); !found[0] {
		t.Error("the shared fill did not reach the cache")
	}
}

// Removing the key fails browsing closed even while the index is cached.
func TestListSkills_RemovedKeyFailsClosed(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, _, _ := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 25); err != nil {
		t.Fatal(err)
	}
	m.tokens = nil
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 25); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("ListSkills = %v, want ErrCredentialUnavailable", err)
	}
	if _, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf"); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("GetSkill = %v, want ErrCredentialUnavailable", err)
	}
}

// blockingCrawler holds every crawl until release is closed.
type blockingCrawler struct {
	skillCrawler
	release chan struct{}
	mu      sync.Mutex
	crawls  int
}

func (b *blockingCrawler) Crawl(ctx context.Context, m *Marketplace, sha, treeETag string) (skillList, error) {
	b.mu.Lock()
	b.crawls++
	b.mu.Unlock()
	<-b.release
	return b.skillCrawler.Crawl(ctx, m, sha, treeETag)
}

// Concurrent callers share one crawl, and a caller that gives up does not
// stop it: the result still reaches the cache.
func TestListSkills_SharedDetachedCrawl(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	crawler := &blockingCrawler{skillCrawler: NewCrawler(sampleRepo(), testLimits, discard()), release: make(chan struct{})}
	store := newMemStore()
	svc := NewService(fakeRegistry{"example": {m}}, store, crawler, fakeBundles{}, time.Hour, discard())

	cancelled, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 3)
	go func() {
		_, err := listOne(cancelled, svc, "example", "team-skills", "", 0, 25)
		errs <- err
	}()
	for range 2 {
		go func() {
			_, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 25)
			errs <- err
		}()
	}
	cancel()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller = %v, want context.Canceled", err)
	}
	close(crawler.release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if crawler.crawls != 1 {
		t.Errorf("crawls = %d, want 1", crawler.crawls)
	}
	if _, ok, _ := store.GetHead(context.Background(), m); !ok {
		t.Error("the shared crawl did not reach the cache")
	}
}

// Across Marketplaces skills sort by title, then Marketplace, then path, and
// keys load only the Marketplaces they name.
func TestListSkills_AcrossMarketplaces(t *testing.T) {
	a := testMarketplace(t, "example", "alpha")
	b := testMarketplace(t, "example", "beta")
	svc, _, _ := newTestService(t, repo(map[string]string{
		"x/SKILL.md": skillMD("x", "X.", "# Zebra Guide\n"),
		"y/SKILL.md": skillMD("y", "Y.", "# apple notes\n"),
	}), a, b)
	ctx := context.Background()

	page, failed, err := svc.ListSkills(ctx, "example", SkillQuery{Limit: 10})
	if err != nil || len(failed) != 0 {
		t.Fatal(err, failed)
	}
	var got []string
	for _, s := range page.Skills {
		got = append(got, s.Title+"@"+s.Marketplace)
	}
	if want := []string{"apple notes@alpha", "apple notes@beta", "Zebra Guide@alpha", "Zebra Guide@beta"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}

	page, _, _ = svc.ListSkills(ctx, "example", SkillQuery{Search: "zebra", Limit: 10})
	if page.Total != 2 {
		t.Errorf("search on title = %d, want 2", page.Total)
	}

	fresh, fc, _ := newTestService(t, sampleRepo(), testMarketplace(t, "example", "alpha"), testMarketplace(t, "example", "beta"))
	page, _, _ = fresh.ListSkills(ctx, "example", SkillQuery{Keys: []string{"alpha:skills/pdf", "bad-key"}, Limit: 10})
	if page.Total != 1 || fc.crawls != 1 {
		t.Errorf("keys = %+v after %d crawls, want one skill from one crawl", page, fc.crawls)
	}
	page, _, _ = fresh.ListSkills(ctx, "example", SkillQuery{Marketplace: "beta", Keys: []string{"alpha:skills/pdf"}, Limit: 10})
	if page.Total != 0 {
		t.Errorf("keys outside the Marketplace = %d, want 0", page.Total)
	}
}

// Search reads the SKILL.md body, not its frontmatter keys.
func TestListSkills_SearchSkipsFrontmatter(t *testing.T) {
	svc, _, _ := newTestService(t, sampleRepo(), testMarketplace(t, "example", "team-skills"))
	page, err := listOne(context.Background(), svc, "example", "team-skills", "description", 0, 10)
	if err != nil || page.Total != 0 {
		t.Errorf("search=description = %d, %v, want 0", page.Total, err)
	}
}

// failingCrawler fails every commit read with err.
type failingCrawler struct {
	skillCrawler
	err error
}

func (f failingCrawler) ResolveCommit(context.Context, *Marketplace, string) (string, string, error) {
	return "", "", f.err
}

// Across Marketplaces any error but Redis or cancellation is a failure of that
// Marketplace alone.
func TestListSkills_UnclassifiedErrorIsAFailure(t *testing.T) {
	m := testMarketplace(t, "example", "broken")
	svc := NewService(fakeRegistry{"example": {m}}, newMemStore(), failingCrawler{err: errors.New("sign github app jwt: bad key")}, fakeBundles{}, time.Hour, discard())
	page, failed, err := svc.ListSkills(context.Background(), "example", SkillQuery{Limit: 10})
	if err != nil || len(failed) != 1 || page.Total != 0 {
		t.Errorf("ListSkills = %+v, %v, %v, want one failure", page, failed, err)
	}
	if msg := failureMessage(failed[0].err); msg != "This Marketplace could not be loaded. Try again later." {
		t.Errorf("message = %q", msg)
	}

	svc = NewService(fakeRegistry{"example": {m}}, newMemStore(), failingCrawler{err: fmt.Errorf("x: %w", storage.ErrRedisUnavailable)}, fakeBundles{}, time.Hour, discard())
	if _, _, err := svc.ListSkills(context.Background(), "example", SkillQuery{Limit: 10}); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("Redis error = %v, want it to fail the request", err)
	}
}

// GET /marketplaces reads the head alone. A Marketplace without a usable key
// shows no sync state.
func TestListMarketplaces(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	got, err := svc.ListMarketplaces(ctx, "example")
	if err != nil || *got[0].Commit != testSHA || *got[0].SkillCount != 6 || store.indexReads != 0 {
		t.Errorf("ListMarketplaces = %+v, %v after %d index reads, want the head's commit and count", got, err, store.indexReads)
	}
	m.tokens = nil
	got, err = svc.ListMarketplaces(ctx, "example")
	if err != nil || got[0].Commit != nil || got[0].SkillCount != nil {
		t.Errorf("ListMarketplaces = %+v, %v, want null sync state", got, err)
	}
}

// A crawl that finds skills and reads none is a failed crawl: cached as a
// failure, a 502 for one Marketplace and listed in failures across them.
func TestListSkills_NoReadableSkillIsAFailure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fakeGitHub)
	}{
		{"every fetch fails", func(g *fakeGitHub) { g.fetchErr = ghclient.ErrUnexpectedStatus }},
		{"every skill is invalid", func(g *fakeGitHub) {
			for p := range g.files {
				g.files[p] = "no frontmatter"
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := sampleRepo()
			tc.setup(g)
			m := testMarketplace(t, "example", "team-skills")
			svc, crawler, store := newTestService(t, g, m)
			ctx := context.Background()

			if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrGitHubFailure) {
				t.Fatalf("one Marketplace = %v, want ErrGitHubFailure", err)
			}
			if _, ok, _ := store.GetHead(ctx, m); ok {
				t.Error("an unreadable crawl was cached")
			}
			page, failed, err := svc.ListSkills(ctx, "example", SkillQuery{Limit: 10})
			if err != nil || len(failed) != 1 || page.Total != 0 {
				t.Errorf("all Marketplaces = %+v, %v, %v, want one failure", page, failed, err)
			}
			if crawler.crawls != 1 {
				t.Errorf("crawls = %d, want 1: the failure is cached", crawler.crawls)
			}
		})
	}
}

// The detail carries the same frontmatter fields as the list item.
func TestGetSkill_CarriesListFields(t *testing.T) {
	g := repo(map[string]string{"s/SKILL.md": "---\nname: s\ndescription: S.\nversion: 1.2\ntags: [a, b]\nallowed-tools: Read\ndisable-model-invocation: true\n---\n# Title\n"})
	svc, _, _ := newTestService(t, g, testMarketplace(t, "example", "m"))
	ctx := context.Background()
	page, err := listOne(ctx, svc, "example", "m", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	skill, err := svc.GetSkill(ctx, "example", "m", "s")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(skill.SkillSummary, page.Skills[0]) {
		t.Errorf("detail = %+v, want the list item %+v", skill.SkillSummary, page.Skills[0])
	}
}

// An expired head whose commit is unchanged is kept after one ref check,
// which resets the retention of the commit's entries. A changed commit crawls
// again, and a pinned commit is checked with one ref read.
func TestHead_RevalidatesAnExpiredHead(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, crawler, store := newServiceFor(g, time.Minute, m)
	noEdit := func(*marketplaceHead) {}

	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.expire(m, noEdit)
	fetches := len(g.fetchedPaths())
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if crawler.crawls != 1 || crawler.resolves != 2 || len(g.fetchedPaths()) != fetches {
		t.Errorf("unchanged commit: crawls %d, resolves %d, file fetches %d, want 1, 2 and none new", crawler.crawls, crawler.resolves, len(g.fetchedPaths())-fetches)
	}
	if h := store.heads[cacheKey(m, "head")]; time.Since(h.SyncedAt) > time.Minute {
		t.Error("the kept head was not marked synced")
	}
	if len(store.kept) != 1 || len(store.kept[0]) != 6 {
		t.Errorf("kept = %v, want the retention of every skill of the commit reset once", store.kept)
	}

	// Pinned to the cached commit: one call reads the commit, nothing else.
	m.Ref = testSHA
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.expire(m, noEdit)
	resolves, crawls, fetches := crawler.resolves, crawler.crawls, len(g.fetchedPaths())
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if crawler.resolves != resolves+1 || crawler.crawls != crawls || len(g.fetchedPaths()) != fetches {
		t.Errorf("pinned commit: resolves +%d, crawls +%d, fetches +%d, want one resolve only",
			crawler.resolves-resolves, crawler.crawls-crawls, len(g.fetchedPaths())-fetches)
	}

	// A changed commit crawls again.
	m.Ref = ""
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.moveCommit(m, otherSHA)
	store.expire(m, noEdit)
	crawls = crawler.crawls
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if crawler.crawls != crawls+1 || store.heads[cacheKey(m, "head")].SHA != testSHA {
		t.Errorf("a changed commit did not crawl again")
	}
}

// The check sends the stored ETags. A 304 on the ref keeps the commit without
// a tree read, and a new commit whose tree answers 304 keeps the cached index.
func TestHead_ETagsKeepTheIndex(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	g.refTag, g.treeTag = `"r1"`, `"t1"`
	svc, crawler, store := newServiceFor(g, time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if h := store.heads[cacheKey(m, "head")]; h.RefETag != `"r1"` || h.TreeETag != `"t1"` {
		t.Fatalf("head ETags = %q, %q, want the ref's and the tree's", h.RefETag, h.TreeETag)
	}

	store.expire(m, func(*marketplaceHead) {})
	trees := g.trees
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
		t.Fatalf("after a 304 = %d, %v", page.Total, err)
	}
	if crawler.crawls != 1 || g.trees != trees || len(store.kept) != 1 {
		t.Errorf("ref 304: crawls %d, tree reads +%d, keeps %d, want the commit kept with no tree read", crawler.crawls, g.trees-trees, len(store.kept))
	}

	// A new commit with the same tree keeps the cached commit and its index.
	store.moveCommit(m, otherSHA)
	store.expire(m, func(h *marketplaceHead) { h.RefETag = `"old"` })
	fetches := len(g.fetchedPaths())
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
		t.Fatalf("after a tree 304 = %d, %v", page.Total, err)
	}
	h := store.heads[cacheKey(m, "head")]
	if h.SHA != otherSHA || h.RefETag != `"r1"` || len(g.fetchedPaths()) != fetches || len(store.kept) != 2 {
		t.Errorf("tree 304: head %s ETag %q, fetches +%d, keeps %d, want the cached commit kept with the new ref ETag",
			h.SHA, h.RefETag, len(g.fetchedPaths())-fetches, len(store.kept))
	}
}

// An index evicted before its head is read again from GitHub.
func TestHead_EvictedIndexCrawlsAgain(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	// The decoded index in memory answers while Redis lost it.
	delete(store.summaries, cacheKey(m, "summaries", testSHA))
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != 1 {
		t.Errorf("evicted index with a decoded copy = %d, %v after %d crawls, want no crawl", page.Total, err, crawler.crawls)
	}
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != 2 {
		t.Errorf("evicted index = %d, %v after %d crawls, want a new crawl", page.Total, err, crawler.crawls)
	}
	// Without the bodies a search matches the title, name and description only.
	delete(store.bodies, cacheKey(m, "bodies", testSHA))
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	if page, err := listOne(ctx, svc, "example", "team-skills", "pypdf", 0, 10); err != nil || page.Total != 0 || crawler.crawls != 2 {
		t.Errorf("evicted bodies = %d, %v after %d crawls, want no body match and no crawl", page.Total, err, crawler.crawls)
	}

	// While a failure is cached, an evicted index returns it without calling GitHub.
	store.failures[cacheKey(m, "failure")] = crawlFailure{Source: m.source(), Transient: true}
	delete(store.summaries, cacheKey(m, "summaries", testSHA))
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	resolves := crawler.resolves
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrGitHubFailure) || crawler.resolves != resolves {
		t.Errorf("evicted index with a cached failure = %v after %d new reads, want ErrGitHubFailure and none", err, crawler.resolves-resolves)
	}

	// A failure of another source does not answer for this one.
	store.failures[cacheKey(m, "failure")] = crawlFailure{Source: "older source", Transient: true}
	crawls := crawler.crawls
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != crawls+1 {
		t.Errorf("evicted index with another source's failure = %d, %v, want a new crawl", page.Total, err)
	}
}

// A request never waits on a check of a commit it can be served: an expired
// head, or one Redis lost that this replica served, answers at once while the
// check runs behind it.
func TestHead_ServesKnownCommitWhileChecking(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newServiceFor(sampleRepo(), time.Minute, m)
	var pending []func()
	svc.background = func(f func()) { pending = append(pending, f) }
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	pending = nil

	store.expire(m, func(*marketplaceHead) {})
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.resolves != 1 || len(pending) != 1 {
		t.Fatalf("expired head = %d, %v after %d commit reads, %d checks queued, want it served and one check behind", page.Total, err, crawler.resolves, len(pending))
	}
	pending[0]()
	pending = nil

	// Redis is replaced and loses every key.
	*store = *newMemStore()
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != 1 || len(pending) != 1 {
		t.Fatalf("lost head = %d, %v after %d crawls, %d checks queued, want the last commit served and one check behind", page.Total, err, crawler.crawls, len(pending))
	}
	pending[0]()
	if _, ok := store.heads[cacheKey(m, "head")]; !ok || crawler.crawls != 2 {
		t.Errorf("after the check: head stored %v, crawls %d, want the commit crawled into Redis again", ok, crawler.crawls)
	}
}

// Past the grace a request waits for the check, so a revoked credential fails
// it at once. A refused credential or a removed repository drops the commit
// from Redis and memory, so it is not served again when the failure record
// expires. An outage keeps serving the commit past the grace.
func TestHead_GraceAndRevocation(t *testing.T) {
	ctx := context.Background()
	beyondGrace := func(h *marketplaceHead) { h.SyncedAt = time.Now().Add(-3 * time.Hour) }
	for name, refErr := range map[string]error{
		"revoked credential": fmt.Errorf("%w: status 401", ghclient.ErrUnauthorized),
		"removed repository": ghclient.ErrNotFound,
	} {
		m := testMarketplace(t, "example", "team-skills")
		g := sampleRepo()
		svc, _, store := newServiceFor(g, time.Minute, m)
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
		store.expire(m, beyondGrace)
		g.refErr = refErr
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err == nil {
			t.Errorf("%s past the grace was served, want the check's failure", name)
		}
		if _, ok := store.heads[cacheKey(m, "head")]; ok {
			t.Errorf("%s left the served commit in Redis", name)
		}
		delete(store.failures, cacheKey(m, "failure"))
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err == nil {
			t.Errorf("%s served the commit again once the failure record expired", name)
		}

		// Within the grace the request that finds it is served while the check
		// runs; the check drops the commit, so the next one fails even with no
		// failure record left.
		g.refErr = nil
		delete(store.failures, cacheKey(m, "failure"))
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
		store.expire(m, func(*marketplaceHead) {})
		g.refErr = refErr
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Errorf("%s within the grace = %v, want the commit served while it is checked", name, err)
		}
		delete(store.failures, cacheKey(m, "failure"))
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err == nil {
			t.Errorf("%s within the grace served the commit again after the check", name)
		}
	}

	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, _, store := newServiceFor(g, time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.expire(m, beyondGrace)
	g.refErr = ghclient.ErrUnavailable
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
		t.Errorf("outage past the grace = %d, %v, want the commit kept", page.Total, err)
	}
}

// A commit one replica drops for a revoked credential is not served from
// another replica's memory after the failure record expires.
func TestHead_DroppedCommitStaysDroppedOnEveryReplica(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	a, _, store := newServiceFor(g, time.Minute, m)
	b := NewService(a.registry, store, NewCrawler(g, testLimits, discard()), fakeBundles{}, time.Minute, discard())
	b.background = inPlace
	for _, svc := range []*Service{a, b} {
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
	}
	g.refErr = fmt.Errorf("%w: status 401", ghclient.ErrUnauthorized)
	store.expire(m, func(h *marketplaceHead) { h.SyncedAt = time.Now().Add(-3 * time.Hour) })
	if _, err := listOne(ctx, a, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("replica a = %v, want ErrCredentialUnavailable", err)
	}
	delete(store.failures, cacheKey(m, "failure"))
	if _, err := listOne(ctx, b, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("replica b after the failure record expired = %v, want ErrCredentialUnavailable", err)
	}
	if _, err := b.GetSkill(ctx, "example", "team-skills", "skills/pdf"); err == nil {
		t.Error("replica b served a skill of the dropped commit")
	}
}

// A catalog read without its bodies is read again on the next request.
func TestListSkills_BodilessCatalogIsReadAgain(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newTestService(t, sampleRepo(), m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	delete(store.bodies, cacheKey(m, "bodies", testSHA))
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	reads := store.indexReads
	for range 2 {
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
	}
	if store.indexReads-reads != 2 {
		t.Errorf("catalog reads = %d, want one per request while the bodies are missing", store.indexReads-reads)
	}
}

// A check that keeps a commit reuses its catalog in memory.
func TestHead_KeptCommitKeepsOneCatalog(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newServiceFor(sampleRepo(), time.Minute, m)
	for range 3 {
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
		store.expire(m, func(*marketplaceHead) {})
	}
	if n := len(svc.catalogs.entries); n != 1 {
		t.Errorf("catalogs in memory = %d, want 1", n)
	}
}

// Warm crawls each Marketplace once, so the first request finds it cached.
func TestService_Warm(t *testing.T) {
	ctx := context.Background()
	a, b := testMarketplace(t, "example", "a"), testMarketplace(t, "other", "b")
	svc, crawler, _ := newServiceFor(sampleRepo(), time.Hour, a, b)
	svc.Warm(ctx, []*Marketplace{a, b})
	if _, err := listOne(ctx, svc, "example", "a", "", 0, 10); err != nil || crawler.crawls != 2 {
		t.Errorf("list after Warm = %v after %d crawls, want one crawl per Marketplace and none on the request", err, crawler.crawls)
	}
}

// While GitHub fails, an expired head is still served.
func TestHead_StaleHeadSurvivesAnOutage(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, _, store := newServiceFor(g, time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.expire(m, func(*marketplaceHead) {})
	g.refErr = ghclient.ErrUnavailable
	for range 2 {
		if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
			t.Errorf("during an outage = %d, %v, want the stale index", page.Total, err)
		}
	}
	// The request that finds the repository removed is served the stale index
	// while the check behind it runs; the next one fails closed.
	g.refErr = ghclient.ErrNotFound
	delete(store.failures, cacheKey(m, "failure"))
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrRepositoryNotFound) {
		t.Errorf("a removed repository = %v, want ErrRepositoryNotFound", err)
	}
}

// A credential that GitHub refuses at revalidation stops serving the cached
// commit, a pinned one included, from the request after the check.
func TestHead_RevokedCredentialAtRevalidationFailsClosed(t *testing.T) {
	for _, ref := range []string{"", testSHA} {
		ctx := context.Background()
		m := testMarketplace(t, "example", "team-skills")
		m.Ref = ref
		g := sampleRepo()
		svc, _, store := newServiceFor(g, time.Minute, m)
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
		store.expire(m, func(*marketplaceHead) {})

		g.refErr = fmt.Errorf("%w: status 401", ghclient.ErrUnauthorized)
		if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			_, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10)
			if !errors.Is(err, ErrCredentialUnavailable) {
				t.Errorf("ref %q: revoked credential = %v, want ErrCredentialUnavailable", ref, err)
			}
			if msg := apiError(err).Message; msg != "The credential for this Marketplace is unavailable." {
				t.Errorf("message = %q", msg)
			}
		}
	}
}

// A refused credential during a crawl fails it as a credential failure, it is
// not a skipped skill.
func TestCrawl_RefusedCredentialFailsTheCrawl(t *testing.T) {
	g := sampleRepo()
	g.failOnce = map[string]error{"skills/pdf/SKILL.md": fmt.Errorf("%w: status 403", ghclient.ErrUnauthorized)}
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newTestService(t, g, m)
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("crawl = %v, want ErrCredentialUnavailable", err)
	}
	if _, ok, _ := store.GetHead(context.Background(), m); ok {
		t.Error("a partial crawl was cached")
	}
}

// A changed commit whose crawl hits an outage keeps serving the stale index,
// and a non-transient failure hides the sync state of GET /marketplaces.
func TestHead_ChangedCommitOutageAndSyncState(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, _, store := newServiceFor(g, time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.moveCommit(m, otherSHA)
	store.expire(m, func(*marketplaceHead) {})

	g.fetchErr = ghclient.ErrUnavailable
	for range 2 {
		if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
			t.Errorf("changed commit during an outage = %d, %v, want the stale index", page.Total, err)
		}
	}

	g.fetchErr = nil
	g.refErr = ghclient.ErrNotFound
	delete(store.failures, cacheKey(m, "failure"))
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("removed repository = %v", err)
	}
	got, err := svc.ListMarketplaces(ctx, "example")
	if err != nil || got[0].Commit != nil || got[0].SkillCount != nil {
		t.Errorf("ListMarketplaces after a closed failure = %+v, %v, want null sync state", got, err)
	}
}

// On an unchanged commit a partial crawl, or one read with other limits, is
// crawled again.
func TestHead_PartialOrOtherLimitsCrawlAgain(t *testing.T) {
	ctx := context.Background()

	// A SKILL.md whose download fails once makes the first crawl partial.
	g := sampleRepo()
	g.failOnce = map[string]error{"skills/pdf/SKILL.md": ghclient.ErrNotFound}
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newServiceFor(g, time.Minute, m)
	page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10)
	if err != nil || page.Total != 5 || !store.heads[cacheKey(m, "head")].Partial {
		t.Fatalf("first crawl = %d, %v, want a partial crawl of 5", page.Total, err)
	}
	// The request that finds the head stale is served it while the crawl runs; the next one sees the crawl.
	store.expire(m, func(*marketplaceHead) {})
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	page, err = listOne(ctx, svc, "example", "team-skills", "", 0, 10)
	if err != nil || page.Total != 6 || crawler.crawls != 2 || store.heads[cacheKey(m, "head")].Partial {
		t.Errorf("partial crawl on an unchanged commit = %d after %d crawls, %v, want a complete crawl", page.Total, crawler.crawls, err)
	}

	// A complete crawl read with other limits is crawled again.
	store.expire(m, func(h *marketplaceHead) { h.Limits.FilesPerSkill = 1 })
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || crawler.crawls != 3 {
		t.Errorf("other limits = %d crawls, %v, want a new crawl", crawler.crawls, err)
	}

	// A complete crawl with the same limits is kept.
	store.expire(m, func(*marketplaceHead) {})
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || crawler.crawls != 3 {
		t.Errorf("complete crawl = %d crawls, %v, want it kept", crawler.crawls, err)
	}
}

// A crawl with skills left out by a limit is complete for those limits: on an
// unchanged commit it is kept after one commit read.
func TestHead_LimitSkippedCrawlIsKept(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	limits := testLimits
	limits.SkillsPerMarketplace = 2
	crawler := &countingCrawler{inner: NewCrawler(sampleRepo(), limits, discard())}
	store := newMemStore()
	svc := NewService(fakeRegistry{"example": {m}}, store, crawler, fakeBundles{}, time.Minute, discard())
	svc.background = inPlace
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 2 || store.heads[cacheKey(m, "head")].Partial {
		t.Fatalf("first crawl = %d, %v, partial %v, want 2 skills and a complete crawl", page.Total, err, store.heads[cacheKey(m, "head")].Partial)
	}
	store.expire(m, func(*marketplaceHead) {})
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if crawler.crawls != 1 || crawler.resolves != 2 {
		t.Errorf("crawls %d, resolves %d, want the crawl kept after one commit read", crawler.crawls, crawler.resolves)
	}
}
