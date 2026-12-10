package skills

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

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

// A crawl resolves the ref once and reads the tree and every file at that
// commit. Skills are identified by folder and come back in path order.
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

	g.treeTag = `W/"tree"`
	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), m, testSHA, "")
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	if list.SHA != testSHA || list.TreeETag != g.treeTag || list.SkillCount != len(list.Skills) {
		t.Errorf("SHA %q tree ETag %q count %d, want the commit, the tree's ETag and the skill count", list.SHA, list.TreeETag, list.SkillCount)
	}
	if want := []string{"other/pdf=pdf", "skills/Alpha=Alpha", "skills/pdf=pdf", "skills/pdf/nested=nested"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
	pdf := list.Skills[slices.IndexFunc(list.Skills, func(s skillRecord) bool { return s.Path == "skills/pdf" })]
	if want := []SkillFileInfo{{Path: "reference.md", Size: 3}, {Path: "scripts/run.py", Size: 7}}; !slices.Equal(infos(pdf.Files), want) {
		t.Errorf("pdf files = %v, want text files relative to the folder, nested skill's files excluded", pdf.Files)
	}
	if pdf.Files[0].SHA != blobSHA("ref") || pdf.Files[1].SHA != blobSHA("print()") {
		t.Errorf("pdf files = %v, want each file's blob SHA from the tree", pdf.Files)
	}
	if !strings.Contains(pdf.Content, "Use pypdf.") {
		t.Errorf("content = %q, want the full SKILL.md", pdf.Content)
	}
	for _, p := range g.fetchedPaths() {
		if !strings.HasSuffix(p, "/SKILL.md") {
			t.Errorf("crawl fetched %s, want only SKILL.md files", p)
		}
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
	g.treeTag = `"t1"`
	if _, err := c.Crawl(context.Background(), m, testSHA, `"t1"`); !errors.Is(err, ghclient.ErrNotModified) || len(g.fetchedPaths()) != 0 {
		t.Errorf("Crawl with the current tree ETag = %v after %d fetches, want ErrNotModified and none", err, len(g.fetchedPaths()))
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
	limits := Limits{SkillsPerMarketplace: 2, FilesPerSkill: 2, BytesPerFile: 1000}

	list, err := NewCrawler(g, limits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a=a", "b=b"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want the first two folders; big skipped for size", crawlNames(list))
	}
	if want := []SkillFileInfo{{Path: "one.md", Size: 1}, {Path: "three.md", Size: 1}}; !slices.Equal(infos(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want two, huge.md skipped for size", list.Skills[0].Files)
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
	list, err := NewCrawler(g, Limits{SkillMdBytesPerMarketplace: budget}, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a=a", "c=c"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v: b passes the budget, c still fits", crawlNames(list), want)
	}
	if len(list.Skills[0].Files) != 2 {
		t.Errorf("files = %v, want both with no file cap", list.Skills[0].Files)
	}
}

// A symbolic link is never read: its tree size is the link path, while the
// contents API returns the target.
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
	list, err := NewCrawler(g, testLimits, logging.NewLoggerWithOutput(&logs)).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"real=real"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
	if want := []SkillFileInfo{{Path: "notes.md", Size: 5}}; !slices.Equal(infos(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want the symlinked file left out", list.Skills[0].Files)
	}
	if slices.Contains(g.fetchedPaths(), "link/SKILL.md") || !strings.Contains(logs.String(), "SKILL.md is a symbolic link") {
		t.Errorf("symlinked SKILL.md was fetched or not logged: %v", g.fetchedPaths())
	}
}

// A failed fetch is retried once, except a missing file or a rate limit.
func TestCrawl_RetriesAFailedFetchOnce(t *testing.T) {
	g := repo(map[string]string{
		"flaky/SKILL.md":   skillMD("flaky", "F.", ""),
		"missing/SKILL.md": skillMD("missing", "M.", ""),
	})
	g.failOnce = map[string]error{
		"flaky/SKILL.md":   ghclient.ErrUnexpectedStatus,
		"missing/SKILL.md": ghclient.ErrNotFound,
	}
	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"flaky=flaky"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v: flaky retried, missing not", crawlNames(list), want)
	}
	count := map[string]int{}
	for _, p := range g.fetchedPaths() {
		count[p]++
	}
	if count["flaky/SKILL.md"] != 2 || count["missing/SKILL.md"] != 1 {
		t.Errorf("fetches = %v, want flaky twice and missing once", count)
	}

	g = repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", "")})
	g.failOnce = map[string]error{"a/SKILL.md": fmt.Errorf("%w: %w", ghclient.ErrUnavailable, ghclient.ErrRateLimited)}
	if _, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, ""); !errors.Is(err, ghclient.ErrRateLimited) || len(g.fetchedPaths()) != 1 {
		t.Errorf("rate limit = %v after %d fetches, want no retry", err, len(g.fetchedPaths()))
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
	list, err := NewCrawler(g, limits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"skills/a=a"}; !slices.Equal(crawlNames(list), want) {
		t.Fatalf("skills = %v, want %v", crawlNames(list), want)
	}
	if want := []SkillFileInfo{{Path: "notes.md", Size: 7}}; !slices.Equal(infos(list.Skills[0].Files), want) {
		t.Errorf("files = %v, want %v: b's file must not reach a", list.Skills[0].Files, want)
	}
}

// Content that is not text is the same on every crawl, so it does not make
// the list partial. A failed download does.
func TestCrawl_PartialOnlyForDownloadsThatMayPass(t *testing.T) {
	g := repo(map[string]string{
		"a/SKILL.md": skillMD("a", "A.", ""),
		"b/SKILL.md": "---\nname: b\n\x00",
	})
	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil || list.Partial {
		t.Errorf("binary SKILL.md = partial %v, %v, want a complete list", list.Partial, err)
	}
	g = repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", ""), "b/SKILL.md": skillMD("b", "B.", "")})
	g.failOnce = map[string]error{"b/SKILL.md": ghclient.ErrNotFound}
	if list, err = NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, ""); err != nil || !list.Partial {
		t.Errorf("failed download = partial %v, %v, want partial", list.Partial, err)
	}
}

// An outage aborts the crawl; a broken skill is only skipped.
func TestCrawl_Errors(t *testing.T) {
	m := testMarketplace(t, "example", "m")
	g := repo(map[string]string{"a/SKILL.md": skillMD("a", "A.", "")})
	g.fetchErr = ghclient.ErrUnavailable
	if _, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), m, testSHA, ""); !errors.Is(err, ghclient.ErrUnavailable) {
		t.Errorf("Crawl = %v, want ErrUnavailable", err)
	}

	g = repo(nil)
	g.refErr = ghclient.ErrNotFound
	if _, _, err := NewCrawler(g, testLimits, discard()).ResolveCommit(context.Background(), m, ""); !errors.Is(err, ghclient.ErrNotFound) {
		t.Errorf("ResolveCommit = %v, want ErrNotFound", err)
	}

	noKey := &Marketplace{TenantID: "example", Marketplace: m.Marketplace}
	if _, err := NewCrawler(repo(nil), testLimits, discard()).Crawl(context.Background(), noKey, testSHA, ""); !errors.Is(err, ErrCredentialUnavailable) {
		t.Errorf("Crawl without a key = %v, want ErrCredentialUnavailable", err)
	}
}

// A file is read at the commit. One that is not text or longer than its tree
// size is not found; an outage fails the read.
func TestFetchFile(t *testing.T) {
	g := repo(map[string]string{
		"skills/pdf/a.md": "a", "skills/pdf/bin.json": "\x00\x01", "skills/pdf/long.md": "longer than the tree says",
	})
	c := NewCrawler(g, testLimits, discard())
	m := testMarketplace(t, "example", "m")
	if got, err := c.FetchFile(context.Background(), m, testSHA, "skills/pdf/a.md", 1); err != nil || got != "a" {
		t.Errorf("FetchFile = %q, %v", got, err)
	}
	for p, size := range map[string]int64{"skills/pdf/bin.json": 2, "skills/pdf/long.md": 4} {
		if _, err := c.FetchFile(context.Background(), m, testSHA, p, size); !errors.Is(err, ErrFileNotFound) {
			t.Errorf("FetchFile %s = %v, want ErrFileNotFound", p, err)
		}
	}
	g.fetchErr = ghclient.ErrUnavailable
	if _, err := c.FetchFile(context.Background(), m, testSHA, "skills/pdf/a.md", 1); !errors.Is(err, ghclient.ErrUnavailable) {
		t.Errorf("FetchFile during an outage = %v, want ErrUnavailable", err)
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
	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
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
	list, err := NewCrawler(g, testLimits, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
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
	list, err := NewCrawler(g, Limits{SkillsPerMarketplace: 2}, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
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
	list, err := NewCrawler(g, Limits{SkillMdBytesPerMarketplace: 150}, discard()).Crawl(context.Background(), testMarketplace(t, "example", "m"), testSHA, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".claude/skills/big=big", "other/pdf=pdf", "skills/other/pdf=pdf"}; !slices.Equal(crawlNames(list), want) {
		t.Errorf("skills = %v, want %v", crawlNames(list), want)
	}
}
