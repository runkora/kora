package sessionmanager

import (
	"path/filepath"
	"slices"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
)

// acpSkills identifies the delivered manifests by the two paths the runner
// exposes. A checkout can contain a different skill with the same name.
type acpSkills struct {
	root  string
	names map[string]bool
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
	return acpSkills{root: runfs.SkillsDir(workDir), names: names}
}

// owns compares exact adapter paths. Cleaning a supplied path could admit a
// different directory through a symlink and "..".
func (s acpSkills) owns(name, dir string) bool {
	return s.names[name] && (dir == filepath.Join(s.root, skillsClaudeDir, name) || dir == filepath.Join(s.root, ".agents/skills", name))
}
