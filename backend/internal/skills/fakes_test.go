package skills

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"slices"
	"sort"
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

func (f fakeRegistry) All() []*Marketplace {
	var tenants []string
	for t := range f {
		tenants = append(tenants, t)
	}
	sort.Strings(tenants)
	var out []*Marketplace
	for _, t := range tenants {
		out = append(out, f[t]...)
	}
	return out
}

// memStore is an in-memory skillStore keyed like the Redis cache. It counts
// summaries and blob reads, and refreshed records the skill paths of each
// Refresh.
type memStore struct {
	mu         sync.Mutex
	heads      map[string]marketplaceHead
	summaries  map[string][]SkillSummary
	bodies     map[string][]string
	manifests  map[string]skillManifest
	blobs      map[string]string
	failures   map[string]crawlFailure
	dropped    map[string]bool
	locks      map[string]bool
	epochs     map[string]bool
	given      map[string]bool
	refreshed  [][]string
	superseded []string
	indexReads int
	blobReads  int
}

func newMemStore() *memStore {
	return &memStore{
		heads: map[string]marketplaceHead{}, summaries: map[string][]SkillSummary{}, bodies: map[string][]string{},
		manifests: map[string]skillManifest{}, blobs: map[string]string{}, failures: map[string]crawlFailure{}, dropped: map[string]bool{},
		locks: map[string]bool{}, epochs: map[string]bool{}, given: map[string]bool{},
	}
}

// wipe drops every key, as a Redis restart without persistence does.
func (s *memStore) wipe() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.heads)
	clear(s.summaries)
	clear(s.bodies)
	clear(s.manifests)
	clear(s.blobs)
	clear(s.epochs)
}

func (s *memStore) GetHead(_ context.Context, m *Marketplace) (marketplaceHead, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.heads[cacheKey(m, "head")]
	return h, ok, nil
}

func (s *memStore) SetHead(_ context.Context, m *Marketplace, head marketplaceHead) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads[cacheKey(m, "head")] = head
	delete(s.dropped, cacheKey(m, "dropped"))
	return nil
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

func (s *memStore) SetCommit(ctx context.Context, m *Marketplace, head marketplaceHead, summaries []SkillSummary, bodies []string, manifests []skillManifest) error {
	s.mu.Lock()
	s.summaries[cacheKey(m, "summaries", head.SHA)] = summaries
	s.bodies[cacheKey(m, "bodies", head.SHA)] = bodies
	for i, man := range manifests {
		s.manifests[cacheKey(m, "skill", head.SHA, summaries[i].Path)] = man
	}
	s.mu.Unlock()
	return s.SetHead(ctx, m, head)
}

func (s *memStore) Refresh(_ context.Context, _ *Marketplace, _ string, paths []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshed = append(s.refreshed, paths)
	return nil
}

func (s *memStore) Supersede(_ context.Context, m *Marketplace, sha string, paths []string, keep map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range paths {
		for _, f := range s.manifests[cacheKey(m, "skill", sha, p)].Files {
			if !keep[f.SHA] {
				s.superseded = append(s.superseded, f.SHA)
			}
		}
	}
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

func (s *memStore) HasBlobs(_ context.Context, tenantID string, shas []string) ([]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, len(shas))
	for i, sha := range shas {
		_, out[i] = s.blobs[tenantKey(tenantID, "blob", sha)]
	}
	return out, nil
}

func (s *memStore) GetBlobs(_ context.Context, tenantID string, files []manifestFile) ([]string, []bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blobReads++
	contents := make([]string, len(files))
	found := make([]bool, len(files))
	for i, f := range files {
		contents[i], found[i] = s.blobs[tenantKey(tenantID, "blob", f.SHA)]
	}
	return contents, found, nil
}

func (s *memStore) SetBlobs(_ context.Context, tenantID string, blobs map[string][]byte, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sha, data := range blobs {
		s.blobs[tenantKey(tenantID, "blob", sha)] = string(data)
	}
	return nil
}

func (s *memStore) Lock(_ context.Context, m *Marketplace, sha string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := cacheKey(m, "lock", sha)
	if s.locks[key] {
		return false, nil
	}
	s.locks[key] = true
	return true, nil
}

func (s *memStore) Unlock(_ context.Context, m *Marketplace, sha string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.locks, cacheKey(m, "lock", sha))
	return nil
}

func (s *memStore) MarkEpoch(_ context.Context, tenantID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epochs[tenantID] {
		return false, nil
	}
	s.epochs[tenantID] = true
	return true, nil
}

func (s *memStore) RecordAgentBlobs(_ context.Context, tenantID, agent string, shas []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sha := range shas {
		s.given[tenantKey(tenantID, "agent", agent, sha)] = true
	}
	return nil
}

func (s *memStore) AgentHasBlobs(_ context.Context, tenantID, agent string, shas []string) ([]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, len(shas))
	for i, sha := range shas {
		out[i] = s.given[tenantKey(tenantID, "agent", agent, sha)]
	}
	return out, nil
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

// fakeGitHub serves one repository at testSHA. refTag is the ETag it answers
// the ref with; a read that sends it gets a 304.
type fakeGitHub struct {
	mu       sync.Mutex
	tree     []ghclient.TreeEntry
	files    map[string]string
	refErr   error
	fetchErr error
	// failOnce fails the first blob read of a path with its error.
	failOnce map[string]error
	refTag   string
	refs     []string
	trees    int
	tarballs int
	// fetched holds the path of each blob read.
	fetched []string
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

func (g *fakeGitHub) GetTree(_ context.Context, _, _, _, sha, _ string) ([]ghclient.TreeEntry, string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.trees++
	if sha != testSHA {
		return nil, "", ghclient.ErrNotFound
	}
	return g.tree, "", nil
}

func (g *fakeGitHub) GetBlob(_ context.Context, _, _, _, sha string, maxBytes int64) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fetchErr != nil {
		return nil, g.fetchErr
	}
	for p, content := range g.files {
		if blobSHA(content) != sha {
			continue
		}
		g.fetched = append(g.fetched, p)
		if err, ok := g.failOnce[p]; ok {
			delete(g.failOnce, p)
			return nil, err
		}
		if int64(len(content)) > maxBytes {
			return nil, ghclient.ErrTooLarge
		}
		return []byte(content), nil
	}
	return nil, ghclient.ErrNotFound
}

func (g *fakeGitHub) GetTarball(_ context.Context, _, _, _, ref string, read func(io.Reader) error) error {
	g.mu.Lock()
	g.tarballs++
	if ref != testSHA {
		g.mu.Unlock()
		return ghclient.ErrNotFound
	}
	if g.fetchErr != nil {
		g.mu.Unlock()
		return g.fetchErr
	}
	entries := map[string]string{}
	for p, c := range g.files {
		entries["example-org-skills-0123456/"+p] = c
	}
	g.mu.Unlock()
	return read(tarball(entries, nil))
}

func (g *fakeGitHub) fetchedPaths() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.fetched...)
}

// tarball is a gzipped tar of regular files by name, after the extra headers.
func tarball(files map[string]string, extra []*tar.Header) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		zw := gzip.NewWriter(pw)
		tw := tar.NewWriter(zw)
		names := make([]string, 0, len(files))
		for n := range files {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, h := range extra {
			_ = tw.WriteHeader(h)
		}
		for _, n := range names {
			_ = tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(files[n])), Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte(files[n]))
		}
		_ = tw.Close()
		_ = zw.Close()
		_ = pw.Close()
	}()
	return pr
}

// blob is a tree entry for a file with content.
func blob(path, content string) ghclient.TreeEntry {
	return ghclient.TreeEntry{Path: path, Type: "blob", Size: int64(len(content)), SHA: blobSHA(content)}
}

// blobSHA is the Git object ID of content.
func blobSHA(content string) string {
	return gitBlobSHA([]byte(content))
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
