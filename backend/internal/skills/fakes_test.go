package skills

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/marketplace"
)

const testSHA = "0123456789abcdef0123456789abcdef01234567"

func discard() logging.Logger { return logging.NewLoggerWithOutput(io.Discard) }

// staticToken is a token provider that never calls GitHub.
func staticToken(t *testing.T) *tokenProvider {
	t.Helper()
	p, err := newTokenProvider(&fakeMinter{}, "1", 2, "skills", testKeyPEM(t))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// testMarketplace is a Marketplace for tenant with a working credential.
func testMarketplace(t *testing.T, tenant, slug string) *Marketplace {
	return &Marketplace{
		TenantID:    tenant,
		Marketplace: marketplace.Marketplace{Slug: slug, Origin: originExternal, Owner: "example-org", Repo: "skills", AppID: "1", InstallationID: 2},
		tokens:      staticToken(t),
	}
}

// fakeRegistry serves fixed Marketplaces.
type fakeRegistry map[string][]*Marketplace

func (f fakeRegistry) Marketplaces(tenantID string) []*Marketplace { return f[tenantID] }

func (f fakeRegistry) Find(tenantID, slug string) (*Marketplace, bool) {
	for _, m := range f[tenantID] {
		if m.Slug == slug {
			return m, true
		}
	}
	return nil, false
}

// memStore is an in-memory skillStore keyed like the Redis cache. It counts
// index and search reads, and kept records the skill paths of each
// KeepCommit.
type memStore struct {
	mu          sync.Mutex
	heads       map[string]marketplaceHead
	indexes     map[string][]indexedSkill
	searches    map[string]map[string][]string
	skills      map[string]skillContent
	failures    map[string]crawlFailure
	kept        [][]string
	indexReads  int
	searchReads int
	// full and bundleFull make every commit's browsed or bundled budget spent.
	full       bool
	bundleFull bool
	// bundled holds the keys written against the bundle budget.
	bundled []string
	// expired holds each ExpireSkills call as "<sha> <paths>".
	expired []string
}

func (s *memStore) ExpireSkills(_ context.Context, _ *Marketplace, sha string, paths []string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expired = append(s.expired, sha+" "+strings.Join(paths, ","))
	return nil
}

func (s *memStore) SetBundledSkill(_ context.Context, m *Marketplace, sha, path string, skill skillContent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := cacheKey(m, "skill", sha, path)
	s.skills[key] = skill
	s.bundled = append(s.bundled, key)
	return nil
}

func (s *memStore) bundledKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bundled...)
}

// fakeBundles serves the bundled paths of each "<tenant>/<marketplace>".
type fakeBundles map[string][]string

func (f fakeBundles) BundledPaths(_ context.Context, tenantID, marketplace string) ([]string, error) {
	return f[tenantID+"/"+marketplace], nil
}

func (s *memStore) Fits(_ context.Context, _ *Marketplace, _ string, _ int64, bundled bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bundled {
		return !s.bundleFull, nil
	}
	return !s.full, nil
}

func newMemStore() *memStore {
	return &memStore{
		heads: map[string]marketplaceHead{}, indexes: map[string][]indexedSkill{}, searches: map[string]map[string][]string{},
		skills: map[string]skillContent{}, failures: map[string]crawlFailure{},
	}
}

func (s *memStore) GetHead(_ context.Context, m *Marketplace) (marketplaceHead, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.heads[cacheKey(m, "head")]
	return h, ok, nil
}

func (s *memStore) GetIndex(_ context.Context, m *Marketplace, sha string) ([]indexedSkill, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexReads++
	index, ok := s.indexes[cacheKey(m, "index", sha)]
	return index, ok, nil
}

func (s *memStore) GetSearch(_ context.Context, m *Marketplace, sha string) (map[string][]string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.searchReads++
	search, ok := s.searches[cacheKey(m, "search", sha)]
	return search, ok, nil
}

func (s *memStore) SetCrawl(_ context.Context, m *Marketplace, head marketplaceHead, index []indexedSkill, search map[string][]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexes[cacheKey(m, "index", head.SHA)] = index
	s.searches[cacheKey(m, "search", head.SHA)] = search
	s.heads[cacheKey(m, "head")] = head
	return nil
}

func (s *memStore) KeepCommit(_ context.Context, m *Marketplace, head marketplaceHead, index []indexedSkill) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads[cacheKey(m, "head")] = head
	paths := make([]string, len(index))
	for i, skill := range index {
		paths[i] = skill.Path
	}
	s.kept = append(s.kept, paths)
	return nil
}

func (s *memStore) GetSkill(_ context.Context, m *Marketplace, sha, path string) (skillContent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	skill, ok := s.skills[cacheKey(m, "skill", sha, path)]
	return skill, ok, nil
}

func (s *memStore) SetSkill(_ context.Context, m *Marketplace, sha, path string, skill skillContent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.skills[cacheKey(m, "skill", sha, path)] = skill
	return nil
}

// expire ages m's head past freshness and lets edit change it.
func (s *memStore) expire(m *Marketplace, edit func(*marketplaceHead)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.heads[cacheKey(m, "head")]
	h.SyncedAt = h.SyncedAt.Add(-time.Hour)
	edit(&h)
	s.heads[cacheKey(m, "head")] = h
}

// moveCommit makes the cached head and index of m those of commit sha.
func (s *memStore) moveCommit(m *Marketplace, sha string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.heads[cacheKey(m, "head")]
	s.indexes[cacheKey(m, "index", sha)] = s.indexes[cacheKey(m, "index", h.SHA)]
	s.searches[cacheKey(m, "search", sha)] = s.searches[cacheKey(m, "search", h.SHA)]
	h.SHA = sha
	s.heads[cacheKey(m, "head")] = h
}

func (s *memStore) GetFailure(_ context.Context, m *Marketplace) (crawlFailure, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.failures[cacheKey(m, "failure")]
	return f, ok, nil
}

func (s *memStore) SetFailure(_ context.Context, m *Marketplace, f crawlFailure) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures[cacheKey(m, "failure")] = f
	return nil
}

// fakeGitHub serves one repository at testSHA. refTag and treeTag are the
// ETags it answers with; a read that sends the current one gets a 304.
type fakeGitHub struct {
	mu       sync.Mutex
	tree     []ghclient.TreeEntry
	files    map[string]string
	refErr   error
	fetchErr error
	// failOnce fails the first fetch of a path with its error.
	failOnce map[string]error
	refTag   string
	treeTag  string
	refs     []string
	trees    int
	fetched  []string
}

func (g *fakeGitHub) ResolveRef(_ context.Context, _, _, _, ref, etag string) (string, string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refs = append(g.refs, ref)
	if g.refErr != nil {
		return "", "", g.refErr
	}
	if etag != "" && etag == g.refTag {
		return "", "", ghclient.ErrNotModified
	}
	return testSHA, g.refTag, nil
}

func (g *fakeGitHub) GetTree(_ context.Context, _, _, _, sha, etag string) ([]ghclient.TreeEntry, string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.trees++
	if sha != testSHA {
		return nil, "", ghclient.ErrNotFound
	}
	if etag != "" && etag == g.treeTag {
		return nil, "", ghclient.ErrNotModified
	}
	return g.tree, g.treeTag, nil
}

func (g *fakeGitHub) GetRawContent(_ context.Context, _, _, _, ref, path string, maxBytes int64) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fetched = append(g.fetched, path)
	if ref != testSHA {
		return nil, ghclient.ErrNotFound
	}
	if g.fetchErr != nil {
		return nil, g.fetchErr
	}
	if err, ok := g.failOnce[path]; ok {
		delete(g.failOnce, path)
		return nil, err
	}
	content, ok := g.files[path]
	if !ok {
		return nil, ghclient.ErrNotFound
	}
	if int64(len(content)) > maxBytes {
		return nil, ghclient.ErrTooLarge
	}
	return []byte(content), nil
}

func (g *fakeGitHub) fetchedPaths() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.fetched...)
}

// blob is a tree entry for a file with content.
func blob(path, content string) ghclient.TreeEntry {
	return ghclient.TreeEntry{Path: path, Type: "blob", Size: int64(len(content))}
}

func skillMD(name, description, body string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n" + body
}

// repo builds a fakeGitHub from path -> content.
func repo(files map[string]string) *fakeGitHub {
	g := &fakeGitHub{files: files}
	for p, c := range files {
		g.tree = append(g.tree, blob(p, c))
	}
	return g
}

var testLimits = Limits{SkillsPerMarketplace: 100, FilesPerSkill: 10, BytesPerFile: 1 << 10}
