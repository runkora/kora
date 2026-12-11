package skills

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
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
	All() []*Marketplace
}

// skillStore is the cache surface the service uses.
type skillStore interface {
	tenantBlobs
	GetHead(ctx context.Context, m *Marketplace) (marketplaceHead, bool, error)
	SetHead(ctx context.Context, m *Marketplace, head marketplaceHead) error
	GetCatalog(ctx context.Context, m *Marketplace, sha string) (*catalog, bool, error)
	SetCommit(ctx context.Context, m *Marketplace, head marketplaceHead, summaries []SkillSummary, bodies []string, manifests []skillManifest) error
	Refresh(ctx context.Context, m *Marketplace, sha string, paths []string) error
	Supersede(ctx context.Context, m *Marketplace, sha string, paths []string, keep map[string]bool) error
	GetManifests(ctx context.Context, m *Marketplace, sha string, paths []string) ([]*skillManifest, error)
	Lock(ctx context.Context, m *Marketplace, sha string, ttl time.Duration) (bool, error)
	Unlock(ctx context.Context, m *Marketplace, sha string) error
	MarkEpoch(ctx context.Context, tenantID string) (bool, error)
	DropHead(ctx context.Context, m *Marketplace, ttl time.Duration) error
	Dropped(ctx context.Context, m *Marketplace) (bool, error)
	GetFailure(ctx context.Context, m *Marketplace) (crawlFailure, bool, error)
	SetFailure(ctx context.Context, m *Marketplace, f crawlFailure) error
}

// skillCrawler is the crawler surface the service uses.
type skillCrawler interface {
	ResolveCommit(ctx context.Context, m *Marketplace, etag string) (string, string, error)
	Crawl(ctx context.Context, m *Marketplace, sha string, blobs tenantBlobs, budget int64) (skillList, error)
	Reusable(head marketplaceHead) bool
	FetchBlob(ctx context.Context, m *Marketplace, f manifestFile) ([]byte, error)
}

// Service serves a tenant's Marketplaces from the cache, crawling on a miss.
type Service struct {
	freshFor time.Duration
	// tenantBytes caps the skill files of the commits a tenant's Marketplaces
	// serve together. Zero is no cap.
	tenantBytes int64
	registry    marketplaceFinder
	cache       skillStore
	crawler     skillCrawler
	logger      logging.Logger
	flights     singleflight.Group
	// catalogs holds recent crawls decoded, so a list does not decode the index again.
	catalogs *catalogCache
	// lastHeads holds the head each Marketplace last served, by head key, so
	// a Redis that lost it still answers while it is read again.
	lastHeads sync.Map
	// nextChecks holds when the check loop next checks each Marketplace, by head key.
	nextChecks map[string]time.Time
	// background runs a check behind a request. Tests run it in place.
	background func(func())
}

// staleGrace is how long past freshFor a commit is served while its check
// runs behind the request; after it the request waits for the check.
const staleGrace = time.Hour

// catalogCacheBytes bounds the decoded crawls held in memory.
const catalogCacheBytes = 16 << 20

// NewService returns a Service that checks a Marketplace's commit every
// freshFor and stores at most tenantBytes of skill files per tenant.
func NewService(registry marketplaceFinder, cache skillStore, crawler skillCrawler, freshFor time.Duration, tenantBytes int64, logger logging.Logger) *Service {
	return &Service{
		registry: registry, cache: cache, crawler: crawler, freshFor: freshFor, tenantBytes: tenantBytes, logger: logger,
		catalogs: newCatalogCache(catalogCacheBytes), nextChecks: map[string]time.Time{}, background: func(f func()) { go f() },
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
	contents, errs, err := s.readFiles(ctx, m, man.Files[:1])
	if err == nil {
		err = errs[0]
	}
	if err != nil {
		return SkillDetail{}, err
	}
	files := make([]SkillFileInfo, 0, len(man.Files)-1)
	for _, f := range man.Files[1:] {
		files = append(files, f.SkillFileInfo)
	}
	return SkillDetail{
		SkillSummary: summary,
		Origin:       m.Origin,
		Repository:   m.Repository(),
		Ref:          m.Ref,
		Commit:       sv.head.SHA,
		Content:      contents[0],
		Files:        files,
	}, nil
}

// GetSkillFile returns one listed supporting file of the skill at path.
func (s *Service) GetSkillFile(ctx context.Context, tenantID, slug, path, file string) (SkillFileContent, error) {
	m, _, _, man, err := s.skill(ctx, tenantID, slug, path)
	if err != nil {
		return SkillFileContent{}, err
	}
	i := slices.IndexFunc(man.Files[1:], func(f manifestFile) bool { return f.Path == file })
	if i < 0 {
		return SkillFileContent{}, ErrFileNotFound
	}
	contents, errs, err := s.readFiles(ctx, m, man.Files[i+1:i+2])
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
// whose commit is returned with its catalog.
func (s *Service) readManifests(ctx context.Context, m *Marketplace, sv served, paths []string) (served, []*skillManifest, error) {
	got, err := s.cache.GetManifests(ctx, m, sv.head.SHA, paths)
	if err != nil || !slices.Contains(got, nil) {
		return sv, got, err
	}
	// The check can answer with a head and no catalog: one another replica
	// stored, or one kept through an outage.
	if sv, err = s.check(ctx, m, marketplaceHead{}, false); err == nil {
		sv, err = s.withCatalog(ctx, m, sv)
	}
	if err != nil {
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
	if err == nil && (manifests[0] == nil || len(manifests[0].Files) == 0) {
		err = ErrGitHubFailure
	}
	if err != nil {
		return nil, served{}, SkillSummary{}, skillManifest{}, err
	}
	return m, sv, summary, *manifests[0], nil
}

// readFiles returns the content of each file of m's tenant, all cached ones
// in one read and the rest from GitHub by SHA. errs holds each file's read
// failure; a Redis failure fails the call.
func (s *Service) readFiles(ctx context.Context, m *Marketplace, files []manifestFile) ([]string, []error, error) {
	contents, found, err := s.cache.GetBlobs(ctx, m.TenantID, files)
	if err != nil {
		return nil, nil, err
	}
	errs := make([]error, len(files))
	var g errgroup.Group
	g.SetLimit(perCrawlFetches)
	for i, f := range files {
		if found[i] {
			continue
		}
		g.Go(func() error {
			res, err := s.detached(ctx, "blob/"+m.TenantID+"/"+f.SHA, func(ctx context.Context) (any, error) {
				return s.fillBlob(ctx, m, f)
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

// fillBlob reads one file of m from GitHub by SHA and caches it for the tenant.
func (s *Service) fillBlob(ctx context.Context, m *Marketplace, f manifestFile) (string, error) {
	// A caller that missed the cache while another fill was finishing finds its result here.
	if contents, found, err := s.cache.GetBlobs(ctx, m.TenantID, []manifestFile{f}); err == nil && found[0] {
		return contents[0], nil
	}
	data, err := s.crawler.FetchBlob(ctx, m, f)
	if errors.Is(err, ghclient.ErrNotFound) {
		return "", fmt.Errorf("%w: %w", ErrFileNotFound, err)
	}
	if err != nil {
		if failure, ok := classify(m, err); ok {
			return "", fmt.Errorf("%w: %w", failure.err(), err)
		}
		return "", err
	}
	if err := s.cache.SetBlobs(ctx, m.TenantID, map[string][]byte{f.SHA: data}, contentTTL); err != nil {
		s.logger.Warn(ctx, "failed to cache skill file", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return string(data), nil
}

// served is the commit a Marketplace serves, with its catalog once read.
type served struct {
	head marketplaceHead
	cat  *catalog
}

// head returns the commit m serves: the cached one, the cached one checked
// again once the check loop has fallen behind, or a new crawl.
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
		// The check loop checks within 1.2 freshFor; a request checks only
		// once it falls behind.
		if time.Since(head.SyncedAt) < s.freshFor*3/2 {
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

const (
	// checkTick is how often the check loop looks for Marketplaces due a check.
	checkTick = 30 * time.Second
	// loopChecks bounds the concurrent checks of the loop on one replica.
	loopChecks = 4
	// refreshEvery is how often a served commit's content keys get a full TTL.
	refreshEvery = 24 * time.Hour
)

// Run checks every Marketplace once per freshFor, with jitter, until ctx
// ends. A tenant whose epoch Redis lost has every Marketplace checked at once,
// which reads them again while replicas serve the heads they hold in memory.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(checkTick)
	defer ticker.Stop()
	for {
		s.checkDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// checkDue checks each Marketplace whose next check has come.
func (s *Service) checkDue(ctx context.Context) {
	now := time.Now()
	lost := map[string]bool{}
	var g errgroup.Group
	g.SetLimit(loopChecks)
	for _, m := range s.registry.All() {
		if _, seen := lost[m.TenantID]; !seen {
			set, err := s.cache.MarkEpoch(ctx, m.TenantID)
			if err != nil {
				s.logger.Warn(ctx, "failed to read the skill cache epoch", logging.Field{Key: "tenant", Value: m.TenantID}, logging.Field{Key: "error", Value: err.Error()})
			}
			lost[m.TenantID] = set
		}
		key := cacheKey(m, "head")
		next, scheduled := s.nextChecks[key]
		switch {
		case !scheduled && !lost[m.TenantID]:
			// A first check lands anywhere in the interval, so replicas started
			// together spread their checks.
			s.nextChecks[key] = now.Add(rand.N(s.freshFor)) // #nosec G404 -- check jitter is not security-sensitive
			continue
		case !lost[m.TenantID] && now.Before(next):
			continue
		}
		s.nextChecks[key] = now.Add(s.freshFor * time.Duration(80+rand.IntN(41)) / 100) // #nosec G404 -- check jitter is not security-sensitive
		g.Go(func() error {
			s.checkNow(ctx, m)
			return nil
		})
	}
	_ = g.Wait()
}

// checkNow checks the commit m serves, or crawls m when no replica serves one.
func (s *Service) checkNow(ctx context.Context, m *Marketplace) {
	if m.tokens == nil {
		return
	}
	head, cached, err := s.cache.GetHead(ctx, m)
	cached = cached && head.Source == m.source()
	if err == nil && !cached {
		head, cached, err = s.lastHead(ctx, m)
	}
	if err == nil {
		_, err = s.check(ctx, m, head, cached)
	}
	if err != nil {
		s.logger.Debug(ctx, "skill marketplace check failed", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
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
		s.catalogs.put(key, cat)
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
// ETag makes the read conditional. A new commit, or one read with other
// limits, is read again. Through an outage, timeout or rate limit during the
// check or the new read, the cached commit stays served.
func (s *Service) revalidate(ctx context.Context, m *Marketplace, head marketplaceHead) (served, error) {
	sha, refETag, err := s.crawler.ResolveCommit(ctx, m, head.RefETag)
	notModified := errors.Is(err, ghclient.ErrNotModified)
	if notModified {
		sha, refETag, err = head.SHA, head.RefETag, nil
	}
	if err != nil {
		return s.keepOnOutage(ctx, m, head, err)
	}
	if sha != head.SHA || !s.crawler.Reusable(head) {
		return s.ingest(ctx, m, sha, refETag, &head)
	}
	head.RefETag = refETag
	return s.keep(ctx, m, head, notModified)
}

// keep serves the cached commit for another freshFor, and gives its content
// keys a full TTL once a refreshEvery. A commit whose index Redis lost is
// read again.
func (s *Service) keep(ctx context.Context, m *Marketplace, head marketplaceHead, notModified bool) (served, error) {
	cat, ok, err := s.cache.GetCatalog(ctx, m, head.SHA)
	if err != nil {
		return served{}, err
	}
	if !ok {
		return s.ingest(ctx, m, head.SHA, head.RefETag, &head)
	}
	head.SyncedAt = time.Now().UTC().Truncate(time.Second)
	s.catalogs.put(catalogKey(m, head), cat)
	s.logger.Info(ctx, "skill marketplace commit unchanged, cached index kept",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "commit", Value: head.SHA},
		logging.Field{Key: "not_modified", Value: notModified},
	)
	if time.Since(head.RefreshedAt) >= refreshEvery {
		if err := s.cache.Refresh(ctx, m, head.SHA, cat.paths()); err != nil {
			s.logger.Warn(ctx, "failed to refresh skill marketplace commit", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		} else {
			head.RefreshedAt = time.Now().UTC()
		}
	}
	if err := s.cache.SetHead(ctx, m, head); err != nil {
		s.logger.Warn(ctx, "failed to keep skill marketplace commit", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return served{head: head, cat: cat}, nil
}

// lockWait is how often a replica that lost an ingest lock looks for the head
// the winner stores.
const lockWait = 250 * time.Millisecond

// ingest reads commit sha of m once across replicas. The replica that takes
// the lock crawls and stores it. Another serves prev, the commit it already
// had, or without one waits for the winner's head, and crawls itself if the
// winner gives up the lock without one.
func (s *Service) ingest(ctx context.Context, m *Marketplace, sha, refETag string, prev *marketplaceHead) (served, error) {
	locked, err := s.cache.Lock(ctx, m, sha, crawlTimeout)
	if err != nil {
		return served{}, err
	}
	if !locked {
		if prev != nil {
			return served{head: *prev}, nil
		}
		var sv served
		var won bool
		if sv, won, err = s.awaitHead(ctx, m, sha); err != nil || !won {
			return sv, err
		}
	}
	defer func() {
		if unlockErr := s.cache.Unlock(context.WithoutCancel(ctx), m, sha); unlockErr != nil {
			s.logger.Warn(ctx, "failed to release skill ingest lock", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: unlockErr.Error()})
		}
	}()
	budget, err := s.budget(ctx, m)
	if err != nil {
		return served{}, err
	}
	list, err := s.crawler.Crawl(ctx, m, sha, s.cache, budget)
	if err != nil {
		if prev != nil {
			return s.keepOnOutage(ctx, m, *prev, err)
		}
		return served{}, s.crawlFailed(ctx, m, err)
	}
	list.RefETag, list.RefreshedAt = refETag, list.CrawledAt
	return s.store(ctx, m, list, prev), nil
}

// budget is what is left of tenantBytes for m: the cap less the commits the
// tenant's other Marketplaces serve. Zero is no cap.
func (s *Service) budget(ctx context.Context, m *Marketplace) (int64, error) {
	if s.tenantBytes == 0 {
		return 0, nil
	}
	left := s.tenantBytes
	for _, other := range s.registry.Marketplaces(m.TenantID) {
		if other.Slug == m.Slug {
			continue
		}
		head, ok, err := s.cache.GetHead(ctx, other)
		if err != nil {
			return 0, err
		}
		if ok && head.Source == other.source() {
			left -= head.Bytes
		}
	}
	return max(left, 1), nil
}

// awaitHead waits for another replica to store commit sha of m. When the lock
// comes free with no head stored, the holder gave up: awaitHead takes the lock
// and reports won, and the caller crawls.
func (s *Service) awaitHead(ctx context.Context, m *Marketplace, sha string) (sv served, won bool, err error) {
	ticker := time.NewTicker(lockWait)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return served{}, false, ctx.Err()
		case <-ticker.C:
		}
		head, ok, err := s.cache.GetHead(ctx, m)
		if err != nil {
			return served{}, false, err
		}
		if ok && head.SHA == sha && head.Source == m.source() {
			return served{head: head}, false, nil
		}
		if won, err = s.cache.Lock(ctx, m, sha, crawlTimeout); err != nil || won {
			return served{}, won, err
		}
	}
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
	return s.ingest(ctx, m, sha, refETag, nil)
}

// store logs a crawl and caches it as the commit m serves: the summaries, the
// SKILL.md bodies, the manifests and the head.
func (s *Service) store(ctx context.Context, m *Marketplace, list skillList, prev *marketplaceHead) served {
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
		manifests[i] = skillManifest{Files: r.Files}
	}
	sv := served{head: list.marketplaceHead, cat: newCatalog(summaries, bodies)}
	s.catalogs.put(catalogKey(m, sv.head), sv.cat)
	if err := s.cache.SetCommit(ctx, m, sv.head, summaries, bodies, manifests); err != nil {
		s.logger.Warn(ctx, "failed to cache skill marketplace", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		return sv
	}
	if prev != nil && prev.SHA != sv.head.SHA {
		s.supersede(ctx, m, prev.SHA, manifests)
	}
	return sv
}

// supersede shortens the life of the keys of commit old, and of the blobs
// only it holds among the commits the tenant serves, now that current
// replaced it. Blob keys are per tenant, so another Marketplace of the tenant
// can hold the same blob.
func (s *Service) supersede(ctx context.Context, m *Marketplace, old string, current []skillManifest) {
	cat, ok, err := s.cache.GetCatalog(ctx, m, old)
	if err != nil || !ok {
		return
	}
	keep := map[string]bool{}
	for _, man := range current {
		for _, f := range man.Files {
			keep[f.SHA] = true
		}
	}
	if err := s.keepServed(ctx, m, keep); err != nil {
		s.logger.Warn(ctx, "failed to read the tenant's other skill marketplaces, superseded blobs kept", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		return
	}
	if err := s.cache.Supersede(ctx, m, old, cat.paths(), keep); err != nil {
		s.logger.Warn(ctx, "failed to expire a superseded skill marketplace commit", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
}

// errServedUnknown is a served commit whose files the cache no longer lists.
var errServedUnknown = errors.New("the files of a served commit are not cached")

// keepServed adds to keep the blobs of the commits the tenant's other
// Marketplaces serve.
func (s *Service) keepServed(ctx context.Context, m *Marketplace, keep map[string]bool) error {
	for _, other := range s.registry.Marketplaces(m.TenantID) {
		if other.Slug == m.Slug {
			continue
		}
		head, ok, err := s.cache.GetHead(ctx, other)
		if err != nil {
			return err
		}
		if !ok || head.Source != other.source() {
			continue
		}
		cat, ok, err := s.cache.GetCatalog(ctx, other, head.SHA)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: %s", errServedUnknown, other.Slug)
		}
		manifests, err := s.cache.GetManifests(ctx, other, head.SHA, cat.paths())
		if err != nil {
			return err
		}
		for _, man := range manifests {
			if man == nil {
				continue
			}
			for _, f := range man.Files {
				keep[f.SHA] = true
			}
		}
	}
	return nil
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
	// A commit past the tenant's budget or the archive bounds leaves the commit
	// served before it served.
	case errors.Is(err, errTenantBudget):
		f.Transient, f.OverBudget = true, true
	case errors.Is(err, ghclient.ErrUnavailable), errors.Is(err, ghclient.ErrArchive), errors.Is(err, errArchiveLimit):
		f.Transient = true
	case errors.Is(err, ghclient.ErrUnexpectedStatus),
		errors.Is(err, ghclient.ErrTreeTruncated), errors.Is(err, ghclient.ErrBadCommit),
		errors.Is(err, httpclient.ErrDecodeBody), errors.Is(err, errFilesMissing), errors.Is(err, errBlobMismatch):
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
	case f.OverBudget:
		return ErrMarketplaceTooLarge
	default:
		return ErrGitHubFailure
	}
}
