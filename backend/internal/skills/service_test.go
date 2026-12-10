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
	inner        skillCrawler
	mu           sync.Mutex
	crawls       int
	resolves     int
	skillFetches int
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

func (c *countingCrawler) FetchSkill(ctx context.Context, m *Marketplace, sha string, s indexedSkill) (skillContent, error) {
	c.mu.Lock()
	c.skillFetches++
	c.mu.Unlock()
	return c.inner.FetchSkill(ctx, m, sha, s)
}

func (c *countingCrawler) FetchFile(ctx context.Context, m *Marketplace, sha, path string, size int64) (string, error) {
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
	return NewService(reg, store, crawler, fakeBundles{}, freshFor, discard()), crawler, store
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

// Browsing reads the index into memory once and reads the bodies only for a query.
func TestListSkills_ReadsSearchOnlyForAQuery(t *testing.T) {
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
	if store.indexReads != 1 || store.searchReads != 0 {
		t.Errorf("index reads %d, search reads %d, want 1 and 0", store.indexReads, store.searchReads)
	}
	if page, err := listOne(ctx, svc, "example", "team-skills", "pypdf", 0, 25); err != nil || page.Total != 1 || store.searchReads != 1 {
		t.Errorf("search = %d, %v after %d search reads, want 1 skill from one read", page.Total, err, store.searchReads)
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

// The skill page reads the whole skill once into one key, and its files are
// served from that key.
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
	if _, ok := store.skills[cacheKey(m, "skill", testSHA, "skills/pdf")]; !ok {
		t.Error("the skill was not cached under its commit")
	}

	indexReads := store.indexReads
	for range 2 {
		file, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md")
		if err != nil || file != (SkillFileContent{Path: "forms.md", Content: "forms"}) {
			t.Errorf("GetSkillFile = %+v, %v", file, err)
		}
	}
	if crawler.crawls != 1 || crawler.skillFetches != 1 || store.indexReads != indexReads {
		t.Errorf("crawls %d, skill fetches %d, index reads +%d, want one crawl, one fetch and the skill key alone",
			crawler.crawls, crawler.skillFetches, store.indexReads-indexReads)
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

// Once the commit's budget is spent, a skill view reads only SKILL.md and a
// file view only that file, and nothing is cached.
func TestGetSkill_OverBudgetReadsOnlyWhatItShows(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, crawler, store := newTestService(t, g, m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	store.full = true

	fetches := len(g.fetchedPaths())
	skill, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf")
	if err != nil || skill.Content != skillMD("pdf", "Read and write PDF files.", "Use pypdf for forms.") || len(skill.Files) != 1 {
		t.Errorf("GetSkill = %+v, %v", skill, err)
	}
	if got := g.fetchedPaths()[fetches:]; !slices.Equal(got, []string{"skills/pdf/SKILL.md"}) {
		t.Errorf("GetSkill fetched %v, want SKILL.md alone", got)
	}

	fetches = len(g.fetchedPaths())
	file, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "forms.md")
	if err != nil || file.Content != "forms" {
		t.Errorf("GetSkillFile = %+v, %v", file, err)
	}
	if got := g.fetchedPaths()[fetches:]; !slices.Equal(got, []string{"skills/pdf/forms.md"}) {
		t.Errorf("GetSkillFile fetched %v, want the file alone", got)
	}
	if _, err := svc.GetSkillFile(ctx, "example", "team-skills", "skills/pdf", "other.md"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("unlisted file = %v, want ErrFileNotFound", err)
	}
	if crawler.skillFetches != 0 || len(store.skills) != 0 {
		t.Errorf("whole-skill reads %d, cached %d, want none", crawler.skillFetches, len(store.skills))
	}
}

// A skill cached under other crawl limits is read again at the same commit.
func TestGetSkill_OtherLimitsReadAgain(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), m)
	ctx := context.Background()
	if _, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf"); err != nil {
		t.Fatal(err)
	}
	key := cacheKey(m, "skill", testSHA, "skills/pdf")
	stale := store.skills[key]
	stale.Limits.FilesPerSkill = 1
	stale.Content = "stale"
	store.skills[key] = stale
	skill, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf")
	if err != nil || skill.Content == "stale" || crawler.skillFetches != 2 {
		t.Errorf("GetSkill = %q, %v after %d fetches, want the skill read again", skill.Content, err, crawler.skillFetches)
	}
}

// A skill read that fails on GitHub maps to the API's GitHub failure and is
// not cached.
func TestGetSkill_FillFailure(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	g := sampleRepo()
	svc, _, store := newTestService(t, g, m)
	ctx := context.Background()
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	g.fetchErr = ghclient.ErrUnavailable
	if _, err := svc.GetSkill(ctx, "example", "team-skills", "skills/pdf"); !errors.Is(err, ErrGitHubFailure) {
		t.Errorf("GetSkill during an outage = %v, want ErrGitHubFailure", err)
	}
	if len(store.skills) != 0 {
		t.Error("a failed skill read was cached")
	}
}

// blockingFetcher holds every skill read until release is closed.
type blockingFetcher struct {
	skillCrawler
	release chan struct{}
	mu      sync.Mutex
	fetches int
}

func (b *blockingFetcher) FetchSkill(ctx context.Context, m *Marketplace, sha string, s indexedSkill) (skillContent, error) {
	b.mu.Lock()
	b.fetches++
	b.mu.Unlock()
	<-b.release
	return b.skillCrawler.FetchSkill(ctx, m, sha, s)
}

// Concurrent reads of one cold skill share one fill, and a caller that gives
// up does not stop it.
func TestGetSkill_SharedDetachedFill(t *testing.T) {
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
		_, err := svc.GetSkill(cancelled, "example", "team-skills", "skills/pdf")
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
		t.Errorf("skill fetches = %d, want 1", crawler.fetches)
	}
	if _, ok, _ := store.GetSkill(context.Background(), m, testSHA, "skills/pdf"); !ok {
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
	delete(store.indexes, cacheKey(m, "index", testSHA))
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != 1 {
		t.Errorf("evicted index with a decoded copy = %d, %v after %d crawls, want no crawl", page.Total, err, crawler.crawls)
	}
	svc.catalogs = newCatalogCache(catalogCacheBytes)
	if page, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); err != nil || page.Total != 6 || crawler.crawls != 2 {
		t.Errorf("evicted index = %d, %v after %d crawls, want a new crawl", page.Total, err, crawler.crawls)
	}
	// Without the bodies a search matches the title, name and description only.
	delete(store.bodies, cacheKey(m, "bodies", testSHA))
	if page, err := listOne(ctx, svc, "example", "team-skills", "pypdf", 0, 10); err != nil || page.Total != 0 || crawler.crawls != 2 {
		t.Errorf("evicted bodies = %d, %v after %d crawls, want no body match and no crawl", page.Total, err, crawler.crawls)
	}

	// While a failure is cached, an evicted index returns it without calling GitHub.
	store.failures[cacheKey(m, "failure")] = crawlFailure{Source: m.source(), Transient: true}
	delete(store.indexes, cacheKey(m, "index", testSHA))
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
	g.refErr = ghclient.ErrNotFound
	delete(store.failures, cacheKey(m, "failure"))
	if _, err := listOne(ctx, svc, "example", "team-skills", "", 0, 10); !errors.Is(err, ErrRepositoryNotFound) {
		t.Errorf("a removed repository = %v, want ErrRepositoryNotFound", err)
	}
}

// A credential that GitHub refuses at revalidation stops serving the cached
// commit, a pinned one included.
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
	store.expire(m, func(*marketplaceHead) {})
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
