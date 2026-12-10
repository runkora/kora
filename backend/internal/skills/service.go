package skills

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

const (
	// crawlTimeout bounds one crawl. A crawl outlives the request that started
	// it, so a client that gives up does not waste the work.
	crawlTimeout = 5 * time.Minute
	// maxKeys bounds the skill keys of one request.
	maxKeys = 200
	// minSearchLength is the shortest query that filters.
	minSearchLength = 3
	// defaultLimit and maxLimit bound a page of skills.
	defaultLimit = 10
	maxLimit     = 100
)

// marketplaceFinder is the registry surface the service uses.
type marketplaceFinder interface {
	Marketplaces(tenantID string) []*Marketplace
	Find(tenantID, slug string) (*Marketplace, bool)
}

// skillStore is the cache surface the service uses.
type skillStore interface {
	GetHead(ctx context.Context, m *Marketplace) (marketplaceHead, bool, error)
	GetCatalog(ctx context.Context, m *Marketplace, sha string) (*catalog, bool, error)
	SetCrawl(ctx context.Context, m *Marketplace, head marketplaceHead, summaries []SkillSummary, bodies []string, manifests []skillManifest) error
	KeepCommit(ctx context.Context, m *Marketplace, head marketplaceHead, paths []string) error
	GetManifests(ctx context.Context, m *Marketplace, sha string, paths []string) ([]*skillManifest, error)
	GetBlobs(ctx context.Context, m *Marketplace, files []manifestFile) ([]string, []bool, error)
	SetBlob(ctx context.Context, m *Marketplace, sha string, f manifestFile, content string, bundled bool) error
	ExpireBlobs(ctx context.Context, m *Marketplace, shas []string, ttl time.Duration) error
	DropHead(ctx context.Context, m *Marketplace, ttl time.Duration) error
	Dropped(ctx context.Context, m *Marketplace) (bool, error)
	GetFailure(ctx context.Context, m *Marketplace) (crawlFailure, bool, error)
	SetFailure(ctx context.Context, m *Marketplace, f crawlFailure) error
}

// skillCrawler is the crawler surface the service uses.
type skillCrawler interface {
	ResolveCommit(ctx context.Context, m *Marketplace, etag string) (string, string, error)
	Crawl(ctx context.Context, m *Marketplace, sha, treeETag string) (skillList, error)
	Reusable(head marketplaceHead) bool
	FetchFile(ctx context.Context, m *Marketplace, sha, path string, size int64) (string, error)
}

// Service serves a tenant's Marketplaces from the cache, crawling on a miss.
type Service struct {
	freshFor time.Duration
	registry marketplaceFinder
	cache    skillStore
	crawler  skillCrawler
	logger   logging.Logger
	flights  singleflight.Group
	// catalogs holds recent crawls decoded, so a list does not decode the index again.
	catalogs *catalogCache
	// lastHeads holds the head each Marketplace last served, by head key, so
	// a Redis that lost it still answers while it is read again.
	lastHeads sync.Map
	// bundles lists the skills a tenant's bundles reference, which each new commit fills.
	bundles bundledSkills
	// background runs the bundle fill after a crawl. Tests run it in place.
	background func(func())
}

// staleGrace is how long past freshFor a commit is served while its check
// runs behind the request; after it the request waits for the check.
const staleGrace = time.Hour

// catalogCacheBytes bounds the decoded crawls held in memory.
const catalogCacheBytes = 16 << 20

// NewService returns a Service that checks a Marketplace's commit once the
// last check is older than freshFor, and fills the skills bundles reference
// against the commit's bundle budget.
func NewService(registry marketplaceFinder, cache skillStore, crawler skillCrawler, bundles bundledSkills, freshFor time.Duration, logger logging.Logger) *Service {
	return &Service{
		registry: registry, cache: cache, crawler: crawler, bundles: bundles, freshFor: freshFor, logger: logger,
		catalogs: newCatalogCache(catalogCacheBytes), background: func(f func()) { go f() },
	}
}

// ListMarketplaces returns the tenant's Marketplaces, oldest first, with the
// commit, sync time and skill count of a cached crawl. It never crawls.
func (s *Service) ListMarketplaces(ctx context.Context, tenantID string) ([]MarketplaceSummary, error) {
	ms := s.registry.Marketplaces(tenantID)
	out := make([]MarketplaceSummary, 0, len(ms))
	for _, m := range ms {
		summary := MarketplaceSummary{Slug: m.Slug, Origin: m.Origin, Name: m.Repo, Repository: m.Repository(), Ref: m.Ref}
		head, ok, err := s.cache.GetHead(ctx, m)
		if err != nil {
			return nil, err
		}
		f, failed, err := s.failure(ctx, m)
		if err != nil {
			return nil, err
		}
		// A Marketplace that fails closed, for a missing key or a cached
		// non-transient failure, reports no sync state.
		closed := m.tokens == nil || (failed && !f.Transient)
		if ok && head.Source == m.source() && !closed {
			summary.Commit, summary.SyncedAt, summary.SkillCount = &head.SHA, &head.SyncedAt, &head.SkillCount
		}
		out = append(out, summary)
	}
	return out, nil
}

// SkillQuery selects a page of skills. An empty Marketplace means every
// Marketplace of the tenant. Keys, as "<slug>:<path>", keep only those skills.
type SkillQuery struct {
	Marketplace string
	Keys        []string
	Search      string
	Offset      int
	Limit       int
}

// failedMarketplace is a Marketplace whose index could not be read.
type failedMarketplace struct {
	slug string
	err  error
}

// ListSkills returns one page of skills in title order. A single Marketplace
// that fails returns its error. Across Marketplaces a failed one is left out
// and reported in the second result.
func (s *Service) ListSkills(ctx context.Context, tenantID string, q SkillQuery) (SkillPage, []failedMarketplace, error) {
	keys := parseKeys(q.Keys)
	ms, err := s.selectMarketplaces(tenantID, q, keys)
	if err != nil {
		return SkillPage{}, nil, err
	}
	query := strings.ToLower(strings.TrimSpace(q.Search))
	searching := utf8.RuneCountInString(query) >= minSearchLength
	indexes, errs := s.readIndexes(ctx, ms)

	var failed []failedMarketplace
	var matches []match
	for i, m := range ms {
		if err := errs[i]; err != nil {
			if q.Marketplace != "" || !isMarketplaceFailure(err) {
				return SkillPage{}, nil, err
			}
			failed = append(failed, failedMarketplace{slug: m.Slug, err: err})
			continue
		}
		cat := indexes[i].cat
		for j, skill := range cat.skills {
			if (q.Keys == nil || keys[m.Slug][skill.Path]) && (!searching || cat.matches(j, query)) {
				matches = append(matches, match{skill: skill, title: cat.titles[j]})
			}
		}
	}
	slices.SortFunc(matches, compareMatches)

	page := SkillPage{Skills: []SkillSummary{}, Total: len(matches), Offset: q.Offset, Limit: q.Limit}
	start := min(q.Offset, len(matches))
	for _, m := range matches[start : start+min(q.Limit, len(matches)-start)] {
		page.Skills = append(page.Skills, m.skill)
	}
	return page, failed, nil
}

// match is a listed skill with its lowercased title, the sort key.
type match struct {
	skill SkillSummary
	title string
}

// parseKeys groups "<slug>:<path>" keys by Marketplace. Malformed keys are
// dropped.
func parseKeys(raw []string) map[string]map[string]bool {
	keys := map[string]map[string]bool{}
	for _, k := range raw {
		if slug, p, ok := strings.Cut(k, ":"); ok && slug != "" && p != "" {
			if keys[slug] == nil {
				keys[slug] = map[string]bool{}
			}
			keys[slug][p] = true
		}
	}
	return keys
}

// selectMarketplaces returns the Marketplaces a query reads. Keys narrow it to
// the Marketplaces they name, so a favorites view crawls nothing else.
func (s *Service) selectMarketplaces(tenantID string, q SkillQuery, keys map[string]map[string]bool) ([]*Marketplace, error) {
	ms := s.registry.Marketplaces(tenantID)
	if q.Marketplace != "" {
		m, ok := s.registry.Find(tenantID, q.Marketplace)
		if !ok {
			return nil, ErrMarketplaceNotFound
		}
		ms = []*Marketplace{m}
	}
	if q.Keys != nil {
		ms = slices.DeleteFunc(slices.Clone(ms), func(m *Marketplace) bool { return keys[m.Slug] == nil })
	}
	return ms, nil
}

// readIndexes reads every Marketplace's catalog concurrently.
func (s *Service) readIndexes(ctx context.Context, ms []*Marketplace) ([]served, []error) {
	out := make([]served, len(ms))
	errs := make([]error, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() {
			out[i], errs[i] = s.serve(ctx, m)
		})
	}
	wg.Wait()
	return out, errs
}

// compareMatches orders by title ignoring case, then Marketplace, then path.
func compareMatches(a, b match) int {
	if n := strings.Compare(a.title, b.title); n != 0 {
		return n
	}
	if n := strings.Compare(a.skill.Marketplace, b.skill.Marketplace); n != 0 {
		return n
	}
	return strings.Compare(a.skill.Path, b.skill.Path)
}

// isMarketplaceFailure reports an error that belongs to one Marketplace.
// Redis and a cancelled request affect every Marketplace and fail the request.
func isMarketplaceFailure(err error) bool {
	return !errors.Is(err, storage.ErrRedisUnavailable) && !errors.Is(err, context.Canceled)
}

// searchBody is the lowercased SKILL.md body that a search matches beside the
// title, name and description.
func searchBody(r skillRecord) string {
	body := r.Content
	if r.BodyStart > 0 && r.BodyStart <= len(body) {
		body = body[r.BodyStart:]
	}
	return strings.ToLower(body)
}

func summarize(slug string, r skillRecord) SkillSummary {
	return SkillSummary{
		Marketplace: slug, Path: r.Path, Name: r.Name, Title: r.Title, Description: r.Description,
		Version: r.Version, Tags: nonNil(r.Tags), Tools: nonNil(r.Tools), ManualOnly: r.ManualOnly,
	}
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// GetSkill returns the skill at path with its SKILL.md and the list of its
// supporting files.
func (s *Service) GetSkill(ctx context.Context, tenantID, slug, path string) (SkillDetail, error) {
	m, sv, summary, man, err := s.skill(ctx, tenantID, slug, path)
	if err != nil {
		return SkillDetail{}, err
	}
	files := make([]SkillFileInfo, len(man.Files))
	for i, f := range man.Files {
		files[i] = f.SkillFileInfo
	}
	return SkillDetail{
		SkillSummary: summary,
		Origin:       m.Origin,
		Repository:   m.Repository(),
		Ref:          m.Ref,
		Commit:       sv.head.SHA,
		Content:      man.Content,
		Files:        files,
	}, nil
}

// GetSkillFile returns one listed supporting file of the skill at path.
func (s *Service) GetSkillFile(ctx context.Context, tenantID, slug, path, file string) (SkillFileContent, error) {
	m, sv, _, man, err := s.skill(ctx, tenantID, slug, path)
	if err != nil {
		return SkillFileContent{}, err
	}
	i := slices.IndexFunc(man.Files, func(f manifestFile) bool { return f.Path == file })
	if i < 0 {
		return SkillFileContent{}, ErrFileNotFound
	}
	contents, errs, err := s.readFiles(ctx, m, sv.head.SHA, []skillFile{{skill: path, manifestFile: man.Files[i]}}, false)
	if err == nil {
		err = errs[0]
	}
	if err != nil {
		return SkillFileContent{}, err
	}
	return SkillFileContent{Path: file, Content: contents[0]}, nil
}

// readManifests returns the manifests of paths at sv's commit. Manifests
// evicted before their commit's summaries are read again with one crawl,
// whose commit is returned.
func (s *Service) readManifests(ctx context.Context, m *Marketplace, sv served, paths []string) (served, []*skillManifest, error) {
	got, err := s.cache.GetManifests(ctx, m, sv.head.SHA, paths)
	if err != nil || !slices.Contains(got, nil) {
		return sv, got, err
	}
	if sv, err = s.check(ctx, m, marketplaceHead{}, false); err != nil {
		return served{}, nil, err
	}
	got, err = s.cache.GetManifests(ctx, m, sv.head.SHA, paths)
	return sv, got, err
}

// skill returns the tenant's Marketplace, its served commit, and the summary
// and manifest of the skill at path.
func (s *Service) skill(ctx context.Context, tenantID, slug, path string) (*Marketplace, served, SkillSummary, skillManifest, error) {
	m, ok := s.registry.Find(tenantID, slug)
	if !ok {
		return nil, served{}, SkillSummary{}, skillManifest{}, ErrMarketplaceNotFound
	}
	sv, err := s.serve(ctx, m)
	if err != nil {
		return nil, served{}, SkillSummary{}, skillManifest{}, err
	}
	summary, ok := sv.cat.find(path)
	if !ok {
		return nil, served{}, SkillSummary{}, skillManifest{}, ErrSkillNotFound
	}
	sv, manifests, err := s.readManifests(ctx, m, sv, []string{path})
	if err == nil && manifests[0] == nil {
		err = ErrGitHubFailure
	}
	if err != nil {
		return nil, served{}, SkillSummary{}, skillManifest{}, err
	}
	return m, sv, summary, *manifests[0], nil
}

// skillFile is one supporting file of the skill at folder path skill.
type skillFile struct {
	skill string
	manifestFile
}

// readFiles returns the content of each file at commit sha, all cached ones
// in one read and the rest from GitHub. Each missing blob is read once for
// every concurrent caller and cached against the commit's browsed or bundled
// budget. errs holds each file's read failure, ErrFileNotFound for one that is
// gone or not text; a Redis failure fails the call.
func (s *Service) readFiles(ctx context.Context, m *Marketplace, sha string, files []skillFile, bundled bool) ([]string, []error, error) {
	blobs := make([]manifestFile, len(files))
	for i, f := range files {
		blobs[i] = f.manifestFile
	}
	contents, found, err := s.cache.GetBlobs(ctx, m, blobs)
	if err != nil {
		return nil, nil, err
	}
	errs := make([]error, len(files))
	var g errgroup.Group
	g.SetLimit(perCrawlFetches)
	for i, f := range files {
		if found[i] {
			if isGone(f.manifestFile, contents[i]) {
				errs[i] = ErrFileNotFound
			}
			continue
		}
		g.Go(func() error {
			res, err := s.detached(ctx, "blob/"+m.TenantID+"/"+m.Slug+"/"+f.SHA, func(ctx context.Context) (any, error) {
				return s.fillBlob(ctx, m, sha, f, bundled)
			})
			if err == nil {
				contents[i] = res.(string)
			}
			errs[i] = err
			return nil
		})
	}
	_ = g.Wait()
	return contents, errs, nil
}

// isGone reports whether the cached content of f marks a file that is gone or
// not text: an empty blob for a file the tree lists with content.
func isGone(f manifestFile, content string) bool {
	return content == "" && f.Size > 0
}

// fillBlob reads one file from GitHub at commit sha and caches it. A file
// that is gone or not text is cached empty, so later reads skip GitHub.
func (s *Service) fillBlob(ctx context.Context, m *Marketplace, sha string, f skillFile, bundled bool) (string, error) {
	// A caller that missed the cache while another fill was finishing finds its result here.
	if contents, found, err := s.cache.GetBlobs(ctx, m, []manifestFile{f.manifestFile}); err == nil && found[0] {
		if isGone(f.manifestFile, contents[0]) {
			return "", ErrFileNotFound
		}
		return contents[0], nil
	}
	content, err := s.crawler.FetchFile(ctx, m, sha, f.skill+"/"+f.Path, f.Size)
	if errors.Is(err, ghclient.ErrNotFound) {
		err = fmt.Errorf("%w: %w", ErrFileNotFound, err)
	}
	if errors.Is(err, ErrFileNotFound) {
		if cacheErr := s.cache.SetBlob(ctx, m, sha, f.manifestFile, "", bundled); cacheErr != nil {
			s.logger.Warn(ctx, "failed to cache skill file", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: cacheErr.Error()})
		}
		return "", err
	}
	if err != nil {
		if failure, ok := classify(m, err); ok {
			return "", fmt.Errorf("%w: %w", failure.err(), err)
		}
		return "", err
	}
	if err := s.cache.SetBlob(ctx, m, sha, f.manifestFile, content, bundled); err != nil {
		s.logger.Warn(ctx, "failed to cache skill file", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return content, nil
}

// served is the commit a Marketplace serves, with its catalog once read.
type served struct {
	head marketplaceHead
	cat  *catalog
}

// head returns the commit m serves: the cached one, the cached one checked
// again once older than freshFor, or a new crawl.
func (s *Service) head(ctx context.Context, m *Marketplace) (served, error) {
	// A Marketplace without a usable key fails closed, cached content included.
	if m.tokens == nil {
		return served{}, ErrCredentialUnavailable
	}
	head, cached, err := s.cache.GetHead(ctx, m)
	if err != nil {
		return served{}, err
	}
	cached = cached && head.Source == m.source()
	if cached {
		s.lastHeads.Store(cacheKey(m, "head"), head)
		if time.Since(head.SyncedAt) < s.freshFor {
			return served{head: head}, nil
		}
	}
	f, failed, err := s.failure(ctx, m)
	if err != nil {
		return served{}, err
	}
	if failed {
		// A stale commit stays served through an outage, timeout or rate
		// limit. Any other failure fails closed.
		if cached && f.Transient {
			return served{head: head}, nil
		}
		return served{}, f.err()
	}
	if !cached {
		if head, cached, err = s.lastHead(ctx, m); err != nil {
			return served{}, err
		}
	}
	// Past the grace, or never read, the request waits for the check, so a
	// revoked credential or repository stops being served within the grace.
	if !cached || time.Since(head.SyncedAt) >= s.freshFor+staleGrace {
		return s.check(ctx, m, head, cached)
	}
	s.checkBehind(ctx, m, head)
	return served{head: head}, nil
}

// lastHead returns the head this replica last served for m after Redis lost
// it, unless any replica has dropped the commit since. The caller has found
// no failure recorded.
func (s *Service) lastHead(ctx context.Context, m *Marketplace) (marketplaceHead, bool, error) {
	last, ok := s.lastHeads.Load(cacheKey(m, "head"))
	if !ok || last.(marketplaceHead).Source != m.source() {
		return marketplaceHead{}, false, nil
	}
	dropped, err := s.cache.Dropped(ctx, m)
	if err != nil || dropped {
		return marketplaceHead{}, false, err
	}
	return last.(marketplaceHead), true, nil
}

// checkBehind checks head in the background, so a person is served the
// commit they had while it is checked.
func (s *Service) checkBehind(ctx context.Context, m *Marketplace, head marketplaceHead) {
	checkCtx := context.WithoutCancel(ctx)
	s.background(func() {
		if _, err := s.check(checkCtx, m, head, true); err != nil {
			s.logger.Debug(checkCtx, "skill marketplace check failed", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		}
	})
}

// serve returns the commit m serves with its catalog.
func (s *Service) serve(ctx context.Context, m *Marketplace) (served, error) {
	sv, err := s.head(ctx, m)
	if err != nil {
		return served{}, err
	}
	return s.withCatalog(ctx, m, sv)
}

// Warm reads every Marketplace into the cache and memory, crawling the ones
// Redis does not hold.
func (s *Service) Warm(ctx context.Context, ms []*Marketplace) {
	for _, m := range ms {
		if _, err := s.serve(ctx, m); err != nil {
			s.logger.Warn(ctx, "failed to warm skill marketplace", logging.Field{Key: "tenant", Value: m.TenantID},
				logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
}

// failure returns the cached failed crawl of m's current source, if any.
func (s *Service) failure(ctx context.Context, m *Marketplace) (crawlFailure, bool, error) {
	f, failed, err := s.cache.GetFailure(ctx, m)
	return f, failed && f.Source == m.source(), err
}

// check revalidates a cached head or crawls m. Concurrent callers for one
// Marketplace share one check.
func (s *Service) check(ctx context.Context, m *Marketplace, head marketplaceHead, cached bool) (served, error) {
	res, err := s.detached(ctx, "crawl/"+m.TenantID+"/"+m.Slug+"/"+m.source(), func(ctx context.Context) (any, error) {
		if cached {
			return s.revalidate(ctx, m, head)
		}
		return s.crawl(ctx, m)
	})
	if err != nil {
		return served{}, err
	}
	return res.(served), nil
}

// catalogKey names the crawl a head serves in memory. A crawl stored again
// at the same commit has a new crawl time; a check that keeps it does not.
func catalogKey(m *Marketplace, head marketplaceHead) string {
	return cacheKey(m, head.SHA, head.CrawledAt.Format(time.RFC3339Nano))
}

// withCatalog adds the catalog to sv, from memory or else the cache. Entries
// evicted before their head are read again from GitHub.
func (s *Service) withCatalog(ctx context.Context, m *Marketplace, sv served) (served, error) {
	if sv.cat != nil {
		return sv, nil
	}
	key := catalogKey(m, sv.head)
	if cat, ok := s.catalogs.get(key); ok {
		sv.cat = cat
		return sv, nil
	}
	cat, ok, err := s.cache.GetCatalog(ctx, m, sv.head.SHA)
	if err != nil {
		return served{}, err
	}
	if ok {
		// A catalog Redis lost the bodies of serves this request only, so the
		// next one reads them again.
		if cat.bodies != nil || len(cat.skills) == 0 {
			s.catalogs.put(key, cat)
		}
		sv.cat = cat
		return sv, nil
	}
	// A cached failure answers until it expires, so an outage does not send
	// every request to GitHub.
	f, failed, err := s.failure(ctx, m)
	if err != nil {
		return served{}, err
	}
	if failed {
		return served{}, f.err()
	}
	// A concurrent check that kept the head through an outage carries no index.
	if sv, err = s.check(ctx, m, marketplaceHead{}, false); err == nil && sv.cat == nil {
		return served{}, ErrGitHubFailure
	}
	return sv, err
}

// revalidate keeps the cached commit when the ref still resolves to it. The
// check reads the ref with an installation token, a pinned commit included, so
// a revoked App, key or repository stops the commit being served. The stored
// ETags make the reads conditional. A new commit, a partial crawl or one read
// with other limits crawls again, and a new commit whose tree is unchanged
// keeps the cached entries. Through an outage, timeout or rate limit during
// the check or the new crawl, the cached commit stays served.
func (s *Service) revalidate(ctx context.Context, m *Marketplace, head marketplaceHead) (served, error) {
	sha, refETag, err := s.crawler.ResolveCommit(ctx, m, head.RefETag)
	notModified := errors.Is(err, ghclient.ErrNotModified)
	if notModified {
		sha, refETag, err = head.SHA, head.RefETag, nil
	}
	if err != nil {
		return s.keepOnOutage(ctx, m, head, err)
	}
	reusable := s.crawler.Reusable(head)
	if sha != head.SHA || !reusable {
		treeETag := ""
		if reusable {
			treeETag = head.TreeETag
		}
		list, err := s.crawler.Crawl(ctx, m, sha, treeETag)
		notModified = errors.Is(err, ghclient.ErrNotModified)
		if err != nil && !notModified {
			return s.keepOnOutage(ctx, m, head, err)
		}
		if !notModified {
			list.RefETag = refETag
			return s.store(ctx, m, list), nil
		}
	}
	head.RefETag = refETag
	return s.keep(ctx, m, head, notModified)
}

// keep serves the cached commit for another freshFor and resets the retention
// of its entries. A commit whose index was evicted is crawled again.
func (s *Service) keep(ctx context.Context, m *Marketplace, head marketplaceHead, notModified bool) (served, error) {
	cat, ok, err := s.cache.GetCatalog(ctx, m, head.SHA)
	if err != nil {
		return served{}, err
	}
	if !ok {
		return s.crawl(ctx, m)
	}
	head.SyncedAt = time.Now().UTC().Truncate(time.Second)
	s.catalogs.put(catalogKey(m, head), cat)
	s.logger.Info(ctx, "skill marketplace commit unchanged, cached index kept",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "commit", Value: head.SHA},
		logging.Field{Key: "not_modified", Value: notModified},
	)
	if err := s.cache.KeepCommit(ctx, m, head, cat.paths()); err != nil {
		s.logger.Warn(ctx, "failed to keep skill marketplace commit", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return served{head: head, cat: cat}, nil
}

// keepOnOutage records a failed check or crawl and keeps the cached commit
// when the failure may pass. Any other failure fails closed.
func (s *Service) keepOnOutage(ctx context.Context, m *Marketplace, head marketplaceHead, err error) (served, error) {
	failure := s.crawlFailed(ctx, m, err)
	if f, ok := classify(m, err); (ok && f.Transient) || errors.Is(err, context.DeadlineExceeded) {
		return served{head: head}, nil
	}
	return served{}, failure
}

// crawl reads the Marketplace from GitHub and caches the result.
func (s *Service) crawl(ctx context.Context, m *Marketplace) (served, error) {
	sha, refETag, err := s.crawler.ResolveCommit(ctx, m, "")
	if err != nil {
		return served{}, s.crawlFailed(ctx, m, err)
	}
	list, err := s.crawler.Crawl(ctx, m, sha, "")
	if err != nil {
		return served{}, s.crawlFailed(ctx, m, err)
	}
	list.RefETag = refETag
	return s.store(ctx, m, list), nil
}

// store logs a crawl and caches it as the commit m serves: the summaries, the
// SKILL.md bodies, the manifests and the head.
func (s *Service) store(ctx context.Context, m *Marketplace, list skillList) served {
	s.logger.Info(ctx, "skill marketplace crawled",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "commit", Value: list.SHA},
		logging.Field{Key: "skills", Value: len(list.Skills)},
	)
	summaries := make([]SkillSummary, len(list.Skills))
	bodies := make([]string, len(list.Skills))
	manifests := make([]skillManifest, len(list.Skills))
	for i, r := range list.Skills {
		summaries[i] = summarize(m.Slug, r)
		bodies[i] = searchBody(r)
		manifests[i] = skillManifest{Content: r.Content, Files: r.Files}
	}
	sv := served{head: list.marketplaceHead, cat: newCatalog(summaries, bodies)}
	s.catalogs.put(catalogKey(m, sv.head), sv.cat)
	// The commit served before this crawl, whose bundled skills are dropped soon after.
	var previous string
	if prev, ok, err := s.cache.GetHead(ctx, m); err == nil && ok && prev.SHA != sv.head.SHA {
		previous = prev.SHA
	}
	if err := s.cache.SetCrawl(ctx, m, sv.head, summaries, bodies, manifests); err != nil {
		s.logger.Warn(ctx, "failed to cache skill marketplace", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		return sv
	}
	// The crawl returns now; the bundled skills fill behind it.
	fillCtx := context.WithoutCancel(ctx)
	s.background(func() { s.fillCommit(fillCtx, m, sv, previous) })
	return sv
}

// detached runs fn once per key, under crawlTimeout and free of the caller's
// cancellation, and returns early if the caller gives up.
func (s *Service) detached(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	ch := s.flights.DoChan(key, func() (any, error) {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), crawlTimeout)
		defer cancel()
		return fn(runCtx)
	})
	select {
	case res := <-ch:
		return res.Val, res.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// crawlFailed logs a failed crawl, caches it when GitHub or the credential
// caused it, and returns the error the API maps.
func (s *Service) crawlFailed(ctx context.Context, m *Marketplace, err error) error {
	s.logger.Warn(ctx, "skill marketplace read failed",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "error", Value: err.Error()},
	)
	f, ok := classify(m, err)
	if !ok {
		return err
	}
	if cacheErr := s.cache.SetFailure(ctx, m, f); cacheErr != nil {
		s.logger.Warn(ctx, "failed to cache crawl failure", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: cacheErr.Error()})
	}
	// A refused credential or a missing repository drops the served commit at
	// once on every replica, so nothing serves it again once the failure record
	// expires. The mark outlives any replica's last head.
	if f.Credential || f.NotFound {
		s.lastHeads.Delete(cacheKey(m, "head"))
		if cacheErr := s.cache.DropHead(ctx, m, s.freshFor+staleGrace); cacheErr != nil {
			s.logger.Warn(ctx, "failed to drop the served commit", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: cacheErr.Error()})
		}
	}
	return fmt.Errorf("%w: %w", f.err(), err)
}

// classify maps a crawl error to the failure it caches. Cancellation and
// internal errors are not GitHub's answer and are not cached.
func classify(m *Marketplace, err error) (crawlFailure, bool) {
	f := crawlFailure{Source: m.source()}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return f, false
	case errors.Is(err, ErrCredentialUnavailable), errors.Is(err, ghclient.ErrUnauthorized):
		f.Credential = true
	case errors.Is(err, ghclient.ErrNotFound):
		f.NotFound = true
	case errors.Is(err, ghclient.ErrUnavailable):
		f.Transient = true
	case errors.Is(err, ghclient.ErrUnexpectedStatus),
		errors.Is(err, ghclient.ErrTreeTruncated), errors.Is(err, ghclient.ErrBadCommit),
		errors.Is(err, httpclient.ErrDecodeBody), errors.Is(err, errNoSkillsRead):
	default:
		return f, false
	}
	return f, true
}

// err is the sentinel a cached failure returns.
func (f crawlFailure) err() error {
	switch {
	case f.NotFound:
		return ErrRepositoryNotFound
	case f.Credential:
		return ErrCredentialUnavailable
	default:
		return ErrGitHubFailure
	}
}
