package sessionmanager

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
)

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

	skipped, err := writeRunSkills(workDir, []SessionSkill{
		{Name: "pdf", Files: map[string]string{"SKILL.md": "first", "scripts/fill.py": "print()"}, Executable: []string{"scripts/fill.py"}},
		{Name: "pdf", Files: map[string]string{"SKILL.md": "second"}},
		{Name: "../escape", Files: map[string]string{"SKILL.md": "x"}},
		{Name: "bad-file", Files: map[string]string{"SKILL.md": "x", "../../etc/passwd": "x", "../zz": "x"}},
		{Name: "..", Files: map[string]string{"SKILL.md": "x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []skippedSkill{
		{name: "pdf", reason: "an earlier skill has this name"},
		{name: "../escape", reason: "name is not one path element"},
		{name: "bad-file", reason: `file "../../etc/passwd" is outside the skill folder`},
		{name: "..", reason: "name is not one path element"},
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
	// Only the owner execute bit is checked: the other bits follow the test runner's umask.
	for rel, exec := range map[string]bool{".claude/skills/pdf/scripts/fill.py": true, ".claude/skills/pdf/SKILL.md": false} {
		fi, err := os.Stat(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode()&0o100 != 0; got != exec {
			t.Errorf("%s mode = %v, want executable %v", rel, fi.Mode().Perm(), exec)
		}
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a stale skill survived: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, ".claude", "skills"))
	if len(entries) != 1 {
		t.Errorf("skill folders = %v, want only pdf", entries)
	}
	// "../escape" under .claude/skills would land at .claude/escape.
	if _, err := os.Stat(filepath.Join(root, ".claude", "escape")); !os.IsNotExist(err) {
		t.Errorf("a skill escaped its folder: %v", err)
	}

	// A run with no skills still gets an empty root for the sandbox mount.
	if _, err := writeRunSkills(workDir, nil); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, ".claude", "skills")); len(entries) != 0 {
		t.Errorf("skills after an empty write = %v", entries)
	}
}

func TestProfilesAddTheSkillsRoot(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "run-1")
	want := []string{runfs.SkillsDir(workDir)}
	if got := (&claudeProfile{}).SessionParams(workDir).AdditionalDirectories; !slices.Equal(got, want) {
		t.Errorf("claude = %v", got)
	}
	if got := (&codexProfile{}).SessionParams(workDir).AdditionalDirectories; !slices.Equal(got, want) {
		t.Errorf("codex = %v", got)
	}
}

// A skills root that is a symlink is refused, so the writes cannot land elsewhere.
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
	if _, err := writeRunSkills(workDir, []SessionSkill{{Name: "pdf", Files: map[string]string{"SKILL.md": "x"}}}); !errors.Is(err, errSkillsRootLink) {
		t.Errorf("err = %v, want errSkillsRootLink", err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Errorf("wrote through the link: %v", entries)
	}
}
