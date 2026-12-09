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
	GetIndex(ctx context.Context, m *Marketplace, sha string) ([]indexedSkill, bool, error)
	GetSearch(ctx context.Context, m *Marketplace, sha string) (map[string][]string, bool, error)
	SetCrawl(ctx context.Context, m *Marketplace, head marketplaceHead, index []indexedSkill, search map[string][]string) error
	KeepCommit(ctx context.Context, m *Marketplace, head marketplaceHead, index []indexedSkill) error
	GetSkill(ctx context.Context, m *Marketplace, sha, path string) (skillContent, bool, error)
	SetSkill(ctx context.Context, m *Marketplace, sha, path string, skill skillContent) error
	SetBundledSkill(ctx context.Context, m *Marketplace, sha, path string, skill skillContent) error
	Fits(ctx context.Context, m *Marketplace, sha string, size int64, bundled bool) (bool, error)
	ExpireSkills(ctx context.Context, m *Marketplace, sha string, paths []string, ttl time.Duration) error
	GetFailure(ctx context.Context, m *Marketplace) (crawlFailure, bool, error)
	SetFailure(ctx context.Context, m *Marketplace, f crawlFailure) error
}

// skillCrawler is the crawler surface the service uses.
type skillCrawler interface {
	ResolveCommit(ctx context.Context, m *Marketplace, etag string) (string, string, error)
	Crawl(ctx context.Context, m *Marketplace, sha, treeETag string) (skillList, error)
	Reusable(head marketplaceHead) bool
	FetchSkill(ctx context.Context, m *Marketplace, sha string, skill indexedSkill) (skillContent, error)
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
	// bundles lists the skills a tenant's bundles reference. Nil means none.
	bundles bundledSkills
	// background runs the bundle fill after a crawl. Tests run it in place.
	background func(func())
}

// NewService returns a Service that checks a Marketplace's commit once the
// last check is older than freshFor.
func NewService(registry marketplaceFinder, cache skillStore, crawler skillCrawler, freshFor time.Duration, logger logging.Logger) *Service {
	return &Service{registry: registry, cache: cache, crawler: crawler, freshFor: freshFor, logger: logger, background: func(f func()) { go f() }}
}

// WithBundles fills the skills bundles reference on each new commit, outside
// the cache budget.
func (s *Service) WithBundles(bundles bundledSkills) *Service {
	s.bundles = bundles
	return s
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
	indexes, errs := s.readIndexes(ctx, ms, searching)

	var failed []failedMarketplace
	var matches []SkillSummary
	for i, m := range ms {
		if err := errs[i]; err != nil {
			if q.Marketplace != "" || !isMarketplaceFailure(err) {
				return SkillPage{}, nil, err
			}
			failed = append(failed, failedMarketplace{slug: m.Slug, err: err})
			continue
		}
		for _, skill := range indexes[i].index {
			if (q.Keys == nil || keys[m.Slug][skill.Path]) && (!searching || matchesSearch(indexes[i].search[skill.Path], query)) {
				matches = append(matches, skill.SkillSummary)
			}
		}
	}
	slices.SortFunc(matches, compareSkills)

	page := SkillPage{Skills: []SkillSummary{}, Total: len(matches), Offset: q.Offset, Limit: q.Limit}
	start := min(q.Offset, len(matches))
	page.Skills = append(page.Skills, matches[start:start+min(q.Limit, len(matches)-start)]...)
	return page, failed, nil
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

// readIndexes reads every Marketplace's index, and its search fields when
// searching, concurrently.
func (s *Service) readIndexes(ctx context.Context, ms []*Marketplace, search bool) ([]served, []error) {
	out := make([]served, len(ms))
	errs := make([]error, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() {
			sv, err := s.head(ctx, m)
			if err == nil {
				sv, err = s.withIndex(ctx, m, sv, search)
			}
			out[i], errs[i] = sv, err
		})
	}
	wg.Wait()
	return out, errs
}

// compareSkills orders by title ignoring case, then Marketplace, then path.
func compareSkills(a, b SkillSummary) int {
	if n := strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); n != 0 {
		return n
	}
	if n := strings.Compare(a.Marketplace, b.Marketplace); n != 0 {
		return n
	}
	return strings.Compare(a.Path, b.Path)
}

// isMarketplaceFailure reports an error that belongs to one Marketplace.
// Redis and a cancelled request affect every Marketplace and fail the request.
func isMarketplaceFailure(err error) bool {
	return !errors.Is(err, storage.ErrRedisUnavailable) && !errors.Is(err, context.Canceled)
}

// matchesSearch reports whether a skill's lowercased search fields hold query.
func matchesSearch(fields []string, query string) bool {
	return slices.ContainsFunc(fields, func(field string) bool { return strings.Contains(field, query) })
}

// searchFields are the lowercased title, name, description and SKILL.md body
// that a search matches.
func searchFields(r skillRecord) []string {
	body := r.Content
	if r.BodyStart > 0 && r.BodyStart <= len(body) {
		body = body[r.BodyStart:]
	}
	return []string{strings.ToLower(r.Title), strings.ToLower(r.Name), strings.ToLower(r.Description), strings.ToLower(body)}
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
	m, sha, skill, err := s.skill(ctx, tenantID, slug, path, "")
	if err != nil {
		return SkillDetail{}, err
	}
	files := skill.Skill.Files
	if files == nil {
		files = []SkillFileInfo{}
	}
	return SkillDetail{
		SkillSummary: skill.Skill.SkillSummary,
		Origin:       m.Origin,
		Repository:   m.Repository(),
		Ref:          m.Ref,
		Commit:       sha,
		Content:      skill.Content,
		Files:        files,
	}, nil
}

// GetSkillFile returns one listed supporting file of the skill at path.
func (s *Service) GetSkillFile(ctx context.Context, tenantID, slug, path, file string) (SkillFileContent, error) {
	_, _, skill, err := s.skill(ctx, tenantID, slug, path, file)
	if err != nil {
		return SkillFileContent{}, err
	}
	content, ok := skill.Files[file]
	if !ok || !slices.ContainsFunc(skill.Skill.Files, func(f SkillFileInfo) bool { return f.Path == file }) {
		return SkillFileContent{}, ErrFileNotFound
	}
	return SkillFileContent{Path: file, Content: content}, nil
}

// skill returns the tenant's Marketplace, its served commit and every file of
// the skill at path. A skill not cached at the commit is read from GitHub
// once, shared by concurrent callers. A skill over the budget holds only
// file, or only SKILL.md when file is empty.
func (s *Service) skill(ctx context.Context, tenantID, slug, path, file string) (*Marketplace, string, skillContent, error) {
	m, ok := s.registry.Find(tenantID, slug)
	if !ok {
		return nil, "", skillContent{}, ErrMarketplaceNotFound
	}
	sv, err := s.head(ctx, m)
	if err != nil {
		return nil, "", skillContent{}, err
	}
	cached, ok, err := s.cache.GetSkill(ctx, m, sv.head.SHA, path)
	if err != nil || (ok && cached.Limits == sv.head.Limits) {
		return m, sv.head.SHA, cached, err
	}
	if sv, err = s.withIndex(ctx, m, sv, false); err != nil {
		return nil, "", skillContent{}, err
	}
	i := slices.IndexFunc(sv.index, func(skill indexedSkill) bool { return skill.Path == path })
	if i < 0 {
		return nil, "", skillContent{}, ErrSkillNotFound
	}
	sha := sv.head.SHA
	bundled := s.isBundled(ctx, m, path)
	fits, err := s.cache.Fits(ctx, m, sha, sv.index[i].bytes(), bundled)
	if err != nil {
		return nil, "", skillContent{}, err
	}
	// A skill over the commit's budget is never cached, so a view reads only
	// what it shows and repeated views cost one GitHub call each.
	if !fits {
		part, partErr := s.readPart(ctx, m, sha, sv.index[i], file)
		return m, sha, part, partErr
	}
	content, err := s.fillShared(ctx, m, sv.head, sv.index[i], bundled)
	if err != nil {
		return nil, "", skillContent{}, err
	}
	return m, sha, content, nil
}

// fillShared fills one skill once for every concurrent caller.
func (s *Service) fillShared(ctx context.Context, m *Marketplace, head marketplaceHead, skill indexedSkill, bundled bool) (skillContent, error) {
	res, err := s.detached(ctx, "skill/"+m.TenantID+"/"+m.Slug+"/"+head.SHA+"/"+skill.Path, func(ctx context.Context) (any, error) {
		// A caller that missed the cache while another fill was finishing finds its result here.
		if filled, ok, cacheErr := s.cache.GetSkill(ctx, m, head.SHA, skill.Path); cacheErr == nil && ok && filled.Limits == head.Limits {
			return filled, nil
		}
		return s.fill(ctx, m, head, skill, bundled)
	})
	if err != nil {
		return skillContent{}, err
	}
	return res.(skillContent), nil
}

// readPart reads only file of skill, or only its SKILL.md when file is empty,
// and caches nothing.
func (s *Service) readPart(ctx context.Context, m *Marketplace, sha string, skill indexedSkill, file string) (skillContent, error) {
	name, size := skillFileName, skill.Size
	if file != "" {
		i := slices.IndexFunc(skill.Files, func(f SkillFileInfo) bool { return f.Path == file })
		if i < 0 {
			return skillContent{}, ErrFileNotFound
		}
		name, size = file, skill.Files[i].Size
	}
	full := skill.Path + "/" + name
	res, err := s.detached(ctx, "file/"+m.TenantID+"/"+m.Slug+"/"+sha+"/"+full, func(ctx context.Context) (any, error) {
		return s.crawler.FetchFile(ctx, m, sha, full, size)
	})
	if err != nil {
		if f, ok := classify(m, err); ok {
			return skillContent{}, fmt.Errorf("%w: %w", f.err(), err)
		}
		return skillContent{}, err
	}
	part := skillContent{Skill: skill, Files: map[string]string{}}
	if file == "" {
		part.Content = res.(string)
	} else {
		part.Files[file] = res.(string)
	}
	return part, nil
}

// fill reads one skill from GitHub at the head's commit and caches it. A
// bundled skill is cached outside the commit's budget.
func (s *Service) fill(ctx context.Context, m *Marketplace, head marketplaceHead, skill indexedSkill, bundled bool) (skillContent, error) {
	content, err := s.crawler.FetchSkill(ctx, m, head.SHA, skill)
	if err != nil {
		if f, ok := classify(m, err); ok {
			return skillContent{}, fmt.Errorf("%w: %w", f.err(), err)
		}
		return skillContent{}, err
	}
	content.Limits = head.Limits
	set := s.cache.SetSkill
	if bundled {
		set = s.cache.SetBundledSkill
	}
	if err := set(ctx, m, head.SHA, skill.Path, content); err != nil {
		s.logger.Warn(ctx, "failed to cache skill", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return content, nil
}

// served is the commit a Marketplace serves. index and search hold the
// entries the read that produced it already has; the rest are read from the
// cache.
type served struct {
	head   marketplaceHead
	index  []indexedSkill
	search map[string][]string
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
	if cached && time.Since(head.SyncedAt) < s.freshFor {
		return served{head: head}, nil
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
	return s.check(ctx, m, head, cached)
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

// withIndex adds the index, and the search fields when asked, to sv. Entries
// evicted before their head are read again from GitHub.
func (s *Service) withIndex(ctx context.Context, m *Marketplace, sv served, search bool) (served, error) {
	ok := true
	var err error
	if sv.index == nil {
		if sv.index, ok, err = s.cache.GetIndex(ctx, m, sv.head.SHA); err != nil {
			return served{}, err
		}
	}
	if ok && search && sv.search == nil {
		if sv.search, ok, err = s.cache.GetSearch(ctx, m, sv.head.SHA); err != nil {
			return served{}, err
		}
	}
	if ok {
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
	if sv, err = s.check(ctx, m, marketplaceHead{}, false); err == nil && sv.index == nil {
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
	index, ok, err := s.cache.GetIndex(ctx, m, head.SHA)
	if err != nil {
		return served{}, err
	}
	if !ok {
		return s.crawl(ctx, m)
	}
	head.SyncedAt = time.Now().UTC().Truncate(time.Second)
	s.logger.Info(ctx, "skill marketplace commit unchanged, cached index kept",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "commit", Value: head.SHA},
		logging.Field{Key: "not_modified", Value: notModified},
	)
	if err := s.cache.KeepCommit(ctx, m, head, index); err != nil {
		s.logger.Warn(ctx, "failed to keep skill marketplace commit", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return served{head: head, index: index}, nil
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

// store logs a crawl and caches it as the commit m serves: the index, the
// search fields and the head.
func (s *Service) store(ctx context.Context, m *Marketplace, list skillList) served {
	s.logger.Info(ctx, "skill marketplace crawled",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "commit", Value: list.SHA},
		logging.Field{Key: "skills", Value: len(list.Skills)},
	)
	sv := served{head: list.marketplaceHead, index: make([]indexedSkill, len(list.Skills)), search: make(map[string][]string, len(list.Skills))}
	for i, r := range list.Skills {
		sv.index[i] = indexedSkill{SkillSummary: summarize(m.Slug, r), Size: int64(len(r.Content)), Files: r.Files}
		sv.search[r.Path] = searchFields(r)
	}
	// The commit served before this crawl, whose bundled skills are dropped soon after.
	var previous string
	if prev, ok, err := s.cache.GetHead(ctx, m); err == nil && ok && prev.SHA != sv.head.SHA {
		previous = prev.SHA
	}
	if err := s.cache.SetCrawl(ctx, m, sv.head, sv.index, sv.search); err != nil {
		s.logger.Warn(ctx, "failed to cache skill marketplace", logging.Field{Key: "marketplace", Value: m.Slug}, logging.Field{Key: "error", Value: err.Error()})
		return sv
	}
	if s.bundles != nil {
		// The crawl returns now; the bundled skills fill behind it.
		fillCtx := context.WithoutCancel(ctx)
		s.background(func() { s.fillCommit(fillCtx, m, sv, previous) })
	}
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
