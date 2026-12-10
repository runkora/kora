package skills

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"strconv"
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
// summaries and bodies reads, kept records the skill paths of each
// KeepCommit, and blobs are keyed by blob SHA as in Redis.
type memStore struct {
	mu         sync.Mutex
	heads      map[string]marketplaceHead
	summaries  map[string][]SkillSummary
	bodies     map[string][]string
	manifests  map[string]skillManifest
	blobs      map[string]string
	failures   map[string]crawlFailure
	dropped    map[string]bool
	kept       [][]string
	indexReads int
	blobReads  int
	// full and bundleFull make every commit's browsed or bundled budget spent.
	full       bool
	bundleFull bool
	// bundled holds the blob keys written against the bundle budget.
	bundled []string
	// expired holds the blob SHAs of each ExpireBlobs call.
	expired []string
}

func newMemStore() *memStore {
	return &memStore{
		heads: map[string]marketplaceHead{}, summaries: map[string][]SkillSummary{}, bodies: map[string][]string{},
		manifests: map[string]skillManifest{}, blobs: map[string]string{}, failures: map[string]crawlFailure{}, dropped: map[string]bool{},
	}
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

func (s *memStore) GetHead(_ context.Context, m *Marketplace) (marketplaceHead, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.heads[cacheKey(m, "head")]
	return h, ok, nil
}

func (s *memStore) GetCatalog(_ context.Context, m *Marketplace, sha string) (*catalog, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexReads++
	summaries, ok := s.summaries[cacheKey(m, "summaries", sha)]
	if !ok {
		return nil, false, nil
	}
	return newCatalog(summaries, s.bodies[cacheKey(m, "bodies", sha)]), true, nil
}

func (s *memStore) SetCrawl(_ context.Context, m *Marketplace, head marketplaceHead, summaries []SkillSummary, bodies []string, manifests []skillManifest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.summaries[cacheKey(m, "summaries", head.SHA)] = summaries
	s.bodies[cacheKey(m, "bodies", head.SHA)] = bodies
	for i, man := range manifests {
		s.manifests[cacheKey(m, "skill", head.SHA, summaries[i].Path)] = man
	}
	s.heads[cacheKey(m, "head")] = head
	delete(s.dropped, cacheKey(m, "dropped"))
	return nil
}

func (s *memStore) KeepCommit(_ context.Context, m *Marketplace, head marketplaceHead, paths []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads[cacheKey(m, "head")] = head
	delete(s.dropped, cacheKey(m, "dropped"))
	s.kept = append(s.kept, paths)
	return nil
}

func (s *memStore) GetManifests(_ context.Context, m *Marketplace, sha string, paths []string) ([]*skillManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*skillManifest, len(paths))
	for i, p := range paths {
		if man, ok := s.manifests[cacheKey(m, "skill", sha, p)]; ok {
			out[i] = &man
		}
	}
	return out, nil
}

func (s *memStore) GetBlobs(_ context.Context, m *Marketplace, files []manifestFile) ([]string, []bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blobReads++
	contents := make([]string, len(files))
	found := make([]bool, len(files))
	for i, f := range files {
		contents[i], found[i] = s.blobs[cacheKey(m, "blob", f.SHA)]
	}
	return contents, found, nil
}

func (s *memStore) SetBlob(_ context.Context, m *Marketplace, _ string, f manifestFile, content string, bundled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := cacheKey(m, "blob", f.SHA)
	if _, ok := s.blobs[key]; ok || (bundled && s.bundleFull) || (!bundled && s.full) {
		return nil
	}
	s.blobs[key] = content
	if bundled {
		s.bundled = append(s.bundled, key)
	}
	return nil
}

func (s *memStore) ExpireBlobs(_ context.Context, _ *Marketplace, shas []string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expired = append(s.expired, shas...)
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

// moveCommit makes the cached head, summaries and manifests of m those of commit sha.
func (s *memStore) moveCommit(m *Marketplace, sha string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.heads[cacheKey(m, "head")]
	s.summaries[cacheKey(m, "summaries", sha)] = s.summaries[cacheKey(m, "summaries", h.SHA)]
	s.bodies[cacheKey(m, "bodies", sha)] = s.bodies[cacheKey(m, "bodies", h.SHA)]
	for _, skill := range s.summaries[cacheKey(m, "summaries", h.SHA)] {
		if man, ok := s.manifests[cacheKey(m, "skill", h.SHA, skill.Path)]; ok {
			s.manifests[cacheKey(m, "skill", sha, skill.Path)] = man
		}
	}
	h.SHA = sha
	s.heads[cacheKey(m, "head")] = h
}

func (s *memStore) DropHead(_ context.Context, m *Marketplace, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.heads, cacheKey(m, "head"))
	s.dropped[cacheKey(m, "dropped")] = true
	return nil
}

func (s *memStore) Dropped(_ context.Context, m *Marketplace) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped[cacheKey(m, "dropped")], nil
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
	return ghclient.TreeEntry{Path: path, Type: "blob", Size: int64(len(content)), SHA: blobSHA(content)}
}

// blobSHA is the Git object ID of content.
func blobSHA(content string) string {
	sum := sha1.Sum([]byte("blob " + strconv.Itoa(len(content)) + "\x00" + content))
	return hex.EncodeToString(sum[:])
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
