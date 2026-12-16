package sessionmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/gitblob"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// fakeBlobs serves file contents by blob SHA and records each request and SHA asked for.
type fakeBlobs struct {
	mu       sync.Mutex
	contents map[string]string
	asked    []string
	reqs     []skillsclient.BlobsRequest
	runs     []string
	err      error
}

func (f *fakeBlobs) FetchBlobs(_ context.Context, runID string, req skillsclient.BlobsRequest) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs, f.runs = append(f.reqs, req), append(f.runs, runID)
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, s := range req.Skills {
		for _, sha := range s.SHAs {
			f.asked = append(f.asked, sha)
			out[sha] = f.contents[sha]
		}
	}
	return out, nil
}

func (f *fakeBlobs) askedFor() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// skill builds a skill whose files hold contents by path, and adds them to blobs.
func skill(blobs *fakeBlobs, name string, files map[string]string, executable ...string) SessionSkill {
	s := SessionSkill{Name: name, Marketplace: "m", Path: "skills/" + name, Commit: "c", Bundles: []string{"tools"}}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		sha := gitblob.SHA([]byte(files[p]))
		if blobs.contents == nil {
			blobs.contents = map[string]string{}
		}
		blobs.contents[sha] = files[p]
		s.Files = append(s.Files, SkillFile{Path: p, Size: int64(len(files[p])), SHA: sha, Executable: slices.Contains(executable, p)})
	}
	return s
}

func testStore(t *testing.T, blobs *fakeBlobs) *skillStore {
	t.Helper()
	return newSkillStore(t.TempDir(), blobs, logging.NewLoggerWithOutput(io.Discard))
}

func TestWriteRunSkills(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "run-1")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(runfs.SkillsDir(workDir), ".claude", "skills", "old", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "first", "scripts/fill.py": "print()"}, "scripts/fill.py")
	skills := []SessionSkill{
		pdf,
		skill(blobs, "pdf", map[string]string{"SKILL.md": "second"}),
		skill(blobs, "../escape", map[string]string{"SKILL.md": "x"}),
		{Name: "bad-file", Files: []SkillFile{{Path: "../../etc/passwd", SHA: gitblob.SHA([]byte("x"))}}},
		{Name: "bad-sha", Files: []SkillFile{{Path: "SKILL.md", SHA: "../x"}}},
		skill(blobs, "..", map[string]string{"SKILL.md": "x"}),
	}
	store := testStore(t, blobs)
	valid := []SessionSkill{skills[0], skills[1], skills[2], skills[5]}
	if err := store.prepare(context.Background(), "run-1", valid); err != nil {
		t.Fatal(err)
	}
	skipped, err := writeRunSkills(workDir, skills, store)
	if err != nil {
		t.Fatal(err)
	}
	want := []skippedSkill{
		{name: "pdf", reason: "an earlier skill has this name"},
		{name: "../escape", reason: `invalid_name: name "../escape" is not one path element`},
		{name: "bad-file", reason: `invalid_path: file "../../etc/passwd" is outside the skill folder or names no blob`},
		{name: "bad-sha", reason: `invalid_path: file "SKILL.md" is outside the skill folder or names no blob`},
		{name: "..", reason: `invalid_name: name ".." is not one path element`},
	}
	if !slices.Equal(skipped, want) {
		t.Errorf("skipped = %v, want %v", skipped, want)
	}
	root := runfs.SkillsDir(workDir)
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	if got := read(".claude/skills/pdf/SKILL.md"); got != "first" {
		t.Errorf("pdf SKILL.md = %q, want the first skill's", got)
	}
	if got := read(".agents/skills/pdf/scripts/fill.py"); got != "print()" {
		t.Errorf("through .agents/skills = %q", got)
	}
	for _, f := range pdf.Files {
		copied, err := os.Stat(filepath.Join(root, ".claude/skills/pdf", f.Path))
		if err != nil {
			t.Fatal(err)
		}
		stored, err := os.Stat(store.blobPath(f))
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(copied, stored) {
			t.Errorf("%s shares the store's file, want a copy", f.Path)
		}
		// Only the owner execute bit is checked: the other bits follow the test runner's umask.
		if exec := copied.Mode()&0o100 != 0; exec != f.Executable {
			t.Errorf("%s mode = %v, want executable %v", f.Path, copied.Mode().Perm(), f.Executable)
		}
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a stale skill survived: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, ".claude", "skills")); len(entries) != 1 {
		t.Errorf("skill folders = %v, want only pdf", entries)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "escape")); !os.IsNotExist(err) {
		t.Errorf("a skill escaped its folder: %v", err)
	}

	// A run with no skills still gets an empty root for the sandbox mount.
	if _, err := writeRunSkills(workDir, nil, store); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, ".claude", "skills")); len(entries) != 0 {
		t.Errorf("skills after an empty write = %v", entries)
	}
}

// A skills root that is a symlink is refused, so the links cannot land elsewhere.
func TestWriteRunSkills_RefusesALinkedRoot(t *testing.T) {
	base := t.TempDir()
	workDir := filepath.Join(base, "run-1")
	victim := filepath.Join(base, "victim")
	for _, d := range []string{workDir, victim, runfs.ConfigDir(workDir)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(victim, runfs.SkillsDir(workDir)); err != nil {
		t.Fatal(err)
	}
	blobs := &fakeBlobs{}
	if _, err := writeRunSkills(workDir, []SessionSkill{skill(blobs, "pdf", map[string]string{"SKILL.md": "x"})}, testStore(t, blobs)); !errors.Is(err, errSkillsRootLink) {
		t.Errorf("err = %v, want errSkillsRootLink", err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Errorf("wrote through the link: %v", entries)
	}
}

// The store fetches only the files it lacks, each once across concurrent run
// starts, and refuses content that does not hash to its SHA.
func TestSkillStore_FetchesMissingOnly(t *testing.T) {
	blobs := &fakeBlobs{}
	a := skill(blobs, "a", map[string]string{"SKILL.md": "a", "notes.md": "shared"})
	b := skill(blobs, "b", map[string]string{"SKILL.md": "b", "notes.md": "shared"})
	store := testStore(t, blobs)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := store.prepare(context.Background(), "run-1", []SessionSkill{a, b}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := blobs.askedFor(); len(got) != 3 {
		t.Errorf("fetched %v, want the three distinct files once", got)
	}
	c := skill(blobs, "c", map[string]string{"SKILL.md": "c", "notes.md": "shared"})
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{a, c}); err != nil {
		t.Fatal(err)
	}
	if got := blobs.askedFor(); len(got) != 4 || got[3] != c.Files[0].SHA {
		t.Errorf("fetched %v, want only c's SKILL.md more", got)
	}

	bad := skill(&fakeBlobs{}, "bad", map[string]string{"SKILL.md": "real"})
	blobs.contents[bad.Files[0].SHA] = "forged"
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{bad}); !errors.Is(err, errBlobMismatch) {
		t.Errorf("forged content = %v, want errBlobMismatch", err)
	}
	if _, err := os.Stat(store.blobPath(bad.Files[0])); !os.IsNotExist(err) {
		t.Error("forged content was stored")
	}

	// A file named by a path rather than a blob SHA is never fetched or read.
	asked := len(blobs.askedFor())
	traversal := SessionSkill{Name: "t", Files: []SkillFile{{Path: "SKILL.md", SHA: "../../etc/passwd"}}}
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{traversal}); err != nil || len(blobs.askedFor()) != asked || store.blobPath(traversal.Files[0]) != "" {
		t.Errorf("a path as a SHA = %v after %d fetches, want none", err, len(blobs.askedFor())-asked)
	}
}

// Each run start asks skills-service, under the run's id, for the run's
// bundles and skills even when the store holds every file, so a revoked
// bundle grant refuses the next run start.
func TestSkillStore_ChecksEachRunStart(t *testing.T) {
	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "pdf"})
	store := testStore(t, blobs)
	for _, run := range []string{"run-1", "run-2"} {
		if err := store.prepare(context.Background(), run, []SessionSkill{pdf}); err != nil {
			t.Fatal(err)
		}
	}
	if len(blobs.reqs) != 2 || !slices.Equal(blobs.runs, []string{"run-1", "run-2"}) || !slices.Equal(blobs.reqs[1].Bundles, []string{"tools"}) ||
		len(blobs.reqs[1].Skills) != 1 || len(blobs.reqs[1].Skills[0].SHAs) != 0 {
		t.Errorf("requests = %+v for runs %v, want one per run start, the second naming the held skill with no SHAs", blobs.reqs, blobs.runs)
	}
	blobs.err = fmt.Errorf("refused: %w", skillsclient.ErrBundleForbidden)
	if err := store.prepare(context.Background(), "run-3", []SessionSkill{pdf}); !errors.Is(err, skillsclient.ErrBundleForbidden) {
		t.Errorf("revoked = %v, want ErrBundleForbidden", err)
	}
}

// A run whose bundle the agent may not use is answered 403 with the
// skill_bundle_forbidden code. kora-agents retries it only while the agent's
// grant may still be landing.
func TestHandleCreateSession_BundleForbidden(t *testing.T) {
	c, workspaces := sandboxTestController(t)
	c.skills = newSkillStore(workspaces, &fakeBlobs{err: skillsclient.ErrBundleForbidden}, discardLogger())
	pdf := skill(&fakeBlobs{}, "pdf", map[string]string{"SKILL.md": "pdf"})
	body, err := json.Marshal(map[string]any{"run_id": "run-1", "agent_type_id": "at-1", "agent_slug": "bot", "tenant_id": "t-1", "model": "m",
		"framework": "claude-code", "skills": []SessionSkill{pdf}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/session", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	c.handleCreateSession(w, r)
	if w.Code != http.StatusForbidden || c.registry.ActiveCount() != 0 || !strings.Contains(w.Body.String(), `"code":"skill_bundle_forbidden"`) {
		t.Errorf("status = %d, sessions %d, want 403 with skill_bundle_forbidden and no session; body: %s", w.Code, c.registry.ActiveCount(), w.Body.String())
	}
}

// A run that changes its copy of a skill file changes neither the store nor
// another run's copy.
func TestWriteRunSkills_RunsGetTheirOwnCopies(t *testing.T) {
	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "real"})
	store := testStore(t, blobs)
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{pdf}); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	var copies []string
	for _, run := range []string{"run-a", "run-b"} {
		workDir := filepath.Join(base, run)
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := writeRunSkills(workDir, []SessionSkill{pdf}, store); err != nil {
			t.Fatal(err)
		}
		copies = append(copies, filepath.Join(runfs.SkillsDir(workDir), ".claude/skills/pdf/SKILL.md"))
	}
	if err := os.WriteFile(copies[0], []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{copies[1], store.blobPath(pdf.Files[0])} {
		if got, _ := os.ReadFile(p); string(got) != "real" {
			t.Errorf("%s = %q after run-a changed its copy, want it untouched", p, got)
		}
	}
}

// A symlink in a run's skills folder cannot send a copy outside the folder.
func TestCopySkill_StaysInsideTheRoot(t *testing.T) {
	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "real"})
	store := testStore(t, blobs)
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{pdf}); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	dir, outside := filepath.Join(base, "skills"), filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(dir, skillsClaudeDir), outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, skillsClaudeDir, "pdf")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := copySkill(root, pdf, store); err == nil {
		t.Error("copySkill wrote through a symlink that leaves the root")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("wrote outside the root: %v", entries)
	}
}

// A stored file that no longer hashes to its SHA is fetched again before the
// next run copies it.
func TestSkillStore_RefetchesACorruptFile(t *testing.T) {
	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "real"})
	store := testStore(t, blobs)
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{pdf}); err != nil {
		t.Fatal(err)
	}
	p := store.blobPath(pdf.Files[0])
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{pdf}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	fi, _ := os.Stat(p)
	if err != nil || string(data) != "real" || fi.Mode().Perm()&0o222 != 0 || len(blobs.askedFor()) != 2 {
		t.Errorf("store = %q, %v, mode %v after %d fetches, want the file fetched again", data, err, fi.Mode().Perm(), len(blobs.askedFor()))
	}
}

// A run whose skill files cannot be fetched is answered 503 before any session
// exists, which kora-agents retries.
func TestHandleCreateSession_SkillFetchFails(t *testing.T) {
	c, workspaces := sandboxTestController(t)
	blobs := &fakeBlobs{err: errors.New("skills-service down")}
	c.skills = newSkillStore(workspaces, blobs, discardLogger())
	pdf := skill(&fakeBlobs{}, "pdf", map[string]string{"SKILL.md": "pdf"})
	body, err := json.Marshal(map[string]any{"run_id": "run-1", "agent_type_id": "at-1", "agent_slug": "bot", "tenant_id": "t-1", "model": "m",
		"framework": "claude-code", "skills": []SessionSkill{pdf}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/session", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	c.handleCreateSession(w, r)
	if w.Code != http.StatusServiceUnavailable || c.registry.ActiveCount() != 0 {
		t.Errorf("status = %d, sessions %d, want 503 and no session; body: %s", w.Code, c.registry.ActiveCount(), w.Body.String())
	}
}

// The sweep removes a file no run copied for storeKeep, and keeps the rest.
func TestSkillStore_Sweep(t *testing.T) {
	blobs := &fakeBlobs{}
	kept := skill(blobs, "kept", map[string]string{"SKILL.md": "kept"})
	gone := skill(blobs, "gone", map[string]string{"SKILL.md": "gone"})
	store := testStore(t, blobs)
	if err := store.prepare(context.Background(), "run-1", []SessionSkill{gone, kept}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-storeKeep - time.Hour)
	if err := os.Chtimes(store.blobPath(gone.Files[0]), old, old); err != nil {
		t.Fatal(err)
	}
	store.lastSweep = time.Time{}
	store.sweep(context.Background())
	if _, err := os.Stat(store.blobPath(gone.Files[0])); !os.IsNotExist(err) {
		t.Errorf("an old file survived: %v", err)
	}
	if _, err := os.Stat(store.blobPath(kept.Files[0])); err != nil {
		t.Errorf("a recent file was swept: %v", err)
	}
}

// A blob lost between prepare and copy fails the start, even after another
// file of the same skill has already been copied.
func TestACPRunner_CopyFailureStopsStart(t *testing.T) {
	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "first", "run.sh": "second"})
	cfg := testACPConfig(newFakeACPAgent(t), &fakeACPProfile{})
	cfg.Skills = []SessionSkill{pdf}
	cfg.SkillStore = testStore(t, blobs)
	if err := cfg.SkillStore.prepare(t.Context(), "run-1", cfg.Skills); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg.SkillStore.blobPath(pdf.Files[1])); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "run-1")
	r := newACPRunner(cfg)
	if err := r.Start(t.Context(), dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("start = %v, want a missing file", err)
	}
	if _, err := os.Stat(filepath.Join(runfs.SkillsDir(dir), skillsClaudeDir, "pdf")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial skill folder survived: %v", err)
	}
}

func TestACPRunner_ResumeKeepsRunSkillsAfterStoreSweep(t *testing.T) {
	blobs := &fakeBlobs{}
	pdf := skill(blobs, "pdf", map[string]string{"SKILL.md": "original"})
	a := newFakeACPAgent(t)
	a.caps = map[string]any{"loadSession": true}
	cfg := testACPConfig(a, &fakeACPProfile{})
	cfg.Skills = []SessionSkill{pdf}
	cfg.SkillStore = testStore(t, blobs)
	dir := filepath.Join(t.TempDir(), "run-1")
	if err := cfg.SkillStore.prepare(t.Context(), "run-1", cfg.Skills); err != nil {
		t.Fatal(err)
	}
	if _, err := writeRunSkills(dir, cfg.Skills, cfg.SkillStore); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg.SkillStore.blobPath(pdf.Files[0])); err != nil {
		t.Fatal(err)
	}
	cfg.ResumeSessionID = "previous"
	r := newACPRunner(cfg)
	if err := r.Start(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if got, err := os.ReadFile(filepath.Join(runfs.SkillsDir(dir), skillsClaudeDir, "pdf", "SKILL.md")); err != nil || string(got) != "original" {
		t.Errorf("resumed skill = %q, %v", got, err)
	}
}
