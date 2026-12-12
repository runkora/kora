package skills

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/gitblob"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	skillFileName = "SKILL.md"
	// perCrawlFetches bounds the concurrent file reads of one crawl.
	perCrawlFetches = 10
)

// Limits caps what one Marketplace may cost a crawl. A zero limit is no cap.
type Limits struct {
	SkillsPerMarketplace       int
	FilesPerSkill              int
	BytesPerFile               int64
	SkillMdBytesPerMarketplace int64
	// ArchiveBytes bounds the skill files one crawl reads from a tarball. A
	// crawl whose archive passes it reads the rest of its files one by one.
	ArchiveBytes int64
	// FallbackReads bounds the files a crawl reads one by one after it
	// abandons an archive. A crawl with more left fails.
	FallbackReads int
}

// over reports whether n passes limit. A zero limit is no cap.
func over[T int | int64](n, limit T) bool {
	return limit > 0 && n > limit
}

// textExtensions are the supporting files fetched. Anything else is treated as
// binary and never downloaded.
var textExtensions = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".adoc": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".cfg": true, ".conf": true,
	".xml": true, ".csv": true, ".tsv": true, ".html": true, ".htm": true, ".css": true, ".scss": true,
	".sh": true, ".bash": true, ".zsh": true, ".ps1": true,
	".py": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true, ".jsx": true,
	".go": true, ".rb": true, ".rs": true, ".java": true, ".kt": true, ".swift": true, ".c": true, ".h": true,
	".cpp": true, ".hpp": true, ".cs": true, ".php": true, ".pl": true, ".lua": true, ".r": true, ".sql": true,
	".tf": true, ".hcl": true, ".j2": true, ".tmpl": true, ".tpl": true,
}

// textNames are extensionless files that are text.
var textNames = map[string]bool{"LICENSE": true, "Makefile": true, "Dockerfile": true, "README": true}

func isTextPath(p string) bool {
	base := path.Base(p)
	return textNames[base] || textExtensions[strings.ToLower(path.Ext(base))]
}

// githubReader is the GitHub client surface the crawler uses.
type githubReader interface {
	ResolveRef(ctx context.Context, token, owner, repo, ref, etag string) (string, string, error)
	GetTree(ctx context.Context, token, owner, repo, sha, etag string) ([]ghclient.TreeEntry, string, error)
	GetTarball(ctx context.Context, token, owner, repo, ref string, read func(io.Reader) error) error
	GetBlob(ctx context.Context, token, owner, repo, sha string, maxBytes int64) ([]byte, error)
}

// tenantBlobs is the store of the files one tenant holds, by Git blob SHA.
// The cache implements it.
type tenantBlobs interface {
	HasBlobs(ctx context.Context, tenantID string, shas []string) ([]bool, error)
	GetBlobs(ctx context.Context, tenantID string, files []manifestFile) ([]string, []bool, error)
	SetBlobs(ctx context.Context, tenantID string, blobs map[string][]byte, ttl time.Duration) error
}

// Crawler reads skills from a Marketplace repository.
type Crawler struct {
	github githubReader
	limits Limits
	logger logging.Logger
	// reads bounds the blob reads in flight across the process.
	reads *semaphore.Weighted
	// ingests bounds the crawls in flight across the process, so a Redis
	// that lost every tenant does not start one crawl per Marketplace at once.
	ingests *semaphore.Weighted
	// tenantIngests holds each tenant's own crawl bound, so one tenant's
	// crawls never hold every slot of ingests.
	tenantIngests sync.Map
}

const (
	// globalReads bounds the blob reads in flight on one replica.
	globalReads = 50
	// globalIngests bounds the crawls in flight on one replica.
	globalIngests = 4
	// tenantIngestSlots bounds one tenant's crawls in flight on one replica.
	tenantIngestSlots = 1
	// ingestTimeout bounds the work of a crawl that holds a slot.
	ingestTimeout = 2 * time.Minute
)

// NewCrawler returns a Crawler bounded by limits.
func NewCrawler(github githubReader, limits Limits, logger logging.Logger) *Crawler {
	return &Crawler{github: github, limits: limits, logger: logger, reads: semaphore.NewWeighted(globalReads), ingests: semaphore.NewWeighted(globalIngests)}
}

// slot waits for one of the tenant's crawl slots, then one of the process's,
// and returns a context that ends ingestTimeout later and the release of both.
func (c *Crawler) slot(ctx context.Context, tenantID string) (context.Context, func(), error) {
	v, _ := c.tenantIngests.LoadOrStore(tenantID, semaphore.NewWeighted(tenantIngestSlots))
	tenant := v.(*semaphore.Weighted)
	if err := tenant.Acquire(ctx, 1); err != nil {
		return nil, nil, err
	}
	if err := c.ingests.Acquire(ctx, 1); err != nil {
		tenant.Release(1)
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ingestTimeout)
	return ctx, func() {
		cancel()
		c.ingests.Release(1)
		tenant.Release(1)
	}, nil
}

const (
	// maxBlobReads is the most files a crawl reads one by one. More are read
	// from one tarball of the commit.
	maxBlobReads = 50
	// maxArchiveEntries bounds the tar entries one crawl reads. A crawl whose
	// archive passes it reads the rest of its files one by one.
	maxArchiveEntries = 100_000
	// archiveCeiling times ArchiveBytes bounds the whole decompressed tarball,
	// and times maxArchiveEntries every entry of it.
	archiveCeiling = 8
	// maxArchiveStream bounds the whole decompressed tarball whatever ArchiveBytes is.
	maxArchiveStream = 8 << 30
	// blobBatchBytes is how much content a crawl holds before it stores it.
	blobBatchBytes = 4 << 20
)

// Crawl reads the skills of commit sha: the tree, then every file of every
// skill that the tenant's blobs lack, from one tarball or by SHA, whichever
// takes fewer calls. It stores the files it reads and returns the skills in
// path order. A file that is not UTF-8 text is left out. A commit whose files
// pass budget bytes is refused before any is read; a zero budget is no cap.
func (c *Crawler) Crawl(ctx context.Context, m *Marketplace, sha string, blobs tenantBlobs, budget int64) (skillList, error) {
	token, err := m.Token(ctx)
	if err != nil {
		return skillList{}, err
	}
	ctx, release, err := c.slot(ctx, m.TenantID)
	if err != nil {
		return skillList{}, err
	}
	defer release()
	tree, _, err := c.github.GetTree(ctx, token, m.Owner, m.Repo, sha, "")
	if err != nil {
		return skillList{}, fmt.Errorf("read tree of %s/%s@%s: %w", m.Owner, m.Repo, sha, err)
	}
	folders := c.skillFolders(ctx, m, tree)
	want := map[string]manifestFile{}
	for _, f := range folders {
		for _, file := range append([]manifestFile{f.skill}, f.files...) {
			want[path.Join(f.path, file.Path)] = file
		}
	}
	size := commitBytes(want)
	if over(size, budget) {
		return skillList{}, fmt.Errorf("%s/%s@%s holds %d bytes, %d left: %w", m.Owner, m.Repo, sha, size, budget, errTenantBudget)
	}
	read, err := c.readMissing(ctx, token, m, sha, want, blobs)
	if err != nil {
		return skillList{}, err
	}
	if err := c.readHeldSkillMDs(ctx, token, m, folders, read, blobs); err != nil {
		return skillList{}, err
	}
	skills := c.records(ctx, m, folders, read)
	now := time.Now().UTC()
	return skillList{
		marketplaceHead: marketplaceHead{
			Source: m.source(), SHA: sha, SyncedAt: now.Truncate(time.Second), CrawledAt: now,
			Limits: c.limits, SkillCount: len(skills), Bytes: size,
		},
		Skills: skills,
	}, nil
}

// commitBytes is the size of the distinct blobs of want.
func commitBytes(want map[string]manifestFile) int64 {
	sizes := map[string]int64{}
	for _, f := range want {
		sizes[f.SHA] = f.Size
	}
	var n int64
	for _, s := range sizes {
		n += s
	}
	return n
}

// Reusable reports whether the crawl of an unchanged commit can be kept: it
// was read with the current limits.
func (c *Crawler) Reusable(head marketplaceHead) bool {
	return head.Limits == c.limits
}

// crawlRead is what a crawl read from GitHub: the SKILL.md files by blob SHA,
// and the SHAs of files that are not text.
type crawlRead struct {
	skillMDs map[string]string
	notText  map[string]bool
}

// readHeldSkillMDs adds to read each SKILL.md of folders the tenant already
// held, in one read. One Redis evicted since the crawl checked is read again
// from GitHub by its SHA and stored.
func (c *Crawler) readHeldSkillMDs(ctx context.Context, token string, m *Marketplace, folders []skillFolder, read crawlRead, blobs tenantBlobs) error {
	var held []manifestFile
	for _, f := range folders {
		if _, ok := read.skillMDs[f.skill.SHA]; !ok && !read.notText[f.skill.SHA] {
			held = append(held, f.skill)
		}
	}
	contents, found, err := blobs.GetBlobs(ctx, m.TenantID, held)
	if err != nil {
		return err
	}
	evicted := map[string]manifestFile{}
	for i, f := range held {
		if found[i] {
			read.skillMDs[f.SHA] = contents[i]
		} else {
			evicted[f.SHA] = f
		}
	}
	if len(evicted) == 0 {
		return nil
	}
	if over(len(evicted), c.limits.FallbackReads) {
		return fmt.Errorf("%w: %d evicted SKILL.md files, over fallbackReads (%d)", errArchiveLimit, len(evicted), c.limits.FallbackReads)
	}
	var mu sync.Mutex
	stored := map[string][]byte{}
	err = c.readBlobs(ctx, token, m, evicted, func(f manifestFile, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if !utf8.Valid(data) || slices.Contains(data, 0) {
			read.notText[f.SHA] = true
			return nil
		}
		read.skillMDs[f.SHA], stored[f.SHA] = string(data), data
		return nil
	})
	if err != nil {
		return err
	}
	return blobs.SetBlobs(ctx, m.TenantID, stored, pendingTTL)
}

// records parses the SKILL.md of each folder into a skill whose files leave
// out the ones that are not text.
func (c *Crawler) records(ctx context.Context, m *Marketplace, folders []skillFolder, read crawlRead) []skillRecord {
	var skills []skillRecord
	for _, f := range folders {
		raw, ok := read.skillMDs[f.skill.SHA]
		if !ok {
			c.skip(ctx, m, f.path, "SKILL.md is not UTF-8 text or could not be read")
			continue
		}
		fm, err := parseSkillFrontmatter(raw)
		if err != nil {
			c.skip(ctx, m, f.path, err.Error())
			continue
		}
		files := []manifestFile{f.skill}
		for _, file := range f.files {
			if !read.notText[file.SHA] {
				files = append(files, file)
			}
		}
		skills = append(skills, skillRecord{
			Path: f.path, Name: fm.Name, Title: fm.Title, Description: fm.Description,
			Version: fm.Version, Tags: fm.Tags, Tools: fm.Tools, ManualOnly: fm.ManualOnly,
			Content: raw, BodyStart: fm.BodyStart, Files: files,
		})
	}
	return skills
}

// missingFiles returns one file of want for each blob SHA the tenant does not hold.
func missingFiles(ctx context.Context, m *Marketplace, want map[string]manifestFile, blobs tenantBlobs) (map[string]manifestFile, error) {
	bySHA := map[string]manifestFile{}
	for _, f := range want {
		bySHA[f.SHA] = f
	}
	shas := slices.Sorted(maps.Keys(bySHA))
	held, err := blobs.HasBlobs(ctx, m.TenantID, shas)
	if err != nil {
		return nil, err
	}
	for i, s := range shas {
		if held[i] {
			delete(bySHA, s)
		}
	}
	return bySHA, nil
}

// readMissing reads every file of want, by path, that the tenant does not
// hold, and stores the text ones.
func (c *Crawler) readMissing(ctx context.Context, token string, m *Marketplace, sha string, want map[string]manifestFile, blobs tenantBlobs) (crawlRead, error) {
	read := crawlRead{skillMDs: map[string]string{}, notText: map[string]bool{}}
	todo, err := missingFiles(ctx, m, want, blobs)
	if err != nil || len(todo) == 0 {
		return read, err
	}
	missing := map[string]bool{}
	for s := range todo {
		missing[s] = true
	}

	var mu sync.Mutex
	batch, batchBytes := map[string][]byte{}, 0
	store := func(f manifestFile, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if !missing[f.SHA] {
			return nil
		}
		delete(missing, f.SHA)
		if !utf8.Valid(data) || slices.Contains(data, 0) {
			read.notText[f.SHA] = true
			return nil
		}
		if f.Path == skillFileName {
			read.skillMDs[f.SHA] = string(data)
		}
		batch[f.SHA], batchBytes = data, batchBytes+len(data)
		if batchBytes < blobBatchBytes {
			return nil
		}
		full := batch
		batch, batchBytes = map[string][]byte{}, 0
		return blobs.SetBlobs(ctx, m.TenantID, full, pendingTTL)
	}
	err = c.readTodo(ctx, token, m, sha, want, todo, func(sha string) bool { return missing[sha] }, store)
	if err == nil && len(missing) > 0 {
		err = fmt.Errorf("%w: %d files", errFilesMissing, len(missing))
	}
	// Files read before a failure are verified, so a retry within pendingTTL
	// keeps them. Storing the commit's head gives them the content TTL.
	if setErr := blobs.SetBlobs(ctx, m.TenantID, batch, pendingTTL); err == nil {
		err = setErr
	}
	if err != nil {
		return read, fmt.Errorf("read files of %s/%s@%s: %w", m.Owner, m.Repo, sha, err)
	}
	return read, nil
}

// readTodo reads the files of todo from one tarball when there are more than
// maxBlobReads, else one by one. An archive past its bounds leaves the files
// still missing to be read one by one.
func (c *Crawler) readTodo(ctx context.Context, token string, m *Marketplace, sha string, want, todo map[string]manifestFile, missing func(string) bool, store func(manifestFile, []byte) error) error {
	if len(todo) > maxBlobReads {
		// A file the archive leaves out or rewrites (export-ignore, eol,
		// export-subst) is read by its SHA, like the rest of an archive past
		// its bounds.
		err := c.readTarball(ctx, token, m, sha, want, store)
		if err != nil && !errors.Is(err, errArchiveTooLarge) {
			return err
		}
		maps.DeleteFunc(todo, func(sha string, _ manifestFile) bool { return !missing(sha) })
		if over(len(todo), c.limits.FallbackReads) {
			return fmt.Errorf("%w: %d files left, over fallbackReads (%d)", errArchiveLimit, len(todo), c.limits.FallbackReads)
		}
	}
	return c.readBlobs(ctx, token, m, todo, store)
}

// readBlobs reads each file of todo by its SHA.
func (c *Crawler) readBlobs(ctx context.Context, token string, m *Marketplace, todo map[string]manifestFile, store func(manifestFile, []byte) error) error {
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(perCrawlFetches)
	for _, f := range todo {
		g.Go(func() error {
			data, err := c.readBlob(gctx, token, m, f)
			if err != nil {
				return err
			}
			return store(f, data)
		})
	}
	return g.Wait()
}

// readTarball reads the files of want from the archive of commit sha. Only an
// archive entry whose path, below the archive's top folder, is a path of want
// is read, so a link, an absolute path or a ".." segment is never used. Each
// file's size and Git blob SHA must match the tree.
func (c *Crawler) readTarball(ctx context.Context, token string, m *Marketplace, sha string, want map[string]manifestFile, store func(manifestFile, []byte) error) error {
	return c.github.GetTarball(ctx, token, m.Owner, m.Repo, sha, func(r io.Reader) error {
		zr, err := gzip.NewReader(r)
		if err != nil {
			return err
		}
		// The wanted bounds count the skill files a crawl wants, so padding
		// outside the skill folders cannot trip them; the stream and entry
		// ceilings bound the work padding costs.
		tr := tar.NewReader(&boundedReader{r: zr, limit: streamCeiling(c.limits.ArchiveBytes)})
		var all, entries int
		var bytes int64
		for {
			if all++; all > maxArchiveEntries*archiveCeiling {
				return fmt.Errorf("%w: over %d entries", errArchiveTooLarge, maxArchiveEntries*archiveCeiling)
			}
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			f, ok := wantedEntry(h, want)
			if !ok {
				continue
			}
			entries++
			if entries > maxArchiveEntries || (c.limits.ArchiveBytes > 0 && h.Size > c.limits.ArchiveBytes-bytes) {
				return fmt.Errorf("%w: over %d entries or %d bytes of skill files", errArchiveTooLarge, maxArchiveEntries, c.limits.ArchiveBytes)
			}
			bytes += h.Size
			if h.Size != f.Size {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(tr, f.Size))
			if err != nil {
				return err
			}
			if gitblob.SHA(data) != f.SHA {
				continue
			}
			if err := store(f, data); err != nil {
				return err
			}
		}
	})
}

// wantedEntry returns the file of want an entry holds at its path below the
// archive's top folder. Links, devices and anything else not a regular file
// are never wanted, so their body is skipped unread.
func wantedEntry(h *tar.Header, want map[string]manifestFile) (manifestFile, bool) {
	_, rel, ok := strings.Cut(h.Name, "/")
	f, wanted := want[rel]
	return f, ok && wanted && h.Typeflag == tar.TypeReg
}

// streamCeiling is the most decompressed tarball a crawl reads: archiveCeiling
// times archiveBytes, never more than maxArchiveStream.
func streamCeiling(archiveBytes int64) int64 {
	if archiveBytes <= 0 || archiveBytes > maxArchiveStream/archiveCeiling {
		return maxArchiveStream
	}
	return archiveCeiling * archiveBytes
}

// boundedReader fails with errArchiveTooLarge once more than limit bytes are
// read. A zero limit is no bound.
type boundedReader struct {
	r           io.Reader
	limit, read int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if b.read += int64(n); over(b.read, b.limit) {
		return n, fmt.Errorf("%w: over %d decompressed bytes", errArchiveTooLarge, b.limit)
	}
	return n, err
}

var (
	// errFilesMissing is a crawl whose archive or blob reads lacked files the tree lists.
	errFilesMissing = errors.New("files of the tree were not read")
	// errBlobMismatch is a file whose content does not hash to its tree SHA.
	errBlobMismatch = errors.New("file content does not match its blob SHA")
	// errArchiveTooLarge is a tarball past its bounds.
	errArchiveTooLarge = errors.New("archive is too large")
	// errArchiveLimit is an abandoned tarball that left more than FallbackReads files.
	errArchiveLimit = errors.New("too many files left after the archive was abandoned")
	// errTenantBudget is a commit that would take its tenant past bytesPerTenant.
	errTenantBudget = errors.New("tenant skill storage budget exceeded")
)

// ResolveCommit returns the commit the Marketplace ref points at and the
// ETag of the answer. A non-empty etag returns ghclient.ErrNotModified when
// the ref still matches it.
func (c *Crawler) ResolveCommit(ctx context.Context, m *Marketplace, etag string) (string, string, error) {
	token, err := m.Token(ctx)
	if err != nil {
		return "", "", err
	}
	ref := m.Ref
	if ref == "" {
		ref = "HEAD"
	}
	sha, newETag, err := c.github.ResolveRef(ctx, token, m.Owner, m.Repo, ref, etag)
	if err != nil {
		return "", "", fmt.Errorf("resolve %s/%s@%s: %w", m.Owner, m.Repo, ref, err)
	}
	return sha, newETag, nil
}

// skillFolder is a folder holding a SKILL.md and its supporting files.
type skillFolder struct {
	path  string
	skill manifestFile
	files []manifestFile
}

// skillFolders finds every folder with a SKILL.md and assigns each other text
// blob to its deepest enclosing skill. Skills and files over the limits are
// skipped and logged.
func (c *Crawler) skillFolders(ctx context.Context, m *Marketplace, tree []ghclient.TreeEntry) []skillFolder {
	folders := c.findSkills(ctx, m, tree)
	kept := make(map[string]*skillFolder, len(folders))
	for _, f := range folders {
		kept[f.path] = f
	}
	// Every folder with a SKILL.md owns the files below it, kept or not, so a
	// skipped nested skill's files never reach its parent.
	skillDirs := map[string]bool{}
	for _, e := range tree {
		if e.Type == "blob" && path.Base(e.Path) == skillFileName {
			skillDirs[path.Dir(e.Path)] = true
		}
	}
	for _, e := range tree {
		if e.Type != "blob" || e.Mode == ghclient.SymlinkMode || path.Base(e.Path) == skillFileName || !isTextPath(e.Path) {
			continue
		}
		owner := kept[deepestSkill(e.Path, skillDirs)]
		switch {
		case owner == nil:
		case over(e.Size, c.limits.BytesPerFile):
			c.skip(ctx, m, e.Path, fmt.Sprintf("over bytesPerFile (%d)", c.limits.BytesPerFile))
		default:
			info := SkillFileInfo{Path: strings.TrimPrefix(e.Path, owner.path+"/"), Size: e.Size, Executable: e.Mode == ghclient.ExecutableMode}
			owner.files = append(owner.files, manifestFile{SkillFileInfo: info, SHA: e.SHA})
		}
	}

	out := make([]skillFolder, len(folders))
	for i, f := range folders {
		slices.SortFunc(f.files, func(a, b manifestFile) int { return strings.Compare(a.Path, b.Path) })
		if over(len(f.files), c.limits.FilesPerSkill) {
			for _, file := range f.files[c.limits.FilesPerSkill:] {
				c.skip(ctx, m, path.Join(f.path, file.Path), fmt.Sprintf("over filesPerSkill (%d)", c.limits.FilesPerSkill))
			}
			f.files = f.files[:c.limits.FilesPerSkill]
		}
		out[i] = *f
	}
	return out
}

// skillIdentity is the folder path without a leading skills root: a top-level
// skills/ or a top-level dot-folder followed by skills/ (.agents/skills/,
// .claude/skills/). It is empty for a folder not under such a root, which is
// never a copy of another skill.
func skillIdentity(dir string) string {
	parts := strings.Split(dir, "/")
	switch {
	case len(parts) > 1 && parts[0] == "skills":
		return strings.Join(parts[1:], "/")
	case len(parts) > 2 && strings.HasPrefix(parts[0], ".") && parts[1] == "skills":
		return strings.Join(parts[2:], "/")
	}
	return ""
}

// findSkills returns the folders holding a SKILL.md in path order, one per
// skill identity, up to skillsPerMarketplace and skillMdBytesPerMarketplace.
func (c *Crawler) findSkills(ctx context.Context, m *Marketplace, tree []ghclient.TreeEntry) []*skillFolder {
	var found []*skillFolder
	for _, e := range tree {
		if e.Type != "blob" || path.Base(e.Path) != skillFileName {
			continue
		}
		dir := path.Dir(e.Path)
		switch {
		case e.Mode == ghclient.SymlinkMode:
			c.skip(ctx, m, e.Path, "SKILL.md is a symbolic link")
		case dir == ".":
			c.skip(ctx, m, e.Path, "a SKILL.md at the repository root is not in a skill folder")
		case over(e.Size, c.limits.BytesPerFile):
			c.skip(ctx, m, dir, fmt.Sprintf("SKILL.md is over bytesPerFile (%d)", c.limits.BytesPerFile))
		default:
			found = append(found, &skillFolder{path: dir, skill: manifestFile{SkillFileInfo: SkillFileInfo{Path: skillFileName, Size: e.Size}, SHA: e.SHA}})
		}
	}
	slices.SortFunc(found, func(a, b *skillFolder) int { return strings.Compare(a.path, b.path) })

	folders := make([]*skillFolder, 0, len(found))
	var budget int64
	// The first kept folder in path order wins a skill kept under more than
	// one skills root. Duplicates use no budget.
	winners := make(map[string]string, len(found))
	for _, f := range found {
		id := skillIdentity(f.path)
		if win, dup := winners[id]; id != "" && dup {
			c.skip(ctx, m, f.path, "duplicate of "+win)
			continue
		}
		switch {
		case over(len(folders)+1, c.limits.SkillsPerMarketplace):
			c.skip(ctx, m, f.path, fmt.Sprintf("over skillsPerMarketplace (%d)", c.limits.SkillsPerMarketplace))
		case over(budget+f.skill.Size, c.limits.SkillMdBytesPerMarketplace):
			c.skip(ctx, m, f.path, fmt.Sprintf("over skillMdBytesPerMarketplace (%d)", c.limits.SkillMdBytesPerMarketplace))
		default:
			budget += f.skill.Size
			folders = append(folders, f)
			winners[id] = f.path
		}
	}
	return folders
}

// deepestSkill returns the nearest folder above p that holds a SKILL.md, or
// "".
func deepestSkill(p string, skillDirs map[string]bool) string {
	for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
		if skillDirs[dir] {
			return dir
		}
	}
	return ""
}

// FetchBlob reads the file f of m again by its Git blob SHA, for a blob Redis
// evicted.
func (c *Crawler) FetchBlob(ctx context.Context, m *Marketplace, f manifestFile) ([]byte, error) {
	token, err := m.Token(ctx)
	if err != nil {
		return nil, err
	}
	return c.readBlob(ctx, token, m, f)
}

// readBlob reads one file by its blob SHA, within the process's read bound,
// and checks it hashes to the SHA.
func (c *Crawler) readBlob(ctx context.Context, token string, m *Marketplace, f manifestFile) ([]byte, error) {
	if err := c.reads.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer c.reads.Release(1)
	data, err := c.github.GetBlob(ctx, token, m.Owner, m.Repo, f.SHA, f.Size)
	if err != nil {
		return nil, fmt.Errorf("read blob %s of %s/%s: %w", f.SHA, m.Owner, m.Repo, err)
	}
	if gitblob.SHA(data) != f.SHA {
		return nil, fmt.Errorf("%w: %s", errBlobMismatch, f.SHA)
	}
	return data, nil
}

// skip logs one skipped skill or file with the reason.
func (c *Crawler) skip(ctx context.Context, m *Marketplace, p, reason string) {
	c.logger.Warn(ctx, "skipping skill marketplace item",
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "path", Value: p},
		logging.Field{Key: "reason", Value: reason},
	)
}
