package sessionmanager

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
	smclient "github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
)

// Bundle skill delivery (docs/adr/2026-11-26-skill-bundles.md, Decision 6).

// skillsClaudeDir holds one folder per skill under the skills root. .agents/skills
// links to it, so Claude Code and Codex find the same skills.
const skillsClaudeDir = ".claude/skills"

// skippedSkill is a skill writeRunSkills left out, with why.
type skippedSkill struct {
	name, reason string
}

// errSkillsRootLink refuses a skills root or config dir that is a symlink, which would point the writes elsewhere.
var errSkillsRootLink = errors.New("skills root is a symlink")

// writeRunSkills replaces the run's skills root with skills, each in its own
// folder, owner-only: the agent and sandbox pods run as the same user. Files
// keep their Marketplace mode, 0755 for an executable and 0644 otherwise. A skill
// whose name is not one path element, or with a file path outside its folder,
// is not written; of two skills with one name the first is.
func writeRunSkills(workDir string, skills []SessionSkill) ([]skippedSkill, error) {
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
	if err := root.Symlink("../.claude/skills", ".agents/skills"); err != nil {
		return nil, fmt.Errorf("link .agents/skills: %w", err)
	}
	var skipped []skippedSkill
	written := map[string]bool{}
	for _, s := range skills {
		reason := skillRejection(s, written)
		if reason == "" {
			reason = writeSkill(root, s)
		}
		if reason != "" {
			skipped = append(skipped, skippedSkill{name: s.Name, reason: reason})
			continue
		}
		written[s.Name] = true
	}
	return skipped, nil
}

// skillRejection is why s cannot be written, or "". It applies the client's
// SessionSkill.Writable rule, which kora-agents also applies before it records a run's skills.
func skillRejection(s SessionSkill, written map[string]bool) string {
	if (smclient.SessionSkill{Name: s.Name, Files: s.Files}).Writable() {
		if written[s.Name] {
			return "an earlier skill has this name"
		}
		return ""
	}
	if !(smclient.SessionSkill{Name: s.Name}).Writable() {
		return "name is not one path element"
	}
	for path := range s.Files {
		if !filepath.IsLocal(path) {
			return fmt.Sprintf("file %q is outside the skill folder", path)
		}
	}
	return "not writable"
}

// writeSkill writes every file of s under its folder, or returns why it could not.
func writeSkill(root *os.Root, s SessionSkill) string {
	folder := filepath.Join(skillsClaudeDir, s.Name)
	for path, content := range s.Files {
		target := filepath.Join(folder, path)
		if err := root.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return errorReason(root.RemoveAll(folder), fmt.Errorf("create folder for %q: %w", path, err))
		}
		mode := os.FileMode(0o644)
		if slices.Contains(s.Executable, path) {
			mode = 0o755
		}
		if err := root.WriteFile(target, []byte(content), mode); err != nil {
			return errorReason(root.RemoveAll(folder), fmt.Errorf("write %q: %w", path, err))
		}
	}
	return ""
}

// errorReason joins a write failure with any failure to remove the partial folder.
func errorReason(cleanup, err error) string {
	return errors.Join(err, cleanup).Error()
}
