package sessionmanager

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
	"github.com/runkora/kora/backend/internal/platform/gitblob"
)

// Bundle skill delivery (docs/adr/2026-11-26-skill-bundles.md, Decision 6).

// skillsClaudeDir holds one folder per skill under the skills root. .agents/skills
// links to it, so Claude Code and Codex find the same skills.
const (
	skillsClaudeDir = ".claude/skills"
	skillsAgentsDir = ".agents/skills"
)

// skippedSkill is a skill writeRunSkills left out, with why.
type skippedSkill struct {
	name, reason string
}

// errSkillsRootLink refuses a skills root or config dir that is a symlink, which would point the writes elsewhere.
var errSkillsRootLink = errors.New("skills root is a symlink")

// writeRunSkills replaces the run's skills root with skills, each in its own
// folder, every file copied from the store with its Marketplace mode, 0755 for
// an executable and 0644 otherwise. Folders are 0700, since the agent and
// sandbox pods run as the same user. A skill whose name is not one path
// element, or with a file path outside its folder, is not written; of two
// skills with one name the first is.
func writeRunSkills(workDir string, skills []SessionSkill, store *skillStore) ([]skippedSkill, error) {
	dir := runfs.SkillsDir(workDir)
	for _, p := range []string{runfs.ConfigDir(workDir), dir} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", errSkillsRootLink, p)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create skills root: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open skills root: %w", err)
	}
	defer func() { _ = root.Close() }()
	for _, stale := range []string{".claude", ".agents"} {
		if err := root.RemoveAll(stale); err != nil {
			return nil, fmt.Errorf("clear %s: %w", stale, err)
		}
	}
	if err := root.MkdirAll(skillsClaudeDir, 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", skillsClaudeDir, err)
	}
	if err := root.Mkdir(".agents", 0o700); err != nil {
		return nil, fmt.Errorf("create .agents: %w", err)
	}
	if err := root.Symlink("../"+skillsClaudeDir, skillsAgentsDir); err != nil {
		return nil, fmt.Errorf("link .agents/skills: %w", err)
	}
	var skipped []skippedSkill
	written := map[string]bool{}
	for _, s := range skills {
		if reason := skillRejection(s, written); reason != "" {
			skipped = append(skipped, skippedSkill{name: s.Name, reason: reason})
			continue
		}
		// The run record lists every accepted manifest as delivered.
		// A partial copy must fail the start before the harness sees it.
		if err := copySkill(root, s, store); err != nil {
			return nil, fmt.Errorf("write skill %q: %w", s.Name, err)
		}
		written[s.Name] = true
	}
	return skipped, nil
}

// skillRejection is why s cannot be written, or "". It applies the client's
// SessionSkill.Check rule, which kora-agents also applies before it records a run's skills.
func skillRejection(s SessionSkill, written map[string]bool) string {
	if err := s.Check(); err != nil {
		return err.Error()
	}
	if written[s.Name] {
		return "an earlier skill has this name"
	}
	return ""
}

// copySkill copies every file of s from the store under its folder, through
// root so no path leaves it. Each run gets its
// own copy, so a run that changes a file changes only its own.
func copySkill(root *os.Root, s SessionSkill, store *skillStore) error {
	folder := filepath.Join(skillsClaudeDir, s.Name)
	now := time.Now()
	for _, f := range s.Files {
		target := filepath.Join(folder, f.Path)
		if err := root.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return errors.Join(fmt.Errorf("create folder for %q: %w", f.Path, err), root.RemoveAll(folder))
		}
		src := store.blobPath(f)
		data, err := os.ReadFile(src)
		if err == nil && gitblob.SHA(data) != f.SHA {
			err = fmt.Errorf("%w: %s", errBlobMismatch, f.SHA)
		}
		if err == nil {
			err = root.WriteFile(target, data, fileMode(f))
		}
		if err != nil {
			return errors.Join(fmt.Errorf("copy %q: %w", f.Path, err), root.RemoveAll(folder))
		}
		// The time of the last copy keeps the file from the store's sweep.
		_ = os.Chtimes(src, now, now)
	}
	return nil
}

// fileMode is the mode of a skill file in a run folder: its Marketplace mode.
func fileMode(f SkillFile) os.FileMode {
	if f.Executable {
		return 0o755
	}
	return 0o644
}
