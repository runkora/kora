package skills

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

func (c *countingCrawler) Crawl(ctx context.Context, m *Marketplace, sha string, blobs tenantBlobs, budget int64) (skillList, error) {
	c.mu.Lock()
	c.crawls++
	c.mu.Unlock()
	return c.inner.Crawl(ctx, m, sha, blobs, budget)
}

func (c *countingCrawler) FetchBlob(ctx context.Context, m *Marketplace, f manifestFile) ([]byte, error) {
	c.mu.Lock()
	c.fileFetches++
	c.mu.Unlock()
	return c.inner.FetchBlob(ctx, m, f)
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
	svc := NewService(reg, store, crawler, freshFor, 0, discard())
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
		!slices.Equal(skill.Files, []SkillFileInfo{{Path: "forms.md", Size: 5}}) {
		t.Errorf("skill = %+v, want the binary file left out", skill)
	}

	indexReads := store.indexReads
	for range 2 {
		file, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md")
		if err != nil || file != (SkillFileContent{Path: "forms.md", Content: "forms"}) {
			t.Errorf("GetSkillFile = %+v, %v", file, err)
		}
	}
	if crawler.crawls != 1 || crawler.fileFetches != 0 || store.indexReads != indexReads {
		t.Errorf("crawls %d, file fetches %d, summaries reads +%d, want one crawl, files from the crawl and no summaries read",
			crawler.crawls, crawler.fileFetches, store.indexReads-indexReads)
	}
	if store.blobs[tenantKey("example", "blob", blobSHA("forms"))] != "forms" {
		t.Error("the file was not cached under the tenant's blob")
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

// A blob Redis evicted is read again from GitHub by its SHA, once, and stored
// for the tenant.
func TestGetSkillFile_EvictedBlobIsReadBySHA(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	delete(store.blobs, tenantKey("example", "blob", blobSHA("forms")))
	for range 2 {
		file, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md")
		if err != nil || file.Content != "forms" {
			t.Errorf("GetSkillFile = %+v, %v", file, err)
		}
	}
	if crawler.fileFetches != 1 || store.blobs[tenantKey("example", "blob", blobSHA("forms"))] != "forms" {
		t.Errorf("file fetches %d, want one read stored for the tenant", crawler.fileFetches)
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

func TestGetSkill_ManifestRecoveryUsesNewSummary(t *testing.T) {
	ctx := t.Context()
	m := testMarketplace(t, "example", "team-skills")
	for _, path := range []string{"skills/pdf", "skills/other"} {
		svc, crawler, store := newTestService(t, sampleRepo(), m)
		if _, err := svc.GetSkill(ctx, m.TenantID, m.Slug, "skills/pdf"); err != nil {
			t.Fatal(err)
		}
		store.moveCommit(m, otherSHA)
		delete(store.manifests, cacheKey(m, "skill", otherSHA, "skills/pdf"))
		content := skillMD("changed", "New description.", "New content.")
		crawler.inner = NewCrawler(repo(map[string]string{path + "/SKILL.md": content}), testLimits, discard())
		got, err := svc.GetSkill(ctx, m.TenantID, m.Slug, "skills/pdf")
		if path != "skills/pdf" {
			if !errors.Is(err, ErrSkillNotFound) {
				t.Errorf("removed skill = %v, want not found", err)
			}
		} else if err != nil || got.Name != "changed" || got.Content != content || got.Commit != testSHA {
			t.Errorf("recovered skill = %+v, %v, want new summary and content", got, err)
		}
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
	clear(store.blobs)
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

func (b *blockingFetcher) FetchBlob(ctx context.Context, m *Marketplace, f manifestFile) ([]byte, error) {
	b.mu.Lock()
	b.fetches++
	b.mu.Unlock()
	<-b.release
	return b.skillCrawler.FetchBlob(ctx, m, f)
}

// Concurrent reads of one cold file share one fill, and a caller that gives
// up does not stop it.
func TestGetSkillFile_SharedDetachedFill(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	crawler := &blockingFetcher{skillCrawler: NewCrawler(sampleRepo(), testLimits, discard()), release: make(chan struct{})}
	store := newMemStore()
	svc := NewService(fakeRegistry{"example": {m}}, store, crawler, time.Hour, 0, discard())
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	clear(store.blobs)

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
	if _, found, _ := store.GetBlobs(context.Background(), m.TenantID, []manifestFile{{SHA: blobSHA("forms")}}); !found[0] {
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

func (b *blockingCrawler) Crawl(ctx context.Context, m *Marketplace, sha string, blobs tenantBlobs, budget int64) (skillList, error) {
	b.mu.Lock()
	b.crawls++
	b.mu.Unlock()
	<-b.release
	return b.skillCrawler.Crawl(ctx, m, sha, blobs, budget)
}

// Concurrent callers share one crawl, and a caller that gives up does not
// stop it: the result still reaches the cache.
func TestListSkills_SharedDetachedCrawl(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	crawler := &blockingCrawler{skillCrawler: NewCrawler(sampleRepo(), testLimits, discard()), release: make(chan struct{})}
	store := newMemStore()
	svc := NewService(fakeRegistry{"example": {m}}, store, crawler, time.Hour, 0, discard())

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
	svc := NewService(fakeRegistry{"example": {m}}, newMemStore(), failingCrawler{err: errors.New("sign github app jwt: bad key")}, time.Hour, 0, discard())
	page, failed, err := svc.ListSkills(context.Background(), "example", SkillQuery{Limit: 10})
	if err != nil || len(failed) != 1 || page.Total != 0 {
		t.Errorf("ListSkills = %+v, %v, %v, want one failure", page, failed, err)
	}
	if msg := failureMessage(failed[0].err); msg != "This Marketplace could not be loaded. Try again later." {
		t.Errorf("message = %q", msg)
	}

	svc = NewService(fakeRegistry{"example": {m}}, newMemStore(), failingCrawler{err: fmt.Errorf("x: %w", storage.ErrRedisUnavailable)}, time.Hour, 0, discard())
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

// A crawl whose file reads fail is a failed crawl: cached as a failure, a 502
// for one Marketplace and listed in failures across them.
func TestListSkills_FailedReadIsAFailure(t *testing.T) {
	g := sampleRepo()
	g.fetchErr = ghclient.ErrUnexpectedStatus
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
	if len(store.refreshed) != 0 {
		t.Errorf("refreshed = %v, want no refresh within a day of the crawl", store.refreshed)
	}
	store.expire(m, func(h *marketplaceHead) { h.RefreshedAt = time.Now().Add(-refreshEvery) })
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if h := store.heads[cacheKey(m, "head")]; len(store.refreshed) != 1 || len(store.refreshed[0]) != 6 || time.Since(h.RefreshedAt) > time.Minute {
		t.Errorf("refreshed = %v, want the content TTL of every skill of the commit reset once a day", store.refreshed)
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

// The check sends the stored ref ETag. A 304 keeps the commit without a tree
// read, and a new commit whose files the tenant holds reads only its tree.
func TestHead_ETagKeepsTheIndex(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	g.refTag = `"r1"`
	svc, crawler, store := newServiceFor(g, time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if h := store.heads[cacheKey(m, "head")]; h.RefETag != `"r1"` {
		t.Fatalf("head ETag = %q, want the ref's", h.RefETag)
	}

	store.expire(m, func(*marketplaceHead) {})
	trees := g.trees
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
		t.Fatalf("after a 304 = %d, %v", page.Total, err)
	}
	if crawler.crawls != 1 || g.trees != trees {
		t.Errorf("ref 304: crawls %d, tree reads +%d, want the commit kept with no tree read", crawler.crawls, g.trees-trees)
	}

	store.moveCommit(m, otherSHA)
	store.expire(m, func(h *marketplaceHead) { h.RefETag = `"old"` })
	fetches := len(g.fetchedPaths())
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
		t.Fatalf("after a new commit = %d, %v", page.Total, err)
	}
	h := store.heads[cacheKey(m, "head")]
	if h.SHA != testSHA || h.RefETag != `"r1"` || len(g.fetchedPaths()) != fetches || g.trees != trees+1 {
		t.Errorf("new commit: head %s ETag %q, fetches +%d, trees +%d, want the commit read from its tree alone",
			h.SHA, h.RefETag, len(g.fetchedPaths())-fetches, g.trees-trees)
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

// A request never waits on a check of an expired head: it answers at once
// while the check runs behind it.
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
	if crawler.resolves != 2 {
		t.Errorf("commit reads after the check = %d, want 2", crawler.resolves)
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

// A commit one replica drops for a revoked credential is not served by another
// replica after the failure record expires.
func TestHead_DroppedCommitStaysDroppedOnEveryReplica(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	a, _, store := newServiceFor(g, time.Minute, m)
	b := NewService(a.registry, store, NewCrawler(g, testLimits, discard()), time.Minute, 0, discard())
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

// The check loop schedules each Marketplace at a jittered time in the interval
// on its first pass, and then checks each once that time comes.
func TestService_CheckLoop(t *testing.T) {
	ctx := context.Background()
	a, b := testMarketplace(t, "example", "a"), testMarketplace(t, "other", "b")
	svc, crawler, _ := newServiceFor(sampleRepo(), time.Hour, a, b)
	svc.checkDue(ctx)
	if crawler.crawls != 0 || len(svc.nextChecks) != 2 {
		t.Errorf("first loop crawled %d times and scheduled %d, want none and both", crawler.crawls, len(svc.nextChecks))
	}
	for key := range svc.nextChecks {
		svc.nextChecks[key] = time.Now().Add(-time.Second)
	}
	svc.checkDue(ctx)
	if crawler.crawls != 2 {
		t.Errorf("due checks crawled %d times, want one per Marketplace", crawler.crawls)
	}
	resolves := crawler.resolves
	svc.checkDue(ctx)
	if crawler.resolves != resolves {
		t.Errorf("a loop before the interval read %d commits, want none", crawler.resolves-resolves)
	}
	for key := range svc.nextChecks {
		if next := svc.nextChecks[key]; time.Until(next) < 47*time.Minute || time.Until(next) > 73*time.Minute {
			t.Errorf("next check of %s in %v, want the interval with 20%% jitter", key, time.Until(next))
		}
		svc.nextChecks[key] = time.Now().Add(-time.Second)
	}
	svc.checkDue(ctx)
	if crawler.resolves != resolves+2 || crawler.crawls != 2 {
		t.Errorf("due checks read %d commits and crawled %d times, want one conditional read each and no crawl", crawler.resolves-resolves, crawler.crawls-2)
	}
}

// After Redis loses every key, a request reads its Marketplace into Redis again.
func TestService_ReadThroughAfterWipe(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newServiceFor(sampleRepo(), time.Hour, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.wipe()
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 {
		t.Fatalf("after the wipe = %d, %v, want the Marketplace read again", page.Total, err)
	}
	if _, ok := store.heads[cacheKey(m, "head")]; !ok || crawler.crawls != 2 || len(store.blobs) == 0 {
		t.Errorf("after the wipe: head %v, crawls %d, blobs %d, want the Marketplace in Redis again", ok, crawler.crawls, len(store.blobs))
	}
}

// The commits a tenant's Marketplaces serve share bytesPerTenant: a
// Marketplace whose commit would pass what the others leave is not read, and
// a new commit past it leaves the commit served before it served.
func TestService_TenantBudget(t *testing.T) {
	ctx := context.Background()
	a, b := testMarketplace(t, "example", "a"), testMarketplace(t, "example", "b")
	svc, _, store := newServiceFor(sampleRepo(), time.Minute, a, b)
	if _, err := listOne(ctx, svc, "example", "a", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	size := store.heads[cacheKey(a, "head")].Bytes
	if size == 0 {
		t.Fatal("the head records no bytes")
	}
	svc.tenantBytes = size + size/2
	for range 2 {
		_, err := listOne(ctx, svc, "example", "b", "", 0, 10)
		if !errors.Is(err, ErrMarketplaceTooLarge) || apiError(err).StatusCode != http.StatusInsufficientStorage {
			t.Errorf("second Marketplace past the budget = %v, want ErrMarketplaceTooLarge as 507", err)
		}
	}
	if _, ok := store.heads[cacheKey(b, "head")]; ok {
		t.Error("a commit past the budget was stored")
	}

	svc.tenantBytes = 1
	store.moveCommit(a, otherSHA)
	store.expire(a, func(*marketplaceHead) {})
	delete(store.failures, cacheKey(a, "failure"))
	for range 2 {
		if page, err := listOne(ctx, svc, "example", "a", "", 0, 10); err != nil || page.Total != 6 {
			t.Errorf("new commit past the budget = %d, %v, want the commit served before", page.Total, err)
		}
	}
	if h := store.heads[cacheKey(a, "head")]; h.SHA != otherSHA {
		t.Errorf("head = %s, want the commit served before kept", h.SHA)
	}
}

// A new commit shortens the life of the blobs only the commit it replaced
// holds, and keeps the ones it or another Marketplace of the tenant serves.
func TestService_NewCommitSupersedesTheOld(t *testing.T) {
	ctx := context.Background()
	m, sibling := testMarketplace(t, "example", "team-skills"), testMarketplace(t, "example", "more-skills")
	svc, _, store := newServiceFor(sampleRepo(), time.Minute, m, sibling)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	kept := manifestFile{SkillFileInfo: SkillFileInfo{Path: "kept.md"}, SHA: "kept"}
	siblingHead := marketplaceHead{Source: sibling.source(), SHA: testSHA, SyncedAt: time.Now(), Limits: testLimits}
	if err := store.SetCommit(ctx, sibling, siblingHead, []SkillSummary{{Path: "skills/x"}}, []string{""}, []skillManifest{{Files: []manifestFile{kept}}}); err != nil {
		t.Fatal(err)
	}
	store.moveCommit(m, otherSHA)
	store.mu.Lock()
	old := store.manifests[cacheKey(m, "skill", otherSHA, "skills/pdf")]
	old.Files = append(slices.Clone(old.Files), manifestFile{SkillFileInfo: SkillFileInfo{Path: "gone.md"}, SHA: "gone"}, kept)
	store.manifests[cacheKey(m, "skill", otherSHA, "skills/pdf")] = old
	store.mu.Unlock()
	store.expire(m, func(*marketplaceHead) {})
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.superseded, []string{"gone"}) {
		t.Errorf("superseded = %v, want only the blob the new commit does not hold", store.superseded)
	}
}

// Replicas that find one new commit ingest it once: the one that takes the
// lock reads it, another serves the commit it had, or without one waits for
// the winner's head.
func TestService_IngestLock(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newServiceFor(sampleRepo(), time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.moveCommit(m, otherSHA)
	store.expire(m, func(*marketplaceHead) {})
	var delayed func()
	svc.background = func(f func()) { delayed = f }
	if _, err := store.Lock(ctx, m, testSHA, time.Minute); err != nil {
		t.Fatal(err)
	}
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != 1 {
		t.Errorf("with the lock held = %d, %v after %d crawls, want the previous commit served and no crawl", page.Total, err, crawler.crawls)
	}
	if h := store.heads[cacheKey(m, "head")]; h.SHA != otherSHA {
		t.Errorf("head = %s, want the previous commit kept", h.SHA)
	}

	// The winner stores its head while this replica waits.
	fresh, freshCrawler, _ := newServiceFor(sampleRepo(), time.Minute, m)
	fresh.cache = store
	store.mu.Lock()
	delete(store.heads, cacheKey(m, "head"))
	store.mu.Unlock()
	store.lostLock = func() {
		store.lostLock = nil
		_ = store.Unlock(ctx, m, testSHA)
		_ = store.SetCommit(ctx, m, marketplaceHead{Source: m.source(), SHA: testSHA}, nil, nil, nil)
	}
	if sv, err := fresh.serve(ctx, m); err != nil || sv.head.SHA != testSHA || freshCrawler.crawls != 0 {
		t.Errorf("waiting replica = %s, %v after %d crawls, want the winner's head and no crawl", sv.head.SHA, err, freshCrawler.crawls)
	}

	// The warm request's delayed refresh must not revalidate its old head.
	if delayed == nil {
		t.Fatal("no refresh scheduled")
	}
	delayed()
	if h, _, _ := store.GetHead(ctx, m); h.SHA != testSHA || crawler.resolves != 1 {
		t.Errorf("delayed check = %s after %d resolves, want peer publication and no extra resolve", h.SHA, crawler.resolves)
	}

	// The winner gives up the lock without a head: the waiting replica crawls.
	gaveUp, gaveUpCrawler, _ := newServiceFor(sampleRepo(), time.Minute, m)
	gaveUp.cache = store
	store.mu.Lock()
	delete(store.heads, cacheKey(m, "head"))
	store.locks[tenantKey(m.TenantID, "ingest")] = testSHA
	store.mu.Unlock()
	store.lostLock = func() {
		store.lostLock = nil
		_ = store.Unlock(ctx, m, testSHA)
	}
	if sv, err := gaveUp.serve(ctx, m); err != nil || sv.head.SHA != testSHA || gaveUpCrawler.crawls != 1 {
		t.Errorf("after the holder gave up = %s, %v after %d crawls, want one crawl", sv.head.SHA, err, gaveUpCrawler.crawls)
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
	clear(store.blobs)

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

// On an unchanged commit a crawl read with other limits is crawled again, and
// one with the same limits is kept.
func TestHead_OtherLimitsCrawlAgain(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newServiceFor(sampleRepo(), time.Minute, m)
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.expire(m, func(h *marketplaceHead) { h.Limits.FilesPerSkill = 1 })
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || crawler.crawls != 2 {
		t.Errorf("other limits = %d crawls, %v, want a new crawl", crawler.crawls, err)
	}
	store.expire(m, func(*marketplaceHead) {})
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || crawler.crawls != 2 {
		t.Errorf("same limits = %d crawls, %v, want it kept", crawler.crawls, err)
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
	svc := NewService(fakeRegistry{"example": {m}}, store, crawler, time.Minute, 0, discard())
	svc.background = inPlace
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 2 {
		t.Fatalf("first crawl = %d, %v, want 2 skills", page.Total, err)
	}
	store.expire(m, func(*marketplaceHead) {})
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if crawler.crawls != 1 || crawler.resolves != 2 {
		t.Errorf("crawls %d, resolves %d, want the crawl kept after one commit read", crawler.crawls, crawler.resolves)
	}
}
