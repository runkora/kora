package sessionmanager

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
)

// acpSkills identifies the delivered manifests by the two paths the runner
// exposes. A checkout can contain a different skill with the same name.
type acpSkills struct {
	workDir string
	root    string
	names   map[string]bool
}

func indexACPSkills(workDir string, skills []SessionSkill) acpSkills {
	if len(skills) == 0 {
		return acpSkills{}
	}
	names := make(map[string]bool, len(skills))
	for _, skill := range skills {
		if skill.Check() != nil {
			continue
		}
		_, duplicate := names[skill.Name]
		names[skill.Name] = !duplicate && skill.Commit != "" && slices.ContainsFunc(skill.Files, func(f SkillFile) bool {
			return f.Path == "SKILL.md"
		})
	}
	return acpSkills{workDir: workDir, root: runfs.SkillsDir(workDir), names: names}
}

// Claude's native Skill call supplies a name without its source directory.
// A checkout or user skill with that name makes attribution ambiguous.
// Check at call time because the checkout can arrive after the session starts.
func (s acpSkills) uniqueClaudeSkill(name string) bool {
	if !s.names[name] {
		return false
	}
	root, err := os.OpenRoot(s.workDir)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, base := range []string{".", filepath.Base(runfs.HomeDir(s.workDir))} {
		for _, candidate := range []string{filepath.Join(base, skillsClaudeDir, name), filepath.Join(base, ".claude/commands", name+".md")} {
			if _, err := root.Lstat(candidate); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		}
	}
	return true
}

// owns compares exact adapter paths. Cleaning a supplied path could admit a
// different directory through a symlink and "..".
func (s acpSkills) owns(name, dir string) bool {
	return s.names[name] && (dir == filepath.Join(s.root, skillsClaudeDir, name) || dir == filepath.Join(s.root, skillsAgentsDir, name))
}
