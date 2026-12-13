package skills

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func crawlNames(l skillList) []string {
	var out []string
	for _, s := range l.Skills {
		out = append(out, s.Path+"="+s.Name)
	}
	return out
}

// crawl reads g into a new store for the tenant "example".
func crawl(t *testing.T, g githubReader, limits Limits) (skillList, error) {
	t.Helper()
	return NewCrawler(g, limits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, newMemStore(), 0)
}

// A crawl reads the tree and every file of every skill at the commit, stores
// them under the tenant by blob SHA, and returns the skills in path order,
// each file list starting with SKILL.md.
func TestCrawl(t *testing.T) {
	g := repo(map[string]string{
		"SKILL.md":                    skillMD("root", "at the root", ""),
		"skills/pdf/SKILL.md":         skillMD("pdf", "Read PDFs.", "Use pypdf."),
		"skills/pdf/reference.md":     "ref",
		"skills/pdf/scripts/run.py":   "print()",
		"skills/pdf/logo.png":         "\x89PNG",
		"skills/Alpha/SKILL.md":       skillMD("Alpha", "First.", ""),
		"other/pdf/SKILL.md":          skillMD("pdf", "Same name, other folder.", ""),
		"skills/broken/SKILL.md":      "no frontmatter",
		"skills/pdf/nested/SKILL.md":  skillMD("nested", "Inside pdf.", ""),
		"skills/pdf/nested/notes.txt": "nested notes",
		"README.md":                   "not a skill file",
	})
	m := testMarketplace(t, "example", "team-skills")
	m.Ref = "main"
	store := newMemStore()

	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), m, testSHA, store, 0)
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	if list.SHA != testSHA || list.SkillCount != len(list.Skills) {
		t.Errorf("SHA %q count %d, want the commit and the skill count", list.SHA, list.SkillCount)
	}
	if want := []string{"other/pdf=pdf", "skills/Alpha=Alpha", "skills/pdf=pdf", "skills/pdf/nested=nested"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
	pdf := list.Skills[slices.IndexFunc(list.Skills, func(s skillRecord) bool { return s.Path == "skills/pdf" })]
	want := []SkillFileInfo{{Path: skillFileName, Size: int64(len(g.files["skills/pdf/SKILL.md"]))}, {Path: "reference.md", Size: 3}, {Path: "scripts/run.py", Size: 7}}
	if !slices.Equal(infos(pdf.Files), want) {
		t.Errorf("pdf files = %v, want SKILL.md then text files relative to the folder, nested skill's files excluded", pdf.Files)
	}
	if pdf.Files[1].SHA != blobSHA("ref") || pdf.Files[2].SHA != blobSHA("print()") {
		t.Errorf("pdf files = %v, want each file's blob SHA from the tree", pdf.Files)
	}
	if !strings.Contains(pdf.Content, "Use pypdf.") {
		t.Errorf("content = %q, want the full SKILL.md", pdf.Content)
	}
	if got, ok := store.blobs[tenantKey("example", "blob", blobSHA("print()"))]; !ok || got != "print()" {
		t.Errorf("stored run.py = %q, %v, want it under the tenant's blob key", got, ok)
	}
	if slices.Contains(g.fetchedPaths(), "README.md") || slices.Contains(g.fetchedPaths(), "skills/pdf/logo.png") {
		t.Errorf("fetched %v, want only skill files", g.fetchedPaths())
	}
}

// A crawl reads only the files the tenant lacks: a second commit that changes
// one file reads that one.
func TestCrawl_ReadsMissingBlobsOnly(t *testing.T) {
	files := map[string]string{"a/SKILL.md": skillMD("a", "A.", ""), "a/one.md": "1", "a/two.md": "2"}
	g := repo(files)
	m := testMarketplace(t, "example", "m")
	store := newMemStore()
	c := NewCrawler(g, testLimits, discard())
	if _, err := c.Crawl(context.Background(), m, testSHA, store, 0); err != nil {
		t.Fatal(err)
	}
	if got := len(g.fetchedPaths()); got != 3 {
		t.Fatalf("first crawl read %d files, want 3", got)
	}
	files["a/two.md"] = "changed"
	next := repo(files)
	list, err := NewCrawler(next, testLimits, discard()).Crawl(context.Background(), m, testSHA, store, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a/two.md"}; !slices.Equal(next.fetchedPaths(), want) {
		t.Errorf("second crawl read %v, want %v", next.fetchedPaths(), want)
	}
	if list.Skills[0].Content != files["a/SKILL.md"] {
		t.Errorf("content = %q, want SKILL.md read from the store", list.Skills[0].Content)
	}
}

// evictingBlobs answers HasBlobs from the store and loses the evict blobs
// before GetBlobs, as Redis can between the two reads.
type evictingBlobs struct {
	*memStore
	evict map[string]bool
}

func (e evictingBlobs) GetBlobs(ctx context.Context, tenantID string, files []manifestFile) ([]string, []bool, error) {
	contents, found, err := e.memStore.GetBlobs(ctx, tenantID, files)
	for i, f := range files {
		if e.evict[f.SHA] {
			contents[i], found[i] = "", false
		}
	}
	return contents, found, err
}

// A held SKILL.md evicted between the check and the read is read again by its
// SHA, and its skill stays.
func TestCrawl_RereadsAnEvictedSkillMD(t *testing.T) {
	files := map[string]string{"a/SKILL.md": skillMD("a", "A.", ""), "a/one.md": "1"}
	m := testMarketplace(t, "example", "m")
	store := newMemStore()
	if _, err := NewCrawler(repo(files), testLimits, discard()).Crawl(context.Background(), m, testSHA, store, 0); err != nil {
		t.Fatal(err)
	}
	next := repo(files)
	blobs := evictingBlobs{memStore: store, evict: map[string]bool{blobSHA(files["a/SKILL.md"]): true}}
	list, err := NewCrawler(next, testLimits, discard()).Crawl(context.Background(), m, testSHA, blobs, 0)
	if err != nil || len(list.Skills) != 1 || list.Skills[0].Content != files["a/SKILL.md"] {
		t.Fatalf("crawl = %+v, %v, want the skill with its SKILL.md", list.Skills, err)
	}
	if want := []string{"a/SKILL.md"}; !slices.Equal(next.fetchedPaths(), want) {
		t.Errorf("read %v, want %v", next.fetchedPaths(), want)
	}
}

// Another tenant's blobs never satisfy a crawl: each tenant reads its own.
func TestCrawl_TenantBlobsAreNotShared(t *testing.T) {
	g := repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", ""), "a/one.md": "1"})
	store := newMemStore()
	c := NewCrawler(g, testLimits, discard())
	if _, err := c.Crawl(context.Background(), testMarketplace(t, "tenant-a", "m"), testSHA, store, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Crawl(context.Background(), testMarketplace(t, "tenant-b", "m"), testSHA, store, 0); err != nil {
		t.Fatal(err)
	}
	if got := len(g.fetchedPaths()); got != 4 {
		t.Errorf("two tenants read %d files, want each to read both", got)
	}
}

// More missing files than maxBlobReads are read from one tarball.
func TestCrawl_ReadsATarballForManyFiles(t *testing.T) {
	files := map[string]string{"a/SKILL.md": skillMD("a", "A.", "")}
	for i := range maxBlobReads {
		files[fmt.Sprintf("a/f%02d.md", i)] = fmt.Sprint(i)
	}
	g := repo(files)
	store := newMemStore()
	limits := Limits{FilesPerSkill: 100}
	list, err := NewCrawler(g, limits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, store, 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.tarballs != 1 || len(g.fetchedPaths()) != 0 {
		t.Errorf("tarballs %d, blob reads %d, want one tarball and no blob reads", g.tarballs, len(g.fetchedPaths()))
	}
	if len(list.Skills) != 1 || len(list.Skills[0].Files) != maxBlobReads+1 || len(store.blobs) != maxBlobReads+1 {
		t.Errorf("skills %d, files %d, stored %d, want every file", len(list.Skills), len(list.Skills[0].Files), len(store.blobs))
	}
}

// tarGitHub serves a fixed archive in place of the repository's.
type tarGitHub struct {
	*fakeGitHub
	archive func() io.Reader
}

func (g tarGitHub) GetTarball(_ context.Context, _, _, _, _ string, read func(io.Reader) error) error {
	return read(g.archive())
}

// The tarball parser reads only regular entries at a wanted path below the
// top folder, with the tree's size and blob SHA. A traversal path, a link or
// an entry at the top level is never read. A wanted file the archive lacks,
// or holds with other content, as export-ignore, eol and export-subst
// attributes make it, is read by its SHA instead.
func TestCrawl_TarballParserLimits(t *testing.T) {
	files := map[string]string{"a/SKILL.md": skillMD("a", "A.", "")}
	for i := range maxBlobReads {
		files[fmt.Sprintf("a/f%02d.md", i)] = fmt.Sprint(i)
	}
	entries := func(edit func(map[string]string)) map[string]string {
		out := map[string]string{}
		for p, c := range files {
			out["top/"+p] = c
		}
		edit(out)
		return out
	}
	for name, tc := range map[string]struct {
		archive func() io.Reader
		reads   int
		wantErr error
	}{
		"valid with hostile extras": {archive: func() io.Reader {
			return tarball(entries(func(e map[string]string) {
				e["top/../a/f00.md"] = "evil"
				e["a/f01.md"] = "no top folder"
				e["top/a/unlisted.md"] = "not in the tree"
			}), []*tar.Header{
				{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": testSHA}},
				{Name: "top/a/f02.md", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
				{Name: "top/a/f04.md", Typeflag: tar.TypeLink, Linkname: "top/a/f05.md"},
				{Name: "top/a/f06.md", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3},
			})
		}},
		"missing file": {archive: func() io.Reader {
			return tarball(entries(func(e map[string]string) { delete(e, "top/a/f03.md") }), nil)
		}, reads: 1},
		"oversized entry": {archive: func() io.Reader {
			return tarball(entries(func(e map[string]string) { e["top/a/f03.md"] = "far longer than the tree says" }), nil)
		}, reads: 1},
		"content mismatch": {archive: func() io.Reader {
			return tarball(entries(func(e map[string]string) { e["top/a/f03.md"] = "x" }), nil)
		}, reads: 1},
		"not gzip": {archive: func() io.Reader { return strings.NewReader("plain") }, wantErr: io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			g := tarGitHub{fakeGitHub: repo(files), archive: tc.archive}
			store := newMemStore()
			list, err := NewCrawler(g, Limits{FilesPerSkill: 100}, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, store, 0)
			if tc.wantErr == nil {
				if err != nil || len(list.Skills) != 1 || store.blobs[tenantKey("example", "blob", blobSHA("3"))] != "3" || len(g.fetchedPaths()) != tc.reads {
					t.Fatalf("Crawl = %v, %v after %d blob reads, want every file, %d read by SHA", list.Skills, err, len(g.fetchedPaths()), tc.reads)
				}
				for key, v := range store.blobs {
					if v == "evil" || v == "no top folder" || v == "not in the tree" {
						t.Errorf("stored %s = %q from a hostile entry", key, v)
					}
				}
				return
			}
			if err == nil || (!errors.Is(err, tc.wantErr) && tc.wantErr != io.ErrUnexpectedEOF) {
				t.Errorf("Crawl = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// The archive bounds count only the skill files a crawl wants: entries outside
// the skill folders never trip them, a stream past archiveCeiling times
// ArchiveBytes is abandoned, and wanted files past ArchiveBytes are too. The
// files an abandoned archive did not yield are read one by one, up to
// FallbackReads; past it the crawl fails without reading them.
func TestCrawl_ArchiveBounds(t *testing.T) {
	files := map[string]string{"a/SKILL.md": skillMD("a", "A.", "")}
	for i := range maxBlobReads {
		files[fmt.Sprintf("a/f%02d.md", i)] = fmt.Sprint(i)
	}
	valid := map[string]string{}
	for p, c := range files {
		valid["top/"+p] = c
	}
	// 1 GiB of zeros outside the skill folders gzips to about 1 MiB.
	bomb := func() io.Reader {
		pr, pw := io.Pipe()
		go func() {
			zw := gzip.NewWriter(pw)
			tw := tar.NewWriter(zw)
			_ = tw.WriteHeader(&tar.Header{Name: "top/zeros", Typeflag: tar.TypeReg, Size: 1 << 30})
			zero := make([]byte, 1<<20)
			for range 1 << 10 {
				if _, err := tw.Write(zero); err != nil {
					break
				}
			}
			_ = pw.CloseWithError(errors.New("abandoned"))
		}()
		return pr
	}
	padding := func() io.Reader {
		extra := make([]*tar.Header, maxArchiveEntries+1)
		for i := range extra {
			extra[i] = &tar.Header{Name: fmt.Sprintf("top/pad/%d", i), Typeflag: tar.TypeReg}
		}
		return tarball(valid, extra)
	}
	// Empty entries outside the skill folders, past the cap on every entry.
	flood := func() io.Reader {
		extra := make([]*tar.Header, maxArchiveEntries*archiveCeiling+1)
		for i := range extra {
			extra[i] = &tar.Header{Name: "top/pad", Typeflag: tar.TypeReg}
		}
		return tarball(valid, extra)
	}
	for _, tc := range []struct {
		name          string
		archive       func() io.Reader
		archiveBytes  int64
		fallbackReads int
		reads         int
		wantErr       error
	}{
		{name: "padding past the entry bound", archive: padding, archiveBytes: 64 << 20, fallbackReads: 100},
		{name: "entry flood with no byte bound", archive: flood, fallbackReads: 100, reads: maxBlobReads + 1},
		{name: "decompression bomb", archive: bomb, archiveBytes: 1 << 20, fallbackReads: 100, reads: maxBlobReads + 1},
		{name: "skill files past ArchiveBytes", archive: func() io.Reader { return tarball(valid, nil) }, archiveBytes: 1, fallbackReads: 100, reads: maxBlobReads + 1},
		{name: "fallback past FallbackReads", archive: bomb, archiveBytes: 1 << 20, fallbackReads: 10, wantErr: errArchiveLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := tarGitHub{fakeGitHub: repo(files), archive: tc.archive}
			limits := Limits{FilesPerSkill: 100, ArchiveBytes: tc.archiveBytes, FallbackReads: tc.fallbackReads}
			list, err := NewCrawler(g, limits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, newMemStore(), 0)
			if got := len(g.fetchedPaths()); got != tc.reads {
				t.Errorf("blob reads = %d, want %d", got, tc.reads)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("Crawl = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || len(list.Skills) != 1 || len(list.Skills[0].Files) != maxBlobReads+1 {
				t.Errorf("Crawl = %v, %v, want every file", list.Skills, err)
			}
		})
	}
}

// slowTreeGitHub holds every tree read of the repository "slow" until release.
type slowTreeGitHub struct {
	*fakeGitHub
	entered, release chan struct{}
}

func (g slowTreeGitHub) GetTree(ctx context.Context, token, owner, repo, sha, etag string) ([]ghclient.TreeEntry, string, error) {
	if repo == "slow" {
		g.entered <- struct{}{}
		select {
		case <-g.release:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	return g.fakeGitHub.GetTree(ctx, token, owner, repo, sha, etag)
}

// Replicas share a tenant budget. A second Marketplace must see the first
// publication before it spends any bytes, while another tenant runs freely.
func TestCrawl_TenantIngestAcrossReplicas(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	md := skillMD("a", "A.", "")
	g := slowTreeGitHub{fakeGitHub: repo(map[string]string{"a/SKILL.md": md}), entered: make(chan struct{}, 1), release: make(chan struct{})}
	slow := testMarketplace(t, "tenant-a", "slow")
	slow.Repo = "slow"
	fast := testMarketplace(t, "tenant-a", "fast")
	other := testMarketplace(t, "tenant-b", "other")
	store := newMemStore()
	waiting := make(chan struct{}, 1)
	store.lostLock = func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	}
	replica := func() *Service {
		return NewService(fakeRegistry{"tenant-a": {slow, fast}, "tenant-b": {other}}, store, NewCrawler(g, testLimits, discard()), time.Hour, int64(len(md)), discard())
	}
	start := func(s *Service, m *Marketplace) <-chan error {
		done := make(chan error, 1)
		go func() { _, err := s.serve(ctx, m); done <- err }()
		return done
	}
	first := start(replica(), slow)
	select {
	case <-g.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	secondSvc := replica()
	second := start(secondSvc, fast)
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := secondSvc.serve(ctx, other); err != nil {
		t.Error(err)
	}
	close(g.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; !errors.Is(err, errTenantBudget) {
		t.Errorf("second Marketplace = %v, want tenant budget rejection", err)
	}
}

// The stream ceiling holds with no archiveBytes and never overflows.
func TestStreamCeiling(t *testing.T) {
	for in, want := range map[int64]int64{0: maxArchiveStream, 1 << 20: archiveCeiling << 20, 1 << 62: maxArchiveStream} {
		if got := streamCeiling(in); got != want {
			t.Errorf("streamCeiling(%d) = %d, want %d", in, got, want)
		}
	}
}

// A commit whose files pass the tenant's budget is refused before any is read.
func TestCrawl_TenantBudget(t *testing.T) {
	g := repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", ""), "a/one.md": "1"})
	size := int64(len(g.files["a/SKILL.md"]) + 1)
	c := NewCrawler(g, testLimits, discard())
	m := testMarketplace(t, "example", "m")
	if _, err := c.Crawl(context.Background(), m, testSHA, newMemStore(), size-1); !errors.Is(err, errTenantBudget) || len(g.fetchedPaths()) != 0 {
		t.Errorf("over budget = %v after %d reads, want errTenantBudget and none", err, len(g.fetchedPaths()))
	}
	list, err := c.Crawl(context.Background(), m, testSHA, newMemStore(), size)
	if err != nil || list.Bytes != size {
		t.Errorf("within budget = %d bytes, %v, want %d", list.Bytes, err, size)
	}
}

// The default branch resolves as HEAD, and a stored ETag that still matches
// returns ErrNotModified.
func TestResolveCommit(t *testing.T) {
	g := repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", "")})
	g.refTag = `"r1"`
	c := NewCrawler(g, testLimits, discard())
	m := testMarketplace(t, "example", "m")
	sha, etag, err := c.ResolveCommit(context.Background(), m, "")
	if err != nil || sha != testSHA || etag != `"r1"` || !slices.Equal(g.refs, []string{"HEAD"}) {
		t.Errorf("ResolveCommit = %q, %q, %v, refs %v, want HEAD resolved", sha, etag, err, g.refs)
	}
	if _, _, err := c.ResolveCommit(context.Background(), m, etag); !errors.Is(err, ghclient.ErrNotModified) {
		t.Errorf("ResolveCommit with the current ETag = %v, want ErrNotModified", err)
	}
}

func TestCrawl_Limits(t *testing.T) {
	big := strings.Repeat("x", 2000)
	g := repo(map[string]string{
		"a/SKILL.md":   skillMD("a", "A.", ""),
		"a/one.md":     "1",
		"a/two.md":     "2",
		"a/three.md":   "3",
		"a/huge.md":    big,
		"b/SKILL.md":   skillMD("b", "B.", ""),
		"c/SKILL.md":   skillMD("c", "C.", ""),
		"big/SKILL.md": skillMD("big", "Big.", big),
	})
	list, err := crawl(t, g, Limits{SkillsPerMarketplace: 2, FilesPerSkill: 2, BytesPerFile: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a=a", "b=b"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want the first two folders; big skipped for size", crawlNames(list))
	}
	if want := []string{skillFileName, "one.md", "three.md"}; !slices.Equal(paths(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want SKILL.md and two, huge.md skipped for size", list.Skills[0].Files)
	}
	if slices.Contains(g.fetchedPaths(), "big/SKILL.md") {
		t.Error("an oversized SKILL.md was fetched")
	}
}

// The SKILL.md budget skips a skill, in path order, that would pass it and
// keeps any later one that fits. A zero limit is no cap.
func TestCrawl_SkillMdBudgetAndNoCap(t *testing.T) {
	g := repo(map[string]string{
		"a/SKILL.md": skillMD("a", "A.", strings.Repeat("x", 100)),
		"b/SKILL.md": skillMD("b", "B.", strings.Repeat("x", 100)),
		"c/SKILL.md": skillMD("c", "C.", ""),
		"a/one.md":   "1",
		"a/two.md":   "2",
	})
	budget := int64(len(g.files["a/SKILL.md"]) + len(g.files["c/SKILL.md"]))
	list, err := crawl(t, g, Limits{SkillMdBytesPerMarketplace: budget})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a=a", "c=c"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v: b passes the budget, c still fits", crawlNames(list), want)
	}
	if len(list.Skills[0].Files) != 3 {
		t.Errorf("files = %v, want SKILL.md and both with no file cap", list.Skills[0].Files)
	}
}

// A symbolic link is never read: its tree size is the link path.
func TestCrawl_SkipsSymlinks(t *testing.T) {
	g := repo(map[string]string{
		"real/SKILL.md": skillMD("real", "Real.", ""),
		"real/notes.md": "notes",
		"link/SKILL.md": skillMD("link", "Linked.", strings.Repeat("x", 500)),
		"real/alias.md": "target",
	})
	for i := range g.tree {
		switch g.tree[i].Path {
		case "link/SKILL.md", "real/alias.md":
			g.tree[i].Mode = ghclient.SymlinkMode
			g.tree[i].Size = 8
		}
	}
	var logs bytes.Buffer
	list, err := NewCrawler(g, testLimits, logging.NewLoggerWithOutput(&logs)).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, newMemStore(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"real=real"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
	if want := []string{skillFileName, "notes.md"}; !slices.Equal(paths(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want the symlinked file left out", list.Skills[0].Files)
	}
	if slices.Contains(g.fetchedPaths(), "link/SKILL.md") || !strings.Contains(logs.String(), "SKILL.md is a symbolic link") {
		t.Errorf("symlinked SKILL.md was fetched or not logged: %v", g.fetchedPaths())
	}
}

// A failed read fails the crawl, and the next crawl reads only what the
// failed one did not store.
func TestCrawl_FailedReadFailsTheCrawl(t *testing.T) {
	g := repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", ""), "a/one.md": "1"})
	g.failOnce = map[string]error{"a/one.md": ghclient.ErrUnavailable}
	m := testMarketplace(t, "example", "m")
	store := newMemStore()
	c := NewCrawler(g, testLimits, discard())
	if _, err := c.Crawl(context.Background(), m, testSHA, store, 0); !errors.Is(err, ghclient.ErrUnavailable) {
		t.Fatalf("Crawl = %v, want ErrUnavailable", err)
	}
	if _, err := c.Crawl(context.Background(), m, testSHA, store, 0); err != nil {
		t.Fatal(err)
	}
	if count := len(g.fetchedPaths()); count > 3 {
		t.Errorf("fetches = %v, want the stored SKILL.md not read again", g.fetchedPaths())
	}
}

// A file below a skipped nested skill is dropped, never given to the parent.
func TestCrawl_SkippedNestedSkillKeepsItsFiles(t *testing.T) {
	g := repo(map[string]string{
		"skills/a/SKILL.md":   skillMD("a", "A.", ""),
		"skills/a/notes.md":   "a notes",
		"skills/a/b/SKILL.md": skillMD("b", "B.", ""),
		"skills/a/b/extra.md": "b extra",
	})
	limits := testLimits
	limits.SkillsPerMarketplace = 1
	list, err := crawl(t, g, limits)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"skills/a=a"}; !slices.Equal(crawlNames(list), want) {
		t.Fatalf("skills = %v, want %v", crawlNames(list), want)
	}
	if want := []string{skillFileName, "notes.md"}; !slices.Equal(paths(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want %v: b's file must not reach a", list.Skills[0].Files, want)
	}
}

// Content that is not UTF-8 text is left out: a SKILL.md skips its skill, a
// supporting file is dropped from the manifest. Neither is stored.
func TestCrawl_LeavesOutContentThatIsNotText(t *testing.T) {
	g := repo(map[string]string{
		"a/SKILL.md":   skillMD("a", "A.", ""),
		"a/data.json":  "\x00\x01",
		"a/notes.md":   "notes",
		"b/SKILL.md":   "---\nname: b\n\x00",
		"b/readme.txt": "b",
	})
	store := newMemStore()
	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, store, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a=a"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
	if want := []string{skillFileName, "notes.md"}; !slices.Equal(paths(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want %v", list.Skills[0].Files, want)
	}
	if _, ok := store.blobs[tenantKey("example", "blob", blobSHA("\x00\x01"))]; ok {
		t.Error("binary content was stored")
	}
}

// An outage aborts the crawl.
func TestCrawl_Errors(t *testing.T) {
	m := testMarketplace(t, "example", "m")
	g := repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", "")})
	g.fetchErr = ghclient.ErrUnavailable
	if _, err := crawl(t, g, testLimits); !errors.Is(err, ghclient.ErrUnavailable) {
		t.Errorf("Crawl = %v, want ErrUnavailable", err)
	}

	g = repo(nil)
	g.refErr = ghclient.ErrNotFound
	if _, _, err := NewCrawler(g, testLimits, discard()).ResolveCommit(context.Background(), m, ""); !errors.Is(err, ghclient.ErrNotFound) {
		t.Errorf("ResolveCommit = %v, want ErrNotFound", err)
	}

	noKey := &Marketplace{TenantID: "example", Marketplace: m.Marketplace}
	if _, err := NewCrawler(repo(nil), testLimits, discard()).Crawl(context.Background(), noKey, testSHA, newMemStore(), 0); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("Crawl without a key = %v, want ErrCredentialUnavailable", err)
	}
}

// A blob is read by SHA, and content that does not hash to it is refused.
func TestFetchBlob(t *testing.T) {
	g := repo(map[string]string{"skills/pdf/a.md": "a"})
	c := NewCrawler(g, testLimits, discard())
	m := testMarketplace(t, "example", "m")
	f := manifestFile{SkillFileInfo: SkillFileInfo{Path: "a.md", Size: 1}, SHA: blobSHA("a")}
	if got, err := c.FetchBlob(context.Background(), m, f); err != nil || string(got) != "a" {
		t.Errorf("FetchBlob = %q, %v", got, err)
	}
	g.files["skills/pdf/a.md"] = "b"
	if _, err := c.FetchBlob(context.Background(), m, manifestFile{SkillFileInfo: f.SkillFileInfo, SHA: blobSHA("b") + "0"}); !errors.Is(err, ghclient.ErrNotFound) {
		t.Errorf("FetchBlob of an unknown SHA = %v, want ErrNotFound", err)
	}
	g.fetchErr = ghclient.ErrUnavailable
	if _, err := c.FetchBlob(context.Background(), m, f); !errors.Is(err, ghclient.ErrUnavailable) {
		t.Errorf("FetchBlob during an outage = %v, want ErrUnavailable", err)
	}
}

// mismatchGitHub answers every blob read with other content.
type mismatchGitHub struct{ *fakeGitHub }

func (mismatchGitHub) GetBlob(context.Context, string, string, string, string, int64) ([]byte, error) {
	return []byte("x"), nil
}

func TestCrawl_RefusesABlobThatDoesNotMatchItsSHA(t *testing.T) {
	g := mismatchGitHub{repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", "")})}
	if _, err := crawl(t, g, testLimits); !errors.Is(err, errBlobMismatch) {
		t.Errorf("Crawl = %v, want errBlobMismatch", err)
	}
	f := manifestFile{SkillFileInfo: SkillFileInfo{Size: 1}, SHA: blobSHA("a")}
	if _, err := NewCrawler(g, testLimits, discard()).FetchBlob(context.Background(), testMarketplace(t, "example", "m"), f); !errors.Is(err, errBlobMismatch) {
		t.Errorf("FetchBlob = %v, want errBlobMismatch", err)
	}
}

// infos drops the blob SHAs of files.
func infos(files []manifestFile) []SkillFileInfo {
	out := make([]SkillFileInfo, len(files))
	for i, f := range files {
		out[i] = f.SkillFileInfo
	}
	return out
}

// paths lists the paths of files.
func paths(files []manifestFile) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Path
	}
	return out
}

func TestIsTextPath(t *testing.T) {
	for p, want := range map[string]bool{
		"a/notes.md": true, "a/run.PY": true, "a/LICENSE": true, "a/logo.png": false, "a/font.woff2": false, "a/archive.zip": false,
	} {
		if got := isTextPath(p); got != want {
			t.Errorf("isTextPath(%q) = %v, want %v", p, got, want)
		}
	}
}

// A skill kept under more than one skills root is returned once. The first
// folder in path order wins and the other copies are never fetched.
func TestCrawl_DedupesSkillsAcrossRoots(t *testing.T) {
	g := repo(map[string]string{
		".agents/skills/pdf/SKILL.md": skillMD("pdf", "From agents.", ""),
		".claude/skills/pdf/SKILL.md": skillMD("pdf", "From claude, differs.", "more"),
	})
	list, err := crawl(t, g, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".agents/skills/pdf=pdf"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
	if list.Skills[0].Description != "From agents." {
		t.Errorf("description = %q, want the .agents/skills copy", list.Skills[0].Description)
	}
	if want := []string{".agents/skills/pdf/SKILL.md"}; !slices.Equal(g.fetchedPaths(), want) {
		t.Errorf("fetched %v, want only %v", g.fetchedPaths(), want)
	}
}

func TestCrawl_DedupeSkillsRootAgainstDotFolder(t *testing.T) {
	g := repo(map[string]string{
		"skills/pdf/SKILL.md":         skillMD("pdf", "Plain.", ""),
		".claude/skills/pdf/SKILL.md": skillMD("pdf", "Claude.", ""),
		"other/pdf/SKILL.md":          skillMD("pdf", "Other.", ""),
	})
	list, err := crawl(t, g, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".claude/skills/pdf=pdf", "other/pdf=pdf"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
}

// A duplicate uses none of the skillsPerMarketplace budget.
func TestCrawl_DuplicatesDoNotCountTowardLimit(t *testing.T) {
	g := repo(map[string]string{
		".agents/skills/a/SKILL.md": skillMD("a", "A.", ""),
		".claude/skills/a/SKILL.md": skillMD("a", "A.", ""),
		"skills/b/SKILL.md":         skillMD("b", "B.", ""),
	})
	list, err := crawl(t, g, Limits{SkillsPerMarketplace: 2})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".agents/skills/a=a", "skills/b=b"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
}

// Only folders under a skills root are copies of one another, and a copy
// skipped for a limit leaves the skill to the next copy.
func TestCrawl_DedupeOnlyKeptCopiesUnderSkillsRoots(t *testing.T) {
	g := repo(map[string]string{
		"other/pdf/SKILL.md":          skillMD("pdf", "Other.", ""),
		"skills/other/pdf/SKILL.md":   skillMD("pdf", "Rooted.", ""),
		".agents/skills/big/SKILL.md": skillMD("big", "Big.", strings.Repeat("x", 200)),
		".claude/skills/big/SKILL.md": skillMD("big", "Small.", ""),
	})
	list, err := crawl(t, g, Limits{SkillMdBytesPerMarketplace: 150})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".claude/skills/big=big", "other/pdf=pdf", "skills/other/pdf=pdf"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
}
